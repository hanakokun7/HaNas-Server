# HaNas

[한국어](README.ko.md) | [English](README.md)

HaNasはGoで開発されたセルフホスト型の個人ファイルストレージで、SQLiteとMySQLに対応しています。ブラウザー上でアカウント管理、ファイル・フォルダー操作、ごみ箱、共有リンク、メディアプレビューを利用できます。

## 主な機能

- ユーザー登録とログイン
- JWTトークンを使用した認証Cookie
- フォルダーとファイルの作成
- ファイルのアップロードと上書き
- コピー、移動、名前変更、削除
- ごみ箱への移動と30日後の完全削除
- ファイル共有リンクの作成と削除
- ファイル・フォルダー名の検索
- 画像・動画サムネイルの生成
- 画像、動画、音声、ドキュメントのプレビュー
- アカウントと関連データの削除

## 技術スタック

- Go `1.25.1`
- `net/http`
- SQLiteまたはMySQLを使用するGORM
- JWT
- bcrypt
- Reactベースの静的フロントエンド
- オプション: `ffmpeg`

フロントエンドの静的ファイルはGoバイナリに埋め込まれるため、別途フロントエンドのビルドは不要です。

## 必要環境

- Go 1.25以上
- ポート`80`を使用できる権限
- 基本機能に追加のシステム依存関係は不要
- 動画サムネイルを使用する場合は`ffmpeg`が`PATH`に必要

macOSまたはLinuxでポート80を使用するには、管理者権限が必要になる場合があります。

```bash
brew install go ffmpeg
```

上記はmacOSの例です。Goとffmpegは各OSのパッケージマネージャーでインストールできます。

## クイックスタート

プロジェクトルートでビルドします。

```bash
go mod download
go build -o hanas .
```

実行ファイルと同じフォルダーに`config.json`を配置してサーバーを起動します。

```bash
./hanas
```

`config.json`の例:

```json
{
  "BACKEND_URL": "http://127.0.0.1:80",
  "db_type": "sqlite",
  "dbFile": "./database.db",
  "db_url": "",
  "dataDir": "./data",
  "thumbDir": "./thumbnails",
  "https_f": false,
  "cert": "server.crt",
  "key": "server.key"
}
```

`BACKEND_URL`には、ブラウザーからサーバーへ接続するURLを設定します。ブラウザーでそのURLを開いてください。

HTTPはポート`80`で待ち受けます。`https_f`を`true`にすると、`cert`と`key`で指定した証明書と鍵を使用してポート`443`でHTTPSを提供し、ポート`80`へのリクエストをHTTPSへリダイレクトします。ポート番号は固定です。macOSまたはLinuxでは、これらのポートの使用に管理者権限が必要になる場合があります。

```bash
sudo ./hanas
```

## 実行設定

`config.json`は実行ファイルがあるディレクトリから読み込まれます。バイナリを別の場所へ配置する場合は、設定ファイルも実行ファイルと同じ場所にコピーしてください。

例:

```text
/opt/hanas/
├── hanas
├── config.json
├── server.crt
├── server.key
├── database.db
├── data/
└── thumbnails/
```

`db_type`には`sqlite`または`mysql`を指定できます。SQLiteは`dbFile`を使用し、MySQLは接続URLを`db_url`に指定します。アップロードファイルと生成サムネイルの保存先は、それぞれ`dataDir`と`thumbDir`で設定します。組み込みHTTPSを有効にするには`https_f`、`cert`、`key`を設定してください。

## データ保存先

保存先は`config.json`で設定し、デフォルトのパスはカレントディレクトリを基準にします。

| パス | 用途 |
| --- | --- |
| `dbFile`（SQLiteのデフォルトは`./database.db`） | ユーザー、ノード、共有、ごみ箱のメタデータ |
| `dataDir`（デフォルトは`./data`） | アップロードされた元ファイル |
| `thumbDir`（デフォルトは`./thumbnails`） | 生成されたサムネイル |

例の設定を使用する場合は、データベースと2つの保存ディレクトリをすべてバックアップしてください。

```bash
mkdir -p backups
cp database.db backups/database.db
cp -R data backups/data
cp -R thumbnails backups/thumbnails
```

稼働中のSQLiteデータベースを直接コピーすると不整合が発生する可能性があるため、バックアップ前にサーバーを停止するか、SQLite対応のバックアップ手順を使用してください。

## プロジェクト構成

```text
.
├── app.go            # サーバー起動とHTTPルート
├── logic.go          # 認証、ファイル、共有API
├── exec.go           # ファイル操作とデータ処理
├── object.go         # データモデル
├── go.mod            # Go依存関係
├── index.html        # Webアプリケーションのエントリーポイント
├── config.json       # サーバー、データベース、保存先、フロントエンド接続先の設定
├── assets/
│   ├── index.js      # ビルド済みフロントエンド
│   ├── index.css     # フロントエンドスタイル
│   ├── config.js     # フロントエンドバックエンドURLのテンプレート
│   ├── icon.ico
│   └── apple-touch-icon.png
├── data/             # アップロードファイル保存先
├── thumbnails/       # サムネイル保存先
└── database.db       # SQLiteデータベース
```

## 動作の仕組み

1. 起動時にSQLiteデータベースを開き、必要なテーブルを自動作成します。
2. 初回起動時にJWT署名用の秘密鍵を生成し、データベースへ保存します。
3. ユーザー登録時にユーザーごとのルートフォルダーを作成します。
4. ログイン成功時にJWTを`HttpOnly`かつ`SameSite=Strict`のCookieへ保存します。
5. アップロードファイルは`data/`に数値のファイルIDで保存され、ノード情報はSQLiteへ保存されます。
6. ごみ箱へ移動した項目はバックグラウンド処理により30日後に完全削除されます。

JWT署名キーはデータベースに保存されるため、既存セッションとの互換性を維持する場合は再デプロイ時に`database.db`も保持してください。

## 主なAPI

ほとんどのユーザーAPIには`token` Cookieが必要です。

| メソッド | パス | 説明 |
| --- | --- | --- |
| `POST` | `/register` | アカウント作成 |
| `POST` | `/login` | ログイン |
| `POST` | `/logout` | ログアウト |
| `GET` | `/me` | 現在のユーザー取得 |
| `GET` | `/node/` | ルートフォルダー取得 |
| `GET` | `/node/{id}` | フォルダー取得 |
| `GET` | `/file/{nodeId}` | ファイルダウンロード |
| `GET` | `/thumbnail/{nodeId}` | サムネイル取得 |
| `POST` | `/upload` | ファイルアップロードまたはフォルダー作成 |
| `POST` | `/copy` | 項目のコピー |
| `POST` | `/move` | 項目の移動 |
| `POST` | `/rename` | 項目の名前変更 |
| `POST` | `/delete` | 項目の完全削除 |
| `POST` | `/trash/in` | ごみ箱へ移動 |
| `GET` | `/trash` | ごみ箱一覧 |
| `GET` | `/trash/info/{id}` | ごみ箱項目の詳細 |
| `POST` | `/trash/restore/{id}` | ごみ箱項目の復元 |
| `POST` | `/share/create` | 共有リンク作成 |
| `POST` | `/share/delete` | 共有リンク削除 |
| `GET` | `/s/{token}` | 共有ファイルへのアクセス |
| `POST` | `/search` | ファイル・フォルダー名の検索 |
| `POST` | `/delete-account` | アカウントとデータの削除 |

検索リクエストには`keyword`と`current_node_id`をJSONで指定します。ログイン中のユーザーの、ごみ箱にないファイルとフォルダーを名前で検索します。

```bash
curl -b cookie.txt \
  -H 'Content-Type: application/json' \
  -d '{"keyword":"photo","current_node_id":1}' \
  http://127.0.0.1/search
```

## アップロード例

JSONリクエストで小さなファイルをアップロードできます。

```bash
curl -b cookie.txt \
  -H 'Content-Type: application/json' \
  -d '{
    "filename": "hello.txt",
    "is_dir": false,
    "data_base64": "aGVsbG8="
  }' \
  http://127.0.0.1/upload
```

multipartアップロードの例:

```bash
curl -b cookie.txt \
  -F 'filename=photo.jpg' \
  -F 'oya_id=1' \
  -F 'file=@photo.jpg' \
  http://127.0.0.1/upload
```

ログインレスポンスで取得したCookieを使用してください。

## 開発と検証

依存関係を取得してビルドします。

```bash
go mod download
go build ./...
```

このプロジェクトには現在、組み込みのGoテストスイートがありません。
