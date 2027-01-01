<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<p align="center">
  <img src="web/public/brand/yoko-full.webp" width="220" height="220" alt="UntitledDrive">
</p>

# UntitledDrive

[简体中文](#zh-cn) · [日本語](#ja) · [English](#en)

<a id="zh-cn"></a>

## 简体中文

UntitledDrive 是一款自托管网盘。你可以在浏览器中整理文件夹、预览图片和文档、播放音视频，也可以和站内用户共享目录，或创建带密码和有效期的分享链接。Go 后端用 PostgreSQL 管理元数据，文件保存在你配置的存储池中。Web 界面使用 TypeScript 和 React。

### 用 Docker Compose 部署

**1. 下载同一版文件。** [v0.1.0 发布页](https://github.com/IwasakiYouko/UntitledDrive/releases/tag/v0.1.0)中的 Alpine 镜像与 Compose 文件须配套使用，适用于 Linux x86-64。镜像 `ghcr.io/iwasakiyouko/untitleddrive:v0.1.0` 包含前端、Nginx、`drive` 和 `drive-node`，无需自行编译。Compose 单独拉取官方 `postgres:16`。节点程序默认不启动。本版不保证支持 AV1 软件解码及依赖该解码能力的预览。

准备 Docker Engine、支持 `--wait` 和 `bind.create_host_path: false` 的 Compose v2、Bash、sudo、curl、OpenSSL、GNU coreutils 和 util-linux。以下是全新安装步骤。先挂载 SSD 和数据盘，在新的空目录中依次执行，任一步失败请停止。若使用其他挂载点，请同步修改命令中的路径。

```bash
(
  set -eu
  release=https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0
  for f in compose.yml env.example IMAGE_DIGEST REVISION SHA256SUMS
  do
    if [[ ! -f "$f" ]]; then curl -fL "$release/$f" -o "$f"; fi
  done
  sha256sum -c --ignore-missing SHA256SUMS
  cp -n env.example .env
  findmnt --mountpoint /mnt/ssd
  findmnt --mountpoint /mnt/hdd
)
```

**2. 配置持久化路径并拉取镜像。** 核对设备，按[模板](deploy/image/.env.example)编辑 `.env`，仅保留自己核实过的 Bash 兼容赋值。每个路径都应在挂载点下，使用各自独立的目录。每次启动前确认挂载，缺盘时停止。

| 变量 | 用途 |
| --- | --- |
| `SSD_PGDATA`、`SSD_STATE` | PostgreSQL 数据与应用状态，含 `master.key` |
| `SSD_PG_PASSWORD_FILE` | 初始化密码文件，首次生成后保留 |
| `HDD_BULK`、`HDD_BACKUP` | 用户文件和备份。定时备份默认关闭，同盘备份无法抵御整盘故障 |
| `HDD_PROXY_TMP` | Nginx 独占的可写临时目录，放在存储池之外 |
| `DRIVE_PROXY_PORT` | 仅绑定 `127.0.0.1`，默认 `8088`，改动时请同步调整访问地址 |

在线拉取后，确认该版本的 `RepoDigests` 包含发布文件 `IMAGE_DIGEST` 中的完整仓库名和摘要。若不匹配，请停止。

```bash
(
  set -euo pipefail
  docker compose config --quiet
  docker compose pull
  expected=$(cat IMAGE_DIGEST)
  [[ "$expected" =~ ^ghcr\.io/iwasakiyouko/untitleddrive@sha256:[0-9a-f]{64}$ ]]
  docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' \
    ghcr.io/iwasakiyouko/untitleddrive:v0.1.0 | grep -Fx -- "$expected"
)
```

<details>
<summary>若无法从 GHCR 拉取应用镜像，可改用同一 Release 中的镜像归档</summary>

按 `SHA256SUMS` 校验归档后导入，确认版本标签可用即可。完全离线时，请预先备好第 1 步的文件、镜像归档及本地 `postgres:16` 镜像，跳过在线拉取，直接执行下方命令。

```bash
(
  set -euo pipefail
  docker compose config --quiet
  if [[ ! -f image-linux-amd64.tar.gz ]]; then
    curl -fLO https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0/image-linux-amd64.tar.gz
  fi
  grep -E '  image-linux-amd64\.tar\.gz$' SHA256SUMS | sha256sum -c -
  docker load -i image-linux-amd64.tar.gz
  docker image inspect ghcr.io/iwasakiyouko/untitleddrive:v0.1.0 >/dev/null
  docker image inspect postgres:16 >/dev/null 2>&1 || docker compose pull postgres
)
```

</details>

**3. 初始化并启动。** 下列命令为新安装创建目录和 `0600` 密码文件。程序和代理以 `999:999` 运行，与数据库套接字认证匹配。不要挂载空目录覆盖镜像中的程序或前端。已有实例请保留所有持久化路径，跳过初始化。

```bash
(
  set -eu
  . ./.env
  mountpoint -q /mnt/ssd
  mountpoint -q /mnt/hdd
  for path in "$SSD_PGDATA" "$SSD_STATE" "$SSD_PG_PASSWORD_FILE" "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  do
    sudo test ! -e "$path"
    sudo test ! -L "$path"
  done
  sudo install -d -m 0700 -o 999 -g 999 "$SSD_PGDATA" "$SSD_STATE" "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  sudo bash -eC -c '
    umask 077
    openssl rand -hex 24 > "$1"
    chown 999:999 "$1"
  ' _ "$SSD_PG_PASSWORD_FILE"
  docker compose up -d --pull never --wait --wait-timeout 180
)
```

**4. 检查并安装。** 服务启动后，检查进程存活和服务就绪，两个地址均应返回 HTTP 200。若 `/readyz` 显示 `degraded`，请检查存储池状态。

```bash
docker compose ps
curl -fsS http://127.0.0.1:8088/healthz
curl -fsS http://127.0.0.1:8088/readyz
```

仅在私密终端查看 `docker compose logs drive` 中最新的 `setup token`。在同一主机打开 [http://127.0.0.1:8088/](http://127.0.0.1:8088/)，输入令牌，按向导创建首个超级管理员。如果在安装完成前重启了服务，请使用新令牌。不要分享日志或提交密钥。重建容器时保留密码文件、数据库、`SSD_STATE`（包括 `master.key`）和存储卷。

模板默认只在本机回环地址 `127.0.0.1:8088` 提供访问，后端和数据库不对外开放。请勿直接改为公网监听。公网部署另需 HTTPS、来源与可信代理配置。最小镜像不含 LibreOffice 和 bubblewrap，勿为启用 Office 转换而降低容器隔离级别。

`REVISION` 记录提交，`IMAGE_DIGEST` 记录 GHCR 镜像地址和摘要。`source.tar.gz` 提供项目源码，`runtime-sources.tar.gz` 含组件清单、许可、FFmpeg 与 x264 对应源码和构建选项。发布镜像从 Alpine 提取运行文件，不含 BusyBox。FFmpeg 以独立进程运行，启用 GPL、v3 和 libx264。PostgreSQL 由 Compose 引用，未打入应用镜像。

重启前核对挂载，使用 `docker compose up -d`。单独重建代理后也要重建 `drive`，使两者共享同一网络命名空间。若使用第二块盘，请把 `compose.override.yml` 放在所用 `compose.yml` 旁边。

<details>
<summary>保留的分盘部署方式（使用 Actions 产物）</summary>

**1. 准备同一版本的程序。** 使用 Linux x86-64、Docker Engine、支持 `bind.create_host_path: false` 的 Compose v2，以及 Bash、sudo、GNU tar、util-linux、OpenSSL 和 curl。打开 [Production builds](https://github.com/IwasakiYouko/UntitledDrive/actions/workflows/ci.yml)，选择前后端都成功的一次构建，使用同一提交的 [deploy/](deploy/) 和同一次尝试的两份产物。

- `web-<sha>-<attempt>` → `web.tar.gz`
- `drive-linux-amd64-<sha>-<attempt>` → `drive.tar.gz`

解开外层 ZIP，把两个 `.tar.gz` 放到仓库根目录，与 `deploy/` 并列。[Dockerfile.drive](deploy/Dockerfile.drive) 只构建运行环境，不编译程序。

**2. 配置挂载。** 以下仅适用于全新安装。先挂载 SSD 和数据盘，在仓库根目录执行下列命令。此后的命令都在 `deploy/` 中执行。

```bash
cd deploy
cp -n .env.example .env
findmnt --mountpoint /mnt/ssd
findmnt --mountpoint /mnt/hdd
```

核对输出中的设备。按[示例](deploy/.env.example)编辑本机 `.env`，仅使用自己核实过的 Bash 兼容赋值。保留 `999:999` 以匹配 PostgreSQL 的 Unix 套接字身份验证。示例使用 `/mnt/ssd` 和 `/mnt/hdd`，改路径时也要改命令中的挂载点。**每次启动前确认挂载，缺盘时停止。** [Compose](deploy/compose.yml) 会拒绝缺失的源路径，但无法识别掉盘后仍存在的空目录。

所有路径应位于仓库外、挂载点下，互不嵌套。SSD 放数据库、状态和程序，数据盘放文件、备份及独立的代理临时目录。定时备份默认关闭，仍须挂载备份目录。同盘备份无法抵御整盘故障。

**3. 解包并启动。** 下方命令会读取 `.env`，仅在目标路径全新时创建目录和数据库初始化密码文件（`0600`）。如有路径已存在，先停止核对。前端目录下应直接有 `index.html` 和 `assets/`，后端目录下应直接有可执行的 `drive` 和 `drive-node`。

```bash
(
  set -eu
  . ./.env
  mountpoint -q /mnt/ssd
  mountpoint -q /mnt/hdd
  test -s ../web.tar.gz
  test -s ../drive.tar.gz
  for path in "$SSD_PGDATA" "$SSD_STATE" "$SSD_PG_PASSWORD_FILE" "$SSD_BIN" "$SSD_WEB" \
              "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  do
    sudo test ! -e "$path"
    sudo test ! -L "$path"
  done
  sudo install -d -m 0700 -o 999 -g 999 "$SSD_PGDATA" "$SSD_STATE" "$HDD_BULK" "$HDD_BACKUP"
  sudo install -d -m 0755 "$SSD_BIN" "$SSD_WEB" "$HDD_PROXY_TMP"
  sudo bash -eC -c '
    umask 077
    openssl rand -hex 24 > "$1"
    chown 999:999 "$1"
  ' _ "$SSD_PG_PASSWORD_FILE"
  sudo tar --no-same-owner -xzf ../web.tar.gz -C "$SSD_WEB"
  sudo tar --no-same-owner -xzf ../drive.tar.gz -C "$SSD_BIN"
  test -r "$SSD_WEB/index.html"
  test -d "$SSD_WEB/assets"
  test -x "$SSD_BIN/drive"
  test -x "$SSD_BIN/drive-node"
  docker compose up -d --build
)
```

</details>

#### 可选：接入第二块硬盘

仅用于新建的空只读池。记下池编号，确认没有在途写入，核对第二块盘已独立挂载且目标目录尚不存在。停止 `drive`，在新盘创建空目录（`999:999`，`0700`），用 `mv -n` 移入该池原有的 `.drive` 标记，确认原目录为空，切勿复制或重建标记。

在 `compose.override.yml` 中将新目录以 `type: bind` 挂载到 `/var/lib/drive/bulk/<pool-id>`，设置 `bind.create_host_path: false`。运行 `docker compose up -d drive` 重建容器，核对挂载和标记，后台检测通过后再启用写入。已有数据的池请走迁移流程。

### 开源许可

项目自有代码采用 [GNU Affero General Public License 第 3 版](LICENSE)（`AGPL-3.0-only`，仅第 3 版）。再分发时保留版权、许可及无担保声明，并附许可证。发布修改版时注明改动和日期，沿用同一许可。分发二进制时按许可提供完整对应源码。若修改版支持网络交互，须在显著位置向远程用户免费提供获取对应源码的途径。[第三方组件](web/src/notices.ts)和[字体](web/public/fonts/NOTICE.txt)分别遵循各自的许可，另见 [OFL](web/public/fonts/OFL.txt)。

<a id="ja"></a>

## 日本語

UntitledDrive は、自分のサーバーで運用できるオンラインストレージです。ブラウザーでフォルダーを整理し、画像や文書をプレビューしたり、音楽や動画を再生したりできます。サイト内のユーザーとフォルダーを共有するほか、パスワードや有効期限を設定した共有リンクも作成できます。Go 製のバックエンドはメタデータを PostgreSQL で管理し、ファイルを指定のストレージプールに保存します。Web 画面には TypeScript と React を使用しています。

### Docker Compose での導入

**1. 同じバージョンのファイルを取得します。** [v0.1.0 のリリースページ](https://github.com/IwasakiYouko/UntitledDrive/releases/tag/v0.1.0)から Linux x86-64 用の Alpine イメージと対応する Compose ファイルを取得します。`ghcr.io/iwasakiyouko/untitleddrive:v0.1.0` には Web 画面、Nginx、`drive`、`drive-node` が入っており、コンパイルは不要です。Compose は公式の `postgres:16` を別途取得します。ノードは既定では起動しません。本版では AV1 のソフトウェアデコードと、それを必要とするプレビューの動作は保証されません。

Docker Engine、`--wait` と `bind.create_host_path: false` に対応する Compose v2、Bash、sudo、curl、OpenSSL、GNU coreutils、util-linux が必要です。以下は新規インストール専用です。SSD とデータ用ディスクをマウントし、新しい空のディレクトリで順に実行します。失敗したら作業を止めてください。マウントポイントが異なる場合はコマンド内のパスも変更します。

```bash
(
  set -eu
  release=https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0
  for f in compose.yml env.example IMAGE_DIGEST REVISION SHA256SUMS
  do
    if [[ ! -f "$f" ]]; then curl -fL "$release/$f" -o "$f"; fi
  done
  sha256sum -c --ignore-missing SHA256SUMS
  cp -n env.example .env
  findmnt --mountpoint /mnt/ssd
  findmnt --mountpoint /mnt/hdd
)
```

**2. 永続化するパスを設定し、イメージを取得します。** デバイスを確認し、[設定例](deploy/image/.env.example)に従って `.env` を編集します。自分で確認した Bash 互換の変数代入のみを使い、各ディレクトリはマウントポイントの下に、互いに重ならないように配置します。起動前に毎回マウントを確認し、ディスクが見つからなければ中止してください。

| 変数 | 用途 |
| --- | --- |
| `SSD_PGDATA`、`SSD_STATE` | PostgreSQL データと `master.key` を含むアプリの状態 |
| `SSD_PG_PASSWORD_FILE` | 初期化用パスワードファイル。初回生成後も保持 |
| `HDD_BULK`、`HDD_BACKUP` | ユーザーファイルとバックアップ。定期バックアップは既定で無効。同じディスク上のバックアップではディスクの故障に備えられません |
| `HDD_PROXY_TMP` | ストレージプール外の Nginx 専用の書き込み可能な一時領域 |
| `DRIVE_PROXY_PORT` | `127.0.0.1` のみで待ち受けます。既定は `8088`。変更した場合はアクセス先も変更してください |

オンラインで取得したら、このバージョンの `RepoDigests` にリリースの `IMAGE_DIGEST` と同じリポジトリ名とダイジェストが含まれることを確認します。一致しない場合は中止してください。

```bash
(
  set -euo pipefail
  docker compose config --quiet
  docker compose pull
  expected=$(cat IMAGE_DIGEST)
  [[ "$expected" =~ ^ghcr\.io/iwasakiyouko/untitleddrive@sha256:[0-9a-f]{64}$ ]]
  docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' \
    ghcr.io/iwasakiyouko/untitleddrive:v0.1.0 | grep -Fx -- "$expected"
)
```

<details>
<summary>GHCR から取得できない場合は同じリリースのイメージアーカイブを使えます</summary>

`SHA256SUMS` でアーカイブを検証してから読み込み、バージョンタグを確認します。完全にオフラインの場合は、手順 1 のファイル、アーカイブ、ローカルの `postgres:16` イメージを事前に用意し、オンライン取得の代わりに次のコマンドを実行してください。

```bash
(
  set -euo pipefail
  docker compose config --quiet
  if [[ ! -f image-linux-amd64.tar.gz ]]; then
    curl -fLO https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0/image-linux-amd64.tar.gz
  fi
  grep -E '  image-linux-amd64\.tar\.gz$' SHA256SUMS | sha256sum -c -
  docker load -i image-linux-amd64.tar.gz
  docker image inspect ghcr.io/iwasakiyouko/untitleddrive:v0.1.0 >/dev/null
  docker image inspect postgres:16 >/dev/null 2>&1 || docker compose pull postgres
)
```

</details>

**3. 初期化して起動します。** 以下のコマンドは初回用のディレクトリとパスワードファイル（`0600`）を作成します。アプリとプロキシはデータベースのソケット認証に合わせて `999:999` で動作します。プログラムや Web ファイルの上に空のディレクトリをマウントしないでください。既存の環境では永続化したパスを保持し、初期化を省略します。

```bash
(
  set -eu
  . ./.env
  mountpoint -q /mnt/ssd
  mountpoint -q /mnt/hdd
  for path in "$SSD_PGDATA" "$SSD_STATE" "$SSD_PG_PASSWORD_FILE" "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  do
    sudo test ! -e "$path"
    sudo test ! -L "$path"
  done
  sudo install -d -m 0700 -o 999 -g 999 "$SSD_PGDATA" "$SSD_STATE" "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  sudo bash -eC -c '
    umask 077
    openssl rand -hex 24 > "$1"
    chown 999:999 "$1"
  ' _ "$SSD_PG_PASSWORD_FILE"
  docker compose up -d --pull never --wait --wait-timeout 180
)
```

**4. 起動を確認し、初期設定を行います。** 起動後、生存確認と準備完了の両方で HTTP 200 が返ることを確認します。`/readyz` が `degraded` を返した場合は、ストレージプールの状態を確認してください。

```bash
docker compose ps
curl -fsS http://127.0.0.1:8088/healthz
curl -fsS http://127.0.0.1:8088/readyz
```

他人に見られない端末で `docker compose logs drive` を実行し、最新の `setup token` を確認します。同じホストで [http://127.0.0.1:8088/](http://127.0.0.1:8088/) を開き、トークンを入力して最初のスーパー管理者を作成します。初期設定前に再起動した場合は新しいトークンを使います。ログを共有したり、秘密情報をコミットしたりしないでください。再構築時にはパスワードファイル、データベース、`SSD_STATE`（`master.key` を含む）、ストレージボリュームを保持します。

テンプレートの既定の公開先はループバックの `127.0.0.1:8088` のみです。バックエンドとデータベースは外部に公開しません。インターネットに直接公開せず、外部公開には HTTPS、オリジン、信頼するプロキシを別途設定してください。最小構成のイメージには LibreOffice と bubblewrap が含まれません。Office 文書の変換を有効にするためにコンテナの隔離を緩めないでください。

`REVISION` にコミット、`IMAGE_DIGEST` に GHCR のイメージ名とダイジェストが記録されます。`source.tar.gz` はプロジェクトのソース、`runtime-sources.tar.gz` はコンポーネント一覧、ライセンス、FFmpeg と x264 の対応ソースとビルド設定を収録します。配布イメージには Alpine から必要な実行ファイルとライブラリを取り出して使用し、BusyBox は含めません。FFmpeg は GPL、v3、libx264 を有効にした独立プロセスです。PostgreSQL は Compose から参照し、アプリのイメージには同梱しません。

再起動前にマウントを確認し、`docker compose up -d` を実行します。プロキシだけを再作成した場合は、ネットワーク名前空間を共有する `drive` も再作成します。2 台目のディスクを使う場合は、`compose.override.yml` を使用中の `compose.yml` と同じ場所に置きます。

<details>
<summary>従来の分割配置（Actions 成果物を使用）</summary>

**1. 同じバージョンの成果物を用意します。** Linux x86-64、Docker Engine、`bind.create_host_path: false` に対応する Compose v2、Bash、sudo、GNU tar、util-linux、OpenSSL、curl が必要です。[Production builds](https://github.com/IwasakiYouko/UntitledDrive/actions/workflows/ci.yml) でフロントエンドとバックエンドの両方が成功した実行を選びます。同じコミットの [deploy/](deploy/) と、同じ試行で生成された次の 2 つの成果物を使ってください。

- `web-<sha>-<attempt>` → `web.tar.gz`
- `drive-linux-amd64-<sha>-<attempt>` → `drive.tar.gz`

外側の ZIP を展開し、2 つの `.tar.gz` をリポジトリのルートにある `deploy/` と同じ階層に置きます。[Dockerfile.drive](deploy/Dockerfile.drive) は実行環境のみを構築します。アプリのコンパイルは行いません。

**2. マウントを設定します。** 以下は新規インストール専用です。SSD とデータ用ディスクをマウントし、リポジトリのルートから次のコマンドを実行します。以降は `deploy/` で作業します。

```bash
cd deploy
cp -n .env.example .env
findmnt --mountpoint /mnt/ssd
findmnt --mountpoint /mnt/hdd
```

表示されたデバイスを確認し、[設定例](deploy/.env.example) に従って手元の `.env` を編集します。自分で確認した Bash 互換の変数代入だけを記述してください。PostgreSQL の Unix ソケット認証に合わせて `999:999` を維持します。`/mnt/ssd` と `/mnt/hdd` を変更する場合は、コマンド内のマウントポイントも変更します。**起動前に毎回マウントを確認し、ディスクが見つからなければ中止してください。** [Compose](deploy/compose.yml) はマウント元が存在しない場合に起動を拒否しますが、ディスクが外れて空のディレクトリが残っている場合は検出できません。

各パスはリポジトリの外でマウントポイントより下に置き、互いに入れ子にしないでください。データベース、状態ファイル、プログラムは SSD に置きます。データ用ディスクにはファイル、バックアップ、プロキシの一時領域を別々に用意します。定期バックアップは初期状態で無効ですが、保存先のマウントは必要です。同じディスク上のバックアップではディスクの故障に備えられません。

**3. 展開して起動します。** 次のコマンドは `.env` を読み込み、すべての配置先が未作成の場合に限り、ディレクトリとデータベース初期化用のパスワードファイル（`0600`）を作成します。既存のパスがあれば作業を止めて確認してください。フロントエンドの直下に `index.html` と `assets/`、バックエンドの直下に実行可能な `drive` と `drive-node` が必要です。

```bash
(
  set -eu
  . ./.env
  mountpoint -q /mnt/ssd
  mountpoint -q /mnt/hdd
  test -s ../web.tar.gz
  test -s ../drive.tar.gz
  for path in "$SSD_PGDATA" "$SSD_STATE" "$SSD_PG_PASSWORD_FILE" "$SSD_BIN" "$SSD_WEB" \
              "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  do
    sudo test ! -e "$path"
    sudo test ! -L "$path"
  done
  sudo install -d -m 0700 -o 999 -g 999 "$SSD_PGDATA" "$SSD_STATE" "$HDD_BULK" "$HDD_BACKUP"
  sudo install -d -m 0755 "$SSD_BIN" "$SSD_WEB" "$HDD_PROXY_TMP"
  sudo bash -eC -c '
    umask 077
    openssl rand -hex 24 > "$1"
    chown 999:999 "$1"
  ' _ "$SSD_PG_PASSWORD_FILE"
  sudo tar --no-same-owner -xzf ../web.tar.gz -C "$SSD_WEB"
  sudo tar --no-same-owner -xzf ../drive.tar.gz -C "$SSD_BIN"
  test -r "$SSD_WEB/index.html"
  test -d "$SSD_WEB/assets"
  test -x "$SSD_BIN/drive"
  test -x "$SSD_BIN/drive-node"
  docker compose up -d --build
)
```

</details>

#### オプション：2 台目のディスクを追加する

新規作成した空の読み取り専用プールだけが対象です。プール ID を控え、書き込みが進行中でないこと、別のディスクが独立してマウントされていること、移動先が未作成であることを確認します。`drive` を停止し、新しいディスクに空のディレクトリ（`999:999`、`0700`）を作成します。元の `.drive` マーカーを `mv -n` で移動し、元のディレクトリが空であることを確認します。マーカーのコピーや再作成はしないでください。

`compose.override.yml` で新しいディレクトリを `type: bind` で `/var/lib/drive/bulk/<pool-id>` にマウントし、`bind.create_host_path: false` を指定します。`docker compose up -d drive` でコンテナを再作成し、マウントとマーカーを確認して管理画面のチェックに合格してから書き込みを有効にします。データのあるプールは移行機能を使ってください。

### ライセンス

本プロジェクト独自のコードには [GNU Affero General Public License 第 3 版](LICENSE)（`AGPL-3.0-only`、第 3 版のみ）が適用されます。再配布時には著作権、ライセンス、無保証の表示を残し、ライセンス全文を添付してください。改変版を配布する場合は変更内容と日付を明記し、同じライセンスを適用します。バイナリの配布時には、ライセンスに従い対応する完全なソースコードを提供します。改変版がネットワーク経由の利用に対応する場合、リモートの利用者が対応するソースコードを無償で取得できる手段を目立つ場所に示してください。[サードパーティ製コンポーネント](web/src/notices.ts) と[フォント](web/public/fonts/NOTICE.txt)にはそれぞれのライセンスが適用されます。[OFL](web/public/fonts/OFL.txt) も参照してください。

<a id="en"></a>

## English

UntitledDrive is a self-hosted drive for organizing files, previewing images and documents, and playing audio and video in your browser. Share folders with other users on the site or create links with passwords and expiration dates. The Go backend stores metadata in PostgreSQL and files in the storage pools you configure. The web interface uses TypeScript and React.

### Deploy with Docker Compose

**1. Get the matching files.** Use the Linux x86-64 Alpine image and Compose file from the same [v0.1.0 release](https://github.com/IwasakiYouko/UntitledDrive/releases/tag/v0.1.0). The image `ghcr.io/iwasakiyouko/untitleddrive:v0.1.0` includes the web UI, Nginx, `drive` and `drive-node`. No compilation is required. Compose pulls the official `postgres:16` image separately. The node stays off by default. This release does not guarantee AV1 software decoding or previews that depend on it.

Use Docker Engine, Compose v2 with `--wait` and `bind.create_host_path: false`, Bash, sudo, curl, OpenSSL, GNU coreutils and util-linux. These steps are for a fresh installation. Mount the SSD and data disk first, then run each block in the same new empty directory. Stop on any error. Adjust the commands if your mount points differ.

```bash
(
  set -eu
  release=https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0
  for f in compose.yml env.example IMAGE_DIGEST REVISION SHA256SUMS
  do
    if [[ ! -f "$f" ]]; then curl -fL "$release/$f" -o "$f"; fi
  done
  sha256sum -c --ignore-missing SHA256SUMS
  cp -n env.example .env
  findmnt --mountpoint /mnt/ssd
  findmnt --mountpoint /mnt/hdd
)
```

**2. Configure persistent storage and pull the image.** Verify the devices and edit `.env` using the [template](deploy/image/.env.example). Use only Bash-compatible assignments you have reviewed. Keep the directories separate and below their mount points. Check the mounts before every start and stop if a disk is missing.

| Variable | Purpose |
| --- | --- |
| `SSD_PGDATA`, `SSD_STATE` | PostgreSQL data and application state, including `master.key` |
| `SSD_PG_PASSWORD_FILE` | Initialization password file. Keep it after first use |
| `HDD_BULK`, `HDD_BACKUP` | User files and backups. Scheduled backups are off by default. A backup on the same disk cannot protect against disk failure |
| `HDD_PROXY_TMP` | Dedicated writable Nginx scratch directory outside the storage pool |
| `DRIVE_PROXY_PORT` | Bound only to `127.0.0.1`. The default is `8088`. Adjust the URLs if you change it |

After pulling, check that `RepoDigests` for this tag contains the exact repository and digest from the release’s `IMAGE_DIGEST` file. Stop on a mismatch.

```bash
(
  set -euo pipefail
  docker compose config --quiet
  docker compose pull
  expected=$(cat IMAGE_DIGEST)
  [[ "$expected" =~ ^ghcr\.io/iwasakiyouko/untitleddrive@sha256:[0-9a-f]{64}$ ]]
  docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' \
    ghcr.io/iwasakiyouko/untitleddrive:v0.1.0 | grep -Fx -- "$expected"
)
```

<details>
<summary>If GHCR is unavailable, load the application image from the same release</summary>

Verify the archive against `SHA256SUMS`, load it and confirm the version tag is available. For a fully offline install, bring the files from step 1 and the archive, and preload `postgres:16`. Run the following block instead of the online pull.

```bash
(
  set -euo pipefail
  docker compose config --quiet
  if [[ ! -f image-linux-amd64.tar.gz ]]; then
    curl -fLO https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0/image-linux-amd64.tar.gz
  fi
  grep -E '  image-linux-amd64\.tar\.gz$' SHA256SUMS | sha256sum -c -
  docker load -i image-linux-amd64.tar.gz
  docker image inspect ghcr.io/iwasakiyouko/untitleddrive:v0.1.0 >/dev/null
  docker image inspect postgres:16 >/dev/null 2>&1 || docker compose pull postgres
)
```

</details>

**3. Initialize and start.** This block creates fresh directories and a password file (`0600`). The app and proxy run as `999:999` to match database socket authentication. Keep the bundled binaries and web files free of empty bind mounts. For an existing installation, preserve all persistent paths and skip initialization.

```bash
(
  set -eu
  . ./.env
  mountpoint -q /mnt/ssd
  mountpoint -q /mnt/hdd
  for path in "$SSD_PGDATA" "$SSD_STATE" "$SSD_PG_PASSWORD_FILE" "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  do
    sudo test ! -e "$path"
    sudo test ! -L "$path"
  done
  sudo install -d -m 0700 -o 999 -g 999 "$SSD_PGDATA" "$SSD_STATE" "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  sudo bash -eC -c '
    umask 077
    openssl rand -hex 24 > "$1"
    chown 999:999 "$1"
  ' _ "$SSD_PG_PASSWORD_FILE"
  docker compose up -d --pull never --wait --wait-timeout 180
)
```

**4. Check the service and finish setup.** Once the services have started, both liveness and readiness should return HTTP 200. If `/readyz` reports `degraded`, check the storage pools.

```bash
docker compose ps
curl -fsS http://127.0.0.1:8088/healthz
curl -fsS http://127.0.0.1:8088/readyz
```

In a private terminal, find the latest `setup token` in `docker compose logs drive`. Open [http://127.0.0.1:8088/](http://127.0.0.1:8088/) on the same host, enter the token and create the first super administrator. If the service restarts before setup is complete, use the new token. Keep logs private and secrets out of Git. Preserve the password file, database, `SSD_STATE` (including `master.key`) and storage volumes when recreating containers.

By default the template publishes only `127.0.0.1:8088` on the loopback interface. The backend and database have no public ports. Do not expose the listener directly to the internet. External access requires separate HTTPS, origin and trusted proxy configuration. The minimal image omits LibreOffice and bubblewrap. Do not relax container isolation to enable Office conversion.

`REVISION` records the commit. `IMAGE_DIGEST` gives the GHCR image reference and digest. `source.tar.gz` contains the project source. `runtime-sources.tar.gz` contains component and license information, the corresponding FFmpeg and x264 sources and build options. The published image uses selected Alpine runtime files and excludes BusyBox. FFmpeg runs as a separate program with GPL, version 3 and libx264 enabled. Compose references PostgreSQL separately from the application image.

Check mounts before restarting with `docker compose up -d`. If you recreate the proxy separately, recreate `drive` too so they share a network namespace. For a second disk, put `compose.override.yml` beside the active `compose.yml`.

<details>
<summary>Alternative installation using separate Actions artifacts</summary>

**1. Get matching builds.** Use Linux x86-64, Docker Engine, Compose v2 with support for `bind.create_host_path: false`, Bash, sudo, GNU tar, util-linux, OpenSSL and curl. In [Production builds](https://github.com/IwasakiYouko/UntitledDrive/actions/workflows/ci.yml), choose a run where both builds succeeded. Use [deploy/](deploy/) from that commit and both artifacts from the same run attempt.

- `web-<sha>-<attempt>` → `web.tar.gz`
- `drive-linux-amd64-<sha>-<attempt>` → `drive.tar.gz`

Unzip the outer ZIP files and put both `.tar.gz` files in the repository root alongside `deploy/`. [Dockerfile.drive](deploy/Dockerfile.drive) builds the runtime image only. It does not compile the application.

**2. Configure the mounts.** These steps are for a fresh installation. Mount the SSD and data disk first. Start in the repository root and stay in `deploy/` after the first command.

```bash
cd deploy
cp -n .env.example .env
findmnt --mountpoint /mnt/ssd
findmnt --mountpoint /mnt/hdd
```

Verify the devices in the output. Edit the local `.env` using the [example](deploy/.env.example). Use only Bash-compatible assignments you have reviewed. Keep `999:999` for PostgreSQL peer authentication over the Unix socket. If you change `/mnt/ssd` or `/mnt/hdd`, adjust the mount checks too. **Verify the mounts before every start. Stop if a disk is missing.** [Compose](deploy/compose.yml) rejects missing source paths but cannot detect an empty directory left behind when a disk is absent.

Use separate, non-overlapping paths outside the repository and below the mount points. Keep the database, state and application on the SSD. Use separate directories for files, backups and proxy scratch space on the data disk. Scheduled backups are off by default, but the backup mount is required. Backups on the same disk cannot protect against disk failure.

**3. Extract and start.** This block sources `.env` and creates the directories and database initialization password file (`0600`) only if all target paths are new. Stop and check any existing paths. The web directory must contain `index.html` and `assets/` directly. The binary directory must contain the executables `drive` and `drive-node` directly.

```bash
(
  set -eu
  . ./.env
  mountpoint -q /mnt/ssd
  mountpoint -q /mnt/hdd
  test -s ../web.tar.gz
  test -s ../drive.tar.gz
  for path in "$SSD_PGDATA" "$SSD_STATE" "$SSD_PG_PASSWORD_FILE" "$SSD_BIN" "$SSD_WEB" \
              "$HDD_BULK" "$HDD_BACKUP" "$HDD_PROXY_TMP"
  do
    sudo test ! -e "$path"
    sudo test ! -L "$path"
  done
  sudo install -d -m 0700 -o 999 -g 999 "$SSD_PGDATA" "$SSD_STATE" "$HDD_BULK" "$HDD_BACKUP"
  sudo install -d -m 0755 "$SSD_BIN" "$SSD_WEB" "$HDD_PROXY_TMP"
  sudo bash -eC -c '
    umask 077
    openssl rand -hex 24 > "$1"
    chown 999:999 "$1"
  ' _ "$SSD_PG_PASSWORD_FILE"
  sudo tar --no-same-owner -xzf ../web.tar.gz -C "$SSD_WEB"
  sudo tar --no-same-owner -xzf ../drive.tar.gz -C "$SSD_BIN"
  test -r "$SSD_WEB/index.html"
  test -d "$SSD_WEB/assets"
  test -x "$SSD_BIN/drive"
  test -x "$SSD_BIN/drive-node"
  docker compose up -d --build
)
```

</details>

#### Optional second disk

Use only a new, empty, read-only pool. Record the pool ID. Verify that no writes are in progress, that the second disk is mounted independently and that the destination does not exist. Stop `drive` and create an empty directory (`999:999`, `0700`) on the new disk. Move the original `.drive` marker with `mv -n` and verify that the old directory is empty. Never copy or recreate the marker.

In `compose.override.yml`, mount the new directory at `/var/lib/drive/bulk/<pool-id>` with `type: bind` and `bind.create_host_path: false`. Recreate the container with `docker compose up -d drive`. Verify the mount and marker and run Probe in the admin panel before enabling writes. Use the migration workflow for pools that already contain data.

### License

The project's own code is licensed under the [GNU Affero General Public License, version 3 only](LICENSE) (`AGPL-3.0-only`). When redistributing it, retain the copyright, license and warranty notices and include the license text. Mark changes and their dates and distribute modified versions under the same license. Provide complete Corresponding Source for binaries as required by the license. If your modified version supports network interaction, prominently offer remote users access to its Corresponding Source at no charge. [Third-party components](web/src/notices.ts) and [fonts](web/public/fonts/NOTICE.txt) retain their respective licenses. See also the [OFL](web/public/fonts/OFL.txt).
