<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# 版本矩阵与外部资料核对（P0 第 3 步）

| 项目 | 内容 |
|---|---|
| 状态 | **草案第 8 稿，待审。** 编码方的独立评审还没有结果，用户没有签字 |
| 核对日期 | 2026-12-27（UTC）。版本号是这一天查到的，之后会变 |
| 起草 | Claude Opus 5.6（文档与主审） |
| 依据 | 《开发规划》v0.29 §0.1 的 D68、§1.1.1、§1.2、§2、§6 P0 第 3 步；《需求基线》B1.20 的 SEC-03、OBS-03、NFR-A11Y-01、NFR-COMP-07、X-18；[依赖许可清单](dependency-licenses.md)第 5 稿；ADR 0001 至 0027 |
| 做法 | 只读公开资料。没有安装、没有接入任何服务、没有注册或登录、没有运行测试 |

## 1. 先看结论

1. **没有任何版本因为本文而被选定。** 仓库里真正写下的版本只有 `go.mod` 的 Go 1.27.5，没有第三方依赖。其余都是候选。
2. **pgx 的建议下限已经更新，还没有签字**：2026-12-26 出了 v5.14.1，修复一个 SQL 注入问题，只在非默认的用法下触发。[ADR 0003](adr/0003-database-access.md) 现行第 4 稿的建议下限是 v5.14.1（第 3 稿起由 v5.14.0 改来）。许可清单第 5 稿也已加上 v5.14.1，v5.11.0 只留作历史快照（3.2）。
3. §1.1.1 的 28 条都读到了官方正文：22 条读完规划所列的网页，5 条的网页只是首页或目录、改读了子页，1 条用替代页。对照规划要的要点，**23 条有了答案，3 条只答了一部分（V6、D2、D4），2 条还缺（L1、L4）**（6.4、6.5）。
4. **28 条都没有做接口实测，也没有一条由用户接受风险。** §1.2 的 15 条里还有多条缺实测。所以 P0 第 3 步**还没有达到验收条件**。
5. 读正文时发现规划有 8 处写法需要更正或补充，另有 5 处可以补上原来“未核实”的内容（第 7 节）。8 处中的 V11 已在规划 v0.29 更正，其余 7 处还没有改。
6. **钉钉的网站登录默认只能给本组织成员用**，官方写明不能申请放开。这影响第二批渠道怎样向用户说明（6.1.2）。
7. §1.2 第 7、8、10 条各补了一项资料：WCAG 2.2 的 A 和 AA 条款、CSP 中与资源加载有关的条文、Prometheus 的指标格式（5.3 至 5.5）。**补的只是资料，产品一项都没有测，三条仍是“部分”。**

## 2. 用词

### 2.1 版本的四种状态

| 用词 | 意思 | 现在有多少 |
|---|---|---|
| 稳定版 | 官网当天标为正式发布的最新版本 | 见第 4 节 |
| 候选 | ADR 或许可清单提到过，供选择 | 大多数 |
| 已选 | 对应 ADR 已签字，版本写进锁定文件 | **0 个**。已发布的 27 份 ADR 都还没有签字 |
| 已验证 | 用这个版本在本项目里做过规定的测试并通过 | **0 个**。P0 试验用过 Go 1.27.5 和 FFmpeg 8.0.1，只说明试验用的是它们 |

**最新不等于批准升级。** 换版本要重新看许可、更新说明和测试结果。

### 2.2 资料核对的三件事

三件事互相不能代替，本文分开写。

| 用词 | 意思 |
|---|---|
| 正文已读 | 打开官方页面，从头读到尾。只说明“官方是这样写的”。搜索摘要、SDK 源码、网页能打开，**都不算** |
| 实测 | 用测试账号或测试机验证过实际行为。**本文全部未做** |
| 接受风险 | 用户明确同意带着缺口继续，并写进发布说明（X-18）。**本文没有代签** |

读的是哪一种页面，分四档：

| 用词 | 意思 |
|---|---|
| 全文 | 规划所列的网页本身读完。换了网址、换了语言或用官方文本版的同一页，也算 |
| 部分 | 规划所列的网页只是首页或目录，正文来自其中几个子页，没有读全站 |
| 替代 | 规划所列的网页读不到，改读另一个官方页面 |
| 未读 | 没有读到任何官方正文 |

上面四档只说规划所列的那个网页。为补缺口另读的页面，在 6.5 里逐页写明读的是“全文”还是“相关段落”。

规划要求最后标成“全文已核”“实测通过”或“已接受风险”。本文的“正文已读”只是给复核人的依据，是否改成“全文已核”由复核人决定。

证据标记：【官方】官方文档；【源码】官方源码；【计算】按数字算出；【推断】没有直接证据；【提议】等待批准。

## 3. 与 ADR、许可清单的差异

### 3.1 建议先处理

| # | 组件 | 现在的写法 | 当天情况 | 建议 |
|---|---|---|---|---|
| 1 | pgx | ADR 0003 第 4 稿建议 v5.14.1 起（第 3 稿起改为这一版，第 2 稿是 v5.14.0）；许可清单第 5 稿列了 v5.14.1，另留 v5.11.0 作历史快照 | v5.14.1（2026-12-26），修复一个中危问题，见 3.2 | 【提议】下限用 v5.14.1。ADR 0003 和许可清单都已改，等评审和用户确认（VM-01） |
| 2 | FFmpeg | 试验用 8.0.1 | 同一系列已到 8.0.4，最新是 9.1 | 选版本时不要直接沿用 8.0.1。换版本后，临时文件试验要按新版本重做 |
| 3 | 分享密码的 argon2id 参数 | 基线写 16 MiB、2 次，P0 定 | **没有落入 OWASP 五组最低组合中的任何一组**，见 3.3 | 【提议】在两个达标的组合里选一个，P0 实测后定（VM-04） |

### 3.2 pgx：三个版本不要混淆

| 说法 | 版本 | 含义 | 已公布的公告中，影响它的有几条 |
|---|---|---|---|
| 已安装 | **没有** | `go.mod` 没有任何第三方依赖，代码也没有引用 pgx | 不适用 |
| 许可清单的历史快照 | v5.11.0 | 许可清单第 4 稿及以前只核过这一版。第 5 稿保留它作记录，写明不建议使用 | 7 条，其中 3 条高危 |
| 原来的建议下限（ADR 0003 第 2 稿） | v5.14.0 | 已由第 3 稿替换，只作历史记录 | 1 条，就是下面这条 |
| 现在的建议下限（ADR 0003 第 4 稿） | v5.14.1 | 也是当天的稳定版。许可清单第 5 稿已核这一版的许可。提议，没有签字 | 当天的维护方公告页上没有 |

| 项目 | [GHSA-m6r9-8553-h4xj](https://github.com/jackc/pgx/security/advisories/GHSA-m6r9-8553-h4xj) 【官方】 |
|---|---|
| 公布时间 | 2026-12-26，中危。当天没有 CVE 编号 |
| 影响版本 | pgx v5 早于 5.14.1 |
| 触发条件 | 使用**非默认的简单协议**；SQL 里有 `E''` 字符串，换行后接着另一段字符串，参数占位符在后一段里；参数由攻击者控制 |
| 不受影响 | 扩展协议的各种方式。pgx 默认就用扩展协议 |
| 对本项目 | ADR 0003 已规定不启用简单协议，所以【推断】按设计不会触发。仍建议升级，不靠一条约定来防 |

- 【官方】v5.14.0 和 v5.14.1 的 `go.mod` 与许可证文件完全相同，所以换到 v5.14.1 不增加依赖，也不改变许可结论。
- **漏洞库和维护方的公告页都要查。** 2026-12-27 04:30（UTC）按公告编号查了一次 Go 漏洞库索引，影响 v5.11.0 的 7 条都没有查到。但索引自己写的最后更新时间是 2026-12-16，其中 4 条在那之后才公布，所以查不到不能说明漏洞库不收录。另外 3 条更早公布，也没有查到，原因不明。没有运行 `govulncheck`。逐条情况见 ADR 0003 的 9.2。
- 来源：[安全公告](https://github.com/jackc/pgx/security/advisories)、[更新记录](https://github.com/jackc/pgx/blob/v5.14.1/CHANGELOG.md)、Go 漏洞库的[索引](https://vuln.go.dev/index/vulns.json)和[更新时间](https://vuln.go.dev/index/db.json)、[ADR 0003](adr/0003-database-access.md)。

### 3.3 分享密码：和 OWASP 的五组逐一比

【官方】OWASP 列出五组最低组合，并说明它们的防护强度相当，并行度都是 1。

| 内存 | 次数 | 分享密码 16 MiB、2 次 | 登录密码 64 MiB、3 次、并行 1 |
|---|---|---|---|
| 46 MiB | 1 | 内存不够 | 达到 |
| 19 MiB | 2 | **内存不够，差 3 MiB** | 达到 |
| 12 MiB | 3 | **次数不够，差 1 次** | 达到 |
| 9 MiB | 4 | 次数不够 | 次数不够 |
| 7 MiB | 5 | 次数不够 | 次数不够 |
| **结论** | | **一组都没有达到** | 达到三组，满足任意一组即可 |

【提议】两种改法都达标，由用户在实测后选：

- 19 MiB、2 次、并行 1：正好等于官方的一组。
- 16 MiB、3 次、并行 1：内存不变，高于 12 MiB、3 次那一组。

基线没有写分享密码的并行度，也要补上。

### 3.4 其他差异

| 组件 | 差异 | 处理 |
|---|---|---|
| pgBackRest 2.60.2 | 【官方】发布说明只写到支持 PostgreSQL 19 的测试版和候选版 | ADR 0025 已写明，等新版或做 RT-01 |
| WAL-G v3.0.10 | PostgreSQL 19 的测试只在预发布版 v3.0.11 | 同上 |
| go-smb2 v1.1.0 | 2022-03 以后没有新版 | 维护状态存疑，X-21 测试时重点看 |
| tus-js-client 4.3.1 | 2025-01 以后没有新稳定版，5.0 仍是预发布 | 可以作候选，关注 5.0 |
| Redis 7.2 | 许可清单写“是否仍有安全维护未核对” | 【官方】维护到 2029-12-01。所选修订版的许可仍要看原文 |
| Redis 8.4、8.6、8.0 | 【官方】已过停止维护日期 | 不作候选 |
| LibreOffice 26.2 | 已停止维护 | 与 ADR 0006 选 26.8 一致 |
| `aws-sdk-go-v2` | 清单写发布批次 release-2026-12-23；Go 模块核心包是 v1.51.2，S3 包是 v1.119.3 | 写法不同，不矛盾。锁定时以 `go.mod` 为准 |
| go-mail、client_golang、tern、goose、i18next、react-i18next、axe-core、Lighthouse、Svelte、rclone、Azure 和 Google 的存储库 | 许可清单第 4 稿没有条目，第 5 稿已在 2.11 补上 | 都没有选定，也没有安装。仍没有核清的：goose 的命令行程序、Lighthouse 的大部分间接依赖、Svelte 自己的依赖、rclone 的整个程序和官方镜像里另装的包。核清前不能入选（SEC-10） |

## 4. 版本总表

“项目现状”写“未定”的，表示仓库里没有锁定。许可一栏的“允许”取自许可清单，只就许可而言。

### 4.1 语言和后端库

平台都是 Linux x86-64。各库当天没有公布固定的支持期限，除非另写。

| 组件 | 项目现状 | ADR 或清单 | 当天稳定版 | 要求的 Go | 许可和限制 | 状态 | 来源 |
|---|---|---|---|---|---|---|---|
| Go | `go.mod` 写 1.27.5 | 1.27.5 | 1.27.5（12-08）；1.26.12 | — | 允许。【官方】每个大版本维护到又出两个更新的大版本为止 | 试验在用 | [发布说明](https://go.dev/doc/devel/release) |
| 路由 | 未定 | 标准库 `ServeMux`，备选 chi v5.5.0 | chi v5.5.0（10-14） | 1.24 | 允许 | 候选（0002） | [chi](https://pkg.go.dev/github.com/go-chi/chi/v5) |
| pgx | 未定 | 0003 建议 v5.14.1；清单列 v5.14.1，另有 v5.11.0 历史快照 | **v5.14.1（12-26）** | 1.25 | 允许。带入的 5 个模块也允许，范围是按源码推算的。v5.14.0 起支持 PostgreSQL 19，不再支持 14 | 候选（0003） | [pgx](https://pkg.go.dev/github.com/jackc/pgx/v5) |
| sqlc | 未定 | v1.32.0 | v1.32.0（12-23） | 开发工具 | 允许 | 候选（0003） | [sqlc](https://github.com/sqlc-dev/sqlc/releases) |
| tern（数据库迁移） | 未定 | v2.4.3；备选 goose v3.30.2 | v2.4.3（08-23） | 1.25 | 允许。goose 只当库用时允许，命令行程序须人工核对 | 候选（0003） | [tern](https://github.com/jackc/tern) |
| tusd（作库） | 未定 | v2.10.4 | v2.10.4（11-26） | 1.26.11 | 允许。协议版本是 tus 1.0.0 | 候选（0005） | [tusd](https://pkg.go.dev/github.com/tus/tusd/v2)、[协议](https://tus.io/protocols/resumable-upload) |
| `x/crypto` | 未定 | v0.62.0 | v0.62.0（12-15） | 1.26 | 允许 | 候选 | [模块](https://pkg.go.dev/golang.org/x/crypto) |
| `x/sys` | 未定 | v0.51.0 | v0.51.0（12-02） | 1.26 | 允许 | 候选（0004） | [模块](https://pkg.go.dev/golang.org/x/sys) |
| `x/oauth2` | 未定 | v0.38.0 | v0.38.0（11-06） | 1.26 | 允许 | 候选（0017） | [模块](https://pkg.go.dev/golang.org/x/oauth2) |
| go-oidc | 未定 | v3.22.0 | v3.22.0（12-03） | 1.25 | 允许 | 候选（0017） | [模块](https://pkg.go.dev/github.com/coreos/go-oidc/v3) |
| go-mail | 未定 | v0.8.2 | v0.8.2（11-08） | 1.26.10 | 允许 | 候选（0018） | [模块](https://pkg.go.dev/github.com/wneessen/go-mail) |
| ALTCHA Go 库 | 未定 | v2.5.0 | v2.5.0（11-17） | 1.25 | 允许。v2.0.0 至 v2.3.0 已撤回，不能用 | 候选（0011） | [模块](https://pkg.go.dev/github.com/altcha-org/altcha-lib-go/v2) |
| client_golang（指标） | 未定 | 清单举例 v1.25.0 | v1.25.0（10-08） | 1.26 | 允许 | 只是一例，未选 | [模块](https://pkg.go.dev/github.com/prometheus/client_golang) |
| pkg/sftp | 未定 | v1.13.13 | v1.13.13（11-24） | 1.25 | 允许 | 候选 | [模块](https://pkg.go.dev/github.com/pkg/sftp) |
| go-smb2 | 未定 | v1.1.0 | v1.1.0（2022-03-12） | 1.12 | 允许。维护状态存疑 | 候选 | [模块](https://pkg.go.dev/github.com/hirochachacha/go-smb2) |
| gowebdav | 未定 | v0.13.0 | v0.13.0（07-09） | 1.17 | 允许 | 候选 | [模块](https://pkg.go.dev/github.com/studio-b12/gowebdav) |
| minio-go | 未定 | v7.4.1 | v7.4.1（10-12） | 1.26 | 允许 | 候选，与下一行二选一 | [模块](https://pkg.go.dev/github.com/minio/minio-go/v7) |
| aws-sdk-go-v2 | 未定 | 见 3.4 | 核心 v1.51.2；S3 v1.119.3（12-22） | 1.25 | 允许 | 候选 | [模块](https://pkg.go.dev/github.com/aws/aws-sdk-go-v2) |
| govips | 未定 | v2.20.0 | v2.20.0（10-16） | 1.25 | 允许，需要 libvips | 候选 | [模块](https://pkg.go.dev/github.com/davidbyttow/govips/v2) |
| `x/image` | 未定 | v0.49.0 | v0.49.0（12-09） | 1.26 | 允许 | 候选 | [模块](https://pkg.go.dev/golang.org/x/image) |

【计算】这些库里要求最高的是 tusd 的 1.26.11，Go 1.27.5 都满足。**这只说明能满足声明的最低版本，没有编译过。**

没有具体候选的类别见 4.8。

### 4.2 数据库、缓存和备份

| 组件 | 项目现状 | ADR 或清单 | 当天稳定版 | 支持期限（官方） | 兼容和许可 | 状态 | 来源 |
|---|---|---|---|---|---|---|---|
| PostgreSQL | 未定 | 19.0 | 19.0；18.7；17.12；16.16；15.20 | 19 到 2031-11-19；18 到 2030-11-14；14 已于 2026-11-12 停止 | 允许。备份工具对 19 的支持见 3.4 | 候选 | [支持政策](https://www.postgresql.org/support/versioning/) |
| Valkey | 未定 | 9.2.2 | 9.2.2；9.1.5；9.0.9 | 9.2：一般维护到 2029-11-19，安全修复到 2031-11-19 | 允许 | 候选 | [版本政策](https://valkey.io/topics/releases/) |
| Redis | 未定 | 7.4 不可用；8 须选 AGPLv3 | 8.12.2；8.10.5；8.8.6 | 8.2 到 2030-09-01；7.2 到 2029-12-01；8.12 未公布 | 7.4 **不可用**；8 起须人工核对 | 候选 | [版本政策](https://redis.io/docs/latest/operate/oss_and_stack/install/version-mgmt/) |
| pgBackRest | 未定 | 2.60.2 | 2.60.2（12-21） | 没有写固定期限。支持 10 个 PostgreSQL 大版本 | 允许。19 见 3.4 | 候选（0008、0025） | [发布说明](https://pgbackrest.org/release.html) |
| WAL-G | 未定 | v3.0.10 | v3.0.10（11-17） | 没有查到 | 官方预编译文件含 LZO，须自行编译 | 备选 | [发布页](https://github.com/wal-g/wal-g/releases) |

只看支持期限和许可，Valkey 9.2 最省事。选哪个仍由 ADR 和用户决定。

### 4.3 媒体和文档

| 组件 | 项目现状 | ADR 或清单 | 当天稳定版 | 支持期限 | 兼容和许可 | 状态 | 来源 |
|---|---|---|---|---|---|---|---|
| FFmpeg | 试验用 8.0.1 | 8.0.1 | 9.1（11-20）；9.0.3；8.1.4；8.0.4（12-01） | 没有写固定期限 | 许可由编译选项决定，**须人工核对** | 未定 | [下载页](https://ffmpeg.org/download.html) |
| LibreOffice | 未定 | 下限 26.8.4 | 26.8.4 | 【官方】一个系列大约维护 9 个月，最后一次更新后 1 个月停止。26.8 的官方停止日期没有读到；第三方网站写 2027-06-13，仅供参考 | 主体允许，整包须人工核对。约每半年要换系列 | 候选（0006） | [下载页](https://www.libreoffice.org/download/download-libreoffice/) |
| PDF.js | 未定 | 6.5.438 | 6.5.438（11-01） | 没有写固定期限 | 允许，要去掉 4 个 Liberation 字体。构建要 Node 22.13 以上或 24 以上 | 候选（0006） | [npm](https://registry.npmjs.org/pdfjs-dist/6.5.438) |
| libvips | 未定 | 8.19.0 | 8.19.0（11-30）；8.18.8 | 没有查到 | 库允许，整套构建须人工核对 | 候选 | [发布页](https://github.com/libvips/libvips/releases) |
| libheif、libde265 | 未定 | 1.23.7、1.1.3 | 1.23.7（10-26）、1.1.3（09-14） | 没有查到 | 允许，编解码插件另查 | 候选 | [libheif](https://github.com/strukturag/libheif/releases)、[libde265](https://github.com/strukturag/libde265/releases) |

### 4.4 前端

浏览器范围是 BD-24：Chrome、Edge、Firefox、Safari 最近 2 个大版本，iOS Safari 16 以上，Android Chrome 最近 2 个大版本，微信内置浏览器（部分功能）。

| 组件 | 项目现状 | ADR 或清单 | 当天稳定版 | 兼容 | 许可 | 状态 | 来源 |
|---|---|---|---|---|---|---|---|
| Node.js（只构建用） | 未定 | 未提 | 26.15.1 和 24.24.0 都是 LTS | 【官方】生产用途只应使用 LTS。20 和 25 已停止维护 | 不随包 | 未定 | [版本页](https://nodejs.org/en/about/previous-releases) |
| TypeScript | 未定 | 7.1.2 | 7.1.2（12-17） | 没有实际构建过 | 允许 | 候选 | [npm](https://registry.npmjs.org/typescript/7.1.2) |
| React | 未定 | 19.3.1 | 19.3.1（10-14） | 官网当前文档对应 19.3 | 允许 | 候选（0012） | [版本页](https://react.dev/versions) |
| Vite | 未定 | 8.4.6 | 8.4.6（12-24） | Node 20.19 以上或 22.12 以上。【官方】8.4 正常更新；7.3、8.3 只收重要修复 | 允许 | 候选 | [支持政策](https://vite.dev/releases) |
| Tailwind CSS | 未定 | 先验证 3.4.19，4 作对照 | 4.3.5（11-06）；3.4.19 是 v3 长期维护版 | v4 要 Safari 16.4 以上，与 iOS 16.0 冲突（UQ-02） | 本体允许，构建依赖须人工核对 | 候选（0012） | [v4](https://tailwindcss.com/docs/compatibility)、[v3](https://v3.tailwindcss.com/docs/browser-support) |
| Base UI | 未定 | 1.10.0 | 1.10.0（12-18） | 同样要求 16.4 以上（0012） | 允许 | 候选（0012） | [npm](https://registry.npmjs.org/@base-ui/react/1.10.0) |
| Radix、React Aria | 未定 | 1.10.0、1.23.0 | 1.10.0（12-25）、1.23.0（12-02） | 见 0012 | 间接依赖须人工核对 | 备选 | [Radix](https://registry.npmjs.org/radix-ui/1.10.0)、[React Aria](https://registry.npmjs.org/react-aria-components/1.23.0) |
| TanStack Query、Virtual | 未定 | 5.108.10、3.15.4 | 5.108.10（12-25）、3.15.4（12-18） | 没有实测 | 允许 | 候选 | [Query](https://registry.npmjs.org/@tanstack/react-query/5.108.10)、[Virtual](https://registry.npmjs.org/@tanstack/react-virtual/3.15.4) |
| tus-js-client | 未定 | 4.3.1 | 4.3.1（2025-01-16） | 见 3.4 | 允许 | 候选 | [npm](https://registry.npmjs.org/tus-js-client/4.3.1) |
| hls.js | 未定 | 1.7.5 | 1.7.5（12-08） | 【官方】iPhone 上 **iOS 17.1 起**才支持，见 4.4.1 | 允许 | 候选 | [说明](https://github.com/video-dev/hls.js/blob/v1.7.5/README.md) |
| lucide-react | 未定 | 1.96.0 | 1.96.0（12-23） | — | 允许 | 候选（0012） | [npm](https://registry.npmjs.org/lucide-react/1.96.0) |
| ALTCHA 网页组件 | 未定 | 3.9.2 | 3.9.2（12-23） | 自带 Svelte 运行时 | 允许。Svelte 是 MIT，但发布包没有附它的许可文本，随包时要自己补上 | 候选（0011） | [npm](https://registry.npmjs.org/altcha/3.9.2) |
| Friendly Captcha SDK | 未定 | 1.1.5 | 1.1.5（11-11） | — | MPL-2.0，服务条款须人工核对 | 候选（0011） | [npm](https://registry.npmjs.org/@friendlycaptcha/sdk/1.1.5) |
| i18next、react-i18next | 未定 | 清单举例 27.2.17、18.0.5 | 27.2.17（12-25）、18.0.5 | 要 Node 22 以上 | 允许 | 只是一例，未选 | [i18next](https://registry.npmjs.org/i18next/27.2.17) |
| axe-core、Lighthouse（只测试用） | 未定 | 清单列 4.14.1、13.9.1 | 4.14.1（11-16）、13.9.1（12-19） | Lighthouse 要 Node 22.19 以上 | 本身都允许；Lighthouse 的间接依赖须人工核对 | 规划点名，未选 | [axe](https://registry.npmjs.org/axe-core/4.14.1)、[Lighthouse](https://registry.npmjs.org/lighthouse/13.9.1) |

【计算】Node 24 和 26 都满足上表全部声明的最低要求。用哪一个由编码方提出。

#### 4.4.1 iPhone 上的 HLS 播放

| 设备 | hls.js 1.7.5 【官方】 | 系统自带播放 【官方】 |
|---|---|---|
| iPhone，iOS 17.1 及以上 | 支持（用 Managed Media Source） | 支持 |
| iPhone，**iOS 16.0 至 17.0** | **不支持** | 支持，用普通的视频标签播放 |
| iPad，iPadOS 13 及以上 | 支持 | 支持 |

所以 hls.js 的缺口只在 iPhone 的 iOS 16.0 至 17.0，这些版本要改用系统自带播放。仍要实测的有两点：

- 自带播放能不能播本项目生成的分段。
- 【推断】自带播放时，页面脚本管不到每个分段的请求。MED-05 要求播放地址 10 分钟到期并自动续签，**这种情况下怎样续签还没有方案**。

来源：[hls.js 说明](https://github.com/video-dev/hls.js/blob/v1.7.5/README.md)、[WebKit 说明](https://webkit.org/blog/14735/webkit-features-in-safari-17-1/)、[Apple 的 HLS 概述](https://developer.apple.com/library/archive/documentation/NetworkingInternet/Conceptual/StreamingMediaGuide/Introduction/Introduction.html)（旧文档存档）。

### 4.5 部署环境

| 组件 | 项目现状 | ADR | 当天稳定版 | 支持期限（官方） | 说明 | 状态 | 来源 |
|---|---|---|---|---|---|---|---|
| Docker Engine | 未定 | 28.0.0 以前有端口暴露问题（0009） | 29.10.2（12-10） | 29 系列维护到 30 系列发布之后，没有给日期；**28、27、26 系列已不维护** | 见 4.6 | 待定下限 | [分支政策](https://github.com/moby/moby/blob/master/project/BRANCHES-AND-TAGS.md) |
| Docker Compose | 未定 | 0026 读的是 v5.8.1 | v5.8.1（11-27） | 没有查到 | 见 4.6 | 待定下限 | [发布页](https://github.com/docker/compose/releases) |
| 宿主机系统 | 未定 | 没有指定 | Debian 13.8；Ubuntu 26.04 LTS、24.04 LTS | Debian 13 到 2028-08-09，LTS 到 2030-06-30；Ubuntu 26.04 标准支持到 2031-05，24.04 到 2029-05 | 都在 Docker 官方支持名单里 | 未定 | [Debian](https://www.debian.org/releases/)、[Docker 在 Debian](https://docs.docker.com/engine/install/debian/)、[Docker 在 Ubuntu](https://docs.docker.com/engine/install/ubuntu/) |
| 容器基础镜像 | 未定 | 没有候选 | — | — | 含 BusyBox 的镜像不可用（许可清单 2.9） | 未定 | — |
| Nginx | 使用者自备 | 1.30.9 | 稳定 1.30.9；主线 1.31.11 | 没有写固定期限 | 1.29.7 起代理默认用 HTTP/1.1 | 候选（PQ-09） | [下载页](https://nginx.org/en/download.html) |
| Apache httpd | 使用者自备 | 2.4.72 | 2.4.72（12-09） | 2.2 已停止，2.4 是当前系列 | — | 候选（PQ-09） | [官网](https://httpd.apache.org/) |
| Caddy | 使用者自备 | 2.11.9 | 2.11.9（11-05） | 没有查到 | — | 候选（PQ-09） | [发布页](https://github.com/caddyserver/caddy/releases) |
| Prometheus 服务端 | 不随包提供 | 没有提 | 3.17.0（12-11）；3.13.7 | 3.13 是长期支持版，到 2027-07-31 | 使用者自备，本项目只提供指标 | 不适用 | [支持政策](https://prometheus.io/docs/introduction/release-cycle/) |

### 4.6 Docker 和 Compose 的最低版本（提议）

NFR-COMP-07 要求由本矩阵确定最低版本。**下面只是提议，等用户批准。**

| 项目 | 提议 | 依据 | 还缺什么 |
|---|---|---|---|
| Docker Engine | 29 系列；安装时用该系列当天的最新修订 | 【源码】28.0.0 以前，绑定到 `127.0.0.1` 的端口仍可能被同网段主机访问（ADR 0009）。【官方】28 系列已不维护 | 没有在任何版本上安装过 |
| Compose | v5.8.1 或更新 | 只读过这一版的源码（ADR 0026） | 更早的版本能不能用，没有核 |
| Linux 内核 | 5.12 或更新 | 【官方】只读挂载要连同里面的子挂载一起只读，需要 5.12 | Debian 13 和 Ubuntu 24.04 的内核实测 |

**基线的“Compose v2”要澄清（VM-03）。** [官方说明](https://docs.docker.com/compose/intro/history/)是这样写的：

| 名称 | 【官方】含义 |
|---|---|
| Compose v2 | 2020 年公布，用 `docker compose` 调用。最后一个 2.x 版本是 v2.40.3（2025-10-30） |
| Compose v5 | 2025 年发布，功能与 v2 相同，主要多了供程序调用的接口。跳过 v3、v4，是为了不和旧的**文件格式** 2.x、3.x 混淆 |
| 现在支持的命令行版本 | v2 和 v5 |

所以基线的写法没有错，但 2.x 已经一年多没有新版。【提议】基线改为“`docker compose` 插件，最低版本见版本矩阵”。

### 4.7 只在测试机使用的工具

strace 7.4、bpftrace 0.27.1、audit 4.2.2、fio 3.43 都与许可清单一致，当天没有更新的稳定版。fio 仅 GPL-2.0，**不能进镜像**。WebDAV 测试对象（X-20）当天是 OpenList v4.2.10、AList v3.70.0，没有选定。

### 4.8 规划提到、总表没有的

| 类别 | 当天稳定版或现状 | 首次用到 | 许可清单 |
|---|---|---|---|
| 网站字体资源圆体 CN | v0.990，上游没有更新 | v1.0。规划已选定字体（D43） | 允许，仅作字体 |
| goose（迁移工具备选） | v3.30.2 | v1.0 | 作库允许；命令行程序须人工核对 |
| rclone | v1.76.1（12-09） | v1.1 | 本身允许；整个程序须人工核对；1.76.1 的 x86-64 官方镜像不可用（许可清单 2.11.4） |
| Azure Blob 的 Go 库 | v1.8.4（12-01） | v1.1 | 允许，只是一例 |
| Google Cloud Storage 的 Go 库 | v1.72.0（12-17） | v1.2 | 允许，只是一例 |

**还没有候选的 10 类**：TOTP 库、Markdown 库、图形验证码库、图表库、二维码库、离线 IP 库、弱密码表、容器基础镜像、更新包的离线签名工具、设备访问的服务端组件（SFTP、FTPS、SMB、NFS）。前 9 类 v1.0 就要用，应先补候选。

### 4.9 依赖数量

按表格一行一行数。一行写了几个名称就算几个，同一上游的两个包分开算。

| 表 | 行数 | 名称数 | 多出来的 |
|---|---|---|---|
| 4.1 语言和后端库 | 20 | 20 | — |
| 4.2 数据库、缓存和备份 | 5 | 5 | — |
| 4.3 媒体和文档 | 5 | 6 | libheif、libde265 同一行 |
| 4.4 前端 | 15 | 19 | 4 行各写了 2 个 |
| 4.5 部署环境 | 8 | 8 | 其中容器基础镜像没有候选 |
| 4.7 测试机工具 | — | 6 | strace、bpftrace、audit、fio、OpenList、AList |
| 4.8 补充 | 5 | 5 | — |
| **合计** | | **69** | |

- 69 是**查过的名称数**，不是要装的数量。有几组只会选一个，例如 Valkey 或 Redis、pgBackRest 或 WAL-G、minio-go 或 aws-sdk-go-v2。
- **现在真正用到的是 1 个**：Go 1.27.5。已安装的第三方依赖是 0 个。
- 不含间接依赖。间接依赖要等锁定文件生成后才能数。

## 5. §1.2 的 15 条

“建议标注”是给复核人的意见，**不是已经标注**。

| # | 内容 | 需要的证据 | 已有依据 | 缺口 | 建议标注 |
|---|---|---|---|---|---|
| 1 | Seafile 组件划分 | 官方页面 | 规划没有依赖它 | 原页面 404 | 不依赖，请用户确认接受 |
| 2 | Nextcloud 撤销分享 | 官方说明 | 撤销是自主设计（ADR 0022） | 官方说明没有找到 | 不依赖，请用户确认接受 |
| 3 | Cloudreve 防盗链 | 官方说明 | 同样是自主设计 | 没有找到 | 不依赖，请用户确认接受 |
| 4 | tusd 的 hooks 和版本 | 源码、版本 | ADR 0002、0005 读过 v2.10.4 源码，方案不用 hooks | 没有实测 | 资料可视为已核，等复核 |
| 5 | LibreOffice、PDF.js | 官方文档、实测 | ADR 0006 | 转换、临时目录、字体都没有实测；整包许可未核 | 资料部分已核，**实测未做** |
| 6 | 验证码 | 官方正文、许可、实测 | 第 6 节 V1 至 V9；ADR 0011、0019 | 接口没有实测；各家服务条款和费用没有核全；图形验证码库没有选 | 部分 |
| 7 | UI 技术和 WCAG | 官方文档、实测 | ADR 0012；5.3。【官方】WCAG 2.2 比 2.1 新增 9 条，原 4.1.1 已废止；2023-10 的版本等同 ISO/IEC 40500:2025 | A 和 AA 共 55 条已逐条对照条文，**产品一条都没有验**；i18n、axe、Lighthouse 没有选定 | 部分 |
| 8 | 安全 | 官方标准、实测 | 见 5.1、5.4 | CSP 只读了与资源加载有关的条文，不是整份标准；实际策略没有写出，也没有在浏览器里测；argon2id 没有在目标服务器实测 | 部分 |
| 9 | VPS 厂商的冗余、快照、存储卷 | 厂商答复 | 规划写明由使用者确认 | 本项目不核 | 不依赖，请用户确认接受 |
| 10 | Go、React、Vite、缓存许可、代理、FFmpeg、文件系统、PostgreSQL 归档、hls.js、Prometheus | 官方文档 | 第 4 节；ADR 0002、0003、0008、0009、0023、0025；5.2、5.5 | FFmpeg 参数只按试验核过；归档和恢复没有实测；指标格式的资料已读，但指标库没有选，响应和抓取都没有实测 | 部分 |
| 11 | 不写死版本 | 本矩阵 | 本文 | 还没有选定任何版本 | 等 ADR 签字后锁定 |
| 12 | §1.1.1 全部条目 | 逐页读正文、实测 | 第 6 节 | 见第 6 节 | **未完成** |
| 13 | 存储接口（§1.1.2） | 官方正文、X-19 至 X-26 实测 | ADR 0004、0027 | 都没有实测 | **未完成**。多数安排在 P8 或以后 |
| 14 | 多实例与更新 | X-19 至 X-21、X-27 至 X-29 | ADR 0020、0027 | 都没有实测 | **未完成**。X-27 要先由用户定签名密钥的保管 |
| 15 | 设备访问、外部存储、防爆破 | X-31 至 X-35 | 规划 §1.1.4，只看过搜索摘要。还没有已发布的 ADR | 官方正文没有逐页读，也没有实测 | **未完成**。多数在 v1.1 至 v1.3 之前做 |

### 5.1 第 8 条细分

| 项目 | 【官方】写法 | 对本项目 |
|---|---|---|
| ASVS | 当前稳定版 5.0.0（2025-05-30）。编号可能随版本变化，引用时要带版本，例如 `v5.0.0-1.2.5` | SEC-12 自查时写明用 5.0.0 |
| argon2id | OWASP 最低组合：47104 KiB 加 1 次；19456 KiB 加 2 次；12288 KiB 加 3 次；9216 KiB 加 4 次；7168 KiB 加 5 次；并行度都是 1 | 登录密码达标；分享密码一组都没有达到，见 3.3 |
| TOTP | RFC 6238，ADR 0013 已读标准 | 用标准数据核对算法，还没有做 |
| SameSite | `Lax` 不随跨站 POST 发送。没有写明 `SameSite` 时，各浏览器的默认处理不一样，有的在 Cookie 设置后两分钟内仍允许跨站 POST | 所有 Cookie 都要显式写明，不靠默认值 |
| CSP | 第 3 级仍是工作草案。已读与资源加载有关的条文，没有通读整份，见 5.4 | ADR 0006、0012 写过具体要求，仍要在真实浏览器里测 |

来源：[ASVS](https://asvs.owasp.org/)、[密码存储](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html)、[Set-Cookie](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/Set-Cookie)、[WCAG](https://www.w3.org/WAI/standards-guidelines/wcag/)、[CSP3](https://www.w3.org/TR/2026/WD-CSP3-20261208/)。

### 5.2 第 10 条中的单文件上限

| 文件系统 | 上限 | 来源 |
|---|---|---|
| ext4，块大小 4 KiB | 16 TiB | [内核文档](https://docs.kernel.org/filesystems/ext4/blocks.html) |
| XFS | 8 EiB（RHEL 8 以后的支持上限） | [Red Hat](https://access.redhat.com/articles/rhel-limits) |

【计算】两者都大于 P0 要测的 1 TiB 单文件。这不代替 1 TiB 写入和改名的实测。

### 5.3 第 7 条：WCAG 2.2 的 A 和 AA 条款

核对的是 [2024-12-12 的正式推荐标准](https://www.w3.org/TR/2024/REC-WCAG22-20241212/)。A 和 AA 的每一条都对照了编号、级别和条文。AAA 的 31 条和附录没有逐条核。

| 原则 | A | AA |
|---|---|---|
| 1 可感知 | 9 条：1.1.1、1.2.1、1.2.2、1.2.3、1.3.1、1.3.2、1.3.3、1.4.1、1.4.2 | 11 条：1.2.4、1.2.5、1.3.4、1.3.5、1.4.3、1.4.4、1.4.5、1.4.10、1.4.11、1.4.12、1.4.13 |
| 2 可操作 | 14 条：2.1.1、2.1.2、2.1.4、2.2.1、2.2.2、2.3.1、2.4.1、2.4.2、2.4.3、2.4.4、2.5.1、2.5.2、2.5.3、2.5.4 | 6 条：2.4.5、2.4.6、2.4.7、2.4.11、2.5.7、2.5.8 |
| 3 可理解 | 7 条：3.1.1、3.2.1、3.2.2、3.2.6、3.3.1、3.3.2、3.3.7 | 6 条：3.1.2、3.2.3、3.2.4、3.3.3、3.3.4、3.3.8 |
| 4 健壮 | 1 条：4.1.2 | 1 条：4.1.3 |
| **合计 55 条** | **31 条** | **24 条** |

2.2 版比 2.1 版新增 9 条，其中 6 条属于 A 或 AA，另外 3 条是 AAA。原来的 4.1.1 已移除，不再计入。

| 新增条款 | 级别 | 【官方】要点 |
|---|---|---|
| 3.2.6 一致的帮助 | A | 多个页面都有的帮助入口，相对次序要一致 |
| 3.3.7 避免重复填写 | A | 同一流程里填过的内容，要自动带出或可以选用；出于安全等原因可以例外 |
| 2.4.11 焦点不被遮挡 | AA | 得到焦点的控件不能被页面内容完全挡住 |
| 2.5.7 拖动 | AA | 能拖动完成的操作，也要能用单点完成 |
| 2.5.8 点按大小 | AA | 至少 24×24 CSS 像素，有间距等例外 |
| 3.3.8 可用的身份验证 | AA | 登录的任何一步都不能只靠记忆或解题，除非另有办法或辅助 |

- 【官方】达到 AA，要同时满足全部 A 和 AA 条款。只按整个页面算，包括不同屏幕大小下的样子；一个流程里的每一页都要达到（该标准的 5.2.1 至 5.2.3）。
- **55 条在产品上都待验证。** 哪些条款适用于哪些页面，也没有逐条列出。
- 【推断】NFR-A11Y-01 用 axe 和 Lighthouse 验收，但自动工具只能查出一部分问题。它们通过，不等于 55 条都通过，还要用键盘和读屏软件人工检查。

### 5.4 第 8 条：CSP 中与资源加载有关的条文

核对的是 [CSP 第 3 级 2026-12-08 的版本](https://www.w3.org/TR/2026/WD-CSP3-20261208/)。它是**工作草案**，官方写明随时可能修改，只能当作进行中的工作来引用。

读的是第 2、3、4、6 节中与策略交付、资源加载、匹配和回退有关的条文，以及 7.8 和 8.1（都是该标准的编号）。违规报告、WebRTC 等其余条文没有逐条核，**不算通读**。

| 方面 | 【官方】写法 | 对本项目 |
|---|---|---|
| 怎样交付 | 首选响应头 `Content-Security-Policy`。写在 `<meta>` 里时，不支持 `frame-ancestors`、`sandbox`、`report-uri`，也管不到它前面的内容 | SEC-03 要求 `frame-ancestors 'none'`，所以必须用响应头 |
| 只报告 | `Content-Security-Policy-Report-Only` 只监测，不拦截 | 可以用来试策略，不能算已经启用 |
| 多份策略 | 每一份都要通过，再加一份只会更严 | 【推断】反向代理不要另加一份，否则可能误拦 |
| `default-src` | 没有写明的资源类指令才回退到它。写明了某一条，就只用那一条，**不合并** | 每条单独写明时，要把 `'self'` 等来源重新写上 |
| 不回退的指令 | `frame-ancestors` 不回退到 `default-src` | 必须单独写 |
| Worker | 依次看 `worker-src`、`child-src`、`script-src`、`default-src`，用最先写明的一条 | ADR 0011 提议 `worker-src 'self'`。单独写明，不靠回退 |
| 媒体 | `media-src` 管视频、音频和字幕轨，回退到 `default-src` | 直接播放和字幕归它管 |
| 连接 | `connect-src` 管 `fetch()`、XHR、WebSocket、EventSource、`sendBeacon` 和链接的 `ping`，回退到 `default-src` | 上传、接口请求归它管 |

- 【推断】用 hls.js 播放时，分片由脚本下载，归 `connect-src`；播放器和 Worker 还可能用到 `blob:` 地址。要放行哪些来源，按选定的版本实测。
- 【官方】`srcdoc`、`blob:`、`data:` 等本地内容会继承来源页面的策略（该标准的 7.8）。这与 ADR 0006 的写法一致。
- **还缺**：写出完整的实际策略，并在 BD-24 的浏览器和微信内置浏览器里测（UV-02、CV-04、CV-08）。标准怎样写，不等于各浏览器都已这样实现。

### 5.5 第 10 条：Prometheus 指标格式

读完了四页官方文档：[指标格式](https://prometheus.io/docs/instrumenting/exposition_formats/)、[格式协商](https://prometheus.io/docs/instrumenting/content_negotiation/)、[名称转义](https://prometheus.io/docs/instrumenting/escaping_schemes/)和 [OpenMetrics 1.0](https://prometheus.io/docs/specs/om/open_metrics_spec/)。[OpenMetrics 2.0](https://prometheus.io/docs/specs/om/open_metrics_spec_2_0/) 只核对了状态：2.0.0-rc2，标为实验性，本文不采用。

**三种“版本”不要混淆**：

| 说法 | 例子 | 含义 |
|---|---|---|
| 采集器的版本 | Prometheus 3.17.0 | 使用者自己装的服务端（4.5） |
| 采集器设置里的协议名 | `PrometheusText0.0.4`、`OpenMetricsText1.0.0` | 采集器用它表示愿意接收哪些格式，**不是**响应里的写法 |
| 响应的格式和版本 | `text/plain; version=0.0.4` | 写在 `Content-Type` 里，每次响应只用一种 |

协商文档还列有 `text/plain; version=1.0.0`。它是 Prometheus 文本格式，**不是** OpenMetrics 1.0。

| 【官方】 | Prometheus 文本 0.0.4 | OpenMetrics 1.0 |
|---|---|---|
| `Content-Type` | `text/plain; version=0.0.4` | `application/openmetrics-text; version=1.0.0; charset=utf-8` |
| 末尾 | 最后一行要有换行符 | 必须以 `# EOF` 结束，后面最好再有一个换行符 |
| 时间戳 | 整数，**毫秒** | **秒**，可以带小数。一般不应写时间戳 |
| 计数器的样本名 | 没有要求后缀 | 必须以 `_total` 结尾 |

- 【官方】Prometheus 3.0 起，`Content-Type` 缺失、无法解析或不受支持时，抓取会失败。
- 【官方】采集器在 `Accept` 里列出能接收的格式，由被抓取的一方选。都不支持、又没有另设备用格式时，必须用文本 0.0.4。
- 【官方】1.0.0 及以上的文本格式，协商时还涉及名称转义参数 `escaping`。没有写明时，应当用 `underscores`。
- 【推断】指标名只用字母、数字和下划线，就不需要转义。
- 【提议】首版至少提供文本 0.0.4。是否同时提供 OpenMetrics，随指标库一起定。
- **还缺**：指标库没有选（client_golang 只是一例，见 4.1）；没有实际的 `/metrics` 响应，也没有用真实的 Prometheus 抓取过。OBS-03 的“外网不可访问”同样没有测。

## 6. §1.1.1 的 28 条

看表之前先记住三点：

- “正文已读”指 2026-12-27 读完所列页面。读的是全文、部分还是替代，见 6.4；为补缺口另读的页面见 6.5，V10、V11 另读的页面直接写在 6.2 的表里。**没有登录任何平台，没有调用任何接口。**
- 28 条的“实测”都是**未做**，“接受风险”都是**未签**，表里不再逐行重复。
- 官方页面没有提到的，不等于不支持。

### 6.1 快捷登录（L1 至 L12）

登录类都需要测试账号或测试应用才能实测。个人能不能申请、费用多少，要由 P0 第 8 步的资质确认来回答。

| 编号 | 需要的证据 | 读到哪一步 | 正文写了什么 | 还缺什么 |
|---|---|---|---|---|
| L1 微信扫码 | 正文、资质、实测 | [正文已读](https://developers.weixin.qq.com/doc/oplatform/Website_App/WeChat_Login/Wechat_Login.html) | 要有审核通过的网站应用；只有 `snsapi_login`；授权码 10 分钟、用一次；用户拒绝时**不会跳回本站** | **认证费用、个人主体、哪些网站类目要认证**，都没有查清，见 6.5.3 |
| L2 微信服务号 | 同上 | [正文已读](https://developers.weixin.qq.com/doc/service/guide/h5/auth.html)（中文版。规划写的英文网址现在会跳到同一页的英文版） | 只给已认证服务号等账号；授权码 5 分钟、用一次；`snsapi_base` 只有 openid；域名要完全一致；快照页会返回虚拟账号标记 | 实际返回字段 |
| L3 QQ 互联 | 同上 | [首页](https://wiki.connect.qq.com/)和 6 个子页正文已读 | `state` 必填；授权码 10 分钟；回调**不能带端口、不能用 localhost**；加 `need_openid=1` 可以随令牌一起取得 openid；unionid 要先开通权限 | 应用审核规范本轮没有重读（ADR 0017 读过） |
| L4 支付宝 | 同上 | 规划所列的[接口页](https://docs.antom.com/ac/solution_api/infoshare)正文已读，另读国内开放平台 7 页（其中概览只读了相关一行），见 6.1.1 | 网页应用可以接；回调地址要与后台一致；`openid` 按应用区分 | **国内现行的网站登录接入指南和接口页读不到正文**；资质有新旧两种说法，见 6.5.3 |
| L5 微博 | 同上 | [正文已读](https://open.weibo.com/wiki/授权机制说明) | 要填回调地址；没有审核的应用，令牌只有 1 天；网站拿不到刷新令牌 | 授权码有效期没有写；页面是 2022 年的 |
| L6 钉钉 | 同上 | 规划所列的是首页。已读[网页登录教程](https://open.dingtalk.com/document/development/tutorial-obtaining-user-personal-information.md)等 7 个子页，见 6.1.2 | 企业内部应用**只限本组织成员**；`unionId` 在同一开放平台账号内唯一；正式环境回调要用 HTTPS | 授权码有效期和次数没有写；`openId` 的范围没有写 |
| L7 飞书 | 同上 | 正文已读。规划的[概述页](https://open.larksuite.com/document/uAjLw4CM/ukTMukTMukTM/reference/authen-v1/login-overview)读的是官方文本版；另读[授权码](https://open.feishu.cn/document/authentication-management/access-token/obtain-oauth-code)、换令牌 v2 和 v3、用户信息 | 授权码 5 分钟、用一次；**v2 换令牌已是历史版本，要用 v3**；PKCE 不写方式时默认是 `plain`；邮箱和手机号没有经过本人验证 | Lark 国际版的 v3 地址没有核 |
| L8 企业微信 | 同上 | [正文已读](https://developer.work.weixin.qq.com/document/path/98152)（登录组件页） | 自建应用用 `CorpApp`；也有服务商登录 `ServiceApp`；域名要配成可信域名；不在应用可见范围的人会被拒绝 | 获取身份的页面由 ADR 0017 读过 |
| L9 Google | 正文、审核、实测 | [正文已读](https://developers.google.com/identity/openid-connect/openid-connect) | `nonce` 必填；用 `sub` 认人，**不能用邮箱**；回调地址要逐字一致；支持 S256 | 面向公众开放时的审核要求已补核，见 6.5.1；授权页的实际显示没有实测 |
| L10 Apple | 正文、会员、实测 | [总览页](https://developer.apple.com/documentation/signinwithapple)已读，**它只是目录**；细节来自 ADR 0017 在 2026-12-26 读的子页 | 总览页没有密钥期限等细节 | 会员条件已从官方表格推出，见 6.5.1；子页本轮没有重读 |
| L11 Microsoft | 正文、实测 | [正文已读](https://learn.microsoft.com/entra/identity-platform/v2-protocols-oidc) | `common` 同时接受个人和工作账号；网页应用建议用 `form_post`，它是跨站 POST | 签发方占位符不在这一页，ADR 0017 读过另一页 |
| L12 GitHub | 正文、实测 | [授权页](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps)和 [PKCE 说明](https://github.blog/changelog/2025-07-14-pkce-support-for-oauth-and-github-app-authentication/)正文已读 | 只接受 S256；授权码 10 分钟。**2027-01-05 起新应用只发会过期的令牌；2027-02-01 起拒绝带 `#` 的回调地址**；可以关闭回调的通配匹配 | 登录只用一次令牌，影响应该很小，但要实测 |

#### 6.1.1 支付宝补核

| 问题 | 【官方】写法 | 出处 |
|---|---|---|
| 哪类应用能用 | “网站支付宝登录”支持第三方应用、网页应用、移动应用 | [开放产品概览](https://opendocs.alipay.com/common/0addup.md)，“网站支付宝登录”一行 |
| 谁能开通（现行） | “支付宝企业账号、支付宝个人账号、个体工商户” | 同上 |
| 谁能开通（2017 年） | “公司运营稳定，具备一定的客户群” | [旧版产品介绍](https://doc.open.alipay.com/docs/doc.htm?docType=1&articleId=105808&treeId=263)，“准入条件” |
| 创建应用 | 要用实名认证的支付宝账号；上线前审核应用名称和图标 | [创建应用](https://opendocs.alipay.com/open/009yp4.md) |
| 回调地址 | “redirect_uri 的值必须与此值保持一致”；填写时系统会做安全检测 | [授权回调地址](https://opendocs.alipay.com/common/02qjlq.md) |
| `openid` | 用户在**一个应用**内的唯一标识，不同网页应用得到的不同 | [openid 简介](https://opendocs.alipay.com/common/0ai2i6.md)，概念表 |
| `unionid` | 同一“应用分组”内相同。应用没有加入分组就不返回；加入后**不能解绑** | [unionid 数据互通](https://opendocs.alipay.com/common/0ai2i8.md) |
| `user_id` | “后续将不再独立开放，以 openid 替换”。新应用正在分批切换 | openid 简介 |
| 授权码 | 用一次；有效期 3 分钟到 24 小时，由平台调整 | [用户授权指引](https://opendocs.alipay.com/mini/05dxgc.md)。这页讲的是小程序，网站登录是否相同待核 |

- **资质的两种说法不一致。** 现行概览写个人账号也支持，2017 年的页面要求公司。以现行页为准较合理，但开通时可能另有条件，要在后台确认。
- **没有读到的**：现行的产品介绍、接入指南、换令牌和用户信息两个接口页。它们只返回空页面。规划所列的接口页在 Antom 站上已归入“弃用”分类，更新时间是 2021 年，不宜再作主要依据。
- 对方案的影响：身份按 `openid` 加应用编号保存，与 ADR 0017 的“换应用编号会变”一致。

#### 6.1.2 钉钉补核

| 问题 | 【官方】写法 | 出处 |
|---|---|---|
| 企业内部应用 | “不支持跨组织授权登录，仅限本组织内用户使用，且无法通过申请开通” | [应用类型与能力说明](https://open.dingtalk.com/document/dingstart/application-type-introduction.md)，常见问题 Q3 |
| 第三方企业应用 | 可以面向多个企业，但必须上架应用广场并通过审核 | 同上，“应用类型详解” |
| 第三方个人应用 | 服务个人用户，**只支持小程序，不支持网页应用** | 同上，“快速概览” |
| 谁能创建 | 企业管理员，或得到开发者权限的成员 | [成为钉钉开发者](https://open.dingtalk.com/document/isv/become-a-dingtalk-developer.md) |
| 上架第三方企业应用 | 要营业执照、企业高级认证，还有客户数等条件 | [合作全流程指引](https://open.dingtalk.com/document/services/isv-cooperation-guide.md) |
| 回调地址 | “重定向URL必须与实际业务域名一致”；“生产环境需使用HTTPS域名”；可以配多个 | [网页登录教程](https://open.dingtalk.com/document/development/tutorial-obtaining-user-personal-information.md)，步骤一 |
| 用户拒绝 | 跳回本站，带 `error` 参数 | [获取登录用户的访问凭证](https://open.dingtalk.com/document/orgapp/obtain-identity-credentials.md)，步骤二 |
| `unionId` | “用户在当前钉钉开放平台账号范围内的唯一标识” | [基础概念](https://open.dingtalk.com/document/orgapp/basic-concepts.md)，“UnionId” |
| 邮箱 | 返回“用户的个人邮箱”，**没有写是否验证过** | [获取用户通讯录个人信息](https://open.dingtalk.com/document/orgapp/dingtalk-retrieve-user-information.md) |

- 本项目由各部署者自己开应用，最合适的是企业内部应用。这时**只有该组织的成员能登录**，后台要写清。这与规划“只对企业内部成员有意义，放在第二批”一致。
- 身份用 `unionId`。换了开放平台账号，编号就会变，按 ADR 0017 的换应用规则处理。
- 官方页对 `scope=openid` 的说明是“授权后可获得用户userid”，而用户信息接口返回的是 `openId` 和 `unionId`。两处对不上，要实测。

### 6.2 验证渠道（V1 至 V12）

| 编号 | 需要的证据 | 读到哪一步 | 正文写了什么 | 还缺什么 |
|---|---|---|---|---|
| V1 Turnstile | 正文、条款、实测 | [正文已读](https://developers.cloudflare.com/turnstile/get-started/server-side-validation/) | 令牌 300 秒。**重复使用检查不是立即生效**：几乎同时的两次核对可能都通过。ADR 0011 第 6.2 节由本站先登记，正好能防住 | 建议在 0011 补上这个原因；中国内地域名另有要求 |
| V2 hCaptcha | 同上 | [正文已读](https://docs.hcaptcha.com) | 只接受表单 POST；令牌默认 120 秒、用一次；`hostname` 来自浏览器，不能当作认证依据 | 条款、额度 |
| V3 reCAPTCHA | 同上 | [正文已读](https://developers.google.com/recaptcha/docs/faq)，**页面已标为弃用** | 可以改用 `www.recaptcha.net`；v3 超出免费额度时**可能放行** | 要找替代页面；超额时怎样识别 |
| V4 Friendly Captcha | 同上 | [正文已读](https://developer.friendlycaptcha.com/docs/v2/getting-started/verify) | 返回 200 不代表通过；官方建议对方故障时放行，本项目不照做（ADR 0011） | 欧盟地址在另一页，见 6.5.1；服务条款须人工核对 |
| V5 ALTCHA | 正文、许可、实测 | [正文已读](https://altcha.org/open-source-captcha/) | 厂商自称 MIT，许可证原文已在许可清单核过 | 低端手机耗时（目标 2 秒以内）没有实测 |
| V6 腾讯云 | 正文、实测 | 规划的国际站页面要先通过人机检查，读不到正文，改读[国内站同名接口](https://cloud.tencent.com/document/product/1110/36926)，正文已读 | **票据 5 分钟、用一次**；只有 `CaptchaCode=1` 是通过；`trerror` 开头的是对方故障时的容灾票据，不能当作通过 | 国际站的现行页读不到，只读到 2023 年的旧资料，见 6.5.2；欠费时的实际行为 |
| V7 阿里云 2.0 | 同上 | [正文已读](https://help.aliyun.com/zh/captcha/captcha2-0/user-guide/server-access) | 地域和接口地址要对应；**超过每秒 1000 次会自动放行（T002）**，测试模式也算通过（T005），所以必须检查返回代码 | 实际返回代码 |
| V8 极验 v4 | 同上 | [正文已读](https://docs.geetest.com/BehaviorVerification/apirefer/api/server) | 签名用 HMAC-SHA256；要同时检查状态、结果和原因，“绕过”状态不能算通过 | 实际返回字段 |
| V9 网易易盾 | 同上 | [首页](https://support.dun.163.com/)和[二次校验接口](https://support.dun.163.com/documents/15588062143475712?docId=69218161355051008)正文已读 | 接口是 `c.dun.163.com/api/v2/verify`；默认 20 分钟、只能通过一次，期限可设 1 至 20 分钟；有固定的降级令牌，不能当作通过 | **文档写的是 `http://`**，要确认能用 HTTPS；签名页没有读。安排在 v1.1 |
| V10 Amazon SES | 正文、实测 | [正文已读](https://docs.aws.amazon.com/ses/latest/dg/send-email-smtp.html)（规划的旧地址已换）。第 8 稿另读：[凭据页](https://docs.aws.amazon.com/ses/latest/dg/smtp-credentials.html)（相关段落）、[凭据种类](https://docs.aws.amazon.com/ses/latest/dg/send-email-concepts-credentials.html)（全文） | 必须用 TLS；身份要先验证。官方现在更推荐另外收费的 Mail Manager。**端口写在凭据页**：STARTTLS 用 25、587、2587，直接加密用 465、2465。SMTP 凭据与访问密钥不同，但**不一定独立生成**，也可以由已有 IAM 用户的访问密钥得出 | [连接设置页](https://docs.aws.amazon.com/ses/latest/dg/smtp-connect.html)只指向其他页面，没有端口，不能作依据。沙箱限制由 ADR 0018 读过。要实测 |
| V11 SendGrid | 正文、实测 | [产品页正文已读](https://www.twilio.com/en-us/products/email-api/smtp-service)。第 8 稿另读：[开发文档](https://www.twilio.com/docs/sendgrid/for-developers/sending-email/getting-started-smtp)（全文）、[SMTP 接入页](https://www.twilio.com/docs/sendgrid/for-developers/sending-email/integrating-with-the-smtp-api)（全文） | 产品页**没有** `smtp.sendgrid.net`，也没有端口。开发文档有地址、587、用户名 `apikey` 和用 API Key 当密码。接入页写明 25、2525、587 **可以不加密，也可以用 TLS**，465 用 SSL | 587 也可能是明文，不能用端口号代替加密确认。后两页没有写 STARTTLS，587 是否用它要实测 |
| V12 阿里云邮件推送 | 正文、实测 | [正文已读](https://help.aliyun.com/zh/direct-mail/user-guide/send-emails-using-smtp) | 控制台设置 SMTP 密码；认证用户名必须与发件地址一致；示例里有 465 加密，也有 80 明文 | 本项目只能用加密端口，要实测 |

### 6.3 部署（D1 至 D4）

部署类不需要账号，只要测试机。实测编号见 ADR 0009 的 PV 和 ADR 0020 的 VT。其中 **PV-02 测有没有写盘，PV-08 测客户端断开后会不会停止读取**，两件事不能互相代替。

| 编号 | 需要的证据 | 读到哪一步 | 正文写了什么 | 还缺什么 |
|---|---|---|---|---|
| D1 Docker 绑定挂载 | 正文、实测 | [正文已读](https://docs.docker.com/engine/storage/bind-mounts/) | 与规划一致：`-v` 会自动建目录，`--mount` 默认报错。子挂载一起只读要内核 5.12 以上 | Compose 长写法默认会建目录，见 ADR 0020；没有实测 |
| D2 Nginx | 正文、实测 | [正文已读](https://nginx.org/en/docs/http/ngx_http_proxy_module.html)，规划原来只有转载 | 关闭响应缓冲后同步转发；临时文件上限设为 0 就不写响应临时文件；请求用分块编码时，代理到后端要用 HTTP/1.1 或 2，否则仍会缓冲 | 缓冲的条件和例外见 6.5.2。是否真的不写盘，由 PV-02 实测 |
| D3 Apache | 正文、实测 | [正文已读](https://httpd.apache.org/docs/2.4/mod/mod_proxy_http.html) | 与规划一致：`proxy-sendcl` 可能先存下整个请求，`proxy-sendchunked` 直接转发 | 同上 |
| D4 Caddy | 正文、实测 | [正文已读](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy) | 请求默认不缓冲；`flush_interval -1` 会在客户端断开后**继续**向后端读取。ADR 0009 提议不设置它 | 是否写盘见 6.5.2，由 PV-02 实测。断开后是否继续读取，文档与源码不一致，由 PV-08 核对 |

### 6.4 汇总

**读了哪种页面**（用词见 2.2）：

| 类别 | 条数 | 全文 | 部分 | 替代 | 未读 | 实测 | 接受风险 |
|---|---|---|---|---|---|---|---|
| 登录 L | 12 | 8 | 4（L3、L6、L8、L10） | 0 | 0 | 0 | 0 |
| 验证 V | 12 | 10 | 1（V9） | 1（V6） | 0 | 0 | 0 |
| 部署 D | 4 | 4 | 0 | 0 | 0 | 0 | 0 |
| **合计** | **28** | **22** | **5** | **1** | **0** | **0** | **0** |

**规划写的要点和 §1.2 第 12 条点名的问题，有没有答案**。这里只说资料有没有回答，**不代表实测过**：

| 结果 | 条数 | 编号 |
|---|---|---|
| 规划所列的页面或它的子页里有 | 16 | L2、L3、L5、L6、L7、L12；V1、V2、V3、V5、V7、V8、V9、V12；D1、D3 |
| 另一个官方页面里有 | 6 | ADR 读过的：L8（成员编号）、L11（签发方占位符）、V10（SMTP 凭据与访问密钥不同，但不一定独立生成）、V11（SMTP 地址，在开发文档和接入页）。本文补读的：L9（公开使用的审核）、V4（欧盟地址） |
| 由官方表格和前提推出，没有一句原文直接写 | 1 | L10（付费会员） |
| 只答了一部分 | 3 | V6、D2、D4 |
| **还缺** | **2** | **L1、L4** |
| **合计** | **28** | |

剩下的 5 条：

| 编号 | 还缺什么 | 怎样补 |
|---|---|---|
| L1 | 认证费用、是否年审、个人主体、要认证的网站类目 | 在微信开放平台后台确认 |
| L4 | 国内现行的网站登录接入指南和接口页 | 由申请账号的人在后台确认 |
| V6 | 国际站现行的域名、字段和价格 | 用国际站账号确认 |
| D2 | 资料说清了条件和例外，但不能确定规划里那条用户报告的原因，也不能证明参考配置真的不写盘 | PV-02 实测 |
| D4 | 官方没有明说默认设置绝不写盘 | PV-02 实测 |

V9 的子页是否够用：规划要的是“找到官方校验接口”，已满足。签名算法在另一页，没有读，v1.1 前补。

### 6.5 八条缺口的补证

第 2 稿列出 8 条缺口。2026-12-27 又分两轮查了公开的官方资料，结果写在这里。表中“范围”说的是那一页读了多少。**8 条都没有实测，也没有登录任何后台。**

#### 6.5.1 资料已回答：L9、L10、V4

**L9 Google：公开使用时要不要审核**

本项目只申请基础权限（`openid`、邮箱、资料），看中间一列。

| 应用状态 | 只申请基础权限 | 申请敏感或受限权限 |
|---|---|---|
| 测试 | 任何用户都能用，不用登记测试用户，授权不会 7 天过期 | 只限登记过的测试用户，最多 100 人 |
| 已发布，未核实 | 任何 Google 用户都能用，但授权页不显示名称和图标。官方标为“Strongly discouraged”（强烈不建议） | 显示警告，累计最多 100 人 |
| 已发布，品牌已核实 | 显示名称和图标 | 还要另外核实权限 |

要显示名称和图标，就要有公开的主页和隐私政策，并验证域名归属。

官方几页的说法有两处冲突：

| 问题 | 较宽的说法 | 较严的说法 |
|---|---|---|
| 发布后超过 100 人 | [应用状态概览](https://developers.google.com/identity/protocols/oauth2/production-readiness/overview)把上限写在“apps requesting sensitive or restricted scopes”之下 | [何时不需要核实](https://support.google.com/cloud/answer/13464323?hl=en)：“Such apps will need to complete a verification, if they want to grow their user base beyond 100.” |
| 测试状态的 100 人 | [应用受众](https://support.google.com/cloud/answer/15549945?hl=en)：只申请基础权限时，“your users do not need to be in the trusted user list” | 何时不需要核实：“the 100-user cap will be in effect when an app is in development/testing/staging” |

本文采用较宽的说法，因为那两页专门写了基础权限的情况。**这是起草者的判断**，官方没有说以哪页为准。另外，[未核实的应用](https://support.google.com/cloud/answer/7454865?hl=en)笼统写着，面向用户的应用上线前要先核实。

范围：上面四页和[品牌核实](https://developers.google.com/identity/protocols/oauth2/production-readiness/brand-verification)都是全文。没有实测：授权页实际显示什么，超过 100 人后会怎样。

**L10 Apple：是否必须付费会员**

【推断】必须。官方没有一句话直接这样写，是由三处推出的：

| 前提 | 【官方】写法 | 范围 |
|---|---|---|
| 只有付费计划有这个能力 | [iOS 能力表](https://developer.apple.com/help/account/reference/supported-capabilities-ios/)的“Sign in with Apple”一行：付费开发者计划（ADP）打勾，企业计划和免费账号都是空白。[macOS 能力表](https://developer.apple.com/help/account/reference/supported-capabilities-macos/)：只有 ADP 打勾 | 表头、这一行和表注 |
| 网站登录要依附一个已有此能力的 App ID | [网页配置](https://developer.apple.com/help/account/capabilities/configure-sign-in-with-apple-for-the-web/)：要关联“an existing primary iOS, macOS, tvOS, or watchOS App ID enabled for Sign in with Apple” | 相关段落 |
| 管理这些标识的后台属于会员资源 | [计划概览](https://developer.apple.com/help/account/membership/programs-overview/)：“The program provides access to membership resources, like Certificates, Identifiers & Profiles” | 相关段落 |

[账号概览](https://developer.apple.com/support/compare-memberships/)笼统地说企业计划也能使用高级能力，但 iOS 能力表中企业计划这一格是空白，以表为准较稳。没有实测：用免费账号能不能建出可用的配置。

**V4 Friendly Captcha：欧盟地址**

| 问题 | 【官方】写法 |
|---|---|
| 地址 | `https://eu.frcapi.com/api/v2/captcha/siteverify`，服务器在德国 |
| 套餐 | “Using this service requires a Friendly Captcha Advanced or Enterprise plan.” |
| 后台条件 | 在应用的“API Endpoint”一栏启用。官方建议先把全球和欧盟两个都打开，确认正常后再关掉全球地址 |
| 网页组件 | 默认用全球地址，要另外设为 `eu`。服务器核对不必跟着改，也可以改用欧盟地址 |

范围：[欧盟端点](https://developer.friendlycaptcha.com/docs/v2/guides/eu-endpoint)和[核对接口](https://developer.friendlycaptcha.com/docs/v2/api/siteverify)都是全文。ADR 0011 的 9.1 已经写过套餐条件，第 2 稿把它列为缺口是疏漏。没有写明的：后台那个开关写的是管网页组件取题，是否也影响服务器核对；套餐不够时返回什么；令牌多久过期。

#### 6.5.2 只答了一部分：V6、D2、D4

**V6 腾讯云：国际站和国内站分开看**

规划所列的国际站网页要先通过人机检查，没有绕过，仍是没有读到。改读了官方发布的国际站 PDF，但内容较旧。

| 项目 | 国际站旧资料（2023-05-04） | 国内站现行页（2026-12-14） | 国际站现行 |
|---|---|---|---|
| 接口名 | `DescribeCaptchaResult` | 相同 | 待核 |
| 核对域名 | `captcha.tencentcloudapi.com` | 相同 | **待核** |
| 规划写的四个参数 | `Ticket`、`Randstr`、`CaptchaAppId`、`AppSecretKey`，都是必填 | 四个都有 | 待核 |
| 访客地址 `UserIp` | 必填 | 必填（ADR 0011 的 9.1） | 待核 |
| 通过的代码 | `CaptchaCode` 为 1 | 相同 | 待核 |
| 票据有效期 | “A ticket is valid for five minutes.” | “Ticket有效期5分钟” | 待核 |
| 风险等级 `EvilLevel` | “not available for Tencent Cloud International yet” | 可用，100 表示恶意 | **待核** |
| 前端脚本 | `sg.captcha.qcloud.com/TCaptcha-global.js` | `turing.captcha.qcloud.com/TJCaptcha.js` | **待核** |
| 价格 | 有 2024-01 的旧价目，不引用 | 没有核 | **待核** |

- 国内站的页面能代替字段说明，**不能代替国际站的脚本地址和价格**。两站不能当成同一套配置，适配器的域名和脚本地址要可以分别设置。【提议】
- ADR 0011 的 9.1 把 `EvilLevel=100` 当作未通过。国际站如果仍不返回这个字段，这条检查就不起作用，要实测。
- 范围：[国际站接口 PDF](https://main.qcloudimg.com/raw/document/intl/product/pdf/1159_50350_en.pdf)共 65 页，核对接口一节（第 58 至 62 页）读完，其他页没有读完；[国际站常见问题 PDF](https://main.qcloudimg.com/raw/document/intl/product/pdf/tencent-cloud_1159_49689_en.pdf)读了部分，脚本地址在第 8 页；[国内核对接口](https://cloud.tencent.com/document/product/1110/36926)是全文；[国内网页接入](https://cloud.tencent.com/document/product/1110/36841)只读相关段落。

**D2 Nginx：关闭缓冲后还会不会写临时文件**

| 方向 | 什么时候会写临时文件 | 怎样避免 | 例外 |
|---|---|---|---|
| 下载（响应） | 开着 `proxy_buffering`，并且内存放不下。这是默认设置 | 关闭 `proxy_buffering`，并把 `proxy_max_temp_file_size` 设为 0 | 开了代理缓存或 `proxy_store` 时，上限设为 0 不起作用；应用返回 `X-Accel-Buffering: yes` 会重新打开缓冲 |
| 上传（请求） | 开着 `proxy_request_buffering`，并且请求体大于内存缓冲。这是默认设置 | 关闭 `proxy_request_buffering`，并让代理到后端用 HTTP/1.1 或 2 | 客户端用分块编码、代理到后端用 HTTP/1.0 时仍会缓冲。1.29.7 以前默认就是 1.0；1.9.14 以前，HTTP/2 请求关不掉缓冲 |

- 这些例外**可以解释**规划里“关闭后仍出现临时文件”的用户报告，但不能证明那位用户就是这个原因。
- 范围：[代理模块](https://nginx.org/en/docs/http/ngx_http_proxy_module.html)本身是全文；[核心模块](https://nginx.org/en/docs/http/ngx_http_core_module.html)和 [HTTP/2 模块](https://nginx.org/en/docs/http/ngx_http_v2_module.html)只读相关段落。官方写的是设置的作用，**没有实测**，由 PV-02 验证。

**D4 Caddy：会不会写盘**

| 情况 | 【官方】写法 |
|---|---|
| 主动设置 `request_buffers` 或 `response_buffers` | “buffered in memory”，放在内存里 |
| 默认设置 | “By default, the proxy partially buffers the response for wire efficiency.” **没有说绝不写盘** |

范围：[模块文档 v2.11.9](https://pkg.go.dev/github.com/caddyserver/caddy/v2@v2.11.9/modules/caddyhttp/reverseproxy)只读缓冲的两个字段；[指令页](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy)是全文。ADR 0009 读过源码，没有看到写临时文件，但那不是实测。由 PV-02 验证。

#### 6.5.3 还缺：L1、L4

**L1 微信扫码**

| 问题 | 【官方】写法 | 结论 |
|---|---|---|
| 认证费用 | [创建移动应用](https://developers.weixin.qq.com/miniprogram/dev/platform-capabilities/miniapp/handbook/web/open_application_create.html)：“开发者资质认证的步骤如下（需支付费用）” | 认证本身要付费。**没有写金额和是否年审**，而且这页讲的是移动应用，不能直接当作网站应用的规则 |
| 网站是否都要认证 | [网站应用审核规范](https://developers.weixin.qq.com/doc/oplatform/Website_App/operation.html) 3.4：“部分类目需你在微信开放平台账号中心完成开发者资质认证后才可选择” | 不一定都要。**没有读到是哪些类目** |
| 个人主体能否开通 | 审核规范分“个人类目与非个人类目”，没有直接回答 | **待核** |

社区帖子里的金额和收费周期只在搜索摘要里见到，说法不一，也不是规则正文，不采用。范围：两页本轮都只读相关段落；审核规范在 ADR 0017 中读过。

**L4 支付宝**

三种资料不能混用：

| 资料 | 读到什么 | 能不能当网站登录的接口依据 |
|---|---|---|
| 站内文章[支付宝登录已申请，能否开发支付登录能力？](https://aipay.alipay.com/article/4257)（2026-10-24） | 换令牌和取用户信息的接口名、网关地址、RSA2 签名，与规划一致；回调地址“必须与后台配置一致”；授权码“通常只能使用一次，而且有有效期” | **不能。** 文章自己写明权限以后台为准，示例仍在用将被替换的 `user_id` |
| 小程序的用户授权指引（6.1.1） | 授权码 3 分钟到 24 小时 | **不能。** 讲的是小程序 |
| 现行的网站登录接入指南和接口页 | 只返回空页面或网页外壳 | **没有读到**，这就是缺口 |

要由申请账号的人在后台确认：开通条件、网站登录的授权码有效期、实际返回 `openid` 还是 `user_id`。范围：站内文章读了大部分，末尾的排查部分没有读完。

## 7. 规划中需要更正或补充的写法

下面由规划维护者决定是否采纳。第 8 项（V11）已在规划 v0.29 更正，这里保留作记录；其余各项还没有改。

“出处”用规划的章节和表格行来写。

| # | 编号 | 规划中的出处 | 现在的写法 | 读到的正文 | 建议改成 |
|---|---|---|---|---|---|
| 1 | L3 | §1.1.1 L3 行；§4.6.3 接入方式表“厂商适配器”行、境内表 QQ 行 | 换令牌后再单独取 openid | 可以用 `need_openid=1` 一起取得 | “换令牌时一起取得 openid，也可以单独取” |
| 2 | L7 | §1.1.1 L7 行；§4.6.3 境内表飞书行 | 用 `authen/v2/oauth/token`；有效期 5 分钟和 3 分钟两种说法 | v2 已是历史版本，新地址是 `accounts.feishu.cn/oauth/v3/token`；读到的各页都写 5 分钟 | 换成 v3 地址；有效期写 5 分钟；Lark 的地址标“待核” |
| 3 | L8 | §1.1.1 L8 行；§4.6.3 境内表企业微信行 | 第三方服务商不能用 | 同一页写明有服务商登录 `ServiceApp` | “本项目只用自建应用，不用服务商登录” |
| 4 | L10 | §1.1.1 L10 行 | 只引用总览页 | 总览页只是目录 | 改引 ADR 0017 列的子页 |
| 5 | V3 | §1.1.1 V3 行；§4.6.2 渠道表 reCAPTCHA 行 | 引用常见问题页 | 页面已标为弃用，`www.recaptcha.net` 的说法还在 | 换成现行页面，找到之前标“依据已弃用” |
| 6 | V6 | §1.1.1 V6 行 | 票据有效期未确认 | 5 分钟，用一次。国内站现行页和国际站 2023 年的资料相同 | 写 5 分钟，注明国际站现行页待核 |
| 7 | V9 | §1.1.1 V9 行；§1.2 第 12 条；§4.6.2 渠道表易盾行 | 官方校验接口未检索到 | 已找到，见 6.2 | 填写接口和网址，核对程度一并更新 |
| 8 | V11 | §1.1.1 V11 行；§4.6.4 渠道表 SendGrid 行 | v0.28 及以前：产品页写有 SMTP 地址 | 产品页没有，开发文档和接入页有；端口能否加密只写在接入页 | 三页分开引用，写明 587 也可能是明文。地址本身没有错。**v0.29 已更正** |

下面五处不是写错，是原来“未核实”的内容现在有了答案：

| 编号 | 规划中的出处 | 可以补的内容 |
|---|---|---|
| L4 | §1.1.1 L4 行；§4.6.3 境内表支付宝行 | 唯一编号是 `openid`，按应用区分；跨应用用 `unionid`。主体要求写“现行概览列有企业、个人和个体工商户，开通条件待确认” |
| L6 | §1.1.1 L6 行；§4.6.3 境内表钉钉行 | 用 `unionId`；企业内部应用只限本组织成员 |
| L9 | §1.2 第 12 条；《需求基线》X-04 | 按较具体的两页：只申请基础权限时，发布后不必先核实，也不套用 100 人上限；要显示名称和图标才须核实品牌。另有两页说法更严，冲突要一并写上，见 6.5.1 |
| L10 | §4.6.3 境外表 Apple 行；§1.2 第 12 条；《需求基线》X-03 | 写“由官方能力表推出，需要付费会员”。实际启用仍要账号 |
| D2 | §1.1.1 D2 行；§1.2 第 12 条 | 改引官方页面，写明 6.5.2 的条件和例外。是否写盘仍待 PV-02 |

另外，L2 的网址已经变化，也建议更新。V10 的旧网址，规划 v0.29 已更新。V10 原写“SMTP 凭据与访问密钥分开生成”，这个写法不准确，是第 8 稿才发现的，不计入上面的 8 处，v0.29 也已更正。

## 8. 需要决定的事

| 编号 | 问题 | 提议 | 谁定 |
|---|---|---|---|
| VM-01 | pgx 的最低版本 | v5.14.1。ADR 0003 第 4 稿和许可清单第 5 稿都按此写 | 编码方复核，用户确认 |
| VM-02 | Docker Engine、Compose 和内核的最低版本 | 见 4.6 | 用户 |
| VM-03 | 基线“Compose v2”怎样改写 | “`docker compose` 插件，最低版本见版本矩阵”（4.6） | 用户 |
| VM-04 | 分享密码的 argon2id 参数 | 19 MiB、2 次，或 16 MiB、3 次；并行都是 1。实测后定（3.3） | 编码方实测，用户确认 |
| VM-05 | iPhone 的 iOS 16.0 至 17.0 怎样播放 HLS | 先实测系统自带播放和地址续签（4.4.1）；不行再讨论浏览器范围。与 UQ-02 一起看 | 编码方实测，用户确认 |
| VM-06 | §1.2 第 1、2、3、9 条是否接受 | 本项目不依赖它们，可以接受 | 用户签字 |
| VM-07 | 哪些登录和人机验证渠道准备测试条件（8.1）。邮件的范围已定：至少一家可用的 SMTP 服务（D68） | 先定首版要实测的渠道，其余保持“待联调” | 用户（P0 第 8 步） |

### 8.1 哪些渠道需要测试条件

规划要求接口行为在测试账号上实测。下表按**指名的第三方渠道**数，谁来准备由 P0 第 8 步确定。

| 类别 | 首版（v1.0） | 后续（v1.1） |
|---|---|---|
| 登录 | 8 个：微信网站扫码（L1）、微信服务号（L2）、QQ（L3）、支付宝（L4）、Google（L9）、Apple（L10）、Microsoft（L11）、GitHub（L12） | 4 个：微博、钉钉、飞书、企业微信（L5 至 L8） |
| 人机验证 | 7 个：Turnstile、hCaptcha、reCAPTCHA、Friendly Captcha、腾讯云、阿里云、极验（V1 至 V4、V6 至 V8） | 1 个：易盾（V9） |
| 邮件 | 0 个。只做通用 SMTP，另计：P7 要至少一家可用的 SMTP 服务，不指定服务商（D68） | — |
| **合计** | **15 个渠道** | **5 个渠道** |

不需要第三方账号的：通用 OIDC（可以自建测试服务）、ALTCHA（V5）、部署四条（D1 至 D4，要测试机）。

邮件的 V10 至 V12 分两件事看：

- **P7 验收**：不要求为 SES、SendGrid、阿里云各备账号或各自联调。三家只作兼容性参考。
- **P0 资料核实**：6.2 的阅读记录保留，三条的接口行为仍**没有实测**，也没有人接受风险（X-18）。D68 没有免除这一项，P7 的验收也不能代替它。

本文第 5 稿及以前写的“18 个渠道”，多算了邮件这 3 家。这个数现在只表示当时的资料范围，不表示首版范围。

**15 和 5 是渠道数，不是账号数。** 要多少个账号、哪些能共用，现在没有足够的资料，不作推定。已知的只有：

| 渠道 | 依据 | 说明 |
|---|---|---|
| 微信扫码和服务号 | ADR 0017 的 3.3：服务号要“与网站应用绑定到同一个开放平台账号” | 网站应用和已认证服务号仍要各自准备 |
| Apple | 6.5.1 | 推断要付费会员 |
| Friendly Captcha 的欧盟地址 | 6.5.1 | 要高级或企业套餐 |
| 腾讯云的国际站和国内站 | 没有查到 | 能不能用同一个账号，不知道 |

缺少测试条件的渠道保持“待联调”。要带着缺口发布的，由用户逐条接受风险，本文不代签。

## 9. 没有做的

- 没有安装、编译或运行任何组件，没有查任何容器镜像。
- 本文没有核对间接依赖，许可清单第 5 稿只核了其中一部分。“要求的 Go”和“要求的 Node”只看了各包自己的声明。
- 没有核对各平台的服务条款全文和费用。主体要求只核到支付宝、钉钉等页面写明的部分。
- 没有逐个查各组件的安全公告，只核了 pgx。其他组件选定前要补查。
- 没有登录任何平台的后台，也没有查看需要登录才能看的页面。
- 要通过人机检查的页面（腾讯云国际站）没有绕过，按没有读到处理。
- 5.3 至 5.5 只读了标准和文档。没有检查过任何页面的无障碍，没有在浏览器里运行过 CSP，没有输出或抓取过指标。

## 10. 下一步

1. 编码方独立评审本稿，用户再评审。编码方的评审还没有结果，本文不当作已经通过。
2. 许可清单第 5 稿已改 pgx 版本，并补上 3.4 列出的缺项，和 ADR 0003 一起等评审。剩下没有核清的项目，以及四种还没有归类的许可，见许可清单第 4 节。
3. 用户决定 VM-01 至 VM-07。ADR 0017 的 3.3 中，Google 的 100 人问题和 Apple 的会员问题原来写“待核”，可以按 6.5.1 更新，并保留冲突和推断的标记。
4. 有测试账号和测试机以后，按 X-18 实测，再逐条更新核对程度。不能核的，请用户接受风险并写进发布说明。
5. ADR 签字后锁定版本，锁定当天再查一次官方版本和安全公告。

## 11. 评审记录

| 角色 | 结论 | 日期 |
|---|---|---|
| 起草和主审（Claude Opus 5.6） | 草案第 8 稿。同一方起草和复核，不能代替编码方评审 | 2026-12-27 |
| 编码方（GPT-6.3-Astra） | 待填。独立评审还没有结果 | |
| 用户 | 待填（VM-01 至 VM-07，均未决定。VM-07 里只有邮件的范围已由 D68 定下） | |

## 12. 修订记录

- 2026-12-27 第 1 稿：初稿。只查公开资料，没有实测，没有修改规划、基线、ADR 或许可清单，没有提交。
- 2026-12-27 第 2 稿：补核支付宝和钉钉（6.1.1、6.1.2）；阅读情况改按全文、部分、替代、未读四档重数，并逐条核对规划要点有没有答案；分清 pgx 的快照、下限和已安装版本；分享密码与 OWASP 五组逐一比较；缩小 iOS 播放缺口的范围，补地址续签问题；按官方说明改写 Compose 版本名；补 4.8 遗漏类别、4.9 数量、第 7 节出处和建议、8.1 测试账号。没有提交，没有修改其他文件。
- 2026-12-27 第 3 稿：汇入 8 条缺口的两轮补证（新增 6.5），分开写资料回答了什么、每页读了多少、有没有实测；28 条的答案重数为 16、6、1、3、2；写盘的实测编号更正为 PV-02，PV-08 只对应客户端断开；腾讯云的国际站旧资料和国内站现行页分开列；8.1 改为按渠道计数，不推定账号数；第 7 节可补的内容由 2 处增为 5 处；只引用已发布的 ADR。没有实测，没有修改其他文件。
- 2026-12-27 第 4 稿：ADR 0003 第 3 稿发布后，同步本文关于 pgx 建议下限的写法和引用；原来的 v5.14.0 保留作历史记录。Go 漏洞库一条改为写明查询的时间、方法和局限，不再写“会漏掉”。其他内容没有改，也没有新的实测或签字。
- 2026-12-27 第 5 稿：许可清单第 5 稿发布后，同步本文关于清单的写法：pgx 的现行建议与 v5.11.0 历史快照分开写，原来“清单未列”的各项改为清单的结论，补上 Svelte、goose 命令行程序和 rclone 镜像的限制。只改与许可清单有关的陈述，没有重新查版本，也没有新的实测或签字。
- 2026-12-27 第 6 稿：按用户决定 D68 同步邮件范围。8.1 的首版指名第三方渠道由 18 个改为 15 个（登录 8、人机验证 7），通用 OIDC 和通用 SMTP 另计；VM-07 去掉邮件部分。V10 至 V12 的阅读记录、结论和“没有实测”的状态都不变，28 条的统计不变。只改与邮件范围有关的陈述，登录部分没有改，没有重新查资料，也没有新的实测或签字。
- 2026-12-27 第 7 稿：补 §1.2 第 7、8、10 条的资料（新增 5.3 至 5.5）：逐条对照 WCAG 2.2 的 55 条 A 和 AA 条款；读 CSP 第 3 级工作草案中与资源加载有关的条文；读完 Prometheus 指标格式的四页文档，OpenMetrics 2.0 只核对状态。三条都仍标“部分”。ADR 0003 的现行引用由第 3 稿改为已发布的第 4 稿，建议下限不变，历史记录不改。28 条的统计、组件版本、渠道数和待决事项都没有改，也没有新的实测、风险接受或签字。
- 2026-12-27 第 8 稿：ADR 0018 第 4 稿和规划 v0.29 更正邮件资料后，同步 V10、V11。Amazon SES 补上实际写有端口的页面，“密码与访问密钥分开”改为“不同，但不一定独立生成”；SendGrid 的产品页、开发文档和 SMTP 接入页分开写，写明 587 也可能是明文，不能用端口号代替加密确认（6.2、6.4、第 7 节）。前几稿的阅读记录保留，新读的页面注明“第 8 稿另读”。V12 核对无误，没有改。28 条的统计、15 个渠道、P7 至少一家可用的 SMTP 服务都不变；§1.2 第 7、8、10 条仍为“部分”；V10 至 V12 仍未实测，X-18 仍未通过，没有新的风险接受或签字。
