<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# 依赖许可：三类清单与 P0 候选核查

| 项目 | 内容 |
|---|---|
| 状态 | **草案，未评审签字** |
| 核对日期 | 2026-12-26（UTC） |
| 起草 | Claude Opus 5.6（文档与主审） |
| 依据 | 《开发规划》v0.27 §6 P0 第 1、2、4 步，§2；《需求基线》B1.19 的 SEC-10、LEG-06、X-28、X-37 |
| 自有软件 | `AGPL-3.0-only`（D57） |

本文给出依赖许可的判定规则，并核查规划第 2、4 步已点名的候选。

- **候选不等于选型。** 选哪个组件由第 2 步的 ADR 决定。表中版本是核对当天的快照，不是锁定版本。
- **只核对了组件自身的许可文本**，没有逐个核对间接依赖，也没有检查任何实际构建出来的镜像。
- 这是工程核查，**不是法律意见**，也不代表已经通过合规审查。

## 1. 判定规则

### 1.1 GNU 官方说明中用到的依据

| 许可 | GNU 的说明 | 出处 |
|---|---|---|
| AGPLv3 与 GPLv3 | 两者的模块可以链接或组合，各部分保留自己的许可 | [AGPLv3 第 13 条](https://www.gnu.org/licenses/agpl-3.0.txt)、[FAQ](https://www.gnu.org/licenses/gpl-faq.html#AGPLGPL) |
| 仅 GPLv2 | 与 AGPLv3 不兼容，与 GPLv3 也不兼容 | [AGPLv3 条目](https://www.gnu.org/licenses/license-list.html#AGPLv3.0)、[FAQ](https://www.gnu.org/licenses/gpl-faq.html#v2v3Compatibility) |
| GPLv2 或更新版本 | 可以选用 GPLv3，因此可以组合 | [FAQ](https://www.gnu.org/licenses/gpl-faq.html#v2v3Compatibility) |
| LGPLv2.1、LGPLv3 | 都与 GPLv3 兼容 | [LGPLv2.1](https://www.gnu.org/licenses/license-list.html#LGPLv2.1)、[LGPLv3](https://www.gnu.org/licenses/license-list.html#LGPLv3)、[兼容表](https://www.gnu.org/licenses/gpl-faq.html#AllCompatibility) |
| Apache-2.0 | 与 GPLv3 兼容，与 GPLv2 不兼容 | [条目](https://www.gnu.org/licenses/license-list.html#apache2) |
| MPL-2.0 | 第 3.3 条明确兼容 AGPLv3。标有“Incompatible With Secondary Licenses”的除外 | [条目](https://www.gnu.org/licenses/license-list.html#MPL-2.0) |
| MIT（GNU 称 Expat）、BSD-2、BSD-3、ISC、zlib | 与 GPL 兼容 | [Expat](https://www.gnu.org/licenses/license-list.html#Expat)、[BSD-2](https://www.gnu.org/licenses/license-list.html#FreeBSD)、[BSD-3](https://www.gnu.org/licenses/license-list.html#ModifiedBSD)、[ISC](https://www.gnu.org/licenses/license-list.html#ISC)、[zlib](https://www.gnu.org/licenses/license-list.html#ZLib) |
| BSD-4、旧版 OpenSSL 许可、CDDL | 与 GPL 不兼容。OpenSSL 3.0 起改用 Apache-2.0 | [BSD-4](https://www.gnu.org/licenses/license-list.html#OriginalBSD)、[OpenSSL](https://www.gnu.org/licenses/license-list.html#OpenSSL)、[CDDL](https://www.gnu.org/licenses/license-list.html#CDDL) |
| EPL-2.0 | 没有指定 GPL 为第二许可时不兼容 | [条目](https://www.gnu.org/licenses/license-list.html#EPL2) |
| 没有许可证 | 不等于公有领域，默认没有使用权 | [条目](https://www.gnu.org/licenses/license-list.html#NoLicense) |

GNU 对宽松许可和 Apache-2.0 写的是“与 GPL（GPLv3）兼容”，没有逐项写 AGPLv3。本文据此推到 AGPLv3，理由是 GNU 说明 AGPLv3 的条款实际上就是 GPLv3 加第 13 条的一段。这一步是**推断**。

### 1.2 GNU 的说明与本项目门槛分开看

| 情形 | GNU 的说明 | 本项目的选型门槛（SEC-10） |
|---|---|---|
| 不兼容的组件**链接**进自有程序 | 许可冲突，不能这样组合分发 | 不可用 |
| 不兼容的程序与自有程序放在同一镜像，**并且满足聚合条件** | 可以一起分发，各程序仍按自己的许可履行义务（[FAQ：聚合](https://www.gnu.org/licenses/gpl-faq.html#MereAggregation)） | **不可用**，见下 |
| 不兼容的程序放在同一镜像，但**不满足或没有核实**聚合条件 | 不能按聚合处理 | **不可用** |

**聚合条件**（[AGPLv3 第 5 条](https://www.gnu.org/licenses/agpl-3.0.txt)末段）：各程序确实是分开、独立的作品，本质上不是自有程序的扩展，没有与它结合成更大的程序，整体打包也没有用来限制使用者依各自许可享有的权利。**放在同一镜像或分成不同进程，本身都不足以认定聚合**，还要看通信方式和交换的内容。

SEC-10 的核查范围写明“镜像内的系统包、FFmpeg、LibreOffice 等独立程序”，并规定“许可证不明或只允许与 AGPL 第 3 版不兼容的许可时不能使用”。规划 P0 第 1 步也写明“许可证不明或不兼容的候选不进入选型”。两处都没有给独立程序留例外，因此：

- 确认**仅 GPL-2.0** 的独立程序，按现行基线列为**不可用**，即使满足聚合条件，附上声明和源码也一样。
- 本文所说的“仅 GPL-2.0”，不包括写明“或更新版本”的、可以另选其他兼容许可的，以及带有**实际适用于本项目用法**的兼容例外的。例外是否适用没有核实时，列为“须人工核对”，核清前不入选。
- 对满足聚合条件的独立程序，这是**本项目自己的选型门槛，不是法律禁止**。门槛比 GNU 的说明更严，要放宽须先改基线。
- SEC-10 另要求“镜像内第三方组件要求提供源码的，也要按各自许可提供”。这是对可用组件的附加义务，不是例外。

### 1.3 三类清单

SEC-10 要求分为“可用、须人工核对、不可用”。下表的“允许”即“可用”。**“须人工核对”的项目在核清之前不进入选型。**

| 类别 | 许可或情形 | 条件 |
|---|---|---|
| **允许** | MIT、BSD-2、BSD-3、ISC、zlib、Apache-2.0 | 保留版权和许可文本。Apache-2.0 有 `NOTICE` 时一并保留 |
| | MPL-2.0（没有不兼容标记） | 该部分文件继续按 MPL 提供源码 |
| | LGPL-2.1、LGPL-3.0（含“或更新版本”） | 随包分发时提供该库源码。静态链接还要让使用者能替换该库后重新链接 |
| | GPL-2.0 或更新版本、GPL-3.0，**作为独立进程** | 随包分发时提供对应源码和许可全文 |
| | SIL OFL 1.1，**仅用于字体** | 附许可和版权声明，遵守保留字体名 |
| **须人工核对** | GPL-2.0 或更新版本、GPL-3.0，**链接进自有程序** | 许可兼容，但会改变组合后程序的义务，须逐次批准 |
| | 版本范围、例外条款或实际包含的组件还没有核实 | 查明原文和实际构建内容后再归类 |
| | 多许可任选、自定义文本、附加条款、许可随编译选项改变 | 写明选用哪一项和实际构建配置 |
| | GNU 清单没有列出的许可 | 读原文后逐项判断 |
| | 第三方在线服务的脚本或 SDK | 除许可证外还要看服务条款 |
| **不可用** | 没有许可证，或核对后仍不明 | 不进入选型 |
| | 仅 GPL-2.0、BSD-4、旧版 OpenSSL、CDDL、未指定第二许可的 EPL-2.0，且没有兼容许可可选，也没有实际适用的兼容例外 | 与 AGPLv3 不兼容。链接、独立进程、字体和只随镜像分发都一样，依据见 §1.2 |
| | RSALv2、SSPLv1、Commons Clause，以及其他限制商用或限制对外提供服务的许可，且没有其他许可可选 | 附加限制与 AGPLv3 不相容，按 SEC-10 同样处理，独立进程也不用 |
| | FFmpeg 使用 `--enable-nonfree` 的构建 | FFmpeg 官方说明这种二进制不能再分发 |

### 1.4 结合方式

| 方式 | 判断 |
|---|---|
| **链接** | Go 包编译进二进制、cgo 调用 C 库、前端库打包进页面脚本，都按同一个程序处理 |
| **独立进程** | 只用命令行参数、管道或套接字通信，通常是两个程序，但交换复杂内部数据结构时仍可能算一个程序，须逐个判断。判断结果不会放宽 §1.2 的门槛（[FAQ：聚合](https://www.gnu.org/licenses/gpl-faq.html#MereAggregation)、[FAQ：插件](https://www.gnu.org/licenses/gpl-faq.html#GPLPlugins)） |
| **随包分发** | 放进镜像或安装包就要履行该组件自己的声明和源码义务，与是否链接无关 |
| **仅运维** | 在测试机上单独使用，不进产品和镜像，也不随包分发。SEC-10 列举的范围没有提到这类工具，本文只记录许可，不作为产品选型 |

除非另有说明，下表都假定**不修改**第三方组件。一旦修改，须重新核对并记录改动。

## 2. 候选核查表

结论栏都归入 §1.3 的三类。一行有两个结论时，各自对应该行写明的部分。不进产品的 Python 标准库不归类。

许可证一栏链接到该版本的原文。“声明”指随包附版权和许可文本，“源码”指随包提供该组件的对应源码。

### 2.1 已在使用

| 组件 | 版本 | 许可证 | 结合与分发 | 义务 | 结论 |
|---|---|---|---|---|---|
| Go 标准库和运行时 | 1.27.5 | [BSD-3-Clause](https://raw.githubusercontent.com/golang/go/go1.27.5/LICENSE) | 静态链接，随包 | 声明 | **允许** |
| Python 标准库 | 随系统 | 未核对 | 仅试验脚本，不随包 | 无 | 不进产品 |

现有 P0 代码没有引入第三方库。

### 2.2 后端库

| 组件 | 快照 | 许可证 | 结合与分发 | 义务 | 结论 |
|---|---|---|---|---|---|
| tusd（作为 Go 库） | v2.10.4 | [MIT](https://raw.githubusercontent.com/tus/tusd/v2.10.4/LICENSE.txt) | 链接，随包 | 声明 | **允许** |
| chi | v5.5.0 | [MIT](https://raw.githubusercontent.com/go-chi/chi/v5.5.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| pgx | v5.11.0 | [MIT](https://raw.githubusercontent.com/jackc/pgx/v5.11.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| sqlc | v1.32.0 | [MIT](https://raw.githubusercontent.com/sqlc-dev/sqlc/v1.32.0/LICENSE) | 开发时生成代码，不随包 | 生成代码是否带入模板文本，选用时确认 | **允许** |
| `golang.org/x/crypto`（argon2id，规划未点名具体库） | v0.62.0 | [BSD-3-Clause](https://raw.githubusercontent.com/golang/crypto/v0.62.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| `golang.org/x/oauth2` | v0.38.0 | [BSD-3-Clause](https://raw.githubusercontent.com/golang/oauth2/v0.38.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| `coreos/go-oidc` | v3.22.0 | [Apache-2.0](https://raw.githubusercontent.com/coreos/go-oidc/v3.22.0/LICENSE) | 链接，随包 | 声明和 `NOTICE` | **允许** |

tusd 的 `handler`、`filestore`、`filelocker`、`memorylocker` 四个包，除 tusd 自身外只引用 `golang.org/x/exp/slog` 和 [`tus/lockfile`（MIT）](https://raw.githubusercontent.com/tus/lockfile/v1.2.0/LICENSE)。云存储和插件依赖来自 tusd 的其他部分，不引用就不会编译进来。选用后以实际构建的依赖清单为准。

### 2.3 数据库、缓存和备份工具

都作为独立进程运行，不链接进自有程序。

| 组件 | 快照 | 许可证 | 分发 | 义务 | 结论 |
|---|---|---|---|---|---|
| PostgreSQL | 19.0 | [PostgreSQL License](https://www.postgresql.org/about/licence/) | 随 Compose 引用镜像 | 声明 | **允许**。GNU 清单没有这一项，官方称它与 BSD、MIT 相近 |
| Valkey | 9.2.2 | [BSD-3-Clause](https://raw.githubusercontent.com/valkey-io/valkey/9.2.2/COPYING) | 同上 | 声明 | **允许** |
| Redis 7.2 及更早 | 读的是 7.2.4 | [BSD-3-Clause](https://raw.githubusercontent.com/redis/redis/7.2.4/COPYING) | 同上 | 声明 | **允许**。是否仍有安全维护未核对 |
| Redis 7.4 系列 | 读的是 7.4.0 | [RSALv2 或 SSPLv1](https://raw.githubusercontent.com/redis/redis/7.4.0/LICENSE.txt) | 同上 | — | **不可用** |
| Redis 8 起 | 8.12.2 | [RSALv2、SSPLv1 或 AGPLv3 任选](https://raw.githubusercontent.com/redis/redis/8.12.2/LICENSE.txt) | 同上 | 选 AGPLv3 时提供源码 | **须人工核对**：须书面选定 AGPLv3，并核对镜像自带模块 |
| pgBackRest | 2.60.2 | [MIT](https://raw.githubusercontent.com/pgbackrest/pgbackrest/release/2.60.2/LICENSE) | 随包 | 声明 | **允许**，所链接的系统库另查 |
| WAL-G | v3.0.10 | [Apache-2.0](https://raw.githubusercontent.com/wal-g/wal-g/v3.0.10/LICENSE.md) | 随包 | 声明 | **允许不含 LZO 的构建**，见 §3.4 |

### 2.4 媒体和文档

| 组件 | 快照 | 许可证 | 结合与分发 | 义务 | 结论 |
|---|---|---|---|---|---|
| FFmpeg / ffprobe | 试验用 8.0.1；上游最新 9.1 | [默认 LGPL-2.1 或更新版本，随编译选项改变](https://raw.githubusercontent.com/FFmpeg/FFmpeg/n9.1/LICENSE.md) | 独立进程，随包 | 声明、源码、编译配置 | **须人工核对**：等构建配置确定，见 §3.1 |
| libx264 | 主分支 | [GPL-2.0 或更新版本](https://code.videolan.org/videolan/x264/-/raw/master/x264.h)，另有商业许可 | 编入 FFmpeg | 使 FFmpeg 变为 GPL | **须人工核对**：随 FFmpeg 一起定 |
| libx265 | 主分支 | [GPL-2.0 或更新版本](https://bitbucket.org/multicoreware/x265_git/raw/master/source/x265.h)，另有商业许可 | 编入 FFmpeg 或 libheif | 同上 | **须人工核对**；只读 HEIC 时不需要 |
| libvips | v8.19.0 | [LGPL-2.1](https://raw.githubusercontent.com/libvips/libvips/v8.19.0/LICENSE)，[README 写明“或更新版本”](https://raw.githubusercontent.com/libvips/libvips/v8.19.0/README.md) | 经 cgo 链接，或作命令行程序；随包 | 声明、源码 | 库本身**允许**；整套构建**须人工核对**，见 §3.2 |
| govips（libvips 的 Go 封装，规划未点名） | v2.20.0 | [MIT](https://raw.githubusercontent.com/davidbyttow/govips/v2.20.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| `golang.org/x/image`（规划只写“Go 图像库”） | v0.49.0 | [BSD-3-Clause](https://raw.githubusercontent.com/golang/image/v0.49.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| libheif | v1.23.7 | [LGPL-3.0 或更新版本](https://raw.githubusercontent.com/strukturag/libheif/v1.23.7/libheif/api/libheif/heif.h) | 由 libvips 加载，随包 | 声明、源码 | 库本身**允许**，编解码插件另查 |
| libde265（HEVC 解码） | v1.1.3 | [LGPL-3.0 或更新版本](https://raw.githubusercontent.com/strukturag/libde265/v1.1.3/libde265/de265.h) | 由 libheif 加载，随包 | 声明、源码 | **允许** |
| LibreOffice | 26.8.4 | [主体 MPL-2.0，另含多种开源许可](https://www.libreoffice.org/about-us/licenses/) | 隔离容器内的独立进程，随包 | 声明、源码 | 主体**允许**；整包**须人工核对**，见 §4 第 5 项 |

### 2.5 前端

都打包进页面脚本，或只在构建时使用。

| 组件 | 快照 | 许可证 | 用途 | 结论 |
|---|---|---|---|---|
| React、React DOM | 19.3.1 | [MIT](https://raw.githubusercontent.com/facebook/react/v19.3.1/LICENSE) | 随包 | **允许** |
| TanStack Query | 5.108.10 | [MIT](https://raw.githubusercontent.com/TanStack/query/release-2026-12-25-1857/LICENSE) | 随包 | **允许** |
| TanStack Virtual | 3.15.4 | [MIT](https://raw.githubusercontent.com/TanStack/virtual/main/LICENSE)（主分支文本） | 随包 | **允许** |
| Radix UI | 1.10.0 | [MIT](https://raw.githubusercontent.com/radix-ui/primitives/main/LICENSE)（主分支文本） | 随包 | **允许** |
| tus-js-client | 4.3.1 | [MIT](https://raw.githubusercontent.com/tus/tus-js-client/v4.3.1/LICENSE) | 随包 | **允许** |
| hls.js | 1.7.5 | [Apache-2.0](https://raw.githubusercontent.com/video-dev/hls.js/v1.7.5/LICENSE) | 随包 | **允许**，保留文件中的第三方署名 |
| PDF.js | 6.5.438 | [Apache-2.0](https://raw.githubusercontent.com/mozilla/pdf.js/v6.5.438/LICENSE) | 随包 | 主体**允许**；附带的 Liberation 字体**不可用**，随包时须去掉，见 §3.3 |
| Tailwind CSS | 4.3.5 | [MIT](https://raw.githubusercontent.com/tailwindlabs/tailwindcss/v4.3.5/LICENSE) | 构建工具，生成的样式随包 | **允许** |
| Vite | 8.4.6 | [MIT](https://raw.githubusercontent.com/vitejs/vite/v8.4.6/LICENSE) | 构建工具。直接依赖 lightningcss 的登记许可为 MPL-2.0 | **允许** |
| TypeScript | 7.1.2 | [Apache-2.0](https://raw.githubusercontent.com/microsoft/TypeScript/v7.1.2/LICENSE.txt)，另有[第三方声明](https://raw.githubusercontent.com/microsoft/TypeScript/v7.1.2/NOTICE.txt) | 构建工具 | **允许** |

### 2.6 人机验证和字体

| 组件 | 快照 | 许可证 | 结合与分发 | 义务 | 结论 |
|---|---|---|---|---|---|
| ALTCHA 网页组件 | 3.9.2 | [MIT](https://raw.githubusercontent.com/altcha-org/altcha/v3.9.2/LICENSE.txt) | 打包进页面，随包 | 声明 | **允许** |
| hash-wasm（ALTCHA 网页组件的依赖） | 主分支 | [MIT](https://raw.githubusercontent.com/Daninet/hash-wasm/master/LICENSE) | 同上 | 声明 | **允许** |
| ALTCHA Go 库 | v2.5.0 | [MIT](https://raw.githubusercontent.com/altcha-org/altcha-lib-go/v2.5.0/LICENSE.txt) | 链接，随包 | 声明 | **允许** |
| 资源圆体 CN | v0.990 | [SIL OFL 1.1](https://raw.githubusercontent.com/CyanoHao/Resource-Han-Rounded/v0.990/LICENSE.txt) | 切片后由网站提供，随包 | 附许可和版权声明 | **允许**，仅作字体 |

- ALTCHA 的 MIT 许可只覆盖上面的开源部分。官网另列 Cloud 和 Sentinel，本次没有核对其条款，不在候选内。
- 资源圆体的许可保留了字体名“Source”。切片属于修改后的版本，对外的字体名不能含有这个词。规划建议的 `YZ Round UI` 没有这个问题。

### 2.7 存储客户端库

规划第 4 步只写了类别，没有指定产品。`pkg/sftp` 在规划的设备访问资料中出现过，**其余四项规划没有点名**，只是先读了许可，不构成推荐。

| 类别 | 组件 | 快照 | 许可证 | 结论（仅就许可） |
|---|---|---|---|---|
| SFTP | `pkg/sftp` | v1.13.13 | [BSD-2-Clause](https://raw.githubusercontent.com/pkg/sftp/v1.13.13/LICENSE) | **允许** |
| SMB | `hirochachacha/go-smb2` | v1.1.0（2022-03） | [BSD-2-Clause](https://raw.githubusercontent.com/hirochachacha/go-smb2/v1.1.0/LICENSE) | **允许**。最新版本已有四年多，维护状态须在 ADR 中判断 |
| WebDAV | `studio-b12/gowebdav` | v0.13.0 | [BSD-3-Clause](https://raw.githubusercontent.com/studio-b12/gowebdav/v0.13.0/LICENSE) | **允许** |
| S3 | `minio/minio-go` | v7.4.1 | [Apache-2.0](https://raw.githubusercontent.com/minio/minio-go/v7.4.1/LICENSE) | **允许**，保留 `NOTICE` |
| S3 | `aws/aws-sdk-go-v2` | release-2026-12-23 | [Apache-2.0](https://raw.githubusercontent.com/aws/aws-sdk-go-v2/release-2026-12-23/LICENSE.txt) | **允许**，保留 `NOTICE` |

### 2.8 测试和追踪工具

只在测试机上使用，不链接、不进产品和镜像。下表的“允许”只针对这种用法，一旦要随包分发，须按 §1 重新核对。

| 工具 | 快照 | 许可证 | 结论 |
|---|---|---|---|
| strace | 7.4 | [LGPL-2.1 或更新版本，测试集为 GPL-2.0 或更新版本](https://raw.githubusercontent.com/strace/strace/v7.4/COPYING) | **允许**（仅运维） |
| bpftrace | 0.27.1 | [Apache-2.0](https://raw.githubusercontent.com/bpftrace/bpftrace/v0.27.1/LICENSE) | **允许**（仅运维） |
| auditd | 4.2.2 | [GPL-2.0 或更新版本](https://raw.githubusercontent.com/linux-audit/audit-userspace/v4.2.2/src/auditd.c) | **允许**（仅运维） |
| fio | 3.43 | [仅 GPL-2.0](https://raw.githubusercontent.com/axboe/fio/fio-3.43/fio.c) | 进产品或镜像**不可用**；测试机上单独使用不属于 SEC-10 列举的范围 |

规划只写了“基于 fanotify、auditd 或 eBPF 的工具”，bpftrace 是 eBPF 工具的一例，不是指定。fanotify 是内核接口，没有单独的组件。fio 出自规划第 5 步，不是第 2、4 步的候选，列在这里只为避免误带进镜像。

### 2.9 还没有具体候选

下列类别没有指定产品，**不猜测、不给结论**，选型时按 §1 核对：

- 数据库迁移工具、TOTP 库、Markdown 解析与过滤库、图形验证码库。
- 图标库、多语言库、图表库，以及 axe 等前端检查工具。
- 容器基础镜像及其中的系统包。须按实际镜像逐包核对，核清前不入选。已确认的一例：[BusyBox 1.38.0](https://busybox.net/downloads/busybox-1.38.0.tar.bz2) 的 LICENSE 写明只能按 GPL 第 2 版分发，按 §1.2 **不可用**，含有它的镜像也不能选。
- 第三方人机验证（Turnstile、hCaptcha 等）和快捷登录厂商的 SDK。除许可证外还涉及服务条款，由第 3 步核对。

Nginx、Apache、Caddy 和 Docker 由使用者自备，不随项目分发，不在核查范围内。

## 3. 需要特别注意的组件

### 3.1 FFmpeg 的许可由编译选项决定

依据 [FFmpeg 9.1 的 LICENSE.md](https://raw.githubusercontent.com/FFmpeg/FFmpeg/n9.1/LICENSE.md)：

| 编译选项 | 结果 |
|---|---|
| 默认 | LGPL-2.1 或更新版本 |
| `--enable-gpl` | GPL-2.0 或更新版本。使用 libx264、libx265 必须打开 |
| `--enable-version3` | 升级到第 3 版的 LGPL 或 GPL。使用 mbedTLS 等 Apache-2.0 库时需要 |
| `--enable-nonfree` | 二进制不能再分发，**不可用**。FDK AAC 与 GPL 组合时属于这一类 |

- **版本差异**　8.0.1 与 9.0.3 的 LICENSE.md 完全相同。9.1 只改了一行：Apache-2.0 库的名单去掉 VMAF，加入 libastcenc。
- **试验环境**　之前的 HLS 试验用 Ubuntu 的 8.0.1 构建，打开了 `--enable-gpl`、libx264 和 libx265，没有打开 `--enable-nonfree`。发行版说明默认的二进制按 GPL-2.0 或更新版本授权，另有一组库实际按 GPL-3.0 或更新版本授权。**这不是产品构建。**
- **其他 GPL 库**　FFmpeg 把 frei0r、librubberband、libvidstab 等也列为“GPL 第 2 版”的库，没有写明是否包含更新版本。上述 Ubuntu 构建打开了这三项。产品不需要它们，默认不启用。要启用须先查原文，确认仅 GPL-2.0 的，含它的整个构建不可用。
- **对本项目的影响**　计划只用命令行启动 FFmpeg，不交换内部数据结构，因此暂按独立程序处理，实现后须再核对。镜像仍须附 FFmpeg 及所链接库的声明、完整对应源码和编译配置。
- **需要先决定的事**　只换封装不需要视频编码器。完整转码到 H.264 需要编码器，用 libx264 就必须采用 GPL 构建。
- 音视频专利与版权许可是两件事，本文没有核查。FFmpeg 官方也[不对专利情况作保证](https://ffmpeg.org/legal.html)。

### 3.2 libvips 的可选依赖会带来 GPL

libvips 会按构建环境自动启用可选库。其中几项是 GPL：

| 可选库 | 许可 | 用途 |
|---|---|---|
| poppler | [GPL](https://gitlab.freedesktop.org/poppler/poppler/-/raw/master/README.md)，源自 xpdf，[可选第 2 版或第 3 版](https://gitlab.freedesktop.org/poppler/poppler/-/raw/master/README-XPDF) | 读取 PDF。优先使用 PDFium，没有时才用它 |
| fftw3 | [GPL-2.0 或更新版本](https://www.fftw.org/doc/License-and-Copyright.html) | 傅里叶变换 |
| libimagequant | [GPL-3.0 或更新版本](https://raw.githubusercontent.com/ImageOptim/libimagequant/main/COPYRIGHT) | 生成调色板 PNG、GIF |
| x265（经 libheif） | GPL-2.0 或更新版本 | 编码 HEIC，缩略图用不到 |

经 cgo 使用 libvips 时，这些库会进入同一个进程，按“须人工核对”处理。按上表的许可，它们都可以选用 GPLv3 与 AGPLv3 程序组合，所以不属于“不可用”。但缩略图功能未必需要，核清前不启用。**建议构建时关闭不用的可选库**，或改用命令行程序隔离。具体做法由 ADR 决定。

### 3.3 PDF.js 附带的字体

发布目录中的标准字体不全是宽松许可。[Foxit 字体](https://raw.githubusercontent.com/mozilla/pdf.js/v6.5.438/external/standard_fonts/LICENSE_FOXIT)是 BSD 类许可，[Liberation 字体](https://raw.githubusercontent.com/mozilla/pdf.js/v6.5.438/external/standard_fonts/LICENSE_LIBERATION)则按 **GPL-2.0** 授权，另有两条例外和 Red Hat 自己的条款。授权部分指定第 2 版，没有写“或更新版本”。

两条例外都不提供兼容的选择：第一条只说明嵌入该字体的**文档**不因此受 GPL 约束，不涉及分发字体文件本身；第二条是对实体产品的要求。SEC-10 的范围包括字体，所以这四个 Liberation 字体文件按现行基线列为**不可用**。这同样是项目门槛，不是说法律禁止分发。

随包时须去掉这四个文件。是否改用许可可用的替代字体，由文档预览 ADR 决定，并测试显示效果。发布包中的 OpenJPEG、JBIG2、QCMS、QuickJS 组件，以及字符映射表和色彩配置文件，都另有许可文件，随包时须一并附上。

### 3.4 WAL-G 的 LZO 选项

默认构建不含 LZO。设置 `USE_LZO` 后会静态链接 [liblzo2（GPL-2.0 或更新版本）](https://www.oberhumer.com/opensource/lzo/)。与 Apache-2.0 代码组合时只能按 GPLv3 分发。本项目用不到 LZO，**建议不启用**。官方预编译文件是否包含它，本次没有核对。

## 4. 未决事项

1. **容器基础镜像**未定。§1.2 的门槛会排除含 BusyBox 的镜像，其他镜像须逐包核对。如果找不到合格的镜像，只能由项目方决定是否修改基线，本文不预设结果。
2. **FFmpeg 的来源和编译配置**未定：自行编译还是用发行版，是否需要 libx264。
3. **图片库**未定：Go 图像库还是 libvips，以及是否支持 HEIC。
4. **缓存**未定。只看许可，Valkey 最简单，Redis 8 须选定 AGPLv3，Redis 7.4 系列不可用。
5. **LibreOffice** 官方要求以安装目录内的 LICENSE 文件为准，内容随版本变化。本次没有安装包，未核对这份文件。
6. **间接依赖**没有核对。选型后须从实际构建生成完整清单。

## 5. 与后续工作的界限

| 工作 | 本文 | 仍须完成 |
|---|---|---|
| P0 第 1 步 | 判定规则、已点名候选的许可 | 评审签字；“须人工核对”各项核清 |
| P0 第 2 步 | 只提供许可方面的输入 | 各 ADR 选型，包括维护状态、安全和性能 |
| SEC-10 的 P1 部分 | 没有实现 | 每次构建检查依赖许可，遇到不明或不可用即失败 |
| SEC-10 的 P6 部分 | 没有进行 | 逐项对照最终镜像，核对声明和源码 |
| X-28 | 没有处理 | 在官方仓库写明“仅第 3 版” |
| X-37 | **没有解决** | 确定怎样向使用者提供对应源码，并由懂开源许可的专业人士复核 |

## 6. 核对方法

- 许可文本直接取自各项目的官方仓库或官网，尽量固定到版本标签。标“主分支”的没有对应到发布版本，选型时须重新核对。
- “或更新版本”以源文件头或官方说明为准，没有只看仓库平台识别的标签。
- GNU 的许可清单页（更新于 2026-04-22）、FAQ（更新于 2026-01-13）和 AGPLv3 全文都在 2026-12-26 正常取回并核对。修订本文时再次访问超时，沿用当天取回的内容。
- 官方仓库的 `LICENSE` 与 GNU 的 AGPLv3 文本只有末尾“如何应用”一段的换行位置不同，条款一致。
- 表中 npm 包的版本来自 npm 官方登记信息，lightningcss 的许可也只看了登记信息，没有读原文。
