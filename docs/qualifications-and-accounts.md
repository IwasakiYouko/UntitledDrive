<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# 资质与账号清单（P0 第 8 步）

| 项目 | 内容 |
|---|---|
| 状态 | **草案第 3 稿，待用户填写和确认。** 没有人签字，P0 没有通过 |
| 整理日期 | 2026-12-27（UTC） |
| 起草 | Claude Opus 5.6（文档与主审） |
| 依据 | 《开发规划》v0.28 §0.1 的 D68、§4.6.2 至 §4.6.4、§6 的 P0 第 8 步和 P7、§8；《需求基线》B1.20 的 GLB-15、IDP-01 至 04、IDP-12、CAP-04、OTP-01、OTP-02、BD-14、X-01 至 07、X-18、GATE-10；[ADR 0017](adr/0017-quick-login.md)、[0018](adr/0018-email-channels.md)、[0019](adr/0019-captcha-routing.md)、[0011](adr/0011-captcha-and-pow.md)；[版本矩阵](version-matrix.md)；[登录按钮品牌核对](login-button-branding.md) |
| 做法 | 只读公开的官方网页和已有文档。**没有登录任何后台，没有申请或使用账号，没有联系厂商，没有付费，没有访问服务器，没有运行测试** |

规划、基线和《UI/UX 设计》都**未随仓库发布**，本文只写名称、版本和条款。

> **这是公开文件。** 不要在这里填写运营主体名称、备案号、账号、应用编号、联系人、服务器地址或密钥。填好的内容怎样保存，见第 11 节。

## 1. 先看结论

1. 首批登录共 **9 个入口**，人机验证共 **7 个第三方渠道**，邮件只做**通用 SMTP**，不指定服务商（D68）。每个入口单独一行，见第 5、8、9 节。
2. **所有正式结论都是“待确认”。** 没有收到答复，不等于“暂缺”，也不等于“不适用”。
3. 只有用户能回答的三件事：有没有 ICP 备案、运营主体是个人还是企业、VPS 在境内还是境外（第 4 节）。
4. **Apple（X-03）**：官方写明，网站要用“Sign in with Apple”，必须**已有一个在 App Store 上架、并使用此功能的 App**。会员协议还要求网站与这个 App 同名、功能相当。所以**只有网站、没有 App 的部署者，按官方原文不符合条件**；付年费或获批免年费都不能代替 App。X-03 仍待用户确认，确认前不启用（第 6 节）。
5. **Google（X-04）**：只申请基本资料时，不需要敏感权限审核。但要不要做**品牌核实**，官方各页说法不一致，其中正式政策写的是必须。建议对外开放的站点按“要做”准备（第 7 节）。
6. 缺资质不影响开发适配器，只影响启用和真机验收。

## 2. 原文要求

| 出处 | 要点 |
|---|---|
| 规划 §6 P0 第 8 步 | 确认备案、主体、VPS 所在地，“据此确定境内快捷登录能否开通”；测试账号“由你或你的团队申请（本规划不代为开通任何服务）” |
| 规划 §6 P0 验收 | “首批快捷登录提供方的资质条件已逐项确认（具备 / 暂缺 / 不适用）” |
| 规划 §6 P7 前提 | 除登录外，还要确认各验证**渠道**的资质条件，并备好测试账号。邮件只需至少一家可用的 SMTP 服务（D68） |
| X-01 | 三件事“P0 由用户确认并记录”。未满足时，微信两种、QQ、支付宝标“资质暂缺”，不启用；其余不受影响 |
| X-02 | 各登录提供方的开发者账号与应用审核。P0 列清单，用户或其团队申请，P7 真机验收 |
| X-03、X-04 | P0 查 Apple 和 Google 的官方文档全文 |
| X-05 | P7 用至少一家可用的 SMTP 服务和测试人员本人的邮箱端到端实测，加密连接，实际收到邮件；配置 SPF、DKIM、DMARC |
| X-06 | P7 在境内网络实测 reCAPTCHA 和 Turnstile 能否稳定加载 |
| X-07 | 腾讯云、阿里云、极验、Friendly Captcha、hCaptcha 等，P7 各完成一次“通过”和一次“拒绝” |
| GLB-15 | 没有拿到的审批写“未取得”，不能写成已完成 |

P0 验收只点名了登录提供方。人机验证和邮件的条件是 P7 的前提，这里一起列出。

## 3. 怎么读

### 3.1 五件事分开看

前一件成立，不代表后一件成立。

| 事情 | 意思 | 现在 |
|---|---|---|
| 平台条件 | 官方要求什么。来自官方正文 | 部分已读，其余标“待核” |
| 部署方资质 | 这个站点的运营者有没有满足条件 | 全部**待确认** |
| 测试账号 | 有没有可以用来联调的平台账号和测试用户 | 全部**待确认** |
| 启用 | 站点后台有没有打开这个入口或渠道 | 产品默认全部关闭；现在没有部署 |
| 联调 | 有没有用真实账号走通过 | 全部**未做** |

每个自建站点的运营者都要用自己的账号和资质。一个站点具备，不代表别的站点也具备。

### 3.2 正式结论怎么填

| 填写 | 什么时候用 |
|---|---|
| **待确认** | 还没有答复。这是初始状态，不是正式结论 |
| **具备** | 用户在对方后台看到相应条件都已通过，并记下查看日期 |
| **暂缺** | 用户**明确说**没有、没有通过，或现在不打算办 |
| **不适用** | 用户**明确说**这个条件或入口与本站无关，并写明理由 |

- 只有用户或其指定的人能把“待确认”改成正式结论。起草者不代填。
- **待确认的一律不启用**，也不会因为时间过去自动变成别的状态。
- ADR 0017 的 OQ-15 和 ADR 0018 的 MQ-16 提议，把没有确认的标为“资质暂缺”。两项都没有批准。本文分开写，是为了不把沉默当成答复；两种写法都不启用。

### 3.3 开发和开通是两回事

| 工作 | 谁做 | 要不要资质 |
|---|---|---|
| 写适配器，用模拟的提供方测试 | 编码方 | 不要。资质暂缺也照常进行（X-01、X-02） |
| 申请账号、认证、付费、接受对方条款 | 用户或其团队 | 本项目不代办（IDP-12） |
| 填写密钥、测试登录、启用 | 站点的超级管理员 | 要 |
| 真机验收 | 测试人员，用本人的账号 | 要。没有做的写“未测” |

登录入口什么时候能启用，按 ADR 0017 的 3.5：资质暂缺，不能启用；测试登录通过、但没有真机验收，可以启用，并显示“尚未完成真机验证”。

## 4. 全站三件事（X-01）

三件事只有用户能回答，起草者没有推测。

| 事项 | 影响哪些首批入口 | 已有依据 | 用户怎么确认 | 正式结论 |
|---|---|---|---|---|
| 网站有没有 ICP 备案 | 微信网站扫码、QQ 要核对备案信息。微信内、支付宝有没有备案要求，**待核** | ADR 0017 的 3.3 | 确认对外使用的域名是否已备案，备案主体与平台登记的主体是否一致 | 待确认 |
| 运营主体是个人还是企业 | 微信两种、QQ、支付宝。Apple 的个人和组织加入条件也不同（第 6 节） | ADR 0017 的 3.3，版本矩阵 6.1.1、6.5.3 | 确认由谁注册平台账号并签署条款 | 待确认 |
| VPS 在境内还是境外 | 原文把它列为境内入口的判断条件。**没有读到**哪个平台直接按服务器所在地审核 | 规划 §6、X-01 | 查看主机厂商的实例地区 | 待确认 |

通用 OIDC、Google、Apple、Microsoft、GitHub 和通用 SMTP 不受 X-01 影响。个别境内邮件服务商另有主体要求，见第 9 节。

## 5. 首批 9 个登录入口（X-02）

### 5.1 数目

| 数什么 | 数量 | 说明 |
|---|---|---|
| 登录页入口 | **9** | BD-14 和规划 §4.6.3 相同，全部默认关闭 |
| 其中的第三方渠道 | **8** | 除通用 OIDC 以外。微信网站扫码和微信内各算一个，与版本矩阵 8.1 相同 |
| 要准备多少个账号 | **不推定** | 微信的两个入口要两个应用，并绑定到同一个开放平台账号，才能认出是同一个人。其他能不能共用，没有足够资料 |

### 5.2 平台条件

第 3 列来自已读的官方正文。Google 和 Apple 由本文补核，日期是 2026-12-27。QQ 的审核规范在第 2 稿重读。其余沿用 ADR 0017（2026-12-26）和版本矩阵（2026-12-27），没有重读，**都要在开通时到后台再核一次**。

| # | 入口 | 官方写明的条件 | 待核 | 依据 |
|---|---|---|---|---|
| 1 | 通用 OIDC | 没有统一的平台审核，条件由所选的身份系统决定。可以自建测试服务 | 用户用不用、用哪个系统 | ADR 0017 的 3.3；矩阵 8.1 |
| 2 | Google | 云项目和授权页面；回调地址逐字相同，用 https。其余见第 7 节 | 见 7.4 | 第 7 节 |
| 3 | Apple | **自己的、已在 App Store 上架并使用此功能的 App**；有效会员；Services ID。见第 6 节 | 见 6.3 | 第 6 节 |
| 4 | Microsoft | 应用登记。回调地址用 https，区分大小写；允许个人账号时最多 100 个，不能用通配符 | 发布者没有验证时，其他组织的用户会看到什么；登记要什么主体、有没有费用 | ADR 0017 的 3.3 |
| 5 | GitHub | 登记 OAuth App | 主体要求和费用没有专门核过 | ADR 0017 的 3.3 |
| 6 | 微信网站扫码 | 开放平台账号；网站应用和“微信登录”都审核通过。官网要写备案信息，备案主体与登记一致。部分类目要先完成开发者资质认证。回调域名与审核时一致 | 个人主体能不能开通；哪些类目要认证；认证金额和是否年审。官方写明“需支付费用”的一页讲的是移动应用 | ADR 0017 的 3.3；矩阵 6.5.3 |
| 7 | 微信内 | 已认证的服务号；已认证的政府、事业单位、媒体类公众号也可以。授权域名逐个登记 | 哪些主体能认证；费用；授权域名有没有备案要求 | ADR 0017 的 3.3；矩阵 6.1 |
| 8 | QQ | 提交公司或个人资料并审核。网站和回调地址都要备案，并与登记一致。回调不能带端口，不能用 localhost。**上线还要另外审核**：登录功能要先做好，按规范放好按钮，并完善应用名称和图标 | 个人主体能通过哪些类别；P0 时怎样填，见 QL-11 | ADR 0017 的 3.3；QQ 应用审核规范（第 13 节，本稿重读） |
| 9 | 支付宝 | 现行概览写“支付宝企业账号、支付宝个人账号、个体工商户”可以开通网站登录。创建应用要用实名认证的账号，上线前审核名称和图标 | 网站登录的现行接入指南没有读到，开通时可能另有条件；2017 年的旧页面要求公司；备案要求 | 矩阵 6.1.1、6.5.3 |

### 5.3 谁来确认，怎么确认

平台后台的栏目名称可能变化，以当时看到的为准。只需要告诉项目结论，**不要发账号、编号或截图里的私人信息**。

| # | 入口 | 谁 | 到哪里看，看什么 |
|---|---|---|---|
| 1 | 通用 OIDC | 用户或身份系统的管理员 | 能不能新建一个客户端，并登记本站的回调地址。不打算接的，由用户写明 |
| 2 | Google | 用户或其团队 | 云控制台的授权平台：用户类型、发布状态、品牌核实状态、登记的回调地址 |
| 3 | Apple | 开发者账号的持有人或管理员 | **先看有没有自己的、已上架并使用此功能的 App**，没有就不用往下看。有的，再逐项核 6.5。后台能建 Services ID，不等于符合条件 |
| 4 | Microsoft | 用户或其团队 | 应用登记里允许哪些账号类型，回调地址是否已登记 |
| 5 | GitHub | 用户或其团队 | OAuth App 设置里的回调地址 |
| 6 | 微信网站扫码 | 开放平台账号的管理员 | 网站应用和“微信登录”的审核状态；所选类目要不要认证 |
| 7 | 微信内 | 服务号的管理员 | 服务号认证是否有效；网页授权域名是否已登记；是否与第 6 项绑定到同一个开放平台账号 |
| 8 | QQ | QQ 互联账号的管理员 | 开发者资料的审核状态；网站应用是否“已上线”；登记的备案信息是否一致 |
| 9 | 支付宝 | 开放平台账号的管理员 | 网站登录能力是否已开通；应用是否已上线；回调地址是否已登记 |

### 5.4 结论（公开版保持空白）

| # | 入口 | 部署方资质 | 测试账号 | 启用 | 联调 | 确认日期 |
|---|---|---|---|---|---|---|
| 1 | 通用 OIDC | 待确认 | 待确认 | 未启用 | 未做 | |
| 2 | Google | 待确认 | 待确认 | 未启用 | 未做 | |
| 3 | Apple | 待确认 | 待确认 | 未启用 | 未做 | |
| 4 | Microsoft | 待确认 | 待确认 | 未启用 | 未做 | |
| 5 | GitHub | 待确认 | 待确认 | 未启用 | 未做 | |
| 6 | 微信网站扫码 | 待确认 | 待确认 | 未启用 | 未做 | |
| 7 | 微信内 | 待确认 | 待确认 | 未启用 | 未做 | |
| 8 | QQ | 待确认 | 待确认 | 未启用 | 未做 | |
| 9 | 支付宝 | 待确认 | 待确认 | 未启用 | 未做 | |

## 6. Apple 网页登录（X-03）

下面的官方原文都在 2026-12-27 读取，来源见第 13 节。

### 6.1 官方直接写明的

**先看 App 条件**

| 官方页面 | 【官方】写法 | 适用范围 | 是不是强制 |
|---|---|---|---|
| [Configuring your environment for Sign in with Apple](https://developer.apple.com/documentation/signinwithapple/configuring-your-environment-for-sign-in-with-apple)（环境配置），“Enable an App ID”一节 | “For users to authenticate with your web service, you must have an existing app in the App Store that uses Sign in with Apple.” | 网站，以及其他平台上的 App。**按“网络服务”写，没有只限 JS** | **是** |
| [Apple Developer Program License Agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/)（会员协议），3.3.5(C) | “Your Corresponding Products must have the same title and substantially equivalent features and functionality as Your Licensed Application.” Corresponding Product 包括“Your website”；Licensed Application 指已由 Apple 选中并签名分发的 App | 用“Sign in with Apple”的网站。协议把它定义为 API **和** JavaScript 库 | **是** |
| [Usage guidelines for websites and other platforms](https://developer.apple.com/sign-in-with-apple/usage-guidelines-for-websites-and-other-platforms/)（网站使用指南），“Sign in with Apple JS”一节 | “An app on the App Store is required in order to use this API.” | 只说 Sign in with Apple **JS** | **是**，限 JS |
| [Configure Sign in with Apple for the web](https://developer.apple.com/help/account/capabilities/configure-sign-in-with-apple-for-the-web/)（网页配置） | “you must create a Services ID and associate your website to an existing primary iOS, macOS, tvOS, or watchOS App ID enabled for Sign in with Apple.” | 网页登录的后台设置。这一页只写 App ID，没有写上架 | **是** |
| [Register a Services ID](https://developer.apple.com/help/account/identifiers/register-a-services-id/) | “For each website, you can create a Services ID, configure your domain and return URL, and create an associated private key.” 操作人要是账号持有人或管理员 | 登记步骤。没有写 App 条件 | 步骤说明 |
| [Incorporating Sign in with Apple into other platforms](https://developer.apple.com/documentation/signinwithapple/incorporating-sign-in-with-apple-into-other-platforms)（接入其他平台） | 不能使用 JS 框架的 App，可以自己发起跳转。`client_id` 填 App ID 或 Services ID；`redirect_uri` 的说明指向上面的环境配置页 | 手动跳转。写给 **App**，没有提到只有网站的情形，也没有写可以免去 App 条件 | — |
| [Sign in with Apple REST API](https://developer.apple.com/documentation/signinwithapplerestapi) | “To sign in from a web app or other platform, like Android, use Sign in with Apple JS.” | 网页应用。官方给网页指的是 JS 方式 | 指引 |

**再看账号和费用**

| 问题 | 【官方】写法 | 适用范围 |
|---|---|---|
| 哪种账号有这个能力 | iOS、macOS、tvOS、watchOS 四张能力表的“Sign in with Apple”一行，都只有 ADP 一栏打勾。表注：ADP 是“Apple Developer Program membership. Members of this paid program can distribute apps on the App Store.” | App 的能力。表里没有单独的“网站”一行 |
| 免费账号能用什么 | 账号概览的对照表中，“Certificates, Identifiers & Profiles”一行，免费注册没有打勾 | 管理 App ID、Services ID 和密钥的后台 |
| 不交年费行不行 | 会员协议第 8 节：“Your continued use of the Program web portal and Services is subject to Your payment of such fees, where applicable.” 获批免年费的除外 | 开发者计划的后台和服务 |
| 会员内容 | 会员说明页的服务清单列有“Sign in with Apple”：“Let users sign in to your apps and websites using their Apple Account.” | 开发者计划 |
| 费用 | “The Apple Developer Program annual fee is 99 USD”，按地区可能用当地货币，价格可能不同 | 每个会员每年 |
| 个人能不能加入 | 能。个人要达到当地成年年龄，开启双重认证，使用法定姓名 | 个人和个体经营者 |
| 组织怎样加入 | 要有法人资格、D-U-N-S 编号（政府机构除外）、代表组织签约的权限、与组织域名对应的邮箱和公开网站 | 组织 |
| 网址数量 | 个人最多登记 10 个，组织 100 个 | 网页登录 |
| 会员过期 | 不能再进入“Certificates, Identifiers & Profiles” | 开发者计划 |
| 协议终止 | 会员协议 11.3：“You agree to immediately cease all use of the Apple Software and services” | 开发者计划 |

**免年费**（官方称 [fee waiver](https://developer.apple.com/help/account/membership/fee-waivers/)）要同时满足：

- 是法人，并且是非营利组织、经认可的教育机构或政府机构；
- 不是个人、个体经营者或一人公司；
- 没有签署“付费应用协议”，或已经终止；
- 不通过自己的任何 App 销售数字商品或服务。

获批后不付年费，每年续期时要重新确认资格。已经付过的费用不退。没有申请、没有获批的，仍按每年 99 美元计算。**这一页只写免年费，没有写可以免去 App 条件。**

### 6.2 推断

| 推断 | 理由 |
|---|---|
| **由服务器跳转的方式也要有已上架的 App** | 环境配置页的条件针对整个网络服务；跳转方式同样要登记 Services ID 和回调地址，它的官方页面也指向环境配置页；会员协议 3.3.5(C) 同时管 API 和 JS。依据是这几页，**不是把 JS 的规定搬过来**。没有一页点名写“服务器跳转” |
| **网页登录需要有效的开发者计划会员** | 上架 App 要会员；能力表只给 ADP 打勾；标识后台不对免费账号开放；协议写明继续使用后台和服务要付年费，免年费的除外。合起来看是必须，但没有一句话点名写“网页登录要付费” |
| 免年费的会员在能力上没有差别 | 免年费的机构仍然是开发者计划会员，免的是年费。该页没有列出能力限制。App 条件照样要满足 |
| 企业计划（ADEP，每年 299 美元）不能代替 | iOS、tvOS、watchOS 能力表中，ADEP 一栏是空白。账号概览写企业计划能进入标识后台，但没有写有这项能力，所以以能力表为准 |

### 6.3 缺口

1. **只有网站、没有 App 能不能用**：第 1 稿写“没有读到明确说法”，**现已更正**。环境配置页明确要求已有上架的 App。没有读到给纯网站的例外，也没有向 Apple 确认过有没有例外。
2. 会员过期后，已经接好的网页登录会不会马上停止，没有写。协议终止后必须停止使用。
3. 会员协议只读了定义、3.3.5(C)、第 8 节和第 11 节，没有通读。官方写明，以账号里实际接受的版本为准。
4. App 只用 TestFlight、企业内部、定制分发或 App Store 以外的渠道分发时，算不算符合，没有读到。环境配置页写的是“in the App Store”。
5. App 下架以后网页登录怎样处理，没有读到。
6. “同名、功能相当”由谁判断、怎样判断，没有读到。
7. 没有用账号试过，也没有问过 Apple。

核清之前按 X-03 处理：**不启用 Apple 登录**，适配器照常开发。

第 1 稿建议在后台试建 App ID 和 Services ID 来确认，**这个办法不够**：登记步骤里没有写会检查 App 是否上架，建得成也不能证明符合条件。要确认例外，只能由部署者自己向 Apple 询问，并保存书面答复。

### 6.4 哪种情况能开通

四件事互相不能代替：

| 事情 | 说明 | 能不能代替已上架的 App |
|---|---|---|
| App 已上架，并使用此功能 | 自己的 App 在 App Store 里，里面能用“Sign in with Apple” | — |
| 登记了 App ID | 只是后台里的一个标识。没有做出 App 也可能登记 | 不能 |
| 有开发者计划会员 | 取得后台和上架的资格 | 不能 |
| 获批免年费 | 只是不用付年费 | 不能 |

| 部署者的情况 | 按官方原文 | 建议 |
|---|---|---|
| 只有网站，没有 App | **不符合** | 不启用。先不要为网页登录付年费 |
| 有会员，登记了 App ID，但 App 没有上架 | **不符合** | 不启用 |
| 有已上架的 App，但 App 没有使用此功能 | **不符合** | 先在 App 里启用 |
| 有已上架并使用此功能的 App，但与网站不同名，或功能不相当 | **不符合**会员协议 3.3.5(C) | 不启用；有疑问向 Apple 确认 |
| 有已上架并使用此功能的 App，同名且功能相当 | App 条件符合 | 再核 6.5 的其余各项 |

- 网页添加到手机桌面（PWA）不是 App Store 里的 App。
- 本项目首版不提供原生 App（基线把它排在 v2.0）。所以自建站点如果没有另外的、符合上述条件的 App，就属于第一种情况。
- 上表只说明官方条件，**不是用户的正式结论**。5.4 的 Apple 一行仍是“待确认”。

### 6.5 启用前要确认的

逐项由账号持有人查看。有一项没有确认，就不启用。

1. 有自己的 App，已在 App Store 上架，并且 App 里能用“Sign in with Apple”。
2. 网站与这个 App 同名，功能相当。
3. 会员有效，或免年费已获批并在有效期内；已接受现行的会员协议。
4. 这个 App 的 App ID 已作为主 App ID 启用此能力。
5. 已建 Services ID，关联到第 4 项，并登记网站域名和回调地址。
6. 已建私钥，并只填进站点后台。
7. 网站用途不在[使用指南](https://developer.apple.com/sign-in-with-apple/usage-guidelines-for-websites-and-other-platforms/)的禁止清单里。
8. 按钮符合官方规范，见[登录按钮品牌核对](login-button-branding.md)的 4.4。
9. 站点后台的测试登录已通过（ADR 0017 的 3.5）。

如果 Apple 书面答复同意例外，第 1、2 项可以改用这份答复，由用户决定。

## 7. Google 对外使用（X-04）

下面的官方原文都在 2026-12-27 读取，来源见第 13 节。

### 7.1 两种审核不要混淆

| 审核 | 审什么 | 本项目 |
|---|---|---|
| 敏感和受限权限审核 | 读取邮件、云盘等数据的权限。要演示视频和用途说明；受限权限还要每年做安全评估 | **不需要。**【官方】“Sign in with Google does not request sensitive and restricted scopes while authenticating a user.” 前提是只申请 `openid`、邮箱和基本资料。以后加了别的权限，要重新判断 |
| 品牌核实 | 应用名称、标志、主页、隐私政策和域名是不是你的 | 要不要做，官方说法不一致，见 7.2。要做的，**登录按钮也必须符合品牌规范** |

### 7.2 品牌核实：官方说法不一致

| 方向 | 【官方】写法 | 出处 |
|---|---|---|
| 可以不做 | “If your app utilizes only non-sensitive scopes, it is not mandatory for your app to complete the app verification process.” 要显示名称和标志，才要做品牌核实 | 核实帮助中心 |
| 可以不做 | 已发布、未核实：“Any Google user can access. Strongly discouraged.” 授权页不显示名称和标志。100 人上限写在敏感和受限权限之下 | 应用状态概览 |
| **必须做** | “For production apps, brand information must be verified.” | OAuth 2.0 政策 |
| **必须做** | “If your application utilizes Sign in with Google for authentication only, you must submit your application for brand verification.” | 登录应用的政策说明 |
| **必须做** | “You need to go through verification before you launch a user-facing app.” 这一页主要讲敏感和受限权限 | 未核实的应用 |
| 超过 100 人才要做 | “Such apps will need to complete a verification, if they want to grow their user base beyond 100.” | 何时不需要核实 |

- **直接支持的**：不做品牌核实，技术上任何 Google 用户仍然能登录，只是看不到应用名称和标志。
- **判断**：能登录不等于符合政策。OAuth 2.0 政策写明自己是 API 服务条款的一部分，分量比帮助页重，所以**对外开放的站点应按“要做”准备**。
- 版本矩阵 6.5.1 采用的是较宽的说法，当时没有引用这两页政策。本文没有改矩阵，请用户在 QL-05 决定。

### 7.3 按站点情况看

| 站点情况 | 【官方】 | 建议 |
|---|---|---|
| 开发和联调 | 测试状态不需要核实。只申请基本资料时，用户不必在测试名单里，授权不会 7 天过期 | 单独建一个测试项目。政策要求测试和正式环境**必须分开建项目** |
| 只给少数认识的人用 | 政策把“少于 100 人，并且都是你本人认识的人”算作个人用途，不算正式应用 | 可以不做。人数增加前要做 |
| 只给本组织的 Google Workspace 用户 | 用户类型选“内部”，不需要核实 | 可以不做 |
| 对外开放 | 见 7.2 | 按要做准备 |

做品牌核实要准备：

- 一个自己拥有、并用 Search Console 验证过的域名；
- 公开的主页，说明网站的用途，**不能只有登录页**，并链接到隐私政策；
- 隐私政策与主页在同一个域名下，写明怎样使用 Google 用户数据；
- 与实际相符的应用名称、标志和联系邮箱；
- 符合官方规范的登录按钮。【官方】“Following these guidelines on displaying the Sign in with Google button is required for app verification.” 细则见[登录按钮品牌核对](login-button-branding.md)的 4.3。这句话只说明做核实时的要求，**没有说哪些网站必须做核实**，所以不改变 7.2 的判断。

自动核实通常几分钟，转人工时通常 2 至 3 个工作日。通过后要在 7 天内发布，改动名称、标志或域名要重新核实。

### 7.4 缺口

1. 测试状态会不会显示警告：应用受众页写明，只申请基本资料时不显示；应用状态概览写会显示测试提示，没有说基本资料是否例外。
2. 测试状态有没有 100 人上限，也有两种说法：“何时不需要核实”写有，应用受众页写只申请基本资料时不受名单限制。
3. 本站的登录页、关于页和政策页合起来算不算合格的主页，没有核，由部署者提交时确认。
4. 没有读到品牌核实是否收费。
5. 没有实测授权页的显示，也没有实测超过 100 人后的情况。

X-04 写的回退是“仅测试用户可用，A12 提示”。按上表，只申请基本资料时，测试状态并不会把用户限制在名单里。所以**不能靠测试状态来限制谁能登录**，本站仍要靠邀请和注册规则。基线文字没有改。

## 8. 首批人机验证：7 个第三方渠道（X-06、X-07）

内置的计算验证和图形验证码不需要账号，不在这张表里。官方条件沿用 ADR 0011 的 9.1、9.2 和 ADR 0019 的第 3 节，日期 2026-12-26，本轮没有重读。**七家的服务条款、主体要求和价格都没有核。**

| # | 渠道 | 适配器阶段 | 官方写明的条件 | 待核 | P7 真机要做的 |
|---|---|---|---|---|---|
| 1 | Cloudflare Turnstile | P1 | 中国版只含在企业版中 | 普通版在境内能否稳定加载 | 通过和拒绝各一次；境内加载（X-06） |
| 2 | hCaptcha | P1 | 中国访问方案只给企业客户；不支持 `localhost` | 免费额度 | 通过和拒绝各一次 |
| 3 | Google reCAPTCHA | P7 | 新版每个组织每月前 10,000 次免费，要绑定付款方式；旧文档写的额度不同 | 以实际账号显示的为准；经 `www.recaptcha.net` 能否稳定加载 | 通过和拒绝各一次；境内加载（X-06） |
| 4 | Friendly Captcha | P7 | 欧盟专用地址要高级或企业套餐 | 令牌有效期 | 通过和拒绝各一次 |
| 5 | 腾讯云验证码 | P7 | 核对时必须提供访客地址。境内站和国际站的前端脚本不同，不能当成同一套配置 | 国际站的现行资料；两站能否共用账号 | 通过和拒绝各一次 |
| 6 | 阿里云验证码 2.0 | P7 | 地域与接口地址必须对应。用子账号，不用主账号密钥（本项目规则） | 令牌有效期 | 通过和拒绝各一次 |
| 7 | 极验 v4 | P7 | 签名用服务器端密钥计算 | 令牌有效期 | 通过和拒绝各一次 |

令牌有效期没有核清的渠道，按 ADR 0011 的提议不启用。

| # | 渠道 | 谁确认 | 怎么确认 | 部署方资质 | 测试账号 | 启用 | 联调 |
|---|---|---|---|---|---|---|---|
| 1 | Turnstile | 用户或其团队 | 后台能不能为测试域名建立站点密钥 | 待确认 | 待确认 | 未启用 | 未做 |
| 2 | hCaptcha | 同上 | 同上 | 待确认 | 待确认 | 未启用 | 未做 |
| 3 | reCAPTCHA | 同上 | 同上，并查看额度和付款要求 | 待确认 | 待确认 | 未启用 | 未做 |
| 4 | Friendly Captcha | 同上 | 同上，并查看所用套餐 | 待确认 | 待确认 | 未启用 | 未做 |
| 5 | 腾讯云 | 同上 | 服务是否已开通；用的是境内站还是国际站；有没有欠费 | 待确认 | 待确认 | 未启用 | 未做 |
| 6 | 阿里云 | 同上 | 服务是否已开通；所选地域；能否建立最小权限的子账号 | 待确认 | 待确认 | 未启用 | 未做 |
| 7 | 极验 | 同上 | 验证 ID 是否可用；境内还是国际服务 | 待确认 | 待确认 | 未启用 | 未做 |

一个渠道没有账号，就不放进渠道链（X-07）。只用内置验证也能运行。不过按规划，注册、找回密码和发送邮件验证码默认要求第三方强度，没有配置任何第三方时降为内置强度，后台会持续提示。

## 9. 首批邮件：通用 SMTP（X-05）

【已定】首版邮件只做通用 SMTP（D68，ADR 0018 的 MQ-01）。**准备一家能用的 SMTP 服务就够，用哪一家由用户选。** 阿里云 DirectMail、Amazon SES、SendGrid 只作兼容性参考：不要求各备账号，不要求各自联调，也不设单独入口。表里保留它们的官方条件，只在用户正好选了其中一家时使用。

| # | 渠道 | 官方写明的条件 | 待核 | 依据 |
|---|---|---|---|---|
| 1 | 通用 SMTP（任意服务商） | 本项目只接受加密连接（OTP-01） | 用户用哪家，以及那一家的条件 | ADR 0018 的 3.2 |
| 参考 | 阿里云 DirectMail | 发信地址和用户名必须相同；新账户有每日上限 | 主体和实名要求；发信域名的资质要求没有读到 | ADR 0018 的 3.3 |
| 参考 | Amazon SES | **新账号在沙箱里**，只能发给已验证的地址，每天 200 封。要申请转为正式 | 申请所需的材料 | 同上 |
| 参考 | SendGrid | 要先验证发件身份 | 主体要求 | 同上 |

| 需要什么 | 谁 | 怎么确认 | 结论 |
|---|---|---|---|
| 至少一个可用的 SMTP 服务 | 用户或其团队 | 服务商后台能取得 SMTP 主机、端口和密码 | 待确认 |
| 一个能修改 DNS 的发信域名 | 用户或域名管理员 | 能添加 SPF、DKIM、DMARC 记录。项目只给说明，不代配 | 待确认 |
| 收件的测试邮箱 | 测试人员 | 用**本人**的邮箱。不发给其他人 | 待确认 |
| 备用渠道（可选） | 用户 | 主备切换先用模拟服务器测试；要真机测才需要第二个服务 | 待确认 |

- 通用 SMTP 本身不受备案和主体影响（X-01）。境内个别服务商有自己的要求，例如 SendCloud 只提供企业认证，腾讯云邮件推送对新开通的个人用户不支持 SMTP。两家都是扩展候选（ADR 0018 的 3.3）。
- 目标是 p95 不超过 60 秒，**还没有实测**。

## 10. 测试账号需求

### 10.1 三种账号不要混淆

| 种类 | 用途 | 谁准备 |
|---|---|---|
| 平台账号 | 在对方那里建应用、取得编号和密钥 | 用户或其团队 |
| 测试用户 | 像普通用户一样点登录 | 测试人员，用本人的账号 |
| 本站账号 | 用来绑定、解绑和找回密码 | 测试环境里新建 |

此外要有一个**公开的 https 测试域名**，用来登记回调地址。Apple 不接受 IP 地址和 localhost；QQ 要求回调地址已备案，并且不带端口。

### 10.2 登录入口

每个入口都要在桌面和手机各完成一次登录、绑定和解绑（IDP-12.2）。

| 入口 | 平台账号 | 测试用户还要注意 |
|---|---|---|
| 通用 OIDC | 不需要第三方平台账号，可以自建测试服务 | 测试服务里建一个用户即可 |
| Google | 一个，里面的测试项目和正式项目分开 | 用一个邮箱与本站已有账号相同的用户，检查不会自动合并 |
| Apple | 一个有效会员，或被加入有会员的团队；**还要有一个符合 6.4 的已上架 App**。没有的，不能做真机验收，写“未测” | 桌面和手机各一次 |
| Microsoft | 一个 | 规则要能区分**两个不同租户**（IDP-02.2）。自动测试用模拟服务；真机要不要也用两个，见 QL-08 |
| GitHub | 一个 | — |
| 微信网站扫码、微信内 | 一个开放平台账号，下面有一个网站应用和一个已认证服务号 | 用**同一个微信**先扫码、再在微信内登录，检查是否进入同一个账号（IDP-04.2） |
| QQ | 一个通过审核的开发者账号和网站应用 | — |
| 支付宝 | 一个通过审核的应用 | — |

表中的“一个”是能开始测试的最少数量，不是采购数量，也没有计算能否与别的渠道共用。

### 10.3 需要多少

| 类别 | 首批渠道 | 说明 |
|---|---|---|
| 登录 | 8 个第三方渠道，加通用 OIDC | 9 个入口 |
| 人机验证 | 7 | 适配器分在 P1 和 P7，真机测试在 P7 |
| 邮件 | 通用 SMTP，不指名服务商 | 至少一家可用的 SMTP 服务（D68、X-05） |

这些都是**渠道数，不是账号数**。指名的第三方渠道共 15 个：8 个登录和 7 个人机验证，与版本矩阵 8.1 相同；通用 OIDC 和通用 SMTP 另计。登录和人机验证准备哪些由用户决定，对应矩阵的 VM-07。

## 11. 怎样填写

1. 用户先回答第 4 节的三件事。
2. 按 5.3 和第 8 节逐行到后台查看；邮件只看准备使用的那一家（第 9 节）。没有打算接的，写“暂缺”或“不适用”，并写理由。
3. 填在**不公开的副本**里，不要提交到仓库。每行只记：结论、查看日期、确认人的角色。
4. 密钥只填进站点后台，由系统加密保存。不要写进文档、聊天或工单。
5. 9 个登录入口都有正式结论以后，P0 验收中“资质条件已逐项确认”这一条才能提请复核。
6. 公开仓库要不要写出结论、写到什么程度，由用户决定（QL-09）。

| 角色 | 负责 |
|---|---|
| 用户（运营者） | 三件事、正式结论、是否付费、是否接受对方条款 |
| 用户的团队 | 申请账号和审核。由用户指定 |
| 超级管理员 | 在站点后台填写密钥、测试、启用 |
| 编码方 | 适配器和模拟测试，不接触真实资质 |
| 测试人员 | P7 真机验收，只用本人的账号和邮箱 |
| 起草者 | 整理条件和缺口，不代填、不代签 |

## 12. 保留的其他渠道和待决问题

### 12.1 不属于首批的

都保留，按原阶段处理。现在不要求准备资质。

| 类别 | 第二批（v1.1） | 按需或扩展候选 |
|---|---|---|
| 登录 | 微博、钉钉、飞书 / Lark、企业微信（4 个） | Gitee、华为帐号、抖音、百度帐号、GitLab、Discord、Facebook、X、LINE、Kakao、Telegram（11 个） |
| 人机验证 | 网易易盾（1 个） | Arkose Labs、顶象、数美（3 个） |
| 邮件 | — | 腾讯云邮件推送、SendCloud、腾讯企业邮、网易企业邮箱、阿里邮箱企业版、Mailgun、Postmark、Resend、SparkPost、Brevo、Mailjet、Azure（12 个） |

登录合计 9 + 4 + 11 = 24 个，与 ADR 0017 相同。邮件是通用 SMTP 1 个、兼容性参考 3 家、扩展候选 12 个，共 16 个，与 ADR 0018 相同。

### 12.2 待决问题

| 编号 | 问题 | 提议 | 谁定 |
|---|---|---|---|
| QL-01 | 第 4 节的三件事 | 不提议，只有用户知道 | 用户 |
| QL-02 | 9 个登录入口各自的正式结论 | 逐行确认，可以先答一部分 | 用户 |
| QL-03 | 人机验证先准备哪几家（VM-07） | 不代选。没有准备的保持“待联调” | 用户 |
| QL-04 | 邮件准备几家（MQ-01） | **已定**（D68）：至少一家可用的 SMTP 服务，不指定服务商。用哪一家、是否已经可用，仍待确认 | 用户，数量已决定 |
| QL-05 | Google 品牌核实按哪种说法 | 对外开放的站点按“要做”准备；只给少数认识的人用时可以不做 | 用户 |
| QL-06 | 没有符合条件的已上架 App 时，Apple 怎样填 | 记“暂缺”，先不付年费。要争取例外的，先向 Apple 取得书面答复。有符合条件的 App 的，按 6.5 逐项核 | 用户 |
| QL-07 | 微信和支付宝没有核清的主体、类目和费用 | 由申请账号的人在后台确认 | 用户或其团队 |
| QL-08 | Microsoft 真机验收要不要两个租户 | 模拟测试两个租户，真机至少一个 | 用户，P7 前 |
| QL-09 | 填好的副本放在哪里，谁复核；公开仓库写不写结论 | 放在不公开的位置；公开版只写有没有完成确认 | 用户 |
| QL-10 | 资质暂缺时能不能启用。X-01 和《UI/UX 设计》03 的 2.11 写不能；规划 P7 前提写“启用这类提供方时，显示……提醒” | 按 X-01：资质暂缺不启用；有资质、没有真机验收的才提醒 | 用户 |
| QL-11 | QQ 的上线审核要等登录功能做好才能通过，P0 时怎样填 | P0 先核开发者资料和备案，写明“上线审核未做”，结论保持“待确认”。能不能这样通过 P0，由用户定 | 用户 |

QL-04 的数量已由用户决定，其余都没有批准。批准前按规划和基线原文执行。

### 12.3 没有核的

- 没有登录任何平台后台，没有实测任何渠道。
- Google、Apple 和 QQ 审核规范以外的官方页面，没有重读。
- 没有核各家的服务条款全文，Apple 的会员协议只读了 6.3 所列的部分；价格只核了 Apple 的年费。
- 没有核备案本身的办理条件，也没有作法律判断。
- 登录按钮的品牌规范另见[登录按钮品牌核对](login-button-branding.md)，也是草案。
- QQ 审核规范里还有几条讲登录流程，例如不得要求用户填写单独的密码。它们与 ADR 0017 的关系不在本文决定。
- 下面几处写在本稿之前，还没有写上 Apple 的 App 条件，以本文第 6 节为准，等各自下次修订时同步：ADR 0017 的 3.3、版本矩阵 6.5.1、登录按钮品牌核对的第 1 节第 5 项和 8.1。

## 13. 来源

**官方页面，2026-12-27 读取。** 都是公开网页，没有登录。

| 页面 | 读了多少 |
|---|---|
| Apple：[环境配置](https://developer.apple.com/documentation/signinwithapple/configuring-your-environment-for-sign-in-with-apple)、[网站使用指南](https://developer.apple.com/sign-in-with-apple/usage-guidelines-for-websites-and-other-platforms/)、[REST API 总览](https://developer.apple.com/documentation/signinwithapplerestapi) | 正文全文（第 2 稿新增）。页面没有标日期。环境配置页的中文版写法相同 |
| Apple：[接入其他平台](https://developer.apple.com/documentation/signinwithapple/incorporating-sign-in-with-apple-into-other-platforms) | 正文，以及 `client_id`、`redirect_uri`、`response_mode` 三个参数（第 2 稿新增） |
| Apple：[会员协议](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/) | 相关定义、3.3.5(C)、第 8 节、第 11 节（第 2 稿新增）。网页上标有 LYL262、2026-10-29 |
| Apple：[登记 App ID](https://developer.apple.com/help/account/identifiers/register-an-app-id/)、[App 分组](https://developer.apple.com/help/account/capabilities/group-apps-for-sign-in-with-apple/) | 全文（第 2 稿新增） |
| Google：[登录按钮品牌规范](https://developers.google.com/identity/branding-guidelines?hl=en) | 全文，图片除外（第 2 稿新增） |
| QQ：[应用审核规范](https://wiki.connect.qq.com/%E7%BD%91%E7%AB%99%E5%AE%A1%E6%A0%B8%E8%A7%84%E8%8C%83/) | 全文（第 2 稿新增） |
| Apple：能力表 [iOS](https://developer.apple.com/help/account/reference/supported-capabilities-ios/)、[macOS](https://developer.apple.com/help/account/reference/supported-capabilities-macos/)、[tvOS](https://developer.apple.com/help/account/reference/supported-capabilities-tvos/)、[watchOS](https://developer.apple.com/help/account/reference/supported-capabilities-watchos/) | 四张表的表头和“Sign in with Apple”一行。表注只读了 iOS 和 macOS |
| Apple：[网页配置](https://developer.apple.com/help/account/capabilities/configure-sign-in-with-apple-for-the-web/)、[关于 Sign in with Apple](https://developer.apple.com/help/account/capabilities/about-sign-in-with-apple/)、[Services ID](https://developer.apple.com/help/account/identifiers/register-a-services-id/)、[私钥](https://developer.apple.com/help/account/capabilities/create-a-sign-in-with-apple-private-key/) | 全文 |
| Apple：[账号概览](https://developer.apple.com/help/account/basics/about-your-developer-account)、[计划概览](https://developer.apple.com/help/account/membership/programs-overview/)、[加入计划](https://developer.apple.com/help/account/membership/program-enrollment/)、[成为会员](https://developer.apple.com/programs/enroll/)、[免年费](https://developer.apple.com/help/account/membership/fee-waivers/)、[续期](https://developer.apple.com/help/account/membership/renewal/) | 全文 |
| Apple：[会员说明](https://developer.apple.com/programs/whats-included/) | 服务清单部分 |
| Google：[应用状态概览](https://developers.google.com/identity/protocols/oauth2/production-readiness/overview)、[登录应用的政策说明](https://developers.google.com/identity/verification/authentication-policy-compliance)、[登录应用的品牌核实](https://developers.google.com/identity/verification/authentication-verification) | 全文。三页都标明更新于 2026-11-18 |
| Google：[OAuth 2.0 政策](https://developers.google.com/identity/protocols/oauth2/policies) | 除末尾一小段外都读了。标明修改于 2026-08-05 |
| Google：[核实帮助中心](https://support.google.com/cloud/answer/13463073?hl=en)、[何时不需要核实](https://support.google.com/cloud/answer/13464323?hl=en)、[核实要求](https://support.google.com/cloud/answer/13464321?hl=en)、[应用受众](https://support.google.com/cloud/answer/15549945?hl=en)、[未核实的应用](https://support.google.com/cloud/answer/7454865?hl=en) | 全文 |
| Google：[品牌设置](https://support.google.com/cloud/answer/15549049?hl=en) | 除末尾版本说明外都读了 |

**其他依据**

| 文档 | 用在哪里 | 是否随仓库发布 |
|---|---|---|
| 《开发规划》v0.28、《需求基线》B1.20 | 范围、阶段、条款 | 否 |
| 《UI/UX 设计》03 的 2.11 | 资质暂缺不能启用 | 否 |
| [ADR 0011](adr/0011-captcha-and-pow.md)、[0017](adr/0017-quick-login.md)、[0018](adr/0018-email-channels.md)、[0019](adr/0019-captcha-routing.md) | 平台条件和待决项。都没有签字 | 是 |
| [版本矩阵](version-matrix.md) 6.1、6.5、8.1 | 微信、支付宝的补核；渠道数 | 是 |

## 14. 评审记录

| 角色 | 结论 | 日期 |
|---|---|---|
| 起草和主审（Claude Opus 5.6） | 草案第 3 稿。同一方起草和复核，不能代替独立评审 | 2026-12-27 |
| 编码方（GPT-6.3-Astra） | 待填 | |
| 用户 | 待填（QL-04 的数量已由 D68 决定，其余**均未决定**） | |

## 15. 修订记录

- 2026-12-27 第 1 稿：初稿。补核 Apple 会员和 Google 对外使用的官方条件，其余沿用已发布的文档。没有修改规划、基线、《UI/UX 设计》、ADR、版本矩阵或其他文件。
- 2026-12-27 第 2 稿：更正 Apple 的条件。官方写明网站必须已有上架并使用此功能的 App，会员协议要求网站与 App 同名、功能相当；补免年费与 App 条件的区别、各种情况能否开通（6.4）和启用前清单（6.5）；撤回“在后台试建”的确认办法。Google 一节补登录按钮规范与品牌核实的关系，结论不变。QQ 补上线审核的前提，新增 QL-11。9 个入口的结论仍全部“待确认”。没有修改其他文件。
- 2026-12-27 第 3 稿：按用户决定 D68 同步邮件口径。邮件只做通用 SMTP，准备一家可用的服务即可，不指定服务商；DirectMail、Amazon SES、SendGrid 改为兼容性参考（第 9 节）；指名的第三方渠道由 18 个改为 15 个（10.3）；QL-04 改为数量已定。登录和人机验证没有改，所有正式结论仍为“待确认”，没有重新读取官方页面。
