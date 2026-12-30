<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# 首版部署入口与运维模板

本目录提供与当前源码及 [ci.yml](../.github/workflows/ci.yml) 产物严格对应的首版**本机回环**部署模板：

| 文件 | 用途 |
| --- | --- |
| [compose.yml](compose.yml) | PostgreSQL 16（仅 Unix 套接字、`network_mode: none`）+ Nginx 静态与反代（仅发布 `127.0.0.1:8088`）+ `drive` 非 root 容器（共享 `proxy` 回环，不暴露 8080）。 |
| [Dockerfile.drive](Dockerfile.drive) | 与 CI `ubuntu-24.04` 运行库一致的最小运行镜像（`libpq5`、`libsodium23`、`ffmpeg`、`curl`、`ca-certificates`），不内置编译器与源码。 |
| [nginx.conf](nginx.conf) | 同源静态页与反向代理配置，覆盖 `= /_internal/index.html`、`= /setup`、`^~ /setup/`（由后端执行真实 HTTP 404/429 门禁与有效令牌 `X-Accel-Redirect`）、`= /api/upload/tus`、`^~ /api/upload/tus/`、`^~ /api/v1/`、`^~ /d/`、`^~ /api/`（404 防回退）、静态资源分流（`^~ /assets/` 长期不可变缓存、`= /theme.js`/`tokens.css`/`app.css`/`fonts/fonts.css` `no-cache` 复验且五处静态 JS/CSS 仅开启预压缩协商 `gzip_static on`/`gzip_vary on`/`gzip_proxied any`，`^~ /brand/` `no-cache`、`^~ /fonts/` 保持既有 `no-store`、`= /index.html` `private, no-store`）与 SPA `/`；全站保持 `gzip off`（无运行时现场压缩），保留原始路径、上传头与流式透传，访问日志脱敏。 |
| [.env.example](.env.example) | SSD/HDD 路径与非敏感回环端口占位变量（复制为 `deploy/.env` 后使用，`.gitignore` 已忽略 `.env`）。 |
| [pools.example.json](pools.example.json) | 服务端 `DRIVE_POOLS` 配置格式示例（全部 `Approved: false`，无真实凭据；不列出尚未准入的 `rclone`/`azure`/`ftps`/`gcs`）。 |

> **范围与未批准门禁声明**：当前实现保持 `127.0.0.1` 回环监听与本机 HTTP `DRIVE_ORIGIN` 校验（[main.go](../cmd/drive/main.go)），**不开放公网端口**，**不代定外部域名/HTTPS 放行与外部可信代理 CIDR 白名单规则**（待 [ADR 0009](../docs/adr/0009-reverse-proxy.md) 签批），也**不启用尚未准入的 WebDAV/SFTP 客户端协议网关**（`/devices` 与 `/connections` 保持 `enabled: false`）。默认 `compose.yml` 仅通过 `DRIVE_TRUST_LOCAL_PROXY=1` 信任同一容器网络命名空间内回环代理（`127.0.0.1`/`::1`）覆盖写入的单一规范化 `X-Forwarded-For`（端口 `8080` 不对外发布；直连默认不信任任何转发头，外部代理与多值头一律拒收）。本模板为静态核对产物，未在本地执行实际 Docker 启动或跨代理实测。

---

## 1. GitHub Actions 产物到同源服务的对应关系

[.github/workflows/ci.yml](../.github/workflows/ci.yml) 生成两份归档，部署时分别解压至独立只读目录并挂载到同一来源 `http://127.0.0.1:8088`：

| Actions 产物 | 归档内容 | 宿主机目录（SSD） | 容器挂载位置 | 服务职责 |
| --- | --- | --- | --- | --- |
| `drive-linux-amd64-<sha>-<attempt>` (`drive.tar.gz`) | `drive`、`drive-node`（`0755`，Linux amd64，动态链接 `libpq5`/`libsodium23`） | `${SSD_BIN}` | `drive:/opt/drive:ro` | 监听回环 `127.0.0.1:8080`，承载 `/api/v1/*`、`/api/upload/tus`（及子路径）与 `/d/*` |
| `web-<sha>-<attempt>` (`web.tar.gz`) | `index.html`、`app.css`、`tokens.css`、`theme.js`、`brand/*`、`fonts/*`、`assets/*.{js,css}` | `${SSD_WEB}` | `proxy:/usr/share/nginx/html:ro` | Nginx 在 `http://127.0.0.1:8088/` 同源托管静态前端并转发上述 API/tus/直链路径 |

- `drive` 与 `proxy` 通过 `network_mode: "service:proxy"` 共享回环网络：`proxy` 将宿主 `127.0.0.1:8088` 转发至容器内 `127.0.0.1:8080`，并通过 `Host $http_host`（保留端口 `127.0.0.1:8088`）与 `DRIVE_ORIGIN=http://127.0.0.1:8088` 保持严格同源。
- **站内代理访客来源识别最小信任边界（`DRIVE_TRUST_LOCAL_PROXY=1`）**：
  - [nginx.conf](nginx.conf) 在 `server {}` 层统一以 `proxy_set_header X-Forwarded-For $remote_addr;` **覆盖**（绝不追加 `$proxy_add_x_forwarded_for`）客户端声明的 `X-Forwarded-For`，并显式清空 `Forwarded` 与 `X-Real-IP`，使发往 `127.0.0.1:8080` 的每个请求仅携带代理实测的单一规范化访客 IP。
  - [compose.yml](compose.yml) 在 `drive` 显式开启 `DRIVE_TRUST_LOCAL_PROXY: "1"`（程序默认关闭，直连或本地开发默认完全忽略 `X-Forwarded-For`）；启用后，后端**仅**在直连 TCP 对端严格为回环地址（`127.0.0.1` 或 `::1`）且 `X-Forwarded-For` 为单行、无逗号、无端口/作用域的合法裸 IP 时采用该来源（用于分享密码每 IP 锁定、A3 访问明细及 `truncateIp` 截断、A9 审计与限流），对任意非回环直连对端（外部代理）或多值/非法转发头一律回退直连地址并在代理诊断标出异常。
  - **前提与现有限制**：仅当应用端口 `8080` **绝不对外发布**且回环内仅有上述覆盖式站内 `proxy` 接入时才可设置 `DRIVE_TRUST_LOCAL_PROXY=1`；若宿主机仅经回环 NAT 访问 `127.0.0.1:8088` 或在 `proxy` 前另叠外部反代，Nginx 自身看到的 `$remote_addr` 将为 Docker 网桥/NAT 或外层代理地址——外部代理 CIDR 白名单、多跳代理链与 Docker 网桥源 IP 保留（PV-04/PV-09）仍待 [ADR 0009](../docs/adr/0009-reverse-proxy.md) 签批与实测。
- `drive-node` 为可选独立存储节点二进制，部署方式及强制登记审批流程见 [docs/backend.md](../docs/backend.md)。
- **静态资源缓存分级、升级刷新与预压缩现状（严格隔离私有响应）**：
  - **内容哈希资源（`location ^~ /assets/`）**：`web.tar.gz` 中的 15 份 `assets/*.js`（由 Vite/Rolldown 注入内容哈希）返回 `Cache-Control: public, max-age=31536000, immutable` 且 `try_files $uri =404;`。升级后旧标签页若按需加载已被替换的旧分块，Nginx 返回真实 HTTP `404`（不回退 `index.html`），前端 `lazyChunk` 捕获并展示三语「网站已更新…刷新页面」提示。
  - **入口 HTML（`location = /index.html` 与 `location = /_internal/index.html`）**：无论直接访问 `/`、`/index.html`、SPA 路由（含公开分享页 `/s/<token>`）还是经 `/setup?token=...` 后端校验后内部跳转的 `/_internal/index.html`，均返回 `Cache-Control: private, no-store`（带 `always`），禁止浏览器与共享缓存保存入口页，避免升级后旧入口 HTML 引用已删除的新旧分块；同时生产 `index.html` 由 [web/vite.config.ts](../web/vite.config.ts) 自动为 `/theme.js`、`/fonts/fonts.css`、`/tokens.css`、`/app.css` 附加各自 SHA-256 前 8 位 `?v=` 参数。
  - **固定文件名公开静态资源（`= /theme.js`、`= /tokens.css`、`= /app.css`、`= /fonts/fonts.css`、`^~ /brand/`）**：绝不标 `immutable`，统一返回 `Cache-Control: public, no-cache` 与 `try_files $uri =404;`；每次复用须凭 Nginx `ETag` 复验（未变返 `304`，升级变更新增 `?v=` 或复验返 `200` 新原件，缺失返真实 `404` 而非 `index.html`）。
  - **字体切片与许可文本（`location ^~ /fonts/`，匹配 40 片 `yz-round-ui-0990-*.woff2` 及 `NOTICE.txt`/`OFL.txt`）**：在字体缓存策略正式定案前，保持既有 `Cache-Control: no-store` 且 `gzip off`（WOFF2 已内含压缩，不再重压），同时设置 `charset utf-8;`（仅作用于 `text/plain` 等文本类型，确保中文 `NOTICE.txt` 与 `OFL.txt` 直开不乱码、不影响 `.woff2` 二进制）与 `try_files $uri =404;` 防缺失回退为 HTML；关于页链接由 [web/vite.config.ts](../web/vite.config.ts) 注入各自 SHA-256 前 8 位 `?v=`，单独更新字体许可后即可刷新链接摘要与分块哈希。
  - **私有 API、安装向导与用户文件隔离**：`/setup`、`/setup/`、`/_internal/index.html`、`/api/upload/tus`、`/api/upload/tus/`、`/api/v1/` 与 `/d/` 均保持 `gzip off`、`proxy_buffering off` 且不启用 `proxy_cache`，后端默认返回 `Cache-Control: private, no-store`（SSE 另带 `no-cache, no-transform`；仅站点公开标志 `/api/v1/site/logo?v=<id>` 返回 `public, max-age=300`），私有接口、安装向导响应与用户文件绝不进入公共缓存。
  - **静态 JS/CSS 预压缩与协商（运行时不现场压缩，保留原件与边界）**：
    - **构建期预压缩与首屏预算门禁**：[web/vite.config.ts](../web/vite.config.ts) 仅使用 Node 内置 `node:zlib`（零新增依赖），在 `vite build` 阶段为全部静态 JS/CSS（`assets/*.{js,css}`、`theme.js`、`tokens.css`、`app.css`、`fonts/fonts.css`）生成 `.gz`（level 9）与 `.br`（quality 11，文本模式）副文件并做无损解压回环核验、同步 `mtime`、保留全部未压缩原件（不压缩 `index.html`、`/fonts/*.woff2` 或 `/brand/*`），同时按去重路由依赖核对登录页、文件列表页与公开分享页首屏 JS `gzip ≤ 300,000 B`（管理后台按 UQ-08 单独报告）。
    - **代理协商与零动态压缩**：[nginx.conf](nginx.conf) 在 `server {}` 层保持 `gzip off;`（绝不对 API、上传、下载、媒体/HLS、SSE、`/setup`、`/_internal/index.html`、`/index.html`、`/brand/*` 或 `/fonts/*.woff2` 执行运行时动态压缩），仅在 5 处公开静态 JS/CSS `location`（`^~ /assets/`、`= /theme.js`、`= /tokens.css`、`= /app.css`、`= /fonts/fonts.css`）启用 Nginx 内置 `gzip_static on; gzip_vary on; gzip_proxied any;`——当客户端支持 `gzip` 且同目录存在 `.gz` 副文件时直接以 `Content-Encoding: gzip` 与 `Vary: Accept-Encoding` 提供预压缩版本（保留独立强 `ETag` 与 `If-None-Match` `304` 复验，兼容 `read_only: true` 根文件系统，无二次压缩）；当客户端不支持 `gzip` 或 `.gz` 副文件缺失时自动回退提供未压缩原件；旧分块缺失仍返回真实 HTTP `404` 触发前端三语手动刷新提示。
    - **Actions `web.tar.gz` 打包白名单与 Brotli 边界**：因受保护的 [.github/workflows/ci.yml](../.github/workflows/ci.yml) 当前白名单仍仅打包 66 份未压缩原件（不包含 `.gz`/`.br` 副文件），部署 Actions `web.tar.gz` 解压至 `${SSD_WEB}` 后须在宿主机执行下方一次性 `gzip -kf9` 生成静态 JS/CSS 的 `.gz` 副文件（若省略该步，Nginx 虽可安全回退原件，但首屏登录/文件列表 JS 原始传输约 353 KB / 429 KB，将超过 300 KB 目标）；此外官方 `nginx:1.27-alpine` 仅内置 `ngx_http_gzip_static_module`、未内置第三方 Brotli 模块（不引入未准入模块，`.br` 需由支持 Brotli 的代理或后续签批方案消费）。

---

## 2. SSD 程序/状态与 HDD 数据目录分离（及机密文件权限）

下表列出 [compose.yml](compose.yml)、[.env.example](.env.example) 与本地多盘 `deploy/compose.override.yml` 的**宿主机路径 <-> 容器路径 <-> 环境变量**逐一对应关系（不修改 `compose.yml` 既有规则）：

| 逻辑用途 | `.env` 变量 / 覆盖配置 | 宿主机示例路径（占位） | 容器挂载位置与环境变量 | 分盘与防误写说明 |
| --- | --- | --- | --- | --- |
| PostgreSQL 数据 | `SSD_PGDATA` | `/mnt/ssd/untitleddrive/pgdata` | `postgres:/var/lib/postgresql/data`（`create_host_path: false`） | 放 SSD，`0700`、`999:999`；源路径缺失时拒绝自动建目录 |
| PG 初始化口令文件 | `SSD_PG_PASSWORD_FILE` | `/mnt/ssd/untitleddrive/pg_init_password` | `postgres:/run/secrets/pg_init_password:ro`（`create_host_path: false`） | 放 SSD 仓库外，`0600`、`999:999`；文件缺失时直接报错，不误建空目录 |
| 状态与主密钥 | `SSD_STATE` | `/mnt/ssd/untitleddrive/state` | `drive:/var/lib/drive/state`（`DRIVE_STATE=/var/lib/drive/state`，`create_host_path: false`） | 放 SSD，`0700`、`999:999`；保存 `0600` `master.key`，升级/重建严禁丢失 |
| 默认存储根与默认池 | `HDD_BULK` | `/mnt/hdd/untitleddrive/bulk`（默认池位于其下 `.../bulk/default`） | `drive:/var/lib/drive/bulk`（`BULK_DIR=/var/lib/drive/bulk`，默认池为 `/var/lib/drive/bulk/default`，`create_host_path: false`） | 放 HDD 且比挂载点深一级，`0700`、`999:999`；用户文件、`.drive`、`packs/`、`avatars/`、`brand/`、`derivatives/` 实际存于 `BULK_DIR/default` |
| 额外本地存储池 | `deploy/compose.override.yml` | `/mnt/hdd2/untitleddrive/<pool-id>` | `drive:/var/lib/drive/bulk/<pool-id>`（须加 `create_host_path: false`） | 仅用于 2.1 节新建空 `readonly` 池接入第二块 HDD；**不可覆盖挂载到已有数据的池目录** |
| 独立备份目录 | `HDD_BACKUP` | 示例 `/mnt/hdd/untitleddrive/backup`（建议独立备份卷如 `/mnt/backup/untitleddrive/backup`） | `drive:/var/lib/drive/backup`（`DRIVE_BACKUP=/var/lib/drive/backup`，`create_host_path: false`） | `0700`、`999:999`，与 `DRIVE_STATE`、`BULK_DIR` 互不重叠；定期备份默认关闭（DR-01），`compose.yml` 保留此挂载以兼容既有 `.env` 与旧卷；若与主程序状态目录或任一本地池同文件系统，向导与后台给出非阻断同盘告警（仅防误删、不防整盘故障） |
| Nginx 临时缓冲 | `HDD_PROXY_TMP` | `/mnt/hdd/untitleddrive/proxy-tmp` | `proxy:/var/cache/nginx`（`create_host_path: false`） | 放 HDD 且须位于 `BULK_DIR` 之外，与 [nginx.conf](nginx.conf) `client_body_temp_path`/`proxy_temp_path` 一致 |

在启动前于宿主机分别在 SSD 卷与 HDD 卷创建彼此不重叠的目录，并按 `DRIVE_UID:DRIVE_GID`（**须保持默认 `999:999`**，与 `postgres:16` 镜像固定 `postgres` 账号 UID/GID `999:999`、`unix_socket_permissions=0700` 及 Unix 套接字 `peer` 认证严格一致；切勿仅修改 `DRIVE_UID`/`DRIVE_GID` 偏离 `999:999`，否则首装或旧卷重启时 `drive` 将因套接字权限或 `peer` 认证失败而无法连库）收紧权限。**只读核对、防自动建目录与空目录边界**：
- **严禁对已挂载、非空或路径未确认的目录执行 `chmod 0000` 或其他权限变更**（否则会直接改写已挂载硬盘根目录权限，影响现有数据访问）；
- **区分「宿主路径不存在」与「挂载丢失但源路径已有空目录」**：
  - [compose.yml](compose.yml) 已对全部启用中的绑定挂载（`SSD_PGDATA`、`SSD_PG_PASSWORD_FILE`、`./nginx.conf`、`SSD_WEB`、`HDD_PROXY_TMP`、`SSD_BIN`、`SSD_STATE`、`HDD_BULK`、`HDD_BACKUP`）显式声明 `bind: { create_host_path: false }`（须使用支持 Compose 规范该字段的 Docker Compose v2）。只要源路径位于挂载点下至少一级（如 `/mnt/hdd/untitleddrive/bulk`、`/mnt/backup/untitleddrive/backup`）且未在父分区误建同名目录，磁盘未挂载导致**路径不存在**时，Docker 会直接拒绝启动容器，不会自动在根盘创建目录。
  - **但 `create_host_path: false` 无法识别「挂载丢失但该路径上已存在空目录」的情况**（例如直接绑定挂载点本身 `/mnt/hdd`/`/mnt/backup`，或误在未挂载父分区预先创建了同名下级目录）；此外，对空目录设 `chmod 0000` 也不能阻止特权 root/Docker 守护进程越权访问。因此，在创建目录及每次 `docker compose up -d`（首装、重启、升级）前，仍必须执行下方**只读挂载核对并在任一项失败时立即停止**。
  - **可选备份与备份盘缺失说明**：定期备份默认关闭（DR-01）；为兼容既有 `.env` 与旧卷升级，[compose.yml](compose.yml) 默认保留 `HDD_BACKUP` 绑定与 `DRIVE_BACKUP=/var/lib/drive/backup`。若使用独立备份盘且备份盘未挂载导致 `${HDD_BACKUP}` 路径不存在，`create_host_path: false` 会阻止 `drive` 启动以免误在父盘新建目录；若服务运行期已观测到的 `DRIVE_BACKUP` 发生挂载设备变更，后端实时标为 `mount_lost` 并拒写（`503 backup`）且保护既往 `ready` 快照；若首次启动时备份盘已未挂载且父盘恰好存在空的可写 `0700` `999:999` 目录，因当前未引入未决灾备哨兵（ADR 0020 `VQ-03`/`RQ-06`），容器无法仅凭空目录与合法同文件系统部署区分，仅给出非阻断同盘告警。若确需在**完全不挂载备份目录**（DR-01 `not_configured`，后台备份开关置灰）的状态下部署或临时排障，勿在未挂载路径上新建假目录，应仅在本地私有模板副本中移除 `HDD_BACKUP` 挂载并置空 `DRIVE_BACKUP`（保持受跟踪的 `compose.yml` 不改，以免影响既有升级用户）。

```bash
# 1) 只读前置核对（不改任何挂载点权限；逐条核对通过后再进入后续步骤，失败即停止）
# 请先按宿主机 /etc/fstab 完成 HDD（及可选独立备份卷）挂载，并用 findmnt / lsblk 人工确认物理盘归属
findmnt -no SOURCE,FSTYPE,TARGET,OPTIONS /mnt/hdd
mountpoint -q /mnt/hdd && echo "OK: /mnt/hdd 已挂载" || echo "STOP: /mnt/hdd 未挂载，禁止继续"
lsblk -o NAME,TYPE,FSTYPE,MOUNTPOINTS   # 人工核实独立物理盘（下文 stat 设备号仅区分文件系统，不能证明物理盘独立）

# 2) 确认步骤 1 全部通过后，创建 SSD 侧目录与 PG 初始化机密文件
sudo install -d -m 0700 -o 999 -g 999 /mnt/ssd/untitleddrive/pgdata /mnt/ssd/untitleddrive/state
sudo install -d -m 0755 /mnt/ssd/untitleddrive/bin /mnt/ssd/untitleddrive/web

# PostgreSQL 首次初始化机密文件（仓库外，先以 0600 与属主 999:999 创建空文件再写入，32-64 位随机字符，须 < 100 字节）
# 仅用于满足 postgres:16 入口脚本在 host reject 且非 trust 时的初始化检查；运行时仅走 Unix 套接字 peer 认证
sudo install -m 0600 -o 999 -g 999 /dev/null /mnt/ssd/untitleddrive/pg_init_password
openssl rand -hex 24 | sudo tee /mnt/ssd/untitleddrive/pg_init_password >/dev/null

# 3) 在子 shell 中以 set -euo pipefail 串联只读核对与 HDD 目录创建：任一项失败立即中止且不会继续建目录
#    注意：stat 设备号不同仅说明跨文件系统挂载点，不能单独证明独立物理盘，物理隔离以步骤 1 lsblk/findmnt 为准；
#    下方将 backup 放在 /mnt/hdd 仅作单 HDD 占位示例（同盘会触发同盘告警，仅防误操作、不防整盘故障）；
#    如需防单块 HDD 故障，请先对独立备份卷（如 /mnt/backup）执行同样只读核对，再将 HDD_BACKUP 指向该独立备份卷内目录
(
  set -euo pipefail
  mountpoint -q /mnt/hdd
  test "$(stat -c '%d' /mnt/hdd)" != "$(stat -c '%d' /mnt/ssd/untitleddrive/state)"
  sudo install -d -m 0700 -o 999 -g 999 /mnt/hdd/untitleddrive/bulk /mnt/hdd/untitleddrive/backup
  sudo install -d -m 0755 /mnt/hdd/untitleddrive/proxy-tmp
)

# 4) 校验后分别解压 Actions 产物（替换路径为实际下载文件；首次安装确认目标 web 目录为空，避免混入旧版文件或旧 .gz）
sudo tar -xzf drive.tar.gz -C /mnt/ssd/untitleddrive/bin
(
  set -euo pipefail
  test -z "$(ls -A /mnt/ssd/untitleddrive/web)"
  sudo tar -xzf web.tar.gz -C /mnt/ssd/untitleddrive/web
  # 5) 为解压后的静态 JS/CSS 生成 .gz 预压缩副文件供 Nginx gzip_static 协商（保留全部原件；不压缩 index.html、WOFF2 字体或图片）
  #    因受保护 .github/workflows/ci.yml 打包白名单暂仅含 66 份未压缩原件，部署 Actions web.tar.gz 时执行此步可使首屏 JS 经 gzip_static 传输降至 ≤300 KB
  sudo find /mnt/ssd/untitleddrive/web/assets -maxdepth 1 -type f \( -name '*.js' -o -name '*.css' \) -exec gzip -kf9 -- {} +
  sudo gzip -kf9 -- /mnt/ssd/untitleddrive/web/theme.js /mnt/ssd/untitleddrive/web/tokens.css /mnt/ssd/untitleddrive/web/app.css /mnt/ssd/untitleddrive/web/fonts/fonts.css
  # 核验每份 .gz 均存在同名未压缩原件且解压字节与原件完全一致（无孤立 .gz 或损坏压缩件）
  sudo find /mnt/ssd/untitleddrive/web -type f -name '*.gz' -print0 | while IFS= read -r -d '' gz; do
    orig="${gz%.gz}"
    test -f "$orig" -a ! -L "$orig"
    gzip -dc -- "$gz" | cmp -s - "$orig"
  done
)
```

- **目录、子挂载遮蔽与分盘核验硬约束**：
  - `cmd/drive` 启动时强制检查 `DRIVE_STATE` 与 `BULK_DIR` 绝对路径且互不包含，`master.key` 必须为 `0600` 普通文件；`DRIVE_BACKUP` 亦须 `0700`、对服务用户可读写且与前两者互不重叠。
  - **父目录与子池路径遮蔽提醒**：按默认模板将 `${HDD_BULK}` 整个挂在 HDD 时，默认池 `${HDD_BULK}/default` 自然落在该 HDD，无需为 `default` 另建子挂载。若运维采用“父目录 `BULK_DIR` 在 SSD、另在 `deploy/compose.override.yml` 以 `create_host_path: false` 将独立 HDD 绑定挂载到 `/var/lib/drive/bulk/default`”的布局，**必须在首次初始化生成 `default/.drive` 与用户数据之前就绪该子挂载**；**严禁在 `${HDD_BULK}/default` 或 `${HDD_BULK}/<pool-id>` 已存有用户数据后直接叠挂新子卷并重建容器**——Linux 挂载语义会直接遮蔽原父目录中的既有文件与 `.drive`，导致已存数据在容器内不可见（若还误复制旧 `.drive` 到空新盘，更会造成已存对象读缺失）。
  - **备份同盘与运行期挂载核验口径**：向导与后台的备份同盘检查逐一核对全部已登记本地存储池的实际目录（`BULK_DIR/default` 及所有 `driver='local'` 的 `BULK_DIR/<pool-id>`）、`DRIVE_STATE` 及已显式配置的 `FAST_DIR`，绝不以父目录 `BULK_DIR` 替代；若任一本地池已判定 `mount_lost`、`.drive` 哨兵异常或无法获取文件系统信息，不会拿父盘残留目录设备号断言“已分盘”，而是按 `unknown` 如实提示，并保留其余健康池的同盘告警。服务启动或首次通过可写核验后，若 `DRIVE_BACKUP` 在运行期发生挂载设备变更，手动/定时备份、校验与清理均会实时拒写（`dirCode="mount_lost"`、`503 backup`）以防误写父盘；容器仅能核对文件系统设备号差异，物理独立硬盘仍需由宿主机核实。
  - 所有由 `drive` 读取的私有配置文件（`DRIVE_POOLS`、`DRIVE_VENDORS`、`DRIVE_CAPTCHA`、节点/远端 CA 及客户端证书私钥等）必须为普通文件（非符号链接）、权限 `0600`（`configFile()` 拒绝组/其他权限位）且属主与容器一致（`999:999`）；存放证书的仓库外目录建议设为 `0700`、属主 `999:999`，并按需以只读方式挂载至 `/etc/drive/certs`（对应 [remote.go](../cmd/drive/remote.go) 实际读取的 `CA`/`Cert`/`Key` 路径及 [pools.example.json](pools.example.json)）。本地私有覆盖配置应放入已被根 `.gitignore` 忽略的 `deploy/compose.override.yml` 或 `deploy/compose.override.yaml`，切勿向正式模板提交真实凭据、默认启用节点或开放公网端口。
  - `${SSD_PG_PASSWORD_FILE}` 同样必须属主 `999:999`、权限 `0600`（`postgres:16` 入口脚本在初始化与重启时均会读取 `POSTGRES_PASSWORD_FILE`，`999:999` + `0600` 既保证最小暴露也兼容直接以 UID `999` 启动）。**首次启动与已有卷重启契约**：只要 `compose.yml` 保留 `POSTGRES_PASSWORD_FILE`，重启已有 `PGDATA` 卷时该文件必须继续以只读存在（不会重跑 `initdb`）；若初始化完成后选择移除该文件，必须同步移除 `compose.yml` 中的 `POSTGRES_PASSWORD_FILE` 与对应挂载。
  - **只读根文件系统与最小可写路径（STO-06 / §5.5.10）**：[compose.yml](compose.yml) 已为 `postgres`、`proxy`、`drive` 全部启用 `read_only: true` 与 `16m` `/tmp` 内存盘（`rw,noexec,nosuid,nodev,size=16m,mode=1777`），不向容器可写层（SSD）落盘；各容器最小可写路径与未验边界区分如下：
    - `drive`（代码核证）：仅向已挂载的 `/var/lib/drive/state`（首装写 `0600` `master.key`）、`/var/lib/drive/bulk`（默认池、可选子池、打包/上传/衍生文件及 `derivatives/tmp-*`/`.src-*`、恢复暂存；[convert.go](../cmd/drive/convert.go) 为 `ffmpeg`/`ffprobe` 显式传入 HDD `TMPDIR`）、`/var/lib/drive/backup`（逻辑快照 `.creating-*`）、`pg_socket`（`/var/run/postgresql`）及可选 `FAST_DIR`（仅手动测速）写入；[cmd/drive](../cmd/drive) 源码不向 `/tmp` 写用户内容。
    - `postgres`（配置核证 + 镜像边界）：持久化数据与 WAL 写入 `/var/lib/postgresql/data`（`${SSD_PGDATA}`），运行期套接字 `.s.PGSQL.5433` 与锁文件写入 `pg_socket` 命名卷（`/var/run/postgresql`），入口脚本 heredoc/临时文件使用 `16m` `/tmp` 内存盘，POSIX 共享内存沿用容器默认 `/dev/shm`；**镜像未验事项**：`postgres:16` 上游入口脚本在具体补丁版本下是否还会触碰根文件系统内其他路径（如 `/var/lib/postgresql` 等）未实机启动验证。
    - `proxy`（配置核证 + 镜像边界）：[nginx.conf](nginx.conf) 将 `client_body_temp_path`/`proxy_temp_path` 指向 HDD 绑定的 `/var/cache/nginx`（与 Nginx 编译默认 `fastcgi`/`uwsgi`/`scgi` 临时目录同根），并将访问与错误日志输出至 `/dev/stdout`、`/dev/stderr`；因官方 `nginx:1.27-alpine` 写入 `/run/nginx.pid`（`/var/run -> /run`），在 `read_only: true` 下额外挂载 `4m` `/run` 内存盘（`mode=0755`）以防启动报 `Read-only file system`；**镜像未验事项**：`nginx:1.27-alpine` 内置 `/docker-entrypoint.d/*` 脚本及默认主配置 `/etc/nginx/nginx.conf` 在拉取后的具体版本下是否还有其他根路径写入，须在实机首次启动时以容器日志核验。
  - **初始化临时实例就绪隔离**：`postgres` 服务有意不设置 `PGPORT` 环境变量，使官方入口脚本的 `docker_temp_server_start` 仅监听临时端口 `5432`，而正式稳态命令与健康检查监听 `5433`（`test -S /var/run/postgresql/.s.PGSQL.5433 && pg_isready -h /var/run/postgresql -p 5433 ...`），从而避免临时初始化实例过早通过健康检查导致 `drive` 抢跑连接。
- 每次建目录、启动、重启与升级前均应执行只读挂载核对并在任一盘未挂载时立即停止（`create_host_path: false` 仅阻止自动建目录，无法识别已存在的空父盘目录；切勿对已挂载、非空或路径未确认的目录改权限，也不要以为 `chmod 0000` 能阻断特权 Docker 服务访问；缺盘时整站停服或降级策略保持待定、不代定），并确保 `HDD_PROXY_TMP` 位于 `BULK_DIR` 之外。

### 2.1 接入第二块本地 HDD 与挂载核验（多盘部署示例）

系统保持**仅由服务端分配池编号**（`BULK_DIR/<pool-id>`）且**不接受宿主机路径、不自动执行挂载/格式化、不开放 Docker 控制权**。在已有单 HDD 实例上接入第二块本地 HDD 时，按以下保守步骤操作（保留回环隔离、默认单盘部署与现有数据；原有合法同盘多池仍可照常使用）：

1. **宿主机只读核验与目录隔离准备（不盲改挂载点权限）**：
   - 先按宿主机 `/etc/fstab`（推荐按 UUID）挂载第二块 HDD 至 `/mnt/hdd2`，再执行只读核对；**任一项失败立即停止，切勿继续创建目录或启动容器**（**严禁对已挂载、非空或路径未确认的挂载点执行 `chmod 0000`**；且 `chmod 0000` 无法阻止特权 root/Docker 守护进程在父分区建目录）：
     ```bash
     findmnt -no SOURCE,FSTYPE,TARGET,OPTIONS /mnt/hdd2
     mountpoint -q /mnt/hdd2 && echo "OK: /mnt/hdd2 已挂载" || echo "STOP: /mnt/hdd2 未挂载，禁止继续"
     lsblk -o NAME,TYPE,FSTYPE,MOUNTPOINTS   # 运维人工核实第二块盘与主盘物理隔离（不凭设备号推断物理盘）
     ```
   - 仅在上面只读核对通过后，才在已挂载的第二块 HDD 内创建池数据父目录（如 `/mnt/hdd2/untitleddrive`），**绝不在未挂载时的父分区预先创建该下级目录**；配合第 3 步的 `create_host_path: false`，缺盘时该次级路径不存在，Docker 会直接拒绝启动容器而不会自动建空目录。
2. **后台创建只读本地池并先核实目标挂载再移哨兵（保持池只读、避免覆盖已有数据）**：
   - 超级管理员登录 `#/admin/pools`，点击「添加」选择 `local`，将**初始状态选为「只读（`readonly`）」**（预算可先填 `0` 不限，接入后再按需调整）并提交；**在完成后续全部挂载与核验前始终保持该池为 `readonly`**。
   - 在存储池卡片记下服务端分配的池编号 `<pool-id>`。程序内仅暴露相对路径 `BULK_DIR/<pool-id>`（对应容器内 `/var/lib/drive/bulk/<pool-id>`），绝不暴露宿主机绝对路径。
   - 因初始为 `readonly`，此时不会有任何新上传落入该池。**切勿将新硬盘直接子挂载到已经存有用户数据的 `BULK_DIR/default` 或已有池目录**（子挂载会直接遮蔽原目录中的既有对象，使已存数据不可见；已有数据须按后台存储池迁移流程搬迁）。先确认该池 `used = 0`、无在途上传，**在移动 `.drive` 前必须先执行只读核对（任一项失败立即停止）：目标磁盘已真实挂载、与 `${HDD_BULK}` 位于不同文件系统挂载点（设备号不同仅确认文件系统边界，物理独立盘仍以步骤 1 `lsblk`/`findmnt` 为准）、目标池目录尚不存在且源 `.drive` 存在**，全部通过后再使用**防覆写移动（`mv -n`，切勿复制 `cp`）**迁移哨兵文件：
     ```bash
     # 替换 <pool-id> 为后台实际分配的池编号；在子 shell 中执行，任一前置只读核对失败即中止，绝不继续建目录或移动哨兵
     (
       set -euo pipefail
       mountpoint -q /mnt/hdd2
       test -d /mnt/hdd2/untitleddrive
       test "$(stat -c '%d' /mnt/hdd2)" != "$(stat -c '%d' /mnt/hdd/untitleddrive/bulk)"
       test ! -e "/mnt/hdd2/untitleddrive/<pool-id>"
       test -f "/mnt/hdd/untitleddrive/bulk/<pool-id>/.drive"
       # 以上只读核对全部通过后，创建空目标目录并以 mv -n 移动哨兵（绝不复制，也不覆写已有文件）
       sudo install -d -m 0700 -o 999 -g 999 "/mnt/hdd2/untitleddrive/<pool-id>"
       sudo mv -n "/mnt/hdd/untitleddrive/bulk/<pool-id>/.drive" "/mnt/hdd2/untitleddrive/<pool-id>/.drive"
       test ! -e "/mnt/hdd/untitleddrive/bulk/<pool-id>/.drive"
       sudo chown 999:999 "/mnt/hdd2/untitleddrive/<pool-id>/.drive"
       sudo chmod 0600 "/mnt/hdd2/untitleddrive/<pool-id>/.drive"
     )
     # 确认原父盘 /mnt/hdd/untitleddrive/bulk/<pool-id> 已为空目录且不含 .drive（保留空目录作为容器挂载目标点）
     ```
   - **关键防回退点**：原父盘目录中绝不可残留 `.drive` 副本。即使后续遗漏了容器绑定挂载或重启时缺盘，容器内看到的是无 `.drive` 的空占位目录，服务端将直接判定 `sentinelOk: false` / `503 offline` 拒写，并拒绝 `readonly -> active` 启用，**绝不自动创建空目录或重造哨兵**。
3. **在仓库外/被忽略的 `deploy/compose.override.yml` 添加长语法绑定挂载**：
   - 新建或编辑已被根 `.gitignore` 忽略的 `deploy/compose.override.yml`（切勿改动正式 `deploy/compose.yml` 或提交真实路径），**必须使用长语法 `type: bind` 并显式声明 `create_host_path: false`**（严禁使用短语法 `- /mnt/hdd2/...:/var/lib/drive/bulk/...`，否则宿主机未挂载时 Docker 会擅自创建空目录充当挂载成功）：
     ```yaml
     services:
       drive:
         volumes:
           - type: bind
             source: /mnt/hdd2/untitleddrive/<pool-id>
             target: /var/lib/drive/bulk/<pool-id>
             bind:
               create_host_path: false
     ```
4. **何时需要重建服务及对上传中断/续传的影响（对照 POOL-03.1 与 X-19）**：
   - **仅在同盘新增本地逻辑池、修改预算/权重或切换只读/读写**：**无需重启或重建容器**，正在进行的上传不中断，容量与选池策略实时生效。
   - **向已有容器新增或修改宿主机第二块 HDD 绑定挂载**：按当前已定保守基线（`X-19`；未批准 `rslave`/`rshared` 容器热挂载传播），保存 `deploy/compose.override.yml` 后**须重建 `drive` 容器**：
     ```bash
     cd deploy
     docker compose up -d drive
     ```
     （在 `deploy/` 目录直接运行 `docker compose` 会自动合并 `compose.yml` 与 `compose.override.yml`；**切勿仅传 `-f compose.yml` 而漏掉 `-f compose.override.yml`**，否则重建 `drive` 会丢失第二块 HDD 的子池挂载、使已存数据在容器内不可见。若未修改 `proxy`/`nginx.conf`，确认 `postgres` 已健康后仅重建 `drive` 即可：`docker compose up -d --no-deps drive`；若同步变更了 `proxy`，按第 3 节以 `--no-deps --force-recreate` 依次重建 `proxy` 与 `drive`，不连带重建运行中的 `postgres`。）
   - **上传中断与续传影响**：重建 `drive` 会短暂中断此刻正在发往 `drive` 的 HTTP 传输连接——普通单次 `multipart` 上传需要重新发起；**`tus` 断点续传会话已提交的分段偏移（`Upload-Offset`）与绑定池（`uploads.pool`）保存在 PostgreSQL 与对应池磁盘中，待 `drive` 启动恢复后，客户端在会话有效期内通过 `HEAD` 对齐服务端偏移并以 `PATCH` 继续续传，不会切换池也不会丢失已提交数据**。建议安排低峰时段执行重建。
5. **核实身份与验证可用性（保持只读先检、启用时由后端实测写入，不伪称“已确认独立物理硬盘”）**：
   - 刷新 `#/admin/pools`，在**仍保持 `readonly` 状态**下核对新池的四项独立指标：
     1. **池哨兵（`sentinelOk`）**：显示「哨兵有效」（`.drive` 与数据库 `pools.marker` 匹配）；
     2. **挂载身份（`mountStatus`）**：显示「独立文件系统挂载点（`separate_fs`）」，说明容器内 `BULK_DIR/<pool-id>` 与父目录 `BULK_DIR` 的内核设备号 `st.Dev` 不同、跨越了挂载边界；**注意：设备号不同仅证明独立文件系统挂载点，容器内 `stat` 无法单独证明物理独立硬盘（同一块盘的不同分区或 LVM 卷同样具有不同 `st.Dev`），物理介质与盘符隔离须由部署者在宿主机核实**；若仍显示 `same_fs_as_bulk`（同默认存储根文件系统），说明独立挂载未生效，**切勿切为读写**；
     3. **容量组设备号（`capacityGroup`）**：出现独立 `fs:<dev2>` 且 `sharedCapacityGroup: false`，与 `default` 所在容量组分别统计、互不重复累计；
     4. **只读预检 + 启用读写实测闭环**：先在 `readonly` 态点击「检测（Probe）」，服务端在不写入任何文件的前提下（`writeProbe: skipped_readonly`）核验哨兵、挂载身份与剩余空间；确认全部符合预期后再将池状态改为「读写（`active`）」——**服务端会在 `PATCH` 事务提交前自动执行哨兵、挂载及真实 `.probe-*` 写入/同步/SHA-256 回读校验/删除**，若挂载为只读文件系统（`ro`）或目录属主/权限非 `999:999` `0700` 将直接拒绝（`503 storage`）并保持池为 `readonly`，不会把未验证可写的池放入选池队列。
6. **缺盘/挂载不可用时的防回退边界与恢复步骤（先只读核验、再恢复读写）**：
   - **容器启动因 `create_host_path: false` 失败**（第二块盘未挂载）：**严禁在父分区手工新建空目录绕过检查**；先排查宿主机硬盘/文件系统并重新挂载第二块盘，执行 `mountpoint -q /mnt/hdd2` 核实挂载及 `/mnt/hdd2/untitleddrive/<pool-id>/.drive` 与既有对象完整（目录 `0700`、`.drive` `0600`、属主 `999:999`），再执行 `docker compose up -d drive` 启动，随后先确认 `#/admin/pools` 显示 `separate_fs` + `sentinelOk: true` 并执行本地单池只读核验（本节本地分盘场景零写入；网络远端池例外见第 4 节）：
     ```bash
     docker compose exec drive /opt/drive/drive fsck --pool <pool-id>
     ```
     （仅在核验退出码为 `0` 后再恢复常规写入；若第二块盘修复前需仅以 `default` 池维持服务，须先确认父盘 `${HDD_BULK}/<pool-id>` 内无 `.drive` 使缺失池保持 `503 offline` 隔离，再临时移除该池 override 挂载启动 `drive`，切勿删除该池记录或重置数据。）
   - **界面报 `sentinelOk: false` / `503 offline`**：先在后台将该池设为 `readonly`，**绝不复制或重造 `.drive` 到父盘**；核查宿主机挂载、`deploy/compose.override.yml` 目标路径与 `999:999` 权限，修复后执行 `docker compose up -d drive`；在**保持 `readonly` 状态**下确认 `separate_fs` + `sentinelOk: true` 并执行本地单池只读核验 `docker compose exec drive /opt/drive/drive fsck --pool <pool-id>`，确认通过后再切回 `active`（由后端在激活前实测写入）。
   - **运行中报 `mount_lost` / `503 mount`**（曾识别为 `separate_fs` 的挂载点在运行期脱落并回落至父盘，即便父盘下方误留旧 `.drive` 也会被立即阻断，且 `default` 等健康池照常服务）：先在后台将该池设为 `readonly` 并执行 `docker compose stop drive`，检查父盘 `${HDD_BULK}/<pool-id>` 确认无误留 `.drive`（若发现未知残留文件先离线核实归属，严禁盲删），修复宿主机第二块盘挂载后执行 `docker compose up -d drive`；在**保持 `readonly` 状态**下确认 `separate_fs` + `sentinelOk: true` 并先运行 `docker compose exec drive /opt/drive/drive fsck --pool <pool-id>` 本地只读核验通过，再切回 `active`。
   - **重启缺盘且父盘误留旧 `.drive` 的现有限制**：当前首版不新增未批准的挂载清单格式，也不持久化易随重启漂移的内核 `st.Dev`。若运维违背第 2 步规范将旧 `.drive` 副本留在父盘且池为 `active`，服务重启后运行期观察表为空，服务端无法仅凭内核状态区分「缺盘回落父盘」与「合法同盘多池」，**新写入可能落入父盘**（但重启前在第二块盘开始的在途 `tus` 续传因父盘无对应暂存文件仍会以 `503 upload_storage` 阻断）。因此**严格执行第 2 步 `mv -n` 清空父盘 `.drive` + 第 3 步 `create_host_path: false` + 核实 `separate_fs` 前保持 `readonly`** 是防重启缺盘误写父盘的必要前提。

### 2.2 可选：为 INS-04 / A11 基准测试映射独立 SSD 目录（`FAST_DIR`）与档案实际效果

- **完全可选、未配置可安全跳过**：默认 `compose.yml` 不设置 `FAST_DIR` 也不挂载该目录；未配置时，向导与「管理后台 -> 性能与硬件（A11）」会如实将 `FAST_DIR` 标记为 `unconfigured` 并自动跳过快盘测速（**绝不猜测路径，也绝不把 `DRIVE_STATE` 冒充为 `FAST_DIR`**），不影响安装或对 `BULK_DIR` 执行测速。
- **独立专用目录与权限要求**（如需对 SSD 执行可选基准测试）：
  1. 在宿主机 SSD 卷仓库外创建**专用于基准临时文件的独立空目录**，必须与 `SSD_PGDATA`、`SSD_STATE`（含 `master.key`）、`SSD_BIN`、`SSD_WEB`、`HDD_BULK`、`HDD_BACKUP` 严格隔离、互不包含，且不存放用户文件；属主须与容器 `DRIVE_UID:DRIVE_GID`（默认 `999:999`）一致、权限严格为 `0700`（服务端会拒绝重叠路径或含组/其他权限位的目录）：
     ```bash
     sudo install -d -m 0700 -o 999 -g 999 /mnt/ssd/untitleddrive/fast-bench
     ```
  2. 在已被根 `.gitignore` 忽略的 `deploy/compose.override.yml` 中显式绑定挂载并声明 `create_host_path: false`（禁止在宿主机目录缺失时由 Docker 擅自新建空目录；切勿把真实路径写入受跟踪的 `deploy/compose.yml`）：
     ```yaml
     services:
       drive:
         environment:
           FAST_DIR: /var/lib/drive/fast
         volumes:
           - type: bind
             source: /mnt/ssd/untitleddrive/fast-bench
             target: /var/lib/drive/fast
             bind:
               create_host_path: false
     ```
     保存覆盖配置后，需执行 `cd deploy && docker compose up -d drive` 重建 `drive` 使挂载生效（同 2.1 节，会短暂中断在途 HTTP 上传，`tus` 断点可按 `HEAD` 偏移安全续传）。
- **测速写入开销与 `.bench/` 清理边界（请勿将临时文件占位误读为累计写入上限）**：
  - 普通环境自检（`POST /api/v1/setup/check`）、页面刷新、断点恢复或提交安装**绝不自动写盘**，仅当安装者或超级管理员在向导第 4 步 / A11 显式启动时执行（同时仅允许 1 个运行，并发返回 `409 benchmark_running`，全局 180 秒超时自动中止并回退保守默认值）。
  - 每个已核验目标目录执行约 60 秒（6×10 秒分段：4 KiB 随机读写、1 MiB 顺序读写、4 MiB 顺序读写）。单盘临时文件 `.bench/run-<id>.tmp` 的**磁盘空间占位上限为 64 MiB，但这不是累计写入上限**：三个 10 秒写阶段会在该 64 MiB 文件内循环覆盖写入、**没有固定累计写入字节上限**，实际累计写入总量取决于磁盘吞吐（高速 SSD 在单轮测速中可累计写入数百 MiB 至数 GiB，计入 SSD TBW 与云盘 IO 额度），按需选择启动或直接跳过。
  - 完成、取消、失败或超时后，程序仅删除本次新建的 `.bench/run-<id>.tmp`；仅当 `.bench` 目录系本次测速新建且为空时才会一并移除 `.bench`，**绝不删除运行前已存在的 `.bench` 目录或其他无关文件，也绝不触碰用户数据**。
- **硬件档案的「推荐 / 已保存 / 运行时实际采用」三层边界**：
  - **推荐（`recommended`）**：由检测到的 CPU、内存、旋转介质（容器/overlay 或无 sysfs 时如实标记 `unknown`）与可选基准结果计算，仅作建议，不自动改写设置。
  - **已保存（`applied`，存 `settings.performance.hardwareProfile`）**：随 `POST /api/v1/setup` 或 A11「保存所选硬件档案」记录档案 ID、来源、检测与基准摘要；仅保存档案不会覆盖管理员手动调优的运行时设置。
  - **已被运行时实际采用的配置（`runtimeEffect.enforced`）**：仅限当前源码中真实消费的三项既有配置——后台转存并行 `performance.workers`（[remote.go](../cmd/drive/remote.go)，默认 `1`）、小文件打包阈值 `storage.packMiB`（[pack.go](../cmd/drive/pack.go)，默认 `4`）与完整视频转码开关 `media.transcode`（[convert.go](../cmd/drive/convert.go)/[playback.go](../cmd/drive/playback.go)，默认 `false`）；A11 点击「恢复档案默认值」（`restoreDefaults: true`）会将上述三项恢复为档案默认值并分别记入设置历史。
  - **尚未接入运行时限速（`runtimeEffect.recordedOnly`）**：档案中的 `hddIopsBudget`（85 IOPS）与 `maxConcurrentStreams`（目标档 8 / 保守档 4）**当前仅作为档案参考值保存，尚未接入应用内 HDD 令牌桶限速器或大文件并发流排队调度**（`iopsSchedulerActive: false`、`streamLimiterActive: false`）；更高自定义 IOPS 档位亦待 `X-08` 目标机实测后定稿，部署运维切勿将其误认为已启用应用层限速。

---

## 3. 配置前提与从空卷到管理员登录

1. 复制 [deploy/.env.example](.env.example) 为 `deploy/.env`（已被根 `.gitignore` 忽略，禁止提交），填入实际 SSD/HDD 路径与 `${SSD_PG_PASSWORD_FILE}`。
2. **可选远端与容器回环/挂载前提**：
   - 如需配置 `DRIVE_POOLS`（参考 [pools.example.json](pools.example.json)），文件及证书目录均应放在仓库外（即使误放 `/deploy/pools.json`、`/deploy/certs/` 或 `/deploy/compose.override.yml`/`.yaml` 亦已被根 `.gitignore` 忽略），配置文件与证书私钥设为普通文件 `0600`、证书目录设为 `0700`、属主均为 `999:999`。按 [remote.go](../cmd/drive/remote.go) 实际传给 `curl --cacert/--cert/--key` 的路径，[pools.example.json](pools.example.json) 中的证书路径位于 `/etc/drive/certs/`（如 `/etc/drive/certs/node-ca.pem`、`client.pem`、`client.key`、`s3-ca.pem`、`webdav-ca.pem`）；该挂载仅用于 `drive` 出站访问远端/节点的 TLS 校验与 mTLS（`proxy` 入站 HTTPS 与外部域名仍受未签署 ADR 0009 限制，本首版模板不向 `proxy` 挂载证书也不开放公网端口）。启用时先在 `deploy/.env` 设置 `SSD_POOLS_FILE` 与 `SSD_CERTS_DIR`，再在被忽略的 `deploy/compose.override.yml` 中使用长语法只读挂载并显式声明 `create_host_path: false`（避免路径缺失时被 Docker 建出空目录），仅在完成目标独立验证后将对应条目 `Approved` 设为 `true`：
     ```yaml
     services:
       drive:
         environment:
           DRIVE_POOLS: /etc/drive/pools.json
         volumes:
           - type: bind
             source: ${SSD_POOLS_FILE}
             target: /etc/drive/pools.json
             read_only: true
             bind:
               create_host_path: false
           - type: bind
             source: ${SSD_CERTS_DIR}
             target: /etc/drive/certs
             read_only: true
             bind:
               create_host_path: false
     ```
     **禁止将真实密钥、证书私钥或口令写入仓库，不默认启用节点或开放额外端口。**
   - **容器内回环前提**：`drive` 使用 `network_mode: "service:proxy"`，因此 `DRIVE_POOLS`（`webdav`/`sftp`/`s3`/`node`）、`DRIVE_SMTP`、`DRIVE_VENDORS`、`DRIVE_CAPTCHA`、`DRIVE_OAUTH_BASE` 中允许的 `127.0.0.1:<端口>` 均指向 **`proxy`/`drive` 共享容器网络命名空间的回环地址**，而非宿主机 `127.0.0.1`；配套本机 `drive-node` 或测试中继须加入同一网络命名空间或显式桥接至该回环。
   - **SMB/NFS 远端挂载前提**：`cmd/drive/remote.go` 通过 `syscall.Statfs` 校验挂载点文件系统类型（SMB/NFS 魔数），须先在宿主机挂载好 SMB/NFS 目录，再将该挂载路径绑定挂载到 `drive` 容器内的相同绝对路径（位于 `DRIVE_STATE`/`BULK_DIR`/`DRIVE_BACKUP` 之外，且对 UID `999:999` 可读写）。
3. 启动服务（**启动前先做只读挂载核对，任一盘未挂载即中止，禁止启动**；`create_host_path: false` 仅在源路径不存在时报错，无法识别未挂载但已存在空目录的情况）：
   ```bash
   (
     set -euo pipefail
     mountpoint -q /mnt/hdd
     # 若已配置独立备份卷或额外本地盘，请在此一并加入对应的 mountpoint -q 核对
     cd deploy
     docker compose up -d --build
   )
   ```
   - **代理重建与 502 共享网络恢复约束（不连带重建运行中的 `postgres`）**：因 `drive` 通过 `network_mode: "service:proxy"` 依附于 `proxy` 网络命名空间，凡更新 `nginx.conf`、升级代理镜像或重建 `proxy` 时，**必须先重建 `proxy` 再重建 `drive`**；同时因 `drive` 声明了 `depends_on: postgres`，**切勿省略 `--no-deps` 直接运行 `docker compose up -d --force-recreate proxy drive`**（省略 `--no-deps` 会将依赖的 `postgres` 纳入收敛范围并在 `--force-recreate` 或模板变更时连带重建数据库容器）。请先确认 `postgres` 已处于 `healthy`，再依次执行：
     ```bash
     docker compose ps postgres
     docker compose up -d --no-deps --force-recreate proxy
     docker compose up -d --no-deps --force-recreate drive
     ```
     若因**单独重启 `proxy` 或 `proxy` 崩溃自启**后出现 `502 Bad Gateway`：
     1. 先核查容器运行状态、日志与共享网络命名空间绑定（例如 `docker compose ps`、`docker compose logs --tail=50 proxy drive`，核对 `drive` 的 `NetworkMode` 仍指向当前运行中的 `proxy` 容器 ID）；
     2. 确认 `postgres` 仍处于 `healthy` 后协调恢复 `proxy` 与 `drive`（先执行 `docker compose restart proxy drive`；若 `proxy` 已重建或仍返回 `502`，依次执行 `docker compose up -d --no-deps --force-recreate proxy` 与 `docker compose up -d --no-deps --force-recreate drive` 使 `drive` 重新挂接至 `proxy` 共享回环，避免连带重建 `postgres`）；
     3. **中断风险、在途 `tus` 安全续传与数据保护提示**：重启/重建 `proxy` 与 `drive` 会**中断当前在途上传与下载连接**。遇 `502`/`504` 时前端不会自动新建上传会话、切池、从头重传或降级为 `multipart`，而是保留原 `tus` 会话（`/api/upload/tus/<id>`）；待服务恢复后，用户点击队列「重试」（若已刷新页面，可在「个人 -> 上传记录」重新选择本机同一原文件续传，前端会核验文件名、大小、`lastModified` 与账号匹配），客户端会先发送 `HEAD /api/upload/tus/<id>` 对齐服务端数据库权威偏移（`Upload-Offset` / `Upload-Length`）：
        - 若中断前末段实际已完成提交，服务端会从 `upload_receipts` 返回 `200`、`Upload-Offset == Upload-Length` 与 `Upload-File-Id`，前端直接确认成功并清理本地断点标记，**不会重发 `PATCH` 或 `/complete`，避免重复提交或覆盖**；
        - 若末段尚未提交，服务端在下次 `PATCH` 写入前按数据库 `uploads.pos` 自动截断磁盘未提交尾字节，客户端以服务端返回的 `Upload-Offset` 附带 `Upload-Checksum: sha1` 安全续传剩余分段；
        - 对于 `<= 4 MiB` 的单次 `multipart` 上传，默认不携带覆写参数（同名文件由服务端返回 `409 conflict` 拒绝静默覆盖），中断后请先刷新目录确认是否已落盘，再决定是否重新发起。
        整个排障恢复过程中**严禁重置、格式化或清空 `PGDATA`、`SSD_STATE`（含 `master.key`）、`HDD_BULK` 或 `HDD_BACKUP`**。
4. **静态走读：从空卷启动到超级管理员登录**：
   1. `postgres` 启动 -> 入口脚本读取 `/run/secrets/pg_init_password` 并切换至 `postgres`（UID `999`）-> `initdb --auth-local=peer --auth-host=reject` 初始化空 `PGDATA` 并追加 `host all all all reject` -> 临时实例在端口 `5432` 完成初始化并退出 -> 稳态 `postgres` 绑定 `/var/run/postgresql/.s.PGSQL.5433`（`0700`，无 TCP）-> 健康检查通过；
   2. `proxy` 绑定宿主 `127.0.0.1:8088:8088` 托管 `${SSD_WEB}`（`web.tar.gz`）并将 `/setup`、`/setup/`、`/api/upload/tus`、`/api/upload/tus/`、`/api/v1/`、`/d/` 转发至 `127.0.0.1:8080`（其中 `/setup` 无令牌/错令牌或安装完成后由后端直接返回真实 HTTP `404`，连续错 10 次锁定 15 分钟返回 `429`，未安装且持有效 `?token=` 时由后端返回 `X-Accel-Redirect: /_internal/index.html` 提供前端）；
   3. `drive`（UID `999:999`）校验目录分离并生成 `0600` `master.key` -> 通过 Unix 套接字 `5433` 以 `peer` 认证连接 PostgreSQL -> 在单事务中按序执行 `001`–`004`（`schema_version` v1–v4）与 `storage_001`、`rls_001`、`assets_001`、`jobs_001`、`install_001`、`links_001`–`006`、`pages_001`–`003`、`space_001`、`audit_001`、`mail_001`、`repo_sync_001`、`pools_002`、`pools_003`、`media_001`、`upload_001`、`shares_001`（`storage_revision` v1–v23）迁移并创建 `default` 池 -> 检测到空用户表后在内存生成本次启动唯一安装令牌并打印日志 -> 监听 `127.0.0.1:8080`；
   4. **获取最新有效安装令牌**（每次空库重启都会生成新令牌并使旧日志中的旧令牌失效，务必确认 `drive` 稳定运行后取最后一条）：
      ```bash
      docker compose logs drive | grep "setup token" | tail -n 1
      ```
   5. 本机浏览器打开 `http://127.0.0.1:8088/setup?token=<最新令牌>`（经 Nginx 转发至 `drive` 校验通过后内部返回 `index.html`，前端立即清洗 URL 中的令牌并自动拉取 `install_state` 断点进度；亦可打开 `http://127.0.0.1:8088/` 后在第 1 步手动输入最新令牌；无令牌或错令牌访问 `/setup` 直接返回真实 HTTP `404`）；
   6. 在向导内依次完成管理员表单、站点名与只读反向代理诊断（`/setup/diagnose` 及 `OPTIONS /api/upload/tus` 能力头探测，不发送真实上传写请求）、默认存储池检查、安全默认值与灾备选择；已完成步骤与非敏感选项随有效令牌持久化至 `install_state`，关闭浏览器后用同一有效令牌可在新浏览器补填管理员凭据并回到断点；
   7. 提交首位超级管理员表单：`POST /api/v1/setup` 核对令牌与空用户表后原子创建 `superadmin`、写入 `setup` 审计并同事务清理 `install_state` 草稿及写入 `completed_at`（此后公网 `/setup` 永久返回真实 HTTP `404`，内部 `/api/v1/setup/*` 永久返回 `403`），随后向导依次调用 `POST /api/v1/login` 签发同源 `HttpOnly` `drive` 会话 Cookie、`GET /api/v1/me` 确认会话并按需 `PATCH /api/v1/admin/settings/{auth,backup}` 应用初始策略，完成后提供进入 `/#/admin/dashboard` 与 `/#/files` 的入口。

---

## 4. 升级、退池、备份与恢复

### 升级步骤
1. **升级前备份与核验（数据库迁移不支持降级）**：升级前先在后台「存储与灾备」触发逻辑备份，待状态变为 `ready` 后在宿主机校验快照并另行安全保管 `${SSD_STATE}/master.key`（`dr verify` 会提示输入 `yes` 或加 `--yes` 并在数据库记录 `dr-verify` 审计）：
   ```bash
   docker compose exec drive /opt/drive/drive dr verify <快照ID> --yes
   ```
   若后续需要回退旧版本，不能直接降级数据库结构，必须按本节下方「逻辑快照恢复」用升级前通过校验的快照在全新空实例恢复。
2. **停止应用与代理、保留覆盖挂载并在全新空暂存目录准备后原子替换构建产物**：执行 `docker compose stop drive proxy` 停止 `drive` 与 `proxy`（保持 `postgres` 与数据卷原样不动）。**严禁对已存在的 `${SSD_WEB}` 目录直接原地覆盖解压 `tar -xzf web.tar.gz -C /mnt/ssd/untitleddrive/web`**——因 Actions `web.tar.gz` 仅含未压缩原件（`.gz=0`），原地解压会覆盖固定文件名 `app.css`、`tokens.css`、`theme.js`、`fonts/fonts.css` 的原件却遗留上一版本的 `*.gz`，而 Nginx `gzip_static on` 忽略 `?v=` 参数且不比对 `.gz` 与原件新旧，若未重新生成 `.gz` 会直接返回旧版压缩件，同时还会残留旧 `assets/*.js` 影响升级后 `404` 刷新提示。请始终在**全新空暂存目录**解压、生成 `.gz`、核验原件与解压字节一致后再整目录原子切换，并随后重建 `proxy` 与 `drive`（使容器挂接至新目录 inode；另注 [nginx.conf](nginx.conf) 全部静态路径均含 `try_files $uri =404;`，缺失原件时不会误返孤立 `.gz`）：
   ```bash
   # 在停止 drive 与 proxy 后执行（替换路径为实际下载的 drive.tar.gz / web.tar.gz）
   (
     set -euo pipefail
     WEB_DIR=/mnt/ssd/untitleddrive/web
     BIN_DIR=/mnt/ssd/untitleddrive/bin
     WEB_NEW="${WEB_DIR}.new"
     BIN_NEW="${BIN_DIR}.new"
     test ! -e "$WEB_NEW" -a ! -e "$BIN_NEW"
     sudo install -d -m 0755 "$WEB_NEW" "$BIN_NEW"
     sudo tar -xzf drive.tar.gz -C "$BIN_NEW"
     sudo tar -xzf web.tar.gz   -C "$WEB_NEW"
     # 仅对全新目录内的静态 JS/CSS 生成 .gz（保留原件；不压缩 index.html、WOFF2 字体或图片）
     sudo find "$WEB_NEW/assets" -maxdepth 1 -type f \( -name '*.js' -o -name '*.css' \) -exec gzip -kf9 -- {} +
     sudo gzip -kf9 -- "$WEB_NEW/theme.js" "$WEB_NEW/tokens.css" "$WEB_NEW/app.css" "$WEB_NEW/fonts/fonts.css"
     # 逐一核验固定文件名与全部 .gz：同名未压缩原件存在且 gzip 解压字节与新版原件完全一致
     for f in theme.js tokens.css app.css fonts/fonts.css; do
       test -f "$WEB_NEW/$f" -a -f "$WEB_NEW/$f.gz"
     done
     sudo find "$WEB_NEW" -type f -name '*.gz' -print0 | while IFS= read -r -d '' gz; do
       orig="${gz%.gz}"
       test -f "$orig" -a ! -L "$orig"
       gzip -dc -- "$gz" | cmp -s - "$orig"
     done
     # 整目录原子切换（保留 .old 便于确认服务正常后再手动清理；若跳过上面 gzip 步骤，因新目录无旧 .gz，Nginx 亦只会回退提供新版原件）
     sudo mv "$BIN_DIR" "${BIN_DIR}.old" && sudo mv "$BIN_NEW" "$BIN_DIR"
     sudo mv "$WEB_DIR" "${WEB_DIR}.old" && sudo mv "$WEB_NEW" "$WEB_DIR"
   )
   ```
   **升级或重建容器前务必确认**：
   - `deploy/.env` 中的 `SSD_PGDATA`、`SSD_STATE`、`HDD_BULK`、`HDD_BACKUP` 路径与升级前完全一致；先以只读 `mountpoint -q` 与 `findmnt` 核对宿主机所有已配置的 HDD / 独立备份盘 / 额外本地池均已挂载，**任一项核对失败立即停止、禁止执行 `docker compose up -d`**（`create_host_path: false` 仅阻止缺失路径自动建目录，无法识别已有空目录；不得指望 `chmod 0000` 阻断特权 Docker 服务，也切勿改写已挂载目录权限）；
   - 若使用了 `deploy/compose.override.yml`（额外本地池 `/var/lib/drive/bulk/<pool-id>`、`default` 独立子挂载、`FAST_DIR` 或 `DRIVE_POOLS`），升级替换模板时必须保留该覆盖文件；在 `deploy/` 目录先确认 `postgres` 仍处于 `healthy`（`docker compose ps postgres`），再依次执行 `docker compose up -d --no-deps --force-recreate proxy` 与 `docker compose up -d --no-deps --force-recreate drive`，既确保 `proxy` 与 `drive` 同步挂接至新的 `${SSD_WEB}`/`${SSD_BIN}` inode 并共享同一网络命名空间，又**不会因 `depends_on` 连带重建运行中的 `postgres`**（仅当本次升级确有意图变更 `postgres` 自身配置或镜像——如首次应用 `postgres` 的 `read_only: true`——才在维护窗口按计划单独重建 `postgres` 并随后按序重建 `proxy` 与 `drive`；若显式传入 `-f`，必须同时写 `-f compose.yml -f compose.override.yml`，切勿遗漏覆盖文件导致子池挂载脱落、已存数据不可见）。
   - 启动时 `drive` 会先核对 `${SSD_STATE}/master.key` 与数据库 `installation` 匹配，再在同一事务内按序执行幂等迁移（`001`–`004` 即 `schema_version` v1–v4，以及 `storage_001`、`rls_001`、`assets_001`、`jobs_001`、`install_001`、`links_001`–`006`、`pages_001`–`003`、`space_001`、`audit_001`、`mail_001`、`repo_sync_001`、`pools_002`、`pools_003`、`media_001`、`upload_001`、`shares_001` 即 `storage_revision` v1–v23）；重复重启不二次迁移，任一步失败整体回滚。
   - **存量数据与页面保护**：原地升级自动将旧明文分享链接迁移为哈希与加密密文以保持原有有效链接可用；**已发布的隐私政策、服务条款、关于与运营者正文原样保留**，不会被软件内置文案自动覆盖（若后续版本真正更新了 `privacy`/`terms` 内置默认正文，后台 A1/A8 将仅向超级管理员展示离线差异并由其显式选择「使用新正文」或「保持现有正文」，首次安装与未发布页面不误报）；历史存量用户的 `accepted_terms_version` 保持 `NULL`，不会推定同意、不会强制老用户重新同意或锁定账号。
3. **升级后只读核验**：启动就绪后执行 `docker compose exec drive /opt/drive/drive fsck`（或针对本地多盘分池执行 `fsck --pool <pool-id>`）确认哨兵与对象一致。
4. **旧 `node` 节点池升级准备**：若升级前已有 `driver="node"` 池，须按 [docs/backend.md](../docs/backend.md) 完成正规登记审批（签发一次性码 -> 节点提交指纹 -> 超级管理员核对指纹批准）；未获批前新远端访问与转存会被阻断，严禁改库绕过审批。
5. **只读池退池**：只读池不运行后台 GC；迁出并等待 7 天副本保留到期后，须在避免新写入的维护窗口临时恢复读写等待清理完成并复核无活跃引用后再退池，完整步骤见 [docs/backend.md](../docs/backend.md)。
6. **关于页与在线更新边界（不主动联网）**：仓库根目录 [ABOUT.md](../ABOUT.md) 提供面向普通用户的三语关于正文初稿（中文与 `<!-- lang:en -->` / `<!-- lang:ja -->`，仅指向 `https://github.com/IwasakiYouko/UntitledDrive`，不含下载项目或源代码引导）；当前首版**未接入** `UPD-01`–`UPD-08` 在线连接 GitHub 刷新 `ABOUT.md`、在线检查/拉取签名安装包以及规划中的 `drive update verify`/`drive upgrade` 命令，程序默认不主动联网，也不虚构发布版本号或验签状态，所有升级均按本节手动完成。

### 日常检查与灾备恢复
- 一致性核验（容器服务名 `drive`，二进制路径 `/opt/drive/drive`，均不自动修复且不扫描未登记孤儿文件）：
  - **单池核验（仅本地池及 SMB/NFS 挂载池无写入；网络远端池遇认证/证书错误存在 BFP-04 写入例外）**：主连接使用 `REPEATABLE READ READ ONLY` 事务，不创建 `master.key`、不执行迁移、不初始化或误查 `default` 池、不持全局写锁 `915277`、也不向 `BULK_DIR` 回写远端缓存；仅核验目标池 `.drive` 哨兵、SMB/NFS 挂载魔数及该池已登记对象与副本，缺失或任一失败非零退出。**远端核验范围区分**：核验远端池时，除原有 `checked <N> failed <M>`（退出码契约不变：`failed != 0` 仍非零退出）外，还会输出 `scope local=<N> local_cache_only=<N> local_cache_unconfirmed_remote=<N> remote_readback=<N>`，并对转存未确认的本地暂存对象逐条输出 `local_cache_unconfirmed_remote <pool> <blob>`——在不扩大远端读流量的前提下，明确区分「仅命中本地缓存（`local_cache_only`）」「仅校验本地暂存、远端尚未确认完成（`local_cache_unconfirmed_remote`）」与「实际远端回读校验（`remote_readback`）」，避免把本地缓存命中误当成远端已验证。**远端例外**：对网络远端池（`webdav`/`sftp`/`s3`/`node`）且本地未缓存的已同步对象回读时，若远端返回 `401`/`403` 或 TLS/证书/认证失败，仍会按 BFP-04 经独立数据库连接写入 `remote_health`（暂停标记）、`remote_denials` 与 `audit`，不承诺普遍零写入：
    ```bash
    docker compose exec drive /opt/drive/drive fsck --pool <pool-id>
    ```
  - **全库核验**（仅限**已初始化实例**使用，非普遍零写入）：会先执行进程启动检查/迁移事务（若误指空库或缺失 `master.key` 会初始化密钥、表结构与 `default` 池），并在核验期间持全局咨询锁 `915277`；核对全部已登记池的哨兵与对象，涉及远端池时同样输出上述 `scope` 核验范围并保留 BFP-04 认证/证书暂停记录行为：
    ```bash
    docker compose exec drive /opt/drive/drive fsck
    ```
- 逻辑快照恢复（恢复前**必须先在宿主机核实预期数据 HDD 已挂载，且 `compose.yml` 中 `drive` 的 `/var/lib/drive/bulk`（`BULK_DIR`）实际映射到该盘，确认无误后再判断目标目录为空**，避免掉盘后把 SSD 上的空挂载点目录误当成恢复目标；必须在**全新空数据库** + **已确认挂载到目标 HDD 的空 `BULK_DIR`** + **已放回原 `master.key` 的新 `DRIVE_STATE`** 上执行，同时将原快照所在的 `${HDD_BACKUP}` 挂载至 `/var/lib/drive/backup`（`dr verify`/`dr restore` 仅需可读，允许只读挂载）；恢复目标 `BULK_DIR` 切勿同时通过 `compose.override.yml` 挂入旧实例非空 `<pool-id>` 子盘；恢复前保持 `drive` 停止，仅启动 `postgres` 与 `proxy` 提供网络命名空间且不对外写，依次运行）：
  ```bash
  docker compose up -d postgres proxy
  docker compose run --rm drive dr verify <快照ID> --yes
  docker compose run --rm drive dr restore <快照ID> --yes
  docker compose run --rm drive fsck
  docker compose up -d drive
  ```
  注意：`dr verify` 或管理后台「校验」通过仅表示快照清单与对象完整，不代表已完成恢复；当前逻辑快照仅按逻辑文件保存单份内容，恢复时全部文件集中落入新实例默认存储池，不会还原原多存储池布局、用户指定存储池或多份物理副本（请先确认新默认池空间足够）。恢复后旧会话、临时令牌、公开链接与远端写任务不会重放，邮件与第三方登录默认关闭需重新确认开启。
- **启动、定时逻辑备份与可选 WAL/物理恢复进程的路径一致性边界**：
  - **主服务启动与定时/手动逻辑备份**：均运行于同一 `drive` 容器（[compose.yml](compose.yml) `/opt/drive/drive`），共享一致的容器路径与环境变量：`DRIVE_STATE=/var/lib/drive/state`、`BULK_DIR=/var/lib/drive/bulk`、`DRIVE_BACKUP=/var/lib/drive/backup`、`DRIVE_PG_SOCKET=/var/run/postgresql`、`DRIVE_PG_PORT=5433`。
  - **可选物理 WAL 归档（`drive wal push/get`）与物理基础备份（`drive dr base/prepare`）**：当前默认 [compose.yml](compose.yml) 的 `postgres:16` 容器**未启用** `archive_mode=on`/`archive_command`，也**未挂载** `/opt/drive`、`SSD_STATE`、`HDD_BULK` 或 `HDD_BACKUP`；最小镜像 [Dockerfile.drive](Dockerfile.drive) 亦未安装 `pg_basebackup`/`pg_verifybackup`（且 CI 构建的 `drive` 面向 `ubuntu-24.04` 动态库，不直接跨发行版挂入 Debian `postgres:16`）。若在独立的 Ubuntu 24.04 + 同版本 PostgreSQL 实验集群按 [docs/backend.md](../docs/backend.md) 启用该可选工具链，须注意：① [cmd/drive/main.go](../cmd/drive/main.go) 在分发 `wal` 与 `dr base/prepare` 前同样强制校验存在的非重叠绝对路径 `DRIVE_STATE` 与 `BULK_DIR`；② 归档/基础备份进程必须指向同一 `DRIVE_BACKUP`（`0700`、属主与执行用户一致），`dr base` 若连接 `5433` 端口须显式传入 `DRIVE_PG_PORT=5433`（未设时默认 `5432`）；③ `drive wal` / `drive dr base` 为短生命周期独立 CLI 进程，不共享常驻 `drive` 服务内存中的运行期设备基线（在未批 `/dr` 哨兵前，除依赖 `create_host_path: false` 防路径缺失外，仍须由宿主机挂载检查防止挂载丢失留空目录误写）。更多前提与边界见 [docs/backend.md](../docs/backend.md)。

---

## 5. 缺失条件与待签批依据

以下能力受限于未签署 ADR 或外部运行环境，本模板保持保守边界、未擅自代定：

- **公网 HTTPS、外部 `DRIVE_ORIGIN` 与外部可信代理 CIDR 白名单**：需先评审签批 [ADR 0009](../docs/adr/0009-reverse-proxy.md) 并完成 Nginx/Apache/Caddy 真实代理、Docker 网桥源 IP（PV-04）与撤权 ≤30 秒中断实测；当前 `cmd/drive/main.go` 仅允许回环 `DRIVE_ORIGIN`，且 `DRIVE_TRUST_LOCAL_PROXY=1` 严格限定为站内回环代理（`127.0.0.1`/`::1`）单一规范化 `X-Forwarded-For`，不接受外部代理 CIDR 或多跳链。
- **生产 Apple `form_post` 202 二次验证**：当前开发代理 [web/callback.ts](../web/callback.ts) 的表单转交逻辑尚无正式服务端替代入口（见 [web/README.md](../web/README.md)）。
- **隔离子进程 Office 预览与默认开关差异**：
  - **现状差异**：既有迁移 `003.sql` 将 `settings.media.office` 初始默认设为 `true`（默认上限遵循 DOC-01 为 `100 MiB`），但当前最小运行镜像 [Dockerfile.drive](Dockerfile.drive) **故意不安装 LibreOffice 与 `bwrap`**，且 [compose.yml](compose.yml) 保持 `cap_drop: ALL`、`no-new-privileges:true` 与非 root `999:999` 加固约束（Ubuntu 24.04 及常规容器 seccomp/AppArmor 亦常限制非特权用户命名空间）。
  - **管理后台如实区分**：登录管理后台「媒体与预览（A7）」（`GET /api/v1/admin/settings/media`）会并排区分**管理员开关状态（`settingEnabled`）**与**当前实例运行状态（`runtimeStatus`: `unavailable` / `unverified`，`verified: false`）**；即便宿主机或自定义环境中检测到 `/usr/bin/soffice`、`bwrap`、`prlimit` 可执行文件存在，亦如实标为「未验证（`unverified`）」而非已验证可用。超级管理员可在 A7 随时关闭 `office` 开关（5 秒内生效，无需修改旧迁移），并按需在 `1 MiB – 256 MiB` 间调整 `officeMaxBytes`。
  - **用户预览回退与权限边界**：缺少组件、未满足隔离条件、超时（60 秒）、超限或转换失败时，服务端返回明确错误码（`office_disabled` / `office_unavailable` / `office_isolation` / `office_too_large` / `office_timeout` / `office_conversion_failed` / `office_invalid_output`）且**绝不回退为非隔离裸转换、绝不将文档外送外部服务、绝不自动安装软件**；用户端预览页按真实权限展示原因与「下载查看」或「重试」替代操作，**仅预览分享链接仍严格隐藏并禁止下载（接口返回 `403`）**。
  - **未准入依赖与待签批范围**：LibreOffice 整包 SEC-10 许可核查（源码 `external/` 含 103 项第三方组件，须按实际安装包 LICENSE 核清）、[ADR 0006](../docs/adr/0006-document-preview.md) 独立 `doc-converter` 容器架构以及 PDF.js 剔除 GPL-2.0-only Liberation 字体后的嵌入方案均尚未签批；**严禁为启用 Office 预览而以 root 运行、放宽 `cap_drop`/`no-new-privileges`/seccomp 或关闭 `bwrap` 沙箱**。
- **静态资源预压缩打包清单（`.gz`/`.br`）与字体切片缓存策略**：[web/vite.config.ts](../web/vite.config.ts) 已在构建期为静态 JS/CSS 生成 `.gz`/`.br` 并核验首屏 JS `gzip ≤ 300,000 B`，[nginx.conf](nginx.conf) 已在 5 处静态 JS/CSS 路径启用 `gzip_static on; gzip_vary on; gzip_proxied any;`（全站保持 `gzip off`、无运行时现场压缩）；但受保护的 [.github/workflows/ci.yml](../.github/workflows/ci.yml) 白名单仍仅打包 66 份未压缩原件（部署 `web.tar.gz` 需按第 2 节步骤 5 于宿主机生成 `.gz`），官方 `nginx:1.27-alpine` 未内置第三方 Brotli 模块（不引入未准入模块），且 [ADR 0009](../docs/adr/0009-reverse-proxy.md) §8.2 与 [ADR 0012](../docs/adr/0012-ui-components-and-tokens.md) §9.4/§10.1 仍待正式签批、`/fonts/*.woff2` 维持既有 `no-store` 与真实浏览器/代理瀑布未实测。
- **未准入协议与外部渠道**：WebDAV/SFTP 客户端网关、rclone/Azure/FTPS/GCS 驱动、真实第三方 OAuth/OIDC/人机验证渠道、`POOL_MOUNT_ROOT` 挂载清单新格式、容器热挂载传播（`rslave`/`rshared`）、应用内 HDD 令牌桶 IOPS 限速与大文件并发流排队调度、`X-08` 目标机实测自定义 IOPS 档位以及物理双盘/PITR 完整演练仍待对应 ADR（[docs/adr/](../docs/adr) 0001–0028）签批及外部联调。
