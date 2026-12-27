<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# 依赖许可：三类清单与 P0 候选核查

| 项目 | 内容 |
|---|---|
| 状态 | **草案，未评审签字**（第 5 稿） |
| 核对日期 | 第 5 稿新增和改动的内容是 2026-12-27（UTC），其余是 2026-12-26 |
| 起草 | Claude Opus 5.6（文档与主审） |
| 依据 | 《开发规划》v0.27 §6 P0 第 1、2、4 步，§2；《需求基线》B1.19 的 SEC-10、LEG-06、X-28、X-37 |
| 自有软件 | `AGPL-3.0-only`（D57） |

本文给出依赖许可的判定规则，并核查规划第 2、4 步点名的候选，以及 ADR 和版本矩阵提到的组件。

- **候选不等于选型。** 选哪个组件由第 2 步的 ADR 决定。表中版本是核对当天的快照，不是锁定版本。
- 除 §2.10、§2.11 另有说明外，**只核对了组件自身的许可文本**，没有逐个核对间接依赖。没有检查任何实际构建出来的产品镜像；第三方成品只查过 §2.10、§2.11 标了“实物”的几项和 §3.4 的两个文件。
- 这是工程核查，**不是法律意见**，也不代表已经通过合规审查。

## 1. 判定规则

### 1.1 GNU 官方说明中用到的依据

| 许可 | GNU 的说明 | 出处 |
|---|---|---|
| AGPLv3 与 GPLv3 | 两者的模块可以链接或组合，各部分保留自己的许可 | [AGPLv3 第 13 条](https://www.gnu.org/licenses/agpl-3.0.txt)、[FAQ](https://www.gnu.org/licenses/gpl-faq.html#AGPLGPL) |
| 仅 GPLv2 | 与 AGPLv3 不兼容，与 GPLv3 也不兼容 | [AGPLv3 条目](https://www.gnu.org/licenses/license-list.html#AGPLv3.0)、[FAQ](https://www.gnu.org/licenses/gpl-faq.html#v2v3Compatibility) |
| GPLv2 或更新版本 | 可以选用 GPLv3，因此可以组合 | [FAQ](https://www.gnu.org/licenses/gpl-faq.html#v2v3Compatibility) |
| LGPLv2.1、LGPLv3 | 都与 GPLv3 兼容 | [LGPLv2.1](https://www.gnu.org/licenses/license-list.html#LGPLv2.1)、[LGPLv3](https://www.gnu.org/licenses/license-list.html#LGPLv3)、[兼容表](https://www.gnu.org/licenses/gpl-faq.html#AllCompatibility) |
| Apache-2.0 | 与 GPLv3 兼容，与 GPLv2 不兼容 | [条目](https://www.gnu.org/licenses/license-list.html#apache2)；与 GPLv3 单向兼容另见 [Apache 官方说明](https://www.apache.org/licenses/GPL-compatibility.html) |
| MPL-2.0 | 第 3.3 条明确兼容 AGPLv3。标有“Incompatible With Secondary Licenses”的除外 | [条目](https://www.gnu.org/licenses/license-list.html#MPL-2.0)、[MPL 原文第 1.5、1.12、3.3 条](https://www.mozilla.org/media/MPL/2.0/index.txt) |
| MIT（GNU 称 Expat）、BSD-2、BSD-3、ISC、zlib | 与 GPL 兼容 | [Expat](https://www.gnu.org/licenses/license-list.html#Expat)、[BSD-2](https://www.gnu.org/licenses/license-list.html#FreeBSD)、[BSD-3](https://www.gnu.org/licenses/license-list.html#ModifiedBSD)、[ISC](https://www.gnu.org/licenses/license-list.html#ISC)、[zlib](https://www.gnu.org/licenses/license-list.html#ZLib) |
| BSD-4、旧版 OpenSSL 许可、CDDL | 与 GPL 不兼容。OpenSSL 3.0 起改用 Apache-2.0 | [BSD-4](https://www.gnu.org/licenses/license-list.html#OriginalBSD)、[OpenSSL](https://www.gnu.org/licenses/license-list.html#OpenSSL)、[CDDL](https://www.gnu.org/licenses/license-list.html#CDDL) |
| EPL-2.0 | 没有指定 GPL 为第二许可时不兼容 | [条目](https://www.gnu.org/licenses/license-list.html#EPL2) |
| 没有许可证 | 不等于公有领域，默认没有使用权 | [条目](https://www.gnu.org/licenses/license-list.html#NoLicense) |

GNU 对宽松许可和 Apache-2.0 写的是“与 GPL（GPLv3）兼容”，没有逐项写 AGPLv3。本文据此推到 AGPLv3，理由是 GNU 说明 AGPLv3 的条款实际上就是 GPLv3 加第 13 条的一段。这一步是**推断**。

上表和 §1.2、§1.4 的 GNU 链接核对到哪一步，见 §6。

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
| pgx（ADR 0003 现在的建议下限） | v5.14.1 | [MIT](https://raw.githubusercontent.com/jackc/pgx/v5.14.1/LICENSE) | 链接，随包 | 声明 | **允许**。间接依赖见 §2.11 |
| pgx（历史快照，不建议使用） | v5.11.0 | [MIT](https://raw.githubusercontent.com/jackc/pgx/v5.11.0/LICENSE) | 链接，随包 | 声明 | 许可**允许**。有已公布的安全公告，见 ADR 0003 |
| sqlc | v1.32.0 | [MIT](https://raw.githubusercontent.com/sqlc-dev/sqlc/v1.32.0/LICENSE) | 开发时生成代码，不随包 | 生成代码是否带入模板文本，选用时确认 | **允许** |
| `golang.org/x/crypto`（argon2id，规划未点名具体库） | v0.62.0 | [BSD-3-Clause](https://raw.githubusercontent.com/golang/crypto/v0.62.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| `golang.org/x/oauth2` | v0.38.0 | [BSD-3-Clause](https://raw.githubusercontent.com/golang/oauth2/v0.38.0/LICENSE) | 链接，随包 | 声明 | **允许** |
| `coreos/go-oidc` | v3.22.0 | [Apache-2.0](https://raw.githubusercontent.com/coreos/go-oidc/v3.22.0/LICENSE) | 链接，随包 | 声明和 `NOTICE` | **允许** |
| `golang.org/x/sys` | v0.51.0 | [BSD-3-Clause](https://raw.githubusercontent.com/golang/sys/v0.51.0/LICENSE)，另附[专利授权](https://raw.githubusercontent.com/golang/sys/v0.51.0/PATENTS) | 链接，随包。直接和间接都会用到，见 §2.10 | 声明 | **允许** |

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
| WAL-G | v3.0.10 | [Apache-2.0](https://raw.githubusercontent.com/wal-g/wal-g/v3.0.10/LICENSE.md) | 随包 | 声明 | **允许**自行编译、不含 LZO 的构建；官方预编译文件**须人工核对**，见 §3.4 |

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
| hash-wasm（ALTCHA 网页组件的依赖） | 4.13.0 | [MIT](https://raw.githubusercontent.com/Daninet/hash-wasm/v4.13.0/LICENSE) | 同上 | 声明 | **允许** |
| ALTCHA Go 库 | v2.5.0 | [MIT](https://raw.githubusercontent.com/altcha-org/altcha-lib-go/v2.5.0/LICENSE.txt) | 链接，随包 | 声明 | **允许** |
| 资源圆体 CN | v0.990 | [SIL OFL 1.1](https://raw.githubusercontent.com/CyanoHao/Resource-Han-Rounded/v0.990/LICENSE.txt) | 切片后由网站提供，随包 | 附许可和版权声明 | **允许**，仅作字体 |

- ALTCHA 网页组件里还编入了 Svelte 运行时，要另外附许可，见 §2.11。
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

- TOTP 库、二维码库、图表库、离线 IP 库、弱密码表。ADR 0013 提到过 `pquerna/otp`，但写明不算准入。
- 更新包的离线签名工具，以及设备访问的服务端组件（SFTP、FTPS、SMB、NFS）。
- 容器基础镜像及其中的系统包。须按实际镜像逐包核对，核清前不入选。已确认的一例：[BusyBox 1.38.0](https://busybox.net/downloads/busybox-1.38.0.tar.bz2) 的 LICENSE 写明只能按 GPL 第 2 版分发，按 §1.2 **不可用**，含有它的镜像也不能选。Alpine 3.25.0 的官方底层文件就含这个版本，见 2.11.4。
- 第三方人机验证（Turnstile、hCaptcha 等，Friendly Captcha 见 §2.10）和快捷登录厂商的 SDK。除许可证外还涉及服务条款，由第 3 步核对。

Nginx、Apache、Caddy 和 Docker 由使用者自备，不随项目分发，不在核查范围内。

### 2.10 ADR 涉及的补核

2026-12-26 补核 ADR 0004、0008、0011、0012 提到、而上表没有的组件。**判定规则没有改变。** 结论只就许可而言，不是选型，也不代替 ADR 的决定。

- “直接”指自有程序会引用；“间接”指由直接依赖带入。
- 间接依赖按 2026-12-26 的版本范围取最新版得出，**没有安装，也没有锁定文件**。实际安装的版本可能不同。
- 数量**不包括**同级依赖（peer）和可选依赖。例如 `lightningcss` 和 `@tailwindcss/oxide` 会按系统另外下载平台专用的程序文件，这些都没有核对。

证据分四种，**互相不能代替**：

| 证据 | 含义 |
|---|---|
| 原文 | 读过该版本的许可证文件。标“主分支”的除外 |
| 登记 | 只看了 npm 登记信息中的许可字段，没有读原文 |
| 服务条款 | 使用在线服务的条件，与代码许可证是两回事 |
| 实物 | 查过发布包或成品里实际有什么 |

只有“登记”的间接依赖，结论一律写**须人工核对**。能读到原文的 MIT、BSD、ISC、Apache-2.0 组件，随包时都要附版权和许可文本。

**界面组件和样式（ADR 0012）**

| 组件 | 快照 | 直接或间接 | 许可证 | 核对到哪一步 | 成品中是否存在 | 结论 |
|---|---|---|---|---|---|---|
| `@base-ui/react` | 1.10.0 | 直接 | [MIT](https://raw.githubusercontent.com/mui/base-ui/v1.10.0/LICENSE) | 原文 | 打包进页面 | **允许** |
| `@base-ui/utils` 0.6.0、`@babel/runtime` 8.1.8、`@floating-ui/react-dom` 2.1.10、`@floating-ui/dom` 1.8.1、`@floating-ui/core` 1.8.1、`@floating-ui/utils` 0.2.13、`reselect` 5.4.0、`use-sync-external-store` 1.7.0 | 见左 | 间接（Base UI 的全部 8 个运行依赖） | MIT | 原文 | 用到的部分打包进页面 | **允许** |
| `radix-ui` 的间接依赖：`@radix-ui` 各包、`react-remove-scroll` 等 | 1.10.0 对应，共 69 个 | 间接 | MIT 68 个，`tslib` 为 0BSD | 登记；`get-nonce`、`detect-node-es` 和 `@floating-ui` 读过原文 | 用到的部分打包进页面 | **须人工核对**：大部分只有登记信息，`tslib` 的许可不在 §1.1 |
| `react-aria-components` | 1.23.0 | 直接，只在文件列表备选时使用 | [Apache-2.0](https://raw.githubusercontent.com/adobe/react-spectrum/main/LICENSE)（主分支文本） | 登记和主分支原文 | 打包进页面 | 本体**允许** |
| 它的 12 个间接依赖 | 1.23.0 对应 | 间接 | Apache-2.0 7 个、MIT 4 个、0BSD 1 个（`tslib`） | 登记 | 用到的部分打包进页面 | **须人工核对** |
| Tailwind CSS 3 | 3.4.19 | 直接 | [MIT](https://raw.githubusercontent.com/tailwindlabs/tailwindcss/v3.4.19/LICENSE) | 原文 | 只有生成的样式，其中含基础重置样式 | **允许** |
| 它的 69 个间接依赖 | 3.4.19 对应 | 间接 | MIT 61 个、ISC 5 个、Apache-2.0 2 个、BSD-3-Clause 1 个 | 登记 | 只在构建时使用，预计不进成品 | **须人工核对** |
| `@tailwindcss/vite`（Tailwind 4 的构建插件） | 4.3.5，含本身共 17 个包 | 直接及间接 | MIT 13 个；`lightningcss` 为 MPL-2.0，`detect-libc` 为 Apache-2.0，`source-map-js` 为 BSD-3-Clause，`graceful-fs` 为 BlueOak-1.0.0 | 登记 | 只在构建时使用，预计不进成品 | **须人工核对** |
| `lucide-react` | 1.96.0 | 直接，没有间接依赖 | [ISC，部分图标为 MIT](https://raw.githubusercontent.com/lucide-icons/lucide/main/LICENSE) | 原文 | 用到的图标打包进页面 | **允许** |

- Base UI 还要求同级安装 `react` 和 `react-dom`（§2.5 已列）。`date-fns`、`@date-fns/tz` 和 `@types/react` 是可选的，没有核对；用到日期组件时要先补。
- Tailwind 的基础重置样式会写进成品。3.4.19 包内为它单独附了一份 [MIT 许可](https://unpkg.com/tailwindcss@3.4.19/lib/css/LICENSE)，随包时要一并附上。
- **0BSD 和 BlueOak-1.0.0 仍未决。** 它们不在 §1.1 的依据里，补核时也没能打开 GNU 清单，所以没有凭印象归类，按“须人工核对”处理。第 5 稿补了资料，仍没有归类，见 §4.1。
- “只在构建时使用”也要以实际产物为准。选用后从锁定文件重新导出，再逐个读原文。

**`golang.org/x/sys` 的来源**

| 路径 | 要求的版本 | 直接或间接 |
|---|---|---|
| 存储驱动（ADR 0004） | v0.51.0 为核对快照 | 直接 |
| `golang.org/x/crypto` v0.62.0 | v0.51.0 | 间接 |
| tusd v2.10.4 | v0.49.0 | 间接 |

Go 会在这些要求中取较高的一个，所以成品里只有一份。以实际构建的模块清单为准。

**人机验证（ADR 0011）**

| 组件 | 快照 | 许可证 | 已核实 | 没有核实 | 结论 |
|---|---|---|---|---|---|
| `@friendlycaptcha/sdk`（网页组件） | 1.1.5 | [MPL-2.0](https://raw.githubusercontent.com/FriendlyCaptcha/friendly-captcha-sdk/main/LICENSE) | 发布包内的许可证与仓库主分支逐字相同；包内其他文件没有“不兼容次级许可”的标记；登记信息中没有依赖，但 `polyfills.min.js` 等文件内含 `promis` 1.1.4（登记为 BSD，原文为 BSD 类），包内**没有附它的许可文本** | 服务条款对本产品是否合适（见下）；数据处理协议 | **须人工核对**：代码许可可用，服务条款没有核清 |
| `friendly-challenge`（旧版 v1 组件） | 0.9.20 | MIT | 间接依赖 `friendly-pow` 0.2.2 **没有登记许可，包内也没有许可证文件** | `friendly-pow` 的许可 | **不可用**，除非查明 `friendly-pow` 的许可。ADR 0011 用的是 v2，不需要它 |

自托管 Friendly Captcha 的网页组件属于随包分发，要按 MPL-2.0 提供该部分源码。服务端直接调用核对接口，不需要另外的 SDK。带 `promis` 的文件要另外附上它的许可文本。

[服务条款](https://friendlycaptcha.com/legal/terms/)（2024-04-24 生效，2026-12-26 查阅）中与本项目有关的几条，**只是摘录，没有作法律判断**：

- 授权只针对它发给客户的站点密钥，以及客户**自己拥有**的网站。用在第三方网站上，要先取得它的同意。因此每个部署者要用自己的账号和密钥，本项目不能提供共用的密钥。
- 客户要按要求写明它的名称并附链接。
- 不得用于关键基础设施。
- 各语言版本不一致时，以德文版为准。

**图形验证码生成库（ADR 0011 没有选定）**

规划和 ADR 都没有点名具体的库，下面四个只是常见的 Go 实现，**不构成推荐**。

| 组件 | 快照 | 代码许可 | 随包素材 | 间接依赖 | 结论 |
|---|---|---|---|---|---|
| `dchest/captcha` | v1.1.0 | [MIT](https://raw.githubusercontent.com/dchest/captcha/v1.1.0/LICENSE) | 不用字体文件；自带数字读音，**没有单独写来源** | 无 | 代码**允许**；读音**须人工核对** |
| `mojocn/base64Captcha` | v1.3.8 | [Apache-2.0](https://raw.githubusercontent.com/mojocn/base64Captcha/v1.3.8/LICENSE) | **默认把 10 个字体编入程序**，包内没有字体许可证。读了其中 9 个 TTF 自带的说明，有的写“保留所有权利”，有的写“免费但不得转售” | `golang/freetype`、`golang.org/x/image` | 照原样**不可用**：字体许可不明或限制商用 |
| `steambap/captcha` | v1.4.1 | [MIT](https://raw.githubusercontent.com/steambap/captcha/v1.4.1/LICENSE) | 编入 1 个字体，说明只写“free”，没有许可条款 | 同上 | 照原样**不可用**：字体许可不明 |
| `wenlng/go-captcha` | v2.0.5 | [Apache-2.0](https://raw.githubusercontent.com/wenlng/go-captcha/v2.0.5/LICENSE) | **本身不带字体文件**，字体和图片由使用者提供。作者另有素材包 `go-captcha-assets`，是单独的模块，没有核对 | 同上 | 代码**允许**；另选的素材和间接依赖**须人工核对** |

- `golang/freetype` 可以任选 [FreeType 许可或 GPL-2.0 以上](https://raw.githubusercontent.com/golang/freetype/e2365dfdc4a0/LICENSE)。属于“多许可任选”，要写明选哪一项，所以是**须人工核对**。
- 要用 `base64Captcha` 或 `steambap/captcha`，须换成许可明确的字体，并确认原来的字体**没有编入成品**。只在运行时改用别的字体不够，默认字体仍会留在程序里。

### 2.11 按版本矩阵补核

2026-12-27 补核版本矩阵 3.4 指出的缺项，以及 ADR 0006 点名、本表一直没有列的预览库。**判定规则没有改变，也没有选定任何组件。**

**地位**一栏分四种：“建议”是 ADR 提议采用，还没有签字；“备选”是 ADR 列出的第二选择；“例子”是规划只写了类别，这里举一个常见的；“点名”是规划写了名称。四种都**没有安装，也没有进入任何构建**。

#### 2.11.1 组件本身

许可证都取自该版本的原文。

| 组件 | 快照 | 地位 | 许可证 | 结合与分发 | 义务 | 结论 |
|---|---|---|---|---|---|---|
| go-mail（发邮件） | v0.8.2 | 建议（ADR 0018） | [MIT](https://raw.githubusercontent.com/wneessen/go-mail/v0.8.2/LICENSE)；`smtp` 目录是 [BSD-3-Clause](https://raw.githubusercontent.com/wneessen/go-mail/v0.8.2/smtp/LICENSE) | 链接，随包 | 两份声明都要附 | **允许** |
| client_golang（指标） | v1.25.0 | 例子 | [Apache-2.0](https://raw.githubusercontent.com/prometheus/client_golang/v1.25.0/LICENSE)；内含一份 BSD-3-Clause 代码 | 链接，随包 | 声明和 [`NOTICE`](https://raw.githubusercontent.com/prometheus/client_golang/v1.25.0/NOTICE) | **允许** |
| tern（数据库迁移） | v2.4.3 | 建议，只用 `migrate` 包（ADR 0003） | [MIT](https://raw.githubusercontent.com/jackc/tern/v2.4.3/LICENSE) | 链接，随包 | 声明 | **允许** |
| goose（数据库迁移） | v3.30.2 | 备选（ADR 0003） | [MIT](https://raw.githubusercontent.com/pressly/goose/v3.30.2/LICENSE) | 只当库链接，随包 | 声明 | 作库**允许**；命令行程序**须人工核对**，见 2.11.2 |
| Azure Blob 的 Go 库 | v1.8.4 | 例子，v1.1 用 | [MIT](https://raw.githubusercontent.com/Azure/azure-sdk-for-go/sdk/storage/azblob/v1.8.4/sdk/storage/azblob/LICENSE.txt) | 链接，随包 | 声明；`arrow-go` 另有 `NOTICE` | **允许** |
| Google Cloud Storage 的 Go 库 | v1.72.0 | 例子，v1.2 用 | [Apache-2.0](https://raw.githubusercontent.com/googleapis/google-cloud-go/storage/v1.72.0/LICENSE) | 链接，随包 | 声明；`grpc` 另有 `NOTICE` | **允许** |
| rclone | v1.76.1 | 点名，v1.1 用独立容器（ADR 0027） | [MIT](https://raw.githubusercontent.com/rclone/rclone/v1.76.1/COPYING) | 独立进程 | 见 2.11.4 | 本身**允许**；整包**须人工核对**；1.76.1 官方镜像**不可用** |
| i18next | 27.2.17 | 例子 | [MIT](https://raw.githubusercontent.com/i18next/i18next/v27.2.17/LICENSE)，没有依赖 | 打包进页面 | 声明 | **允许** |
| react-i18next | 18.0.5 | 例子 | [MIT](https://raw.githubusercontent.com/i18next/react-i18next/v18.0.5/LICENSE)；唯一的依赖 `html-parse-stringify` 4.0.1 也是 MIT，读过原文 | 打包进页面 | 声明 | **允许** |
| axe-core | 4.14.1 | 点名，只测试用 | [MPL-2.0](https://raw.githubusercontent.com/dequelabs/axe-core/v4.14.1/LICENSE)，没有不兼容标记；内含的 [MIT 和 ISC 代码](https://raw.githubusercontent.com/dequelabs/axe-core/v4.14.1/LICENSE-3RD-PARTY.txt)另有名单 | 不随包 | 随包时才有 | **允许** |
| Lighthouse | 13.9.1 | 点名，只测试用 | [Apache-2.0](https://raw.githubusercontent.com/GoogleChrome/lighthouse/v13.9.1/LICENSE) | 不随包 | 随包时才有 | 本身**允许**；间接依赖**须人工核对**，见 2.11.3 |
| OpenList、AList（WebDAV 测试对象，X-20） | v4.2.10、v3.70.0 | 例子，只测试用 | 都附 AGPL 第 3 版全文（[OpenList](https://raw.githubusercontent.com/OpenListTeam/OpenList/v4.2.10/LICENSE)、[AList](https://raw.githubusercontent.com/AlistGo/alist/v3.70.0/LICENSE)）；是否“或更新版本”没有核 | 测试机上单独运行 | 不随包 | 只记录，不归类 |

`axe-core` 和 Lighthouse 虽然不随包，但如果写进前端的锁定文件，P1 的构建检查就会查到它们和它们的依赖。放在哪里由编码方决定。

#### 2.11.2 Go 库会带入哪些模块

做法：按每个库自己的 `go.mod` 所写的版本，从源码的引用关系逐层推出会编入的模块，再取每个模块的许可原文，用程序与 SPDX 的标准正文比对。条件是 Linux x86-64、不用 cgo。**模块范围是推算的，没有编译过。**

| 库 | 按哪些包推算 | 带入的模块 | 许可 |
|---|---|---|---|
| pgx v5.14.1 | 根包、`pgxpool`、`pgconn`、`pgtype` | 5 | MIT 3、BSD-3 2 |
| go-mail | 根包 | 2 | BSD-3 2（`x/crypto`、`x/text`） |
| client_golang | `prometheus`、`promhttp` | 8 | Apache-2.0 3（都有 `NOTICE`）、BSD-3 3、MIT 2 |
| tern | `migrate` | 15 | MIT 10、BSD-3 4、Apache-2.0 1（`goutils`） |
| tern 命令行程序 | 根包 | 18 | MIT 11、BSD-3 5、Apache-2.0 2 |
| goose | 根包 | 3 | MIT 2、BSD-3 1 |
| Azure Blob | 根包 | 14 | MIT 5、BSD-3 5、Apache-2.0 2、BSD-2 1；`klauspost/compress` 含 Apache-2.0、MIT 和 BSD-3 三部分。`arrow-go` 的许可文件里另附 BSD-3 和 MIT 的部分 |
| Google Cloud Storage | 根包 | 45 | Apache-2.0 23、BSD-3 11、MIT 2；OpenTelemetry 的 9 个模块含 Apache-2.0 和 BSD-3 两部分 |

- 上表的模块全部属于 §1.3 的“允许”，没有 GPL、LGPL，也没有缺许可证的。**只在推算的范围内成立。**
- 几个库一起用时，同一模块取较高的版本。例如 tern 自己要求 pgx v5.10.0，项目用 v5.14.1 时成品里只有 v5.14.1。版本变了要重新核对。
- `go.mod` 里声明的比实际编入的多。例如 goose 声明了 89 个，包括多种数据库的驱动，只用根包时编入 3 个。反过来，多引用一个包就可能多带入模块，例如 Azure 改用微软账号认证时要另加 `azidentity`，没有核。
- goose 的命令行程序没有推算。【原文】它的源码默认引入 ClickHouse、SQL Server、MySQL、PostgreSQL、SQLite、Turso、Vertica、YDB 等驱动，可以用构建标签逐个去掉。这些驱动和它们的依赖都没有核，所以作库的结论不能用到命令行程序上。
- 比对结果：每份许可文件都含有完整的标准正文。多出来的只有版权行、Apache-2.0 的附录，以及 `arrow-go` 和 `klauspost/compress` 的分段说明；`arrow-go` 有一部分是带 LLVM 例外的 Apache-2.0。
- 只看了模块根目录和所用目录里的许可文件，没有逐个读源文件头。

#### 2.11.3 前端和测试工具

**ALTCHA 里的 Svelte**

| 问题 | 查到的 |
|---|---|
| 有没有编入 | 有。【实物】3.9.2 发布包的 `dist/main` 和 `dist/external` 里有 12 个脚本带 Svelte 运行时的代码 |
| 版本 | 脚本里只写了大版本 5。ALTCHA 仓库 3.9.2 标签的[锁定文件](https://raw.githubusercontent.com/altcha-org/altcha/v3.9.2/package-lock.json)是 5.60.2，【推断】发布包用的就是它 |
| 许可 | 【原文】[MIT](https://raw.githubusercontent.com/sveltejs/svelte/svelte@5.60.2/LICENSE.md) |
| 发布包有没有附 | **没有。** 包里只有 ALTCHA 自己的许可证，脚本里也没有 Svelte 的许可文本 |
| 结论 | **允许**。随包时要由我们自己补上 Svelte 的版权和许可文本 |

Svelte 自己还有 15 个直接依赖，其中有没有一起编入发布包，没有核。

**Lighthouse 的间接依赖**：按 2026-12-27 的版本范围，登记信息中查到 66 个：MIT 43、Apache-2.0 9、ISC 5、BSD-3 5、BSD-2 1、MPL-2.0 1（就是 `axe-core`）、BlueOak-1.0.0 1（`graceful-fs`）、“MIT 或 CC0-1.0”1（`type-fest`）。其中 `chromium-bidi` 再带入的 `mitt` 和 `zod`，按它写的版本范围会取到 3.0.1 和 4.6.7，读过原文，都是 MIT。除这两个和 `axe-core`、`graceful-fs` 外没有读原文，所以是**须人工核对**。

**文档预览用的库（ADR 0006）**：都是建议，都会打包进页面。

| 组件 | 快照 | 许可证（原文） | 结论 |
|---|---|---|---|
| markdown-it | 15.2.1 | [MIT](https://raw.githubusercontent.com/markdown-it/markdown-it/15.2.1/LICENSE) | 本身**允许** |
| 它的 6 个依赖：`argparse` 3.0.5、`entities` 8.1.0、`linkify-it` 6.1.2、`mdurl` 2.1.0、`punycode.js` 2.3.1、`uc.micro` 3.0.0 | 见左 | `argparse` 是 [PSF-2.0](https://raw.githubusercontent.com/nodeca/argparse/3.0.5/LICENSE)；`entities` 是 BSD-2；其余 4 个是 MIT | `argparse` **须人工核对**，见 §4.1；其余**允许** |
| DOMPurify | 3.5.2 | [Apache-2.0](https://raw.githubusercontent.com/cure53/DOMPurify/3.5.2/LICENSE) 或 [MPL-2.0](https://raw.githubusercontent.com/cure53/DOMPurify/3.5.2/LICENSE-MPL) 任选。另有一个可选依赖 `@types/trusted-types`，查到的 2.0.7 是 MIT，只有类型声明 | **须人工核对**：两种都在“允许”里，但按 §1.3 要写明选哪一种 |
| highlight.js | 11.13.0 | [BSD-3-Clause](https://raw.githubusercontent.com/highlightjs/highlight.js/11.13.0/LICENSE)，没有依赖 | **允许** |
| Papa Parse | 5.7.2 | [MIT](https://raw.githubusercontent.com/mholt/PapaParse/5.7.2/LICENSE)，没有依赖 | **允许** |

【实物】markdown-it 的发布包里，只有命令行程序引用了 `argparse`。【推断】只在页面里用时不会打包进去，仍要看实际产物。

#### 2.11.4 rclone：源码、程序和镜像分开看

| 形式 | 核对到哪一步 | 结论 |
|---|---|---|
| rclone 自己的源码 | 原文 MIT，另有几处内含代码是 MIT 或 BSD 类 | **允许** |
| 整个程序（官方预编译文件，或照原样自行编译） | `go.mod` 声明了 269 个模块，都取到了许可文件，但只按关键语句自动归类，特殊的几个才看过正文。**没有查预编译文件** | **须人工核对** |
| 1.76.1 官方容器镜像 | 查了公开的镜像信息和底层文件，**没有下载或解开镜像本身**，见下表 | **不可用**：底层含仅 GPL-2.0 的 BusyBox 等软件包 |

**官方镜像的依据**

| 步骤 | 查到的 |
|---|---|
| 构建文件 | [1.76.1 的 Dockerfile](https://raw.githubusercontent.com/rclone/rclone/v1.76.1/Dockerfile) 以 `alpine:latest` 为底，另装 `ca-certificates`、`fuse3`、`mailcap`、`tzdata`。`latest` 会变，只看这个文件不知道是哪一版 |
| 镜像信息 | [Docker Hub 上 1.76.1 的分层记录](https://hub.docker.com/v2/repositories/rclone/rclone/tags/1.76.1/images)写明，x86-64 镜像的第一层是 `alpine-minirootfs-3.25.0-x86_64.tar.gz` |
| 底层文件 | 【实物】[Alpine 官方的同名文件](https://dl-cdn.alpinelinux.org/alpine/v3.25/releases/x86_64/alpine-minirootfs-3.25.0-x86_64.tar.gz)与官方 SHA-256 一致。它的软件包记录里有 `busybox` 1.38.0-r9，登记为仅 GPL-2.0；`apk-tools`、`alpine-baselayout`、`scanelf` 也登记为仅 GPL-2.0 |
| 适用范围 | 只到 1.76.1 的 x86-64 镜像。【推断】镜像里仍保留这些包。其他架构、其他版本和另装的四个包都没有查 |

269 个模块的归类：

| 许可 | 个数 | 说明 |
|---|---|---|
| MIT、BSD、ISC、Apache-2.0，以及它们的组合 | 262 | 允许的类别。其中 18 个有 `NOTICE` |
| MPL-2.0 | 4 | `hashicorp` 的 4 个模块，没有不兼容标记 |
| LGPL-3.0 | 1 | `cloudsoda/sddl`。连接 SMB 用的库引用了它，会静态编入，随包时要提供源码，并让使用者能替换后重新编译 |
| CC0-1.0 | 1 | `zeebo/blake3`，见 §4.1 |
| 0BSD | 1 | `mikelolasagasti/xz`，见 §4.1 |

- 269 是**声明的数量**，包括测试和其他系统才用的，实际编入的会少一些。没有发现 GPL、AGPL 或缺许可证的模块，但这只是模块根目录的归类，不能代替对成品的核对。
- 如果 rclone 由使用者自备、不随项目分发，就与 Nginx 一样不在核查范围内。用哪种方式由 v1.1 的 ADR 决定，本文不代选。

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

默认构建不含 LZO。设置 `USE_LZO` 后会静态链接 [liblzo2（GPL-2.0 或更新版本）](https://www.oberhumer.com/opensource/lzo/)。与 Apache-2.0 代码组合时只能按 GPLv3 分发。本项目用不到 LZO，**建议不启用**。

**官方预编译文件**：2026-12-26 从 [v3.0.10 官方发布页](https://github.com/wal-g/wal-g/releases/tag/v3.0.10)下载了**两个**文件，只读取内容，**没有运行**。以下结论只适用于这两个文件。

| 证据 | PostgreSQL 版，Ubuntu 24.04，amd64 | PostgreSQL 版，Ubuntu 24.04，aarch64 |
|---|---|---|
| 压缩包 | `wal-g-pg-24.04-amd64.tar.gz` | `wal-g-pg-24.04-aarch64.tar.gz` |
| SHA-256 | `03ead332e08282be8e57dc10762fd2c418ba6a38262f6e3d096252ef45339fd5` | `b472c96cf4b34377bf45a7c2cc3bc7a60e8eef369c7e956786143bebd378ed0c` |
| 校验依据 | 与同一发布页的 `.sha256` 文件、GitHub 登记的文件摘要都一致 | 相同 |
| 程序内记录的源码提交 | `c4f30d45e0ff…`，就是 v3.0.10 标签所指的提交；另记有“源码有改动” | 相同 |
| 程序内记录的构建标签 | 含 `lzo`、`brotli`、`libsodium` | 相同 |
| 程序内记录的模块 | 含 `cyberdelia/lzo` v1.0.0，并有它的解压函数 | 相同 |
| 动态链接的库 | 只有 `libc` 和 `libm`，没有 `liblzo2` | `libc`、`libm` 和系统加载器，没有 `liblzo2` |

- 构建标签、模块记录和解压函数说明，**这两个文件含有 LZO 代码**。[发布流程](https://github.com/wal-g/wal-g/blob/v3.0.10/.github/workflows/release.yml)也设置了 `USE_LZO: 1`。
- 两个文件都没有动态链接 `liblzo2`，结合[编译脚本](https://github.com/wal-g/wal-g/blob/v3.0.10/Makefile)可以**推断**它是静态链接的。程序里没有找到 `liblzo2` 的版本号。
- 摘要一致只说明下载的就是官方发布的文件，不能证明它由哪份源码构建。校验文件和程序在同一个发布页，没有核对独立的签名。
- **没有核对**：20.04 和 22.04 的文件、其他数据库的版本、其他 WAL-G 版本，以及 `liblzo2` 的确切版本和对应源码。
- 按 §1.3，GPL 组件作为独立进程可以使用，但要提供完整的对应源码。两个文件分别记录了 141 和 140 个依赖模块，都没有逐个核对。所以这两个文件列为**须人工核对**，其他官方文件没有查过，同样不能入选。这与 ADR 0008“不选官方预编译文件”一致。
- 自行编译时，成品的构建标签里不能有 `lzo`，模块记录里不能有 `cyberdelia/lzo`。

## 4. 未决事项

1. **容器基础镜像**未定。§1.2 的门槛会排除含 BusyBox 的镜像，其他镜像须逐包核对。如果找不到合格的镜像，只能由项目方决定是否修改基线，本文不预设结果。
2. **FFmpeg 的来源和编译配置**未定：自行编译还是用发行版，是否需要 libx264。
3. **图片库**未定：Go 图像库还是 libvips，以及是否支持 HEIC。
4. **缓存**未定。只看许可，Valkey 最简单，Redis 8 须选定 AGPLv3，Redis 7.4 系列不可用。
5. **LibreOffice** 官方要求以安装目录内的 LICENSE 文件为准，内容随版本变化。本次没有安装包，未核对这份文件。
6. **间接依赖**只核对了 §2.10、§2.11 写明的部分。选型后须从实际构建生成完整清单。
7. **四种不在 §1.1 里的许可**怎样归类，见 §4.1。
8. **DOMPurify** 选 Apache-2.0 还是 MPL-2.0。
9. **rclone** 怎样提供：使用者自备，还是随项目分发。随项目分发时不能用官方镜像，整包也要先核清。
10. **仍未补核**：goose 的命令行程序、Svelte 自己的依赖、rclone 的预编译文件和镜像另装的包、Friendly Captcha 的数据处理协议，以及 §2.9 各类。

### 4.1 四种还没有归类的许可

都读了许可原文，并与 SPDX 的标准正文比对过。**现在仍按“须人工核对”处理。**

| 许可 | 出现在 | 与标准正文比对 | 原文的主要条件 |
|---|---|---|---|
| 0BSD | `tslib` 2.9.1（Radix、React Aria 的间接依赖）、rclone 的 `mikelolasagasti/xz` v1.0.1 | 只有版权行不同 | 可以随意使用、修改和分发，**没有要求附声明**；不提供担保 |
| BlueOak-1.0.0 | `graceful-fs` 4.2.12（Tailwind 4 插件和 Lighthouse 的间接依赖） | 相同 | 分发时要附许可文本或它的链接；接到违反这一条的书面通知后，30 天内改正可以保留许可；含专利授权 |
| PSF-2.0 | `argparse` 3.0.5（markdown-it 的依赖） | 相同 | 保留许可和版权声明；分发修改版时要简要说明改动；重大违约时许可自动终止 |
| CC0-1.0 | rclone 的 `zeebo/blake3` v0.2.4 | 只多开头一行说明 | 放弃版权；放弃无效时，改为无条件授权。**不授予专利权** |

官方怎么说：

| 许可 | OSI | GNU 或自由软件基金会 |
|---|---|---|
| 0BSD | [2015-10-14 批准](https://opensource.org/license/0bsd) | GNU 清单提到过它，但正文没有存下来，**未核** |
| BlueOak-1.0.0 | [2024-01-19 批准](https://opensource.org/license/blue-oak-model-license) | **未核** |
| PSF-2.0 | SPDX 登记为未经批准。OSI 批准的是包含它在内的整套 [Python-2.0](https://opensource.org/license/python-2-0)，那是另一个许可编号 | **未核** |
| CC0-1.0 | SPDX 登记为未经批准；[OSI 的问答](https://opensource.org/faq)写明目前不建议用它发布软件 | [GNU 清单](https://www.gnu.org/licenses/license-list.html#CC0)写明与 GPL 兼容，但因为不授予专利权，不建议用于软件 |

- **OSI 批准只说明它是开源许可，不说明与 AGPLv3 兼容。** SPDX 只登记了自由软件基金会对 CC0-1.0 的意见（属于自由许可），另外三种没有登记。没有登记不等于不兼容。
- “未核”是没有读到 GNU 的正文，不能写成“GNU 没有列出”。
- 官方意见和本项目的门槛是两件事。即使 GNU 说 CC0-1.0 兼容，它也不在 §1.3 的“允许”里，仍要由用户决定。
- 【推断】0BSD 的条件比 MIT 还少，BlueOak 的声明义务与 MIT 相近，看不出与 AGPLv3 冲突的条款。这是起草者读原文的看法，没有官方依据。
- 【提议】先读到 GNU 清单对 0BSD 的说明，再由用户决定是否把 0BSD 和 BlueOak-1.0.0 列入“允许”，条件是随包附许可文本。另外两种等确定会进入成品时再定。**这会改变 §1.3 的规则，本文没有改，也不代为决定。**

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
- **GNU 的 21 个链接**（不算 §4.1 的 CC0 条目）去掉重复后是 3 个页面，各核对到哪一步见本节末尾的表。
- MPL-2.0 和 Apache-2.0 另外读了 Mozilla 和 Apache 的官方页面，与 GNU 的说法一致。其他条目没有找到能代替 GNU 说明的官方页面。
- 官方仓库的 `LICENSE` 与 GNU 的 AGPLv3 文本只有末尾“如何应用”一段的换行位置不同，条款一致。
- 表中 npm 包的版本来自 npm 官方登记信息，lightningcss 的许可也只看了登记信息，没有读原文。
- §2.11 的 Go 模块取自 Go 官方模块代理，前端包取自 npm 官方登记处，都只在内存中解包读取。组件本身的许可文件与仓库对应标签里的逐字相同。
- §2.10 中只有“登记”的包，没有下载。标“实物”或“原文”的，以及 §3.4 的两个文件，只解包读取，没有安装、编译或运行。

GNU 页面的核对范围：

| 页面 | 锚点 | 正文 | 2026-12-27 复查 |
|---|---|---|---|
| 许可清单（更新于 2026-04-22） | 15 个，2026-12-26 取回时都在 | 当天读过各条目的开头部分，支持 §1.1 的说法 | 有一次打得开，但没有保存正文，之后都超时。**没有重新核对** |
| FAQ（更新于 2026-01-13） | 5 个，2026-12-26 取回时都在 | 当天读过各条目的开头部分，以及兼容表中 GPL 和 LGPL 的各行，支持 §1 的说法 | 超时，**没有重新核对** |
| AGPLv3 全文 | 没有用锚点 | 第 5 条末段和第 13 条 | 原链接超时；从 GNU 的[下载站](https://ftp.gnu.org/gnu/Licenses/agpl-3.0.txt)重新读到，与 2026-12-26 取回的完全相同 |

## 7. 修订记录

- 2026-12-26 第 1、2 稿：判定规则和已点名候选的核查。
- 2026-12-26 第 3 稿：新增 §2.10，补核 Base UI 及备选、`golang.org/x/sys`、Friendly Captcha 网页组件和图形验证码生成库；§3.4 补上 WAL-G 官方预编译文件含 LZO 的证据。
- 2026-12-26 第 4 稿：分开写许可证原文、登记信息、服务条款和实物四种证据；写明同级依赖和可选依赖没有计入；补 Friendly Captcha 服务条款摘录；写明 `go-captcha` 本身不带字体；§3.4 补上两个文件的来源、完整摘要和源码提交，并限定结论范围。各稿都没有改变判定规则。
- 2026-12-27 第 5 稿：新增 §2.11，补核版本矩阵 3.4 的缺项（go-mail、client_golang、tern、goose、i18next、react-i18next、axe-core、Lighthouse、Svelte、rclone、Azure 和 Google 的存储库）和 ADR 0006 的预览库；pgx 加上 v5.14.1，v5.11.0 保留作历史快照；hash-wasm 改为按版本核对；新增 §4.1，列出 0BSD、BlueOak-1.0.0、PSF-2.0、CC0-1.0 的原文条件，仍不归类；复核时补上 GNU 各链接的核对范围、四种许可的官方意见，以及 rclone 1.76.1 官方镜像的底层版本；更新 §2.9 和 §4。没有改变判定规则，没有选定组件，没有安装、编译或运行。
