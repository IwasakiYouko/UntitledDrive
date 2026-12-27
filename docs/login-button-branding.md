<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# 登录按钮品牌规范核对（P0 第 3 步）

| 项目 | 内容 |
|---|---|
| 状态 | **草案第 2 稿，待审。** 用户没有签字，P0 没有通过 |
| 整理日期 | 2026-12-27（UTC） |
| 起草 | Claude Opus 5.6（文档与主审） |
| 依据 | 《开发规划》v0.27 §4.6.3、§6 的 P0 第 3 步；《需求基线》B1.19 的 BD-14、IDP-04、IDP-09、IDP-12、THM-02、X-03、X-04；《UI/UX 设计》01 的 U6.1a 和 U6.9-1、04 的 §1.3a 和 §3.2、05 的登录文案、06 的 P0-12；[ADR 0017](adr/0017-quick-login.md)、[0012](adr/0012-ui-components-and-tokens.md)；[资质与账号清单](qualifications-and-accounts.md) |
| 做法 | 只读公开的官方网页。**没有登录，没有申请账号，没有联系厂商，没有下载、收集或重绘品牌图片，没有运行测试** |

规划、基线和《UI/UX 设计》都**未随仓库发布**，本文只写名称、版本和条款。

## 1. 先看结论

1. 24 个入口都查过，各占一行。**首批 9 个里，4 个读到了网页登录按钮的规则**：Google、Apple、Microsoft、QQ。GitHub 只有通用的标志规则。支付宝只读到收银台的素材说明。微信两个入口都没有读到按钮规则。通用 OIDC 不是品牌，不适用。
2. **按钮只写“Google”不行。**官方明确反对。Apple 只允许三种固定标题。Microsoft 和 QQ 也有官方文字。这四家不能用默认的“图标 + 名称”（第 7 节）。
3. 现有设计有 6 处与官方规则冲突，最重要的是：**临时故障时把图标变灰、奇数时最后一个按钮占满一行、纯黑模式下的 Apple 白色按钮**（第 6 节）。
4. **能不能把品牌图片放进开源仓库，没有一家明确同意。** QQ 的版权声明还写着不得与其它产品捆绑。设计要求图标随程序打包，这一点要用户决定（SB-06）。
5. **Apple（X-03）**：官方环境配置页写明，用户要在网站上用这种登录，必须**已有一个在 App Store 上架、并使用此功能的 App**。这一条针对整个网络服务，不只限 JS。所以只有网站、没有 App 的部署者，按官方原文不符合条件。服务器跳转方式同样适用，是本文的推断，官方没有点名写。X-03 仍待用户确认，**不启用**（第 8 节）。
6. QQ 的页面规范也管登录以后的页面：显示用户名处“应该同时显示”昵称和头像，首次登录“需提供欢迎页面”。现方案不使用 QQ 头像，也没有查到欢迎页（第 11 节）。
7. 没有读到规则，不等于没有规则，也不等于可以随便用。

## 2. 原文要求

| 出处 | 要点 |
|---|---|
| 规划 §4.6.3、基线 IDP-09 | 按钮带文字，“符合各家品牌规范（P0 逐家核对）” |
| D35 | 按钮是“小品牌图标 + 提供方名称”，图文整体可点。品牌规范有固定文案或样式时，**以品牌规范为准** |
| 01 的 U6.1a | 图标 20×20，按钮高 40（手机 44），每行 2 个。不为适配主题改动品牌图标的颜色和比例。图标用官方文件，随程序打包，不远程加载 |
| 01 的 U6.9-1 | 规则与 D35 冲突时，“列出来请用户决定，不自行取舍” |
| D42 | 临时故障的按钮保留、置灰，并写“暂时不可用” |
| 06 的 P0-12 | 核对强制文案、按钮样式、图标版本与授权。这是 P0 核对项，不是基线验收编号；IDP-09.1 至 09.6 仍在 P7 验收 |
| BD-14 | 首批 9 个入口，全部默认关闭 |

## 3. 怎么读

三件事分开看，一件满足不代表另一件满足：

| 事情 | 问的是什么 |
|---|---|
| 按钮样式 | 文字、颜色、大小、留白怎样做 |
| 商标和素材 | 能不能用这个名称和图片，能不能再分发 |
| 上线审核 | 对方会不会检查，不合格会怎样 |

| 标记 | 意思 |
|---|---|
| **硬** | 官方用了“必须”“只能”“不得”一类的词 |
| 建议 | 官方用了“建议”“推荐” |
| 【计算】 | 本文按官方色值算出的对比度，没有渲染 |
| 没有读到 | 查过，但没有找到或打不开正文 |

只记**网页端**适用的内容。只写给 App 或小程序的规则，会注明，不拿来代替网页规则。

## 4. 首批 9 个入口

### 4.1 总表

| # | 入口 | 网页按钮规则 | 商标和素材 | 上线审核会不会看按钮 | 缺口 |
|---|---|---|---|---|---|
| 1 | 通用 OIDC | 不适用。用管理员填写的名称和中性钥匙图标 | 不使用 OpenID 标志 | 由所接的系统决定 | 4.2 |
| 2 | Google | **已读到** | 可下载预先批准的按钮。没有写明的用法要书面同意 | 会。做应用核实时必须符合 | 4.3 |
| 3 | Apple | **已读到** | 只能用官方标志文件 | 网站必须遵守。没有读到网站是否逐个审核 | 4.4 |
| 4 | Microsoft | **已读到**，尺寸在图里没有读 | 可下载官方按钮，不得改标志 | 没有读到 | 4.5 |
| 5 | GitHub | 没有读到专门的登录按钮规则 | 有标志规则，写明要书面许可 | 没有读到 | 4.6 |
| 6 | 微信网站扫码 | **没有读到** | 协议正文没有读到 | 审核规范没有提到登录按钮 | 4.7 |
| 7 | 微信内 | **没有读到** | 同上 | 没有读到 | 4.7 |
| 8 | QQ | **已读到** | 有版权声明，限制很严 | 会。审核规范第 2 节、第 6 节第 3 项 | 4.8 |
| 9 | 支付宝 | 只有收银台的素材说明，**没有读到网页登录的** | 同左 | 没有读到 | 4.9 |

### 4.2 通用 OIDC

- 它是协议，不是品牌。按 U6.1a 用中性钥匙图标，不用 OpenID 标志。
- OpenID 基金会对自己的标志有规则：整体显示，不拆分、不变色、不叠加，底色用纯浅色或纯深色。本项目不用这个标志，所以没有影响。
- 管理员可以自己填名称。如果填的是某家公司的品牌名，那一家的规则由部署者自己核对。

### 4.3 Google

| 项目 | 官方内容 | 性质 |
|---|---|---|
| 文字 | 推荐“Sign in with Google”“Sign up with Google”“Continue with Google”，允许并鼓励翻译 | 建议 |
| 只写“Google” | “Don't Use the term "Google" by itself in the button to represent the action of Sign in with Google.” | **硬** |
| 标志 | 只能用标准彩色 G，不能改大小和颜色，不能用单色版，不能自己画，不能用旧版 | **硬** |
| 标志的底色 | 一处写必须放在白底上；另一处只禁止放在浅色、深色、中性三种以外的底色上，并给出了深色按钮。**两处不完全一致** | 待核 |
| 三种配色 | 浅色：底 `#FFFFFF`，边 `#747775`，字 `#1F1F1F`。深色：底 `#131314`，边 `#8E918F`，字 `#E3E3E3`。中性：底 `#F2F2F2`，无边，字 `#1F1F1F` | 自制时照此 |
| 字体和留白 | Google Sans Medium 14/20。网页：标志左 12、标志右 10、文字右 12 px | 自制时照此 |
| 形状和大小 | 矩形或药丸形。可以缩放，但标志不能变形 | 可定制 |
| 与其他按钮 | 至少同样显眼，大小和视觉分量相近 | 列在最佳做法里 |
| 官方组件 | “推荐”用官方 SDK。也可以用官方生成的 HTML、下载的按钮图片，或自制 | **不强制** |
| 核实 | “Following these guidelines on displaying the Sign in with Google button is required for app verification.” | **硬**，做核实时适用 |

页面标明更新于 2026-07-07，全文已读。示例图片没有看。

### 4.4 Apple

| 项目 | 官方内容 | 性质 |
|---|---|---|
| 文字 | 只能用三种标题：Sign in with Apple、Sign up with Apple、Continue with Apple | **硬** |
| 颜色 | 标志和标题只能同为黑色或同为白色。底色整体保持黑或白 | **硬** |
| 白色按钮 | 用在对比足够的深色背景上 | 用法说明 |
| 白底加边框 | 用在白色或浅色背景上；避免用在深色背景上 | 用法说明 |
| 黑色按钮 | 用在白色或浅色背景上，**不要用在黑色或深色背景上** | **硬** |
| 大小 | 保持最小宽 140、高 30，四周留白至少是高度的 1/10 | **硬**；数值注明供参考 |
| 字号 | 标题与按钮高度保持系统比例，约 43%。官方例子：高 44 用 19 | **硬**；同页又允许调整字号，见 SB-05 |
| 右侧留白 | 标题到右边至少是按钮宽度的 8% | **硬** |
| 标志 | 只能用 Apple 设计资源里的文件，高度与按钮相同，不裁剪，不加上下留白，不能自己画 | **硬** |
| 形状 | 带文字的按钮是矩形，圆角可以改 | 可定制 |
| 可以改的 | 字体、字重、全大写、边框、阴影、轻微纹理 | 可定制 |
| 与其他按钮 | **不能比其他登录按钮小**，避免让人滚动才能看到 | **硬**；避免滚动是建议 |
| 官方组件 | 可以自制，例如为了让多个登录按钮的标志对齐 | **不强制** |
| 适用网站 | “Your website or app must follow the design guidelines” | **硬** |

这里只讲按钮。部署者能不能开通 Apple 登录，先看第 8 节。

设计指南的变更记录停在 2022-09-14。英文版全文已读，中文版和日文版只核对了标题。写明会逐个检查自制按钮的是 App Review，没有写网站怎样检查。

### 4.5 Microsoft

| 项目 | 官方内容 | 性质 |
|---|---|---|
| 文字 | 标志与“Sign in with Microsoft”一起用。放不下时可以缩短为“Sign in” | 指引 |
| 配色 | 浅色和深色两种，都有官方图片 | 可选 |
| 标志 | 不得改动 | **硬** |
| 说明文字 | 可以配合使用“work or school account”；不要用“enterprise account”“business account”“corporate account” | **硬** |
| 不对用户出现 | Azure、Active Directory、“Microsoft 365 ID”“Azure ID” | **硬** |
| 尺寸和留白 | 有一张“推荐尺寸”图，数字只在图里，**没有读** | 待核 |
| 官方组件 | 没有要求 | — |

正文日期 2023-12-15，页面更新于 2026-12-05，全文已读。微软的商标总规则拒绝自动读取，没有读到。

### 4.6 GitHub

| 项目 | 官方内容 | 性质 |
|---|---|---|
| 标志颜色 | 只用白色或黑色，少数情况用灰色或绿色 | **硬** |
| 改动 | 不得改颜色、尺寸，不得变形、加阴影或渐变 | **硬** |
| 单独使用标志 | 只在 GitHub 自己的环境，或品牌已经清楚的地方 | 用法说明 |
| 显眼程度 | 不能比自己的产品名称和标志更显眼 | 用法说明 |
| 表示集成 | 可以用“允许的”标志，说明自己的项目与 GitHub 集成 | 允许 |
| 许可 | “Do not use GitHub trademarks, logos, or artwork without GitHub's prior written permission.” | **硬** |

- 后两行放在一起，**看不出登录按钮要不要另外申请许可**。没有写登录按钮的段落。
- 官方教程的示例链接写“Login with GitHub”，这是代码示例，不是品牌规定。
- “尺寸不得改动”怎样理解，也没有说明。按比例缩小算不算改动，待核。

### 4.7 微信的两个入口

两个入口用不同的平台账号和流程，分开查，结果都是**没有读到按钮规则**。

| 项目 | 微信网站扫码 | 微信内 |
|---|---|---|
| 读了什么 | 两份网站应用登录指南（编辑于 2026-06-25、2026-05-27）、网站应用审核规范（2026-03-19） | 网页授权文档（2026-07-04），只按关键字查了按钮、图标、样式 |
| 按钮文字、图标、颜色 | 没有写 | 没有写 |
| 有关的内容 | 可以跳转到微信页面，也可以把二维码嵌进网页。嵌入时支持浅色和深色，扫码区建议至少 220×220 px | 需要用户确认的授权，应在用户点按钮时发起。不规范发起的，会进入网页快照页 |
| 应用资料 | 应用名称和图标不得含“微信”“腾讯”等品牌。这说的是**本站自己的**名称和图标 | 没有读到 |

- 《微信开放平台开发者服务协议》的正文由脚本加载，没有读到。微信设计团队的品牌资源页也只有外壳。
- 另一份《微信开发者平台服务协议》写明，“微信”等标识未经腾讯书面许可不得使用。**它管的是另一个平台**，不能直接套用，只说明不能默认可以用。
- 登录指南写明，电脑上已登录微信客户端时可以直接确认，不必扫码。所以“微信扫码登录”不总是准确。是否改字不属于品牌要求，这里只提示。

### 4.8 QQ

“审核规范”指[应用审核规范](https://wiki.connect.qq.com/%E7%BD%91%E7%AB%99%E5%AE%A1%E6%A0%B8%E8%A7%84%E8%8C%83/)，“页面规范”指[网站前端页面规范](https://wiki.connect.qq.com/%E7%BD%91%E7%AB%99%E5%89%8D%E7%AB%AF%E9%A1%B5%E9%9D%A2%E8%A7%84%E8%8C%83/)。

| 项目 | 官方内容 | 性质 | 出处 |
|---|---|---|---|
| 标志 | 用腾讯提供的标准“QQ登录”标识，不允许做任何修改 | **硬** | 审核规范第 2 节；页面规范第 1 节 |
| 文字 | 小图标加文字时，文字可以稍作调整，但必须标有“QQ登录”“QQ”“登录”相关文字 | **硬** | 审核规范第 2 节第 2 项 |
| 旁边的说明 | 中、小图标旁“建议增加说明文字”，例如“QQ登录”“QQ账号登录” | 建议 | 页面规范 2.3 |
| 规格 | 长图标 230×48、170×32、120×24、105×16；中图标 63×24、50×16；小图标 16×16 加文字。素材页另有 24×24 和 76×24，各有蓝色和**灰色** | 可选 | 页面规范 1.1 至 1.3；视觉素材页 |
| 位置 | 必须容易找到。建议放在首页、登录页和注册页 | **硬**；具体页面是建议 | 页面规范 2.1、2.2 |
| 审核 | 必须按规范放置按钮，否则腾讯有权单方面中止服务。首页、注册页、登录页等页面的主要位置没有入口，是常见的驳回原因 | **硬** | 审核规范第 2 节、第 6 节第 3 项 |
| 版权 | 素材“仅供开发应用使用”。未经书面许可，不得复制、修改、传播，或“与其它产品捆绑使用” | **硬** | 视觉素材页 |
| 服务停止后 | 必须立即删除按钮和图标 | **硬** | 开发者协议 2.5.6 |
| 官方组件 | 有 JS 组件，不强制 | — | 放置按钮页 |

四个页面全文已读；开发者协议只查了标识条款。没有读到深色背景、净空和英文、日文文字的规则。灰色图标是什么用途，官方没有说明。

### 4.9 支付宝

- 读到的“界面规范”是**收银台**的：建议使用标准 Logo 和按钮标识，并提供素材包。写明的范围是收款和其他相关产品的接口功能，没有单独写网页登录。
- 另有一份“APP支付宝登录界面规范”，正文没有读到。它写给 App，读到了也不能代替网页规则。
- 网页登录的按钮文字、颜色、大小、净空和标志许可，都没有读到。

## 5. 其余 15 个入口

都保留原阶段，**现在不做，也不影响首批**。做到哪一家，再重读一次。

### 5.1 第二批（v1.1，4 个）

| # | 入口 | 已读到的 | 缺口 |
|---|---|---|---|
| 10 | 微博 | 标识页提供 16 至 64 px 的 Logo、图标和按钮图片，**2011 年的旧页面**。登录按钮设置页有按钮、图标加文字、文字三种样式，尺寸 200×50、145×35、100×25、85×20。审核时会看页面上有没有可用的微博组件 | 能不能改颜色、许可条件、深色背景 |
| 11 | 钉钉 | 官方设计页的搜索摘要提到有《钉钉品牌授权规范手册》和标志素材 | 正文没有读到，**不能当依据** |
| 12 | 飞书 / Lark | 在网页登录概述里按关键字查过，没有提到按钮、图标或品牌 | 没有找到品牌规则。飞书和 Lark 可能不同，也没有核 |
| 13 | 企业微信 | 设计资源页提供登录按钮下载，说明是给**第三方服务商网站**用的。登录组件不支持自定义样式，只能选面板大小 | 企业自建应用能不能用同一套按钮；按钮使用指南没有读 |

### 5.2 按需（11 个）

| # | 入口 | 已读到的 | 缺口 |
|---|---|---|---|
| 14 | Gitee | 没有读到。OAuth 文档页只有外壳 | 全部 |
| 15 | 华为帐号 | 有一份“华为帐号登录图标使用规范”，正文没有读到 | 全部。搜索摘要里的数字没有采用 |
| 16 | 抖音 | 没有读到。登录文档页只有外壳 | 全部 |
| 17 | 百度帐号 | 没有找到 | 全部 |
| 18 | GitLab | 商标规则（2024-07-03）写明，把标志用在**网站登录按钮**上的申请“will generally be refused”。名称可以如实使用，首次出现要加 TM 并写商标声明 | 自建 GitLab 是否相同 |
| 19 | Discord | 标志可用彩色、黑色或白色，不得改动、变形或改色。除规则写明的用法外都要许可，**没有写登录按钮** | 登录按钮要不要许可 |
| 20 | Facebook | 用官方“f”标志，放在文字前，不得改动。首选“Continue with Facebook”或“Login with Facebook”。颜色用蓝白，做不到时用黑白。文字必须在按钮内 | 同一页写了 `#1877F2` 和 `5890FF` 两种蓝色 |
| 21 | X | “Sign in with X”必须至少与其他登录方式同样显眼。登录后必须显示对方的 X 账号、头像和标志 | 品牌素材页拒绝自动读取 |
| 22 | LINE | 底色只能用 `#06C755`，字和标志用白色；停用时另有规定颜色。文字不能换行。官方给出了多语言文字：简体中文“用LINE帐号登录”，日文“LINEでログイン”。装按钮即视为同意使用条款，条款允许免费使用，不得改图；对方要求更新图片时必须立即更新 | 能不能在开源仓库再分发 |
| 23 | Kakao | 底色 `#FEE500`，标志 `#000000`，文字为 85% 黑，圆角 12。必须有标志。只给出韩文和英文文字 | 中文和日文文字；许可条件 |
| 24 | Telegram | 支持标准 OIDC，也有官方按钮组件，可选圆角、边框、图标等样式。标志页允许用于插图和“转发到 Telegram”按钮等，但不能让人误以为是官方 | 不用官方组件时，登录按钮怎样做 |

首批 9 + 第二批 4 + 按需 11 = **24 个**，没有重复，与 ADR 0017 相同。

## 6. 与现有设计的冲突

下面只列问题和建议。**没有改设计、主题或画面。**

| # | 现有设计 | 官方规则 | 涉及 | 建议 | 决定 |
|---|---|---|---|---|---|
| 1 | 默认只写名称，如“Google”“Apple” | Google 反对；Apple 只允许三种标题；Microsoft、QQ 有官方文字 | Google、Apple、Microsoft、QQ | 改用第 7 节的官方文字。D35 已写“以品牌规范为准”，不算推翻 | SB-01 |
| 2 | 纯黑模式的填充区域不亮于 `#161616` | Apple 的黑色按钮不能用在深色背景上，白色按钮远超上限 | Apple | 把 Apple 白色按钮列为例外，与 ADR 0012 的 UQ-05 一起定 | SB-02 |
| 3 | 临时故障时图标变浅灰，按钮里再加一行 12 px 小字（D42） | Google 禁止单色 G；Apple 只能黑或白；Microsoft、QQ 不得改标志；GitHub 不得改颜色 | 首批 5 家 | 标志不变色。“暂时不可用”放在按钮**外面**，同时保留停用状态和读屏说明。D42 的“置灰”是用户决定，要由用户改 | SB-03 |
| 4 | 奇数时最后一个按钮占满一行 | Apple 不能比其他按钮小；Google 要大小相近 | Apple、Google | 启用这两家时，所有按钮同宽，或改为每行一个 | SB-04 |
| 5 | 名称统一 14 px | Apple 按高度的 43%：高 40 约 17，高 44 是 19 | Apple | 先按官方比例做，再看是否放得下 | SB-05 |
| 6 | 图标 20×20，随程序打包 | QQ 只提供 16、24 等固定大小；GitHub 不得改尺寸。各家都没有写可以在开源仓库再分发 | 全部具名品牌 | 见 SB-06 | SB-06 |

下面几项没有冲突：

- **不远程加载**：Google、Apple、QQ 的官方组件都要加载对方脚本，会在用户点按钮之前向对方发请求，与 ADR 0017 不符。三家都不强制用组件，所以可以用本地按钮。
- **Apple 在苹果设备上排第一**：Apple 没有要求排第一，也没有禁止。Google 要求同样显眼，没有规定顺序。
- **大小**：桌面按钮宽 186、高 40，手机高 44，都超过 Apple 的最小值。按钮间距 8，也超过高度的 1/10。
- **图标加载失败时只显示名称**：这是故障时的临时情形，首批没有读到针对它的规则。但 Google 要求按钮始终带彩色 G，所以应尽量避免，例如把图标直接写进页面。

### 6.1 六种主题

| 主题 | Google | Apple | Microsoft | QQ |
|---|---|---|---|---|
| 樱粉浅色、蔚蓝浅色 | 浅色版。边框对底色 4.53【计算】 | 黑色，或白底加边框 | 浅色版 | 官方彩色图标 |
| 樱粉深色 | 深色版。边框 5.30【计算】 | 白色 | 深色版 | 没有读到深色规则 |
| 蔚蓝深色 | 深色版。边框 5.11【计算】 | 白色 | 深色版 | 同上 |
| 樱粉纯黑、蔚蓝纯黑 | 深色版。底色 `#131314` **没有超过**纯黑上限，边框 6.11【计算】 | 白色**超过上限**（SB-02） | 深色版的色值没有读到，待核 | 同上 |

- 对比度按面板底色 `surface` 计算。边框都不低于 3:1。
- GitHub 用黑色或白色标志即可，放在普通按钮底上，按钮本身不必改色。
- 微信两种和支付宝没有依据，不填颜色。
- 品牌按钮不跟随站点自定义配色。

### 6.2 窄屏和可访问性

| 问题 | 说明 |
|---|---|
| 320 px 宽、每行两个 | 假设左右边距各 16、间距 8，每个按钮约 140 px，刚好是 Apple 的最小宽度，官方文字很可能放不下。建议窄屏改为每行一个，**待实测** |
| 长文字省略 | Apple 的标题和 Google 的动作文字被截断后就不完整了。品牌按钮不宜省略，应换成每行一个 |
| 读屏名称 | 现在写“使用 X 登录”。可见文字换成官方文字后，读屏名称要包含完全相同的文字，例如“通过 Apple 登录” |
| 滚动 | Apple 建议不要让人滚动才看到按钮。登录按钮在密码表单下方，手机上要实测 |
| QQ 长图标 | 文字画在图片里，不能放大或翻译。建议用“小图标 + 文字” |
| 按需渠道的对比度 | LINE 的白字对绿底 2.26、Facebook 的白字对蓝底 4.23【计算】，都低于 4.5。LINE 没有别的配色；Facebook 可以用黑白。做到时再定 |

## 7. 三种语言的文字

只写官方页面里出现过的文字。**没有依据的写“待核”，不自行翻译。**

| 入口 | 中文 | 英文 | 日文 | 说明 |
|---|---|---|---|---|
| Google | 使用 Google 账号登录 | Sign in with Google | Google でログイン | 中文页的建议文字又写作“通过 Google 登录”。允许翻译 |
| Apple | 通过 Apple 登录 | Sign in with Apple | Appleでサインイン | 日文中间没有空格，不能换成“ログイン” |
| Microsoft | 通过 Microsoft 登录 | Sign in with Microsoft | Microsoft でサインイン | 中文和日文取自官方翻译页，同页还有别的写法。以官方按钮图片或术语库为准，待核 |
| GitHub | 待核 | 待核 | 待核 | 没有固定文字。可沿用本站写法 |
| QQ | QQ登录 | 待核 | 待核 | 中文写在官方规范里 |
| 微信网站扫码、微信内 | 待核 | 待核 | 待核 | 本站现有写法没有官方依据，也没有读到禁止 |
| 支付宝 | 待核 | 待核 | 待核 | 同上 |
| 通用 OIDC | 管理员填写 | 管理员填写 | 管理员填写 | 不适用品牌文字 |

注册页要不要用“Sign up with…”，官方允许但不强制。为了简单，建议统一用登录文字。

## 8. 与 X-03、X-04 有关的原文

### 8.1 Apple：没有 App 的网站

完整的条件、缺口和启用前清单在[资质与账号清单](qualifications-and-accounts.md)第 2 稿的第 6 节，以那里为准。这里只列与本文有关的原文。

| 官方页面 | 【官方】写法 | 适用范围 | 是不是强制 |
|---|---|---|---|
| [Configuring your environment for Sign in with Apple](https://developer.apple.com/documentation/signinwithapple/configuring-your-environment-for-sign-in-with-apple)（环境配置），“Enable an App ID”一节 | “For users to authenticate with your web service, you must have an existing app in the App Store that uses Sign in with Apple.” | 网站，以及其他平台上的 App。按“网络服务”写，没有只限 JS | **是** |
| [Apple Developer Program License Agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/)（会员协议）3.3.5(C) | “Your Corresponding Products must have the same title and substantially equivalent features and functionality as Your Licensed Application.” | 使用此功能的网站。协议把此功能定义为 API 和 JavaScript 库 | **是** |
| [Configure Sign in with Apple for the web](https://developer.apple.com/help/account/capabilities/configure-sign-in-with-apple-for-the-web/)（网页配置） | “you must create a Services ID and associate your website to an existing primary iOS, macOS, tvOS, or watchOS App ID enabled for Sign in with Apple.” | 网页登录的后台设置。这一页没有写上架 | **是** |
| [Sign in with Apple usage guidelines for websites and other platforms](https://developer.apple.com/sign-in-with-apple/usage-guidelines-for-websites-and-other-platforms/)（网站使用指南），“Sign in with Apple JS”一节 | “An app on the App Store is required in order to use this API.” | 只说 Sign in with Apple **JS** | **是**，限 JS |
| 同上 | “If Sign in with Apple is enabled in your app on the App Store, we recommend offering Sign in with Apple on any associated websites” | 已有 App 的配套网站 | 建议 |
| [Incorporating Sign in with Apple into other platforms](https://developer.apple.com/documentation/signinwithapple/incorporating-sign-in-with-apple-into-other-platforms)（接入其他平台） | 不能使用 JS 框架的 App，可以自己发起跳转。`redirect_uri` 的说明指向环境配置页 | 写给其他平台的 **App**。没有提到只有网站的情形，也没有写可以免去 App 条件 | — |
| [设计指南](https://developer.apple.com/design/human-interface-guidelines/sign-in-with-apple) | 可以在每个版本的 App 或网站提供，包括非 Apple 平台 | 设计上的总说明，没有谈资格 | — |

五件事分开看，后面四件都不能代替第一件：

| 事情 | 官方依据 |
|---|---|
| 有自己的 App，已在 App Store 上架并使用此功能 | 环境配置页 |
| 网站与已获 Apple 签名分发的 App 同名、功能相当 | 会员协议 3.3.5(C) |
| Services ID 关联到已启用此能力的主 App ID | 网页配置页 |
| 开发者计划会员 | 能力表等，见资质清单 6.1、6.2。“网页登录需要会员”是推断 |
| 年费，或获批免年费 | 资质清单 6.1。只涉及费用，没有写可以免去 App 条件 |

- **官方明示**：网站要用这种登录，必须已有上架并使用此功能的 App。只有网站、没有 App 的，按原文不符合条件。
- **推断**：服务器跳转方式也在这一条之内。理由是环境配置页针对整个网络服务，跳转方式的官方页面也指向它。**没有一页点名写“服务器跳转”。**
- **没有读到**：给纯网站的例外。也没有向 Apple 确认过。
- X-03 保持待确认，**不启用 Apple 登录**，适配器照常开发。Apple 怎样填，见资质清单的 QL-06，还没有决定。
- 本文关于 Apple 按钮的内容（SB-02、SB-04、SB-05 等），只有部署者符合条件、准备启用时才用得上。三项仍待决定。
- 网站使用指南还列出禁止使用的网站类型，并写明 Apple 可以随时停用。是否符合由部署者确认。

### 8.2 Google：公开网站的品牌核实

- 按钮规范写明：**要通过应用核实，就必须符合按钮规范。**它没有写哪些网站必须做核实。
- 所以这份规范**不能解决**资质与账号清单 7.2 的说法冲突。X-04 和 QL-05 保持待定。
- 不管最后做不做核实，按钮都应按规范做，以后不用返工。

## 9. 最小待验证事项

都还**没有做**。等用户决定后，在正式登录页或 P7 完成，不另外新增画面。

| 编号 | 验证什么 | 需要什么 |
|---|---|---|
| BN-01 | 首批 9 个入口的文字、标志和颜色，逐个对照第 4 节 | SB-01、SB-06 的决定和官方素材 |
| BN-02 | 6 种主题下的按钮边框、文字对比度；纯黑上限和例外 | SB-02 |
| BN-03 | 三种语言，320 px 宽和 200% 缩放，文字不截断、不溢出 | SB-04、SB-05 |
| BN-04 | 可用数 1、2、3、5、9 时，Apple 和 Google 不比别的按钮小 | SB-04 |
| BN-05 | 临时故障时标志没有变色，读屏能读出“暂时不可用” | SB-03 |
| BN-06 | 可见文字与读屏名称一致；键盘焦点环完整 | SB-01 |
| BN-07 | 点按钮之前，浏览器不连接任何提供方 | 正式登录页 |
| BN-08 | Google、QQ 的实际审核结果 | 用户的平台账号，P7。QQ 的上线审核要等登录功能做好，P0 时怎样填见资质清单的 QL-11，还没有决定 |

## 10. 需要用户决定

| 编号 | 问题 | 提议 | 谁定 |
|---|---|---|---|
| SB-01 | 四家是否改用官方文字 | 改用第 7 节的文字。Microsoft 的中日文先核对官方按钮图片 | 用户 |
| SB-02 | 纯黑模式下，Apple 白色按钮算不算例外 | 算例外，与 UQ-05 一起定。不同意时，纯黑模式不显示 Apple 按钮，不能改用黑色 | 用户 |
| SB-03 | 临时故障时怎样表示 | 标志不变色，说明放在按钮外。要改 D42 的样式 | 用户 |
| SB-04 | 有 Apple 或 Google 时，奇数个按钮怎样排 | 全部同宽。窄屏每行一个 | 用户 |
| SB-05 | Apple 按钮的字号 | 按官方比例。其他按钮不变 | 设计评审 |
| SB-06 | 品牌图片怎样取得和分发 | **先不放进仓库。**逐家确认许可后再放，不画代替图标。Google、Apple、Microsoft、QQ 的按钮都要带标志，所以确认前不启用，也不能只显示文字代替 | 用户，必要时请人做法律复核 |
| SB-07 | 微信两种和支付宝没有查到规则 | 由申请账号的人在后台或向客服确认。确认前不启用；适配器照常开发 | 用户或其团队 |
| SB-08 | GitHub 登录按钮要不要书面许可 | 由用户向 GitHub 确认，并一起问只写名称行不行。确认前不用标志 | 用户 |
| SB-09 | GitLab 以后怎样显示 | 只写名称，不用标志。做到时再定 | 用户 |

以上都没有批准。批准前按规划、基线和《UI/UX 设计》原文执行。

## 11. 顺带看到的，不在本文处理

下面是登录流程的要求，不是按钮样式。本文只列出原文和差异，**没有改变账号、头像或安全规则**，留给 ADR 0017 复核。

### 11.1 QQ 原文

| 官方原文 | 出处 | 性质 |
|---|---|---|
| “网站需提供欢迎页面对用户进行引导”（第一次用 QQ 登录并完成授权以后） | [网站前端页面规范](https://wiki.connect.qq.com/%E7%BD%91%E7%AB%99%E5%89%8D%E7%AB%AF%E9%A1%B5%E9%9D%A2%E8%A7%84%E8%8C%83/) 3.1 | 写作“需”，是要求 |
| “建议在欢迎页上显示用户QQ空间的昵称和头像以及登录途径” | 同上，3.1 | 建议 |
| “在网站的显示用户名处，应该同时显示用户QQ空间的昵称和头像” | 同上，第 4 节 | 写作“应该”。没有写不照做的后果 |
| “保证用户在输入QQ账号并登录后，享有与应用注册用户同等权限（如浏览、发表、评论等）” | [应用审核规范](https://wiki.connect.qq.com/%E7%BD%91%E7%AB%99%E5%AE%A1%E6%A0%B8%E8%A7%84%E8%8C%83/)第 5 节第 2 项 | 审核上线规范 |
| “不能强制用户填写QQ邮箱” | 同上，第 5 节第 3 项 | 审核上线规范 |
| “禁止应用要求用户填写单独的密码” | 同上，第 5 节第 4 项 | 审核上线规范 |

审核规范第 6 节列出的常见驳回原因里，没有提到头像、欢迎页或密码。审核时会不会看，没有读到。

### 11.2 与现方案的差异

| 事项 | 现方案 | 判断 |
|---|---|---|
| 头像 | 不向 QQ 申请头像，对方返回的当场丢弃（GLB-01，ADR 0017 的 10.2）。昵称只作新账号的默认显示名称，用户可以改 | **与页面规范第 4 节不一致** |
| 欢迎页 | ADR 0017、基线和《UI/UX 设计》里，按关键字没有查到第三方首次登录后的欢迎页 | **缺口**，对应页面规范 3.1 |

下面几项，原文的适用范围不清楚，**保持待核，不算已经违规**：

| 事项 | 现方案 | 不清楚的地方 |
|---|---|---|
| 单独的密码 | 受邀用 QQ 建立的账号不设密码。以后要解绑 QQ，须先有邮箱和密码，或另一个第三方身份（IDP-08）。没有密码的人要关闭二次验证或换邮箱，提议先设密码（OQ-10，没有批准） | “禁止应用要求用户填写单独的密码”只管登录和注册，还是也管这些后续操作 |
| 同等权限 | 没有绑定、也没有邀请的人不能进入（IDP-06）。管理员默认不能用 QQ 登录（IDP-11） | “同等权限”是只比较已经登录的用户，还是也管这两种情形。审核人员怎样登录，也没有读到 |

不要求填写 QQ 邮箱，与审核规范一致。

### 11.3 Apple 和 X

- Apple [设计指南](https://developer.apple.com/design/human-interface-guidelines/sign-in-with-apple)写明，不要让用户另外提供密码，除非用户已不再用 Apple 登录；用户给出中转邮箱时，**避免**再要个人邮箱。
- X 要求登录后显示对方的账号和头像。
- X 的 OAuth 1.0a 对新应用已停用，计划 2027-03-31 退役。以后做 X 要用 OAuth 2.0。

## 12. 没有核的

- 没有看任何示例图片，没有下载素材包，只写在图片里的数字都没有读。
- 没有读各家素材包自带的许可文件。
- 没有做商标或版权的法律判断。
- 没有在浏览器里渲染，没有量过文字宽度。
- 没有核对各家后台里才能看到的规则。
- 没有向 Apple 或腾讯询问过，第 8 节和第 11 节不清楚的地方仍待核。
- Apple 的会员协议只读了资质清单 6.3 所列的部分。

## 13. 来源

都在 2026-12-27 读取，都是公开网页，没有登录。

**首批**

| 入口 | 页面 | 读了多少 |
|---|---|---|
| Google | [按钮品牌规范](https://developers.google.com/identity/branding-guidelines?hl=en) | 英文全文。中文和日文版只核对了文字段 |
| Google | [网页按钮参数](https://developers.google.com/identity/gsi/web/reference/js-reference?hl=en) | 按钮参数一节 |
| Apple | [设计指南](https://developer.apple.com/design/human-interface-guidelines/sign-in-with-apple)，另有[中文版](https://developer.apple.com/cn/design/human-interface-guidelines/sign-in-with-apple)、[日文版](https://developer.apple.com/jp/design/human-interface-guidelines/sign-in-with-apple) | 英文全文；中日文只核对标题 |
| Apple | [网站和其他平台使用指南](https://developer.apple.com/sign-in-with-apple/usage-guidelines-for-websites-and-other-platforms/) | 全文 |
| Apple | [网页按钮](https://developer.apple.com/documentation/signinwithapple/displaying-sign-in-with-apple-buttons-on-the-web)、[接入其他平台](https://developer.apple.com/documentation/signinwithapple/incorporating-sign-in-with-apple-into-other-platforms) | 正文已读。接入其他平台一页另读了 `client_id`、`redirect_uri`、`response_mode` 三个参数，其余参数表没有取到 |
| Apple | [环境配置](https://developer.apple.com/documentation/signinwithapple/configuring-your-environment-for-sign-in-with-apple)、[网页配置](https://developer.apple.com/help/account/capabilities/configure-sign-in-with-apple-for-the-web/) | 全文（第 2 稿新增） |
| Apple | [会员协议](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/) | 相关定义、3.3.5(C)、第 8 节、第 11 节（第 2 稿新增） |
| Microsoft | [登录按钮品牌指引](https://learn.microsoft.com/en-us/entra/identity-platform/howto-add-branding-in-apps) | 英文全文，图片除外；中日文只核对按钮文字 |
| GitHub | [标志](https://brand.github.com/foundations/logo)、[标志政策](https://docs.github.com/en/site-policy/other-site-policies/github-logo-policy) | 全文 |
| GitHub | [登录按钮教程](https://docs.github.com/en/apps/creating-github-apps/writing-code-for-a-github-app/building-a-login-with-github-button-with-a-github-app) | 只查了示例文字 |
| 微信 | [登录指南](https://developers.weixin.qq.com/doc/oplatform/Website_App/WeChat_Login/Wechat_Login.html)、[审核规范](https://developers.weixin.qq.com/doc/oplatform/Website_App/operation.html) | 两页全文，图片除外 |
| 微信 | [新版登录指南](https://developers.weixin.qq.com/doc/oplatform/developers/dev/auth/web) | 前半部分；后半按关键字查 |
| 微信 | [网页授权](https://developers.weixin.qq.com/doc/service/guide/h5/auth.html)、[开发者平台协议](https://developers.weixin.qq.com/miniprogram/dev/platform-capabilities/miniapp/pre-read/sdk/agreement/platform.html) | 只按关键字查 |
| QQ | [前端页面规范](https://wiki.connect.qq.com/%E7%BD%91%E7%AB%99%E5%89%8D%E7%AB%AF%E9%A1%B5%E9%9D%A2%E8%A7%84%E8%8C%83/)、[视觉素材](https://wiki.connect.qq.com/%E8%A7%86%E8%A7%89%E7%B4%A0%E6%9D%90%E4%B8%8B%E8%BD%BD/)、[放置按钮](https://wiki.connect.qq.com/%E6%94%BE%E7%BD%AEqq%E7%99%BB%E5%BD%95%E6%8C%89%E9%92%AE_oauth2-0/)、[审核规范](https://wiki.connect.qq.com/%E7%BD%91%E7%AB%99%E5%AE%A1%E6%A0%B8%E8%A7%84%E8%8C%83/) | 全文，图片除外 |
| QQ | [开发者协议](https://wiki.connect.qq.com/%E5%BC%80%E5%8F%91%E8%80%85%E5%8D%8F%E8%AE%AE/) | 只查了标识条款 |
| 支付宝 | [收银台界面规范](https://opendocs.alipay.com/open/0191v1)、[另一份界面规范](https://opendocs.alipay.com/open/270/01arn8) | 正文已读，图片和素材包除外 |
| 通用 OIDC | [OpenID 基金会政策](https://openid.net/policies/) | 只读了标志规则 |

**其余**

| 入口 | 页面 | 读了多少 |
|---|---|---|
| 微博 | [标识](https://open.weibo.com/wiki/%E5%BE%AE%E5%8D%9A%E6%A0%87%E8%AF%86)、[登录按钮](https://open.weibo.com/widget/loginbutton.php)、[网页接入](https://open.weibo.com/wiki/%E7%BD%91%E7%AB%99%E6%8E%A5%E5%85%A5%E4%BB%8B%E7%BB%8D) | 标识页全文，其余部分 |
| 飞书 | [网页登录概述](https://open.feishu.cn/document/sso/web-application-sso/login-overview?lang=zh-CN) | 只按关键字查 |
| 企业微信 | [设计资源](https://developer.work.weixin.qq.com/document/path/90306)、[登录组件](https://developer.work.weixin.qq.com/document/path/98171) | 设计资源页正文；组件页按关键字查 |
| GitLab | [商标规则](https://handbook.gitlab.com/handbook/marketing/brand-and-product-marketing/brand/brand-activation/trademark-guidelines/) | 第 1、2 节和第 3 节一部分 |
| Discord | [品牌](https://discord.com/branding) | 全文 |
| Facebook | [体验设计](https://developers.facebook.com/docs/facebook-login/userexperience/) | 按钮设计一节 |
| X | [开发者政策](https://developer.x.com/en/developer-terms/policy)、[登录说明](https://docs.x.com/fundamentals/authentication/guides/log-in-with-x) | 登录和标志两段；登录说明前半 |
| LINE | [按钮设计](https://developers.line.biz/en/docs/line-login/login-button/)、[按钮使用条款](https://terms2.line.me/LINE_Developers_Guidelines_for_Login_Button?lang=en) | 两页全文，图片除外 |
| Kakao | [按钮设计](https://developers.kakao.com/docs/en/kakaologin/design-guide) | 全文，图片除外 |
| Telegram | [登录](https://core.telegram.org/bots/telegram-login)、[标志](https://telegram.org/tour/screenshots) | 登录页前半；标志一段 |

钉钉、Gitee、华为、抖音、百度没有读到可用的正文，所以不列链接。

## 14. 评审记录

| 角色 | 结论 | 日期 |
|---|---|---|
| 起草和主审（Claude Opus 5.6） | 草案第 2 稿。同一方起草和复核，不能代替独立评审 | 2026-12-27 |
| 编码方（GPT-6.3-Astra） | 待填 | |
| 用户 | 待填（SB-01 至 SB-09，**均未决定**） | |

## 15. 修订记录

- 2026-12-27 第 1 稿：初稿。24 个入口逐个核对，首批写到条目，其余保留阶段和缺口。没有修改规划、基线、《UI/UX 设计》、ADR、资质与账号清单或其他文件。
- 2026-12-27 第 2 稿：更正两处。一是 Apple 的条件：第 1 稿没有读到环境配置页，只写了 JS 接口要有已上架的 App；现改为网站都要有，并补会员协议、Services ID 和会员的区别（第 1 节、8.1），与资质与账号清单第 2 稿一致。二是 QQ 的出处：显示昵称和头像出自网站前端页面规范第 4 节，不是审核规范；补欢迎页要求和现方案的差异（第 11 节），并给 4.8 逐项加上出处。SB-01 至 SB-09、BN-01 至 BN-08 仍未决定或未做。没有修改其他文件。
