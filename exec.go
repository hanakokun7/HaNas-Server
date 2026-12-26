package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	mrand "math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func hashPassword(password string) (string, error) {
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), 14)
	return string(bytes), err
}

func checkPasswordHash(password, hash string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

func initJWTSecret() error {
	var config Config
	err := db.First(&config, "`key` = ?", "jwt_secret").Error
	if err != nil {
		if err != gorm.ErrRecordNotFound {
			return fmt.Errorf("failed to load jwt secret: %w", err)
		}
		b := make([]byte, 32)
		for i := range b {
			b[i] = byte(mrand.Intn(256))
		}
		jwtSecret = base64.StdEncoding.EncodeToString(b)
		config = Config{
			Key:   "jwt_secret",
			Value: jwtSecret,
		}
		if err := db.Create(&config).Error; err != nil {
			return fmt.Errorf("failed to save jwt secret: %w", err)
		}
		fmt.Println("Generated new JWT secret")
	} else {
		jwtSecret = config.Value
		fmt.Println("Loaded JWT secret from database")
	}
	return nil
}

func generateToken(userID uint, username string) (string, error) {
	claims := &Claims{
		UserID:   userID,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(876000 * time.Hour)), // ~100 years
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(jwtSecret))
}

func return_root(userID uint) Node {
	var root Node
	db.Preload("Ko").First(&root, "oya_id IS NULL AND user_id = ?", userID)
	if len(root.Ko) > 1 {
		sort.Slice(root.Ko, func(i, j int) bool {
			if root.Ko[i].IsDir != root.Ko[j].IsDir {
				return root.Ko[i].IsDir
			}
			return root.Ko[i].Name < root.Ko[j].Name
		})
	}
	for i := range root.Ko {
		if root.Ko[i].Fid != nil {
			p := fmt.Sprintf("%s/%d", acfg.DataDir, *root.Ko[i].Fid)
			if st, err := os.Stat(p); err == nil {
				root.Ko[i].Size = st.Size()
			}
		} else if root.Ko[i].IsDir {
			root.Ko[i].Size = calculateDirSize(root.Ko[i].ID, userID)
		}
		var childShare Share
		if err := db.First(&childShare, "node_id = ? AND user_id = ?", root.Ko[i].ID, userID).Error; err == nil {
			root.Ko[i].ShareToken = childShare.Token
		}
	}
	return root
}

func getnode(id uint, userID uint) Node {
	var node Node
	db.Preload("Ko").First(&node, "id = ? AND user_id = ? AND del_f = ?", id, userID, false)
	node.Path = return_path(node, userID)
	if node.Fid != nil {
		p := fmt.Sprintf("%s/%d", acfg.DataDir, *node.Fid)
		if st, err := os.Stat(p); err == nil {
			node.Size = st.Size()
		}
	} else {
		node.Size = calculateDirSize(node.ID, userID)
	}
	var share Share
	if err := db.First(&share, "node_id = ? AND user_id = ?", node.ID, userID).Error; err == nil {
		node.ShareToken = share.Token
	}
	if len(node.Ko) > 1 {
		sort.Slice(node.Ko, func(i, j int) bool {
			if node.Ko[i].IsDir != node.Ko[j].IsDir {
				return node.Ko[i].IsDir
			}
			return node.Ko[i].Name < node.Ko[j].Name
		})
	}
	for i := range node.Ko {
		if node.Ko[i].Fid != nil {
			p := fmt.Sprintf("%s/%d", acfg.DataDir, *node.Ko[i].Fid)
			if st, err := os.Stat(p); err == nil {
				node.Ko[i].Size = st.Size()
			}
		} else if node.Ko[i].IsDir {
			node.Ko[i].Size = calculateDirSize(node.Ko[i].ID, userID)
		}
		var childShare Share
		if err := db.First(&childShare, "node_id = ? AND user_id = ?", node.Ko[i].ID, userID).Error; err == nil {
			node.Ko[i].ShareToken = childShare.Token
		}
	}
	return node
}

func UploadFile(reader io.Reader) (uint, error) {
	if err := os.MkdirAll(acfg.DataDir, 0755); err != nil {
		return 0, fmt.Errorf("cannot create data dir: %w", err)
	}
	uploadMutex.Lock()
	r := mrand.New(mrand.NewSource(time.Now().UnixNano()))
	var filename uint
	for {
		filename = uint(r.Intn(100000000))
		filepath := fmt.Sprintf("%s/%d", acfg.DataDir, filename)
		file, err := os.OpenFile(filepath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			uploadMutex.Unlock()
			return 0, fmt.Errorf("cannot create file: %w", err)
		}
		uploadMutex.Unlock()
		_, err = io.Copy(file, reader)
		file.Close()
		if err != nil {
			os.Remove(filepath)
			return 0, fmt.Errorf("cannot write file: %w", err)
		}
		break
	}
	return filename, nil
}

func UploadNode(filename string, reader io.Reader, isDir bool, oyaID *uint, userID uint) (uint, error) {
	var nodeID uint
	err := db.Transaction(func(tx *gorm.DB) error {
		var existing Node
		err := tx.First(&existing, "name = ? AND oya_id = ? AND user_id = ?", filename, oyaID, userID).Error
		if err == nil {
			if isDir {
				return fmt.Errorf("item_exists")
			}
			if !existing.IsDir {
				if !UpdateNode(existing.Fid, reader) {
					return fmt.Errorf("failed to update existing node")
				}
			} else {
				if err := DeleteNodeRecursive(tx, existing.ID, userID); err != nil {
					return fmt.Errorf("failed to remove existing target: %w", err)
				}
				goto newfile
			}
			existing.UpdatedAt = time.Now()
			if existing.Del_f {
				var trs Trash
				err := tx.Select("nid").First(&trs, "nid = ? AND user_id = ?", existing.ID, userID).Error
				if err == nil {
					existing.Del_f = false
					if err := tx.Delete(&trs).Error; err != nil {
						return fmt.Errorf("failed to remove trash record: %w", err)
					}
				} else if err != gorm.ErrRecordNotFound {
					return err
				}
			}
			if err := tx.Save(&existing).Error; err != nil {
				return fmt.Errorf("failed to update timestamp: %w", err)
			}
			nodeID = existing.ID
			return nil
		}
		if err != gorm.ErrRecordNotFound {
			return err
		}
		if isDir {
			newNode := Node{
				UserID: userID,
				Name:   filename,
				IsDir:  true,
				OyaID:  oyaID,
			}
			if result := tx.Create(&newNode); result.Error != nil {
				return result.Error
			}
			nodeID = newNode.ID
			return nil
		}
	newfile:
		fid, err := UploadFile(reader)
		if err != nil {
			return err
		}
		newNode := Node{
			UserID: userID,
			Fid:    &fid,
			Name:   filename,
			IsDir:  false,
			OyaID:  oyaID,
		}
		if result := tx.Create(&newNode); result.Error != nil {
			return result.Error
		}
		nodeID = newNode.ID
		return nil
	})
	return nodeID, err
}

func UpdateNode(fid *uint, reader io.Reader) bool {
	if fid == nil {
		return false
	}
	fileLocks.Lock()
	lock, exists := fileLocks.m[*fid]
	if !exists {
		lock = &sync.RWMutex{}
		fileLocks.m[*fid] = lock
	}
	fileLocks.Unlock()
	lock.Lock()
	defer lock.Unlock()
	filepath := fmt.Sprintf("%s/%d", acfg.DataDir, *fid)
	tmpPath := filepath + ".tmp"
	file, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return false
	}
	_, err = io.Copy(file, reader)
	file.Close()
	if err != nil {
		os.Remove(tmpPath)
		return false
	}
	if err := os.Rename(tmpPath, filepath); err != nil {
		os.Remove(tmpPath)
		return false
	}
	return true
}

func CopyNode(tx *gorm.DB, src Node, newOyaID uint, userID uint) (uint, error) {
	if src.IsDir {
		newNode := Node{
			UserID: userID,
			Name:   src.Name,
			IsDir:  true,
			OyaID:  &newOyaID,
		}
		if res := tx.Create(&newNode); res.Error != nil {
			return 0, res.Error
		}
		var children []Node
		if err := tx.Where("oya_id = ? AND user_id = ?", src.ID, userID).Find(&children).Error; err != nil {
			return 0, err
		}
		for _, c := range children {
			_, err := CopyNode(tx, c, newNode.ID, userID)
			if err != nil {
				return 0, err
			}
		}
		return newNode.ID, nil
	}
	fid, err := UploadFile(bytes.NewReader(src.return_file()))
	if err != nil {
		return 0, err
	}
	newNode := Node{
		UserID: userID,
		Fid:    &fid,
		Name:   src.Name,
		IsDir:  false,
		OyaID:  &newOyaID,
	}
	result := tx.Create(&newNode)
	if result.Error != nil {
		return 0, result.Error
	}
	return newNode.ID, nil
}

func findChildByName(tx *gorm.DB, oyaID uint, name string, userID uint) (Node, bool, error) {
	var n Node
	if err := tx.First(&n, "oya_id = ? AND name = ? AND user_id = ?", oyaID, name, userID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return Node{}, false, nil
		}
		return Node{}, false, err
	}
	return n, true, nil
}

func isAncestor(ancestorID uint, nodeID uint, userID uint) bool {
	var cur Node
	if err := db.First(&cur, "id = ? AND user_id = ?", nodeID, userID).Error; err != nil {
		return false
	}
	for cur.OyaID != nil {
		if *cur.OyaID == ancestorID {
			return true
		}
		if err := db.First(&cur, "id = ? AND user_id = ?", *cur.OyaID, userID).Error; err != nil {
			break
		}
	}
	return false
}

func DeleteNodeRecursive(tx *gorm.DB, id uint, userID uint) error {
	var n Node
	if err := tx.Preload("Ko").First(&n, "id = ? AND user_id = ?", id, userID).Error; err != nil {
		return err
	}
	for _, c := range n.Ko {
		if err := DeleteNodeRecursive(tx, c.ID, userID); err != nil {
			return err
		}
	}
	if n.Fid != nil {
		p := fmt.Sprintf("%s/%d", acfg.DataDir, *n.Fid)
		_ = os.Remove(p)
		thumbPath := fmt.Sprintf("%s/%d.jpg", acfg.ThumbDir, *n.Fid)
		_ = os.Remove(thumbPath)
	}
	result := tx.Delete(&n)
	if result.Error != nil {
		return result.Error
	}
	var trs Trash
	if err := tx.First(&trs, "nid = ? AND user_id = ?", id, userID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil
		}
		return err
	}
	if err := tx.Delete(&trs).Error; err != nil {
		return err
	}
	return nil
}

func MoveNode(tx *gorm.DB, src Node, newOyaID uint) error {
	src.OyaID = &newOyaID
	result := tx.Save(&src)
	return result.Error
}

func RenameNode(tx *gorm.DB, src Node, newName string) error {
	src.Name = newName
	result := tx.Save(&src)
	return result.Error
}

func calculateDirSize(nodeID uint, userID uint) int64 {
	var totalSize int64
	var children []Node
	db.Where("oya_id = ? AND user_id = ?", nodeID, userID).Find(&children)
	for _, child := range children {
		if child.IsDir {
			totalSize += calculateDirSize(child.ID, userID)
		} else if child.Fid != nil {
			p := fmt.Sprintf("%s/%d", acfg.DataDir, *child.Fid)
			if st, err := os.Stat(p); err == nil {
				totalSize += st.Size()
			}
		}
	}
	return totalSize
}

func extractVideoFrame(videoPath string) (image.Image, error) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("ffmpeg not found: %v", err)
	}
	tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("thumb_%d.jpg", time.Now().UnixNano()))
	defer os.Remove(tmpFile)
	cmd := exec.Command(ffmpegPath,
		"-i", videoPath,
		"-ss", "00:00:05",
		"-vframes", "1",
		"-vf", "scale=200:200:force_original_aspect_ratio=decrease,pad=200:200:-1:-1:color=black",
		"-q:v", "2",
		"-f", "image2",
		"-update", "1",
		"-y",
		tmpFile,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg error: %v - stderr: %s", err, stderr.String())
	}
	file, err := os.Open(tmpFile)
	if err != nil {
		return nil, fmt.Errorf("failed to open thumbnail: %v", err)
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		return nil, fmt.Errorf("failed to decode thumbnail: %v", err)
	}
	return img, nil
}

func generateShareToken() string {
	b := make([]byte, 16)
	for i := range b {
		b[i] = byte(mrand.Intn(256))
	}
	return base64.URLEncoding.EncodeToString(b)
}

func tDelete(id uint, userID uint) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var n Node
		if err := tx.Preload("Ko").First(&n, "id = ? AND user_id = ?", id, userID).Error; err != nil {
			return err
		}
		var s Share
		if err := tx.First(&s, "node_id = ?", n.ID).Error; err == nil {
			if err := tx.Delete(&s).Error; err != nil {
				return err
			}
		} else if err != gorm.ErrRecordNotFound {
			return err
		}
		n.Del_f = true
		if err := tx.Save(&n).Error; err != nil {
			return err
		}
		t := Trash{
			Nid:       n.ID,
			UserID:    userID,
			DeletedAt: time.Now(),
		}
		return tx.Save(&t).Error
	})
}

func gomikago_akeru() {
	for true {
		time.Sleep(5 * time.Minute)
		var tmp []Trash
		db.Find(&tmp)
		l := len(tmp)
		ct := time.Now()
		for i := 0; i < l; i++ {
			if (ct.Sub(tmp[i].DeletedAt)) > 30*24*time.Hour {
				DeleteNodeRecursive(db, tmp[i].Nid, tmp[i].UserID)
			}
		}
	}
}

func return_path(n Node, userID uint) string {
	if n.OyaID == nil {
		return "/"
	}
	parts := []string{n.Name}
	cur := n
	for cur.OyaID != nil {
		var parent Node
		if err := db.First(&parent, "id = ? AND user_id = ?", *cur.OyaID, userID).Error; err != nil {
			break
		}
		if parent.OyaID == nil {
			break
		}
		parts = append([]string{parent.Name}, parts...)
		cur = parent
	}
	return "/" + strings.Join(parts, "/")
}

func search(keyword string, userID uint) []Node {
	var tmp []Node
	db.Where("name LIKE ? AND user_id = ? AND del_f = ?", "%"+keyword+"%", userID, false).Find(&tmp)
	return tmp
}

func genZip(nodes []Node) []byte {
	var buf bytes.Buffer
	zipWriter := zip.NewWriter(&buf)
	for _, node := range nodes {
		recursiveZip(zipWriter, node, "")
	}
	zipWriter.Close()
	return buf.Bytes()
}

func recursiveZip(zipWriter *zip.Writer, node Node, oyaName string) {
	if node.IsDir {
		var children []Node
		db.Where("oya_id = ?", node.ID).Find(&children)
		if oyaName != "" {
			if len(children) == 0 {
				zipWriter.Create(oyaName + "/" + node.Name + "/")
			}
			nm := oyaName + "/" + node.Name
			for _, child := range children {
				recursiveZip(zipWriter, child, nm)
			}
		} else {
			if len(children) == 0 {
				zipWriter.Create(node.Name + "/")
			}
			for _, child := range children {
				recursiveZip(zipWriter, child, node.Name)
			}
		}
	} else {
		file, _ := os.Open(fmt.Sprintf("%s/%d", acfg.DataDir, *node.Fid))
		if oyaName != "" {
			zipFile, _ := zipWriter.Create(oyaName + "/" + node.Name)
			io.Copy(zipFile, file)
		} else {
			zipFile, _ := zipWriter.Create(node.Name)
			io.Copy(zipFile, file)
		}
		file.Close()
	}
}
