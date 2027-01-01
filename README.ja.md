<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<p align="center">
  <img src="web/public/brand/yoko-full.webp" width="220" height="220" alt="UntitledDrive">
</p>

# UntitledDrive

[简体中文](README.md) · [日本語](README.ja.md) · [English](README.en.md)

<a id="ja"></a>

UntitledDrive は、自分のサーバーで運用できるオンラインストレージです。ブラウザーでフォルダーを整理し、画像や文書をプレビューしたり、音楽や動画を再生したりできます。サイト内のユーザーとフォルダーを共有するほか、パスワードや有効期限を設定した共有リンクも作成できます。Go 製のバックエンドはメタデータを PostgreSQL で管理し、ファイルを指定のストレージプールに保存します。Web 画面には TypeScript と React を使用しています。

Linux x86-64 の 1 台のマシンに新規導入する例です。いずれか一方を選び、起動時にセットアップ用トークンが表示されるため、他人に見られない端末で一般ユーザーの Bash を使用します。まず [v0.1.0 のリリースページ](https://github.com/IwasakiYouko/UntitledDrive/releases/tag/v0.1.0) に必要なファイルと同名の `.sha256` があることを確認してください。既存の環境は再初期化しないでください。

## 方法 1 · ビルド済みバイナリを実行する

Ubuntu 24.04 LTS を想定しています。sudo が使え、ポート 8080 と 8088 が空いていることを確認してください。インストール先の絶対パスは半角英数字と `. _ - /` のみで 75 文字以内にします。バックエンド、Web 画面、起動スクリプトが同梱されており、Docker もコンパイルも不要です。

```bash
(
  set -eu
  sudo apt-get update
  sudo apt-get install -y --no-install-recommends curl ca-certificates postgresql-16 libpq5 libsodium23 ffmpeg iproute2
  mkdir -m 700 "$HOME/untitleddrive"
  cd "$HOME/untitleddrive"
  url=https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0
  pkg=untitleddrive-v0.1.0-linux-amd64.tar.gz
  curl -fLO "$url/$pkg"
  curl -fLO "$url/$pkg.sha256"
  sha256sum -c "$pkg.sha256"
  tar -xzf "$pkg"
  apt-get download nginx nginx-common
  for deb in nginx*.deb; do dpkg-deb -x "$deb" runtime; done
  ./start.sh
)
```

フォアグラウンドで起動します。Ctrl+C で停止し、次回は `~/untitleddrive/start.sh` を実行します。Nginx はインストール先にのみ展開されます。専用の PostgreSQL 16 をローカルソケット経由で利用し、システムの既定のデータベースには接続しません。データベース、`state/master.key`、ファイル、バックアップを含む `~/untitleddrive/data/` 全体を保管してください。

## 方法 2 · Docker Compose で起動する

Docker Engine、`--wait` 対応の Compose v2、curl を用意します。単一ホスト用の構成は v0.1.0 のダイジェストを指定し、アプリと `postgres:16` を取得してローカルの名前付きボリュームを初期化します。ポート 8088 が空いていることを確認し、新規プロジェクト `untitleddrive-compose` として起動します。

```bash
(
  set -eu
  unset COMPOSE_FILE COMPOSE_PROJECT_NAME
  existing=$(docker volume ls -q --filter label=com.docker.compose.project=untitleddrive-compose)
  test -z "$existing"
  mkdir -m 700 "$HOME/untitleddrive-compose"
  cd "$HOME/untitleddrive-compose"
  url=https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0
  curl -fLO "$url/compose.min.yml"
  curl -fLO "$url/compose.min.yml.sha256"
  sha256sum -c compose.min.yml.sha256
  mv compose.min.yml compose.yml
  docker compose up -d --wait --wait-timeout 180
  docker compose logs --no-color drive | grep 'setup token ' | tail -1
)
```

以後は `~/untitleddrive-compose` で `docker compose stop` または `docker compose up -d` を実行します。プロジェクト名は変更せず、データベース、鍵、ファイル、バックアップのボリュームを保持してください。`docker compose down -v` は実行しないでください。

## 初回アクセス

他人が見られない端末で最新の `setup token` を確認し、同じマシンで [http://127.0.0.1:8088/](http://127.0.0.1:8088/) を開いて、ウィザードで最初のスーパー管理者を作成します。セットアップ完了前に再起動した場合は新しいトークンを使います。ログを共有しないでください。別の端末で次の 2 件が HTTP 200 を返すことを確認し、`degraded` と表示された場合はストレージプールを確認してください。

```bash
curl -fsS http://127.0.0.1:8088/healthz
curl -fsS http://127.0.0.1:8088/readyz
```

既定ではループバックのみで待ち受けます。外部公開には HTTPS、オリジン、信頼するプロキシの設定が必要です。定期バックアップは初期状態では無効です。同じディスク上のバックアップではディスク障害に備えられません。メディア処理には FFmpeg を使います。AV1 のソフトウェアデコードとそれに依存するプレビューは保証されません。最小構成に Office 変換環境は含まれません。隔離設定は緩めないでください。

<details>
<summary>ディスクを分ける構成、オフライン用イメージ、2 台目のディスク</summary>

ディスクを分ける場合は従来の [Compose](deploy/image/compose.yml) と[環境設定例](deploy/image/.env.example)を使用します。起動前に毎回 SSD とデータディスクのマウントを確認し、各ディレクトリを分けて所有者を `999:999` にします。オフライン用の `image-linux-amd64.tar.gz` は元の `SHA256SUMS` で検証します。[旧テンプレート](deploy/compose.yml)を含む詳細は [v0.1.0 の導入手順](https://github.com/IwasakiYouko/UntitledDrive/blob/v0.1.0/README.md#ja)をご覧ください。イメージの依存ライブラリのライセンスと対応するソースコードは `runtime-sources.tar.gz` に収録されています。以下はディスクを分ける場合のみの手順です。

### オプション：2 台目のディスクを追加する

新規作成した空の読み取り専用プールだけが対象です。プール ID を控え、書き込みが進行中でないこと、別のディスクが独立してマウントされていること、移動先が未作成であることを確認します。`drive` を停止し、新しいディスクに空のディレクトリ（`999:999`、`0700`）を作成します。元の `.drive` マーカーを `mv -n` で移動し、元のディレクトリが空であることを確認します。マーカーのコピーや再作成はしないでください。

`compose.override.yml` で新しいディレクトリを `type: bind` で `/var/lib/drive/bulk/<pool-id>` にマウントし、`bind.create_host_path: false` を指定します。`docker compose up -d drive` でコンテナを再作成し、マウントとマーカーを確認して管理画面のチェックに合格してから書き込みを有効にします。データのあるプールは移行機能を使ってください。

</details>

## ライセンス

本プロジェクト独自のコードには [GNU Affero General Public License 第 3 版](LICENSE)（`AGPL-3.0-only`、第 3 版のみ）が適用されます。再配布時には著作権、ライセンス、無保証の表示を残し、ライセンス全文を添付してください。改変版を配布する場合は変更内容と日付を明記し、同じライセンスを適用します。バイナリの配布時には、ライセンスに従い対応する完全なソースコードを提供します。改変版がネットワーク経由の利用に対応する場合、リモートの利用者が対応するソースコードを無償で取得できる手段を目立つ場所に示してください。[サードパーティ製コンポーネント](web/src/notices.ts) と[フォント](web/public/fonts/NOTICE.txt)にはそれぞれのライセンスが適用されます。[OFL](web/public/fonts/OFL.txt) も参照してください。
