<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<p align="center">
  <img src="web/public/brand/yoko-full.webp" width="220" height="220" alt="UntitledDrive">
</p>

# UntitledDrive

[简体中文](README.md) · [日本語](README.ja.md) · [English](README.en.md)

<a id="zh-cn"></a>

UntitledDrive 是一款自托管网盘。你可以在浏览器中整理文件夹、预览图片和文档、播放音视频，也可以和站内用户共享目录，或创建带密码和有效期的分享链接。Go 后端用 PostgreSQL 管理元数据，文件保存在你配置的存储池中。Web 界面使用 TypeScript 和 React。

以下两种方式任选一种，均用于 Linux x86-64 单机全新安装。用普通用户在私密 Bash 终端中执行，启动时会显示安装令牌。先在 [v0.1.0 发布页](https://github.com/IwasakiYouko/UntitledDrive/releases/tag/v0.1.0)确认所选附件及同名 `.sha256` 已列出。已有实例请保留数据，勿重复初始化。

## 方式一 · 运行预编译二进制

以 Ubuntu 24.04 LTS 为基准，需 sudo 和空闲的 8080、8088 端口。安装路径限 75 个字符以内，使用英文字母、数字、点、下划线、连字符和斜杠。原生包包含后端、网页和启动脚本，无需 Docker 或编译。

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

脚本在前台运行，按 Ctrl+C 停止，再次启动用 `~/untitleddrive/start.sh`。Nginx 只解包到安装目录。程序使用独立的 PostgreSQL 16 实例，仅通过本地套接字连接，不使用系统默认库。保留整个 `~/untitleddrive/data/`，其中包括数据库、`state/master.key`、文件和备份目录。

## 方式二 · Docker Compose

准备 Docker Engine、支持 `--wait` 的 Compose v2 和 curl。单机模板固定 v0.1.0 镜像摘要，自动拉取应用和 `postgres:16`，初始化本地命名卷。确保本机 8088 端口空闲。下例使用全新的 `untitleddrive-compose` 项目。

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

以后在 `~/untitleddrive-compose` 下执行 `docker compose stop` 或 `docker compose up -d`。保持项目名不变，保留数据库、密钥、文件和备份等卷，不要执行 `docker compose down -v`。

## 首次访问

在私密终端查看最新的 `setup token`，打开本机 [http://127.0.0.1:8088/](http://127.0.0.1:8088/)，按向导创建首个超级管理员。安装前重启请取新令牌，勿公开日志。可在另一终端检查服务，两个请求均应返回 HTTP 200，若就绪状态为 `degraded`，请检查存储池。

```bash
curl -fsS http://127.0.0.1:8088/healthz
curl -fsS http://127.0.0.1:8088/readyz
```

默认仅监听本机回环地址。公网使用前需单独配置 HTTPS、来源及可信代理。定时备份默认关闭，同盘备份无法抵御整盘故障。媒体处理依赖 FFmpeg，本版不保证 AV1 软件解码及相关预览。最小安装不含 Office 转换环境，勿降低隔离要求。

<details>
<summary>分盘部署、离线镜像与第二块硬盘</summary>

分盘用原版 [Compose](deploy/image/compose.yml) 和 [环境模板](deploy/image/.env.example)。每次启动前核实 SSD 和数据盘已挂载，保持目录独立、属主 `999:999`。离线镜像 `image-linux-amd64.tar.gz` 用原版 `SHA256SUMS` 校验。分盘、离线及[旧模板](deploy/compose.yml)的完整步骤见 [v0.1.0 部署说明](https://github.com/IwasakiYouko/UntitledDrive/blob/v0.1.0/README.md#zh-cn)。镜像依赖的许可和对应源码见 `runtime-sources.tar.gz`。以下操作仅适用于分盘模板。

### 可选：接入第二块硬盘

仅用于新建的空只读池。记下池编号，确认没有在途写入，核对第二块盘已独立挂载且目标目录尚不存在。停止 `drive`，在新盘创建空目录（`999:999`，`0700`），用 `mv -n` 移入该池原有的 `.drive` 标记，确认原目录为空，切勿复制或重建标记。

在 `compose.override.yml` 中将新目录以 `type: bind` 挂载到 `/var/lib/drive/bulk/<pool-id>`，设置 `bind.create_host_path: false`。运行 `docker compose up -d drive` 重建容器，核对挂载和标记，后台检测通过后再启用写入。已有数据的池请走迁移流程。

</details>

## 开源许可

项目自有代码采用 [GNU Affero General Public License 第 3 版](LICENSE)（`AGPL-3.0-only`，仅第 3 版）。再分发时保留版权、许可及无担保声明，并附许可证。发布修改版时注明改动和日期，沿用同一许可。分发二进制时按许可提供完整对应源码。若修改版支持网络交互，须在显著位置向远程用户免费提供获取对应源码的途径。[第三方组件](web/src/notices.ts)和[字体](web/public/fonts/NOTICE.txt)分别遵循各自的许可，另见 [OFL](web/public/fonts/OFL.txt)。
