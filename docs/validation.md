# 实际验证记录

最近一次验证于 2026-12-25 完成。各轮使用独立生成的测试资料，避开线上站点和现有资料目录。具体环境和范围见各轮记录。

## 文件操作与浏览交互（待发布）

在 Linux ARM64 上使用 Go 1.27.5 编译原生程序。浏览器测试使用 Node.js 22、Playwright 1.58.2 和 Chromium。以下各组均通过。

| 检查范围 | 通过项数 |
| --- | ---: |
| 应用界面、相册整理、选片、搜索和设置 | 153 |
| 上传队列、大目录浏览 | 41、23 |
| 回收站与续传界面、缩略图、编辑保存、上传确认 | 45、19、18、2 |
| 跨功能一致性、文件生命周期与续传 | 259、272 |

解压检查先放入内容不同的同名文件，验证只选目录和取消操作都保留原内容，确认后才发生替换。取消上传连续失败两次后，单项和批量重试都只发出取消请求。大目录检查覆盖 1,505 个项目和六种布局。

ARM 上的 `go vet ./...` 和 `go test -count=1 ./...` 通过。默认测试账户跳过的 4 个权限用例在普通用户下通过。依赖大小写不敏感文件系统的用例在 macOS 上通过。慢下载测试限制了测试连接的发送缓冲区，保留对并发写入和断开连接的检查。

macOS 上的 Chromium、Firefox、WebKit 分别连接同一份 ARM 程序，各通过 9 组交互检查。手机场景使用触摸视口模拟。ARM 上的应用界面检查选取了与本轮改动相关的场景，未运行独立的音视频播放、账户会话和磁力下载模块。

## 缩略图 CSP 兼容与回收站容量（0.2.6）

对现网 0.2.5 只读观察发现：5 个 PDF 缩略图接口均返回 HTTP 200，但随后 5 个 Blob 图片加载被浏览器 CSP 拒绝。页面收到的策略允许同源图片，却不允许 `blob:`。以相同策略、独立生成资料运行旧版对照，四种缩略图同样返回 200 后因 `img-src / blob / enforce` 失败；没有将问题归因于原资料丢失。

修复后，在 Blob 图片无法加载时回退到原同源生成接口，保留缩放／类型参数和权限校验。正常加载仍有 16 MiB 前端读取预算；回退的第二次原生图片响应不受该 JavaScript 字节预算控制。默认缓存下复用已有输出，关闭缓存可能再次生成；没有修改现网 CSP。

回收站默认字节上限改为 0（不限容量），正整数配置仍生效。30 天保留期、10000 项上限及整数溢出检查保留；负容量配置在启动时拒绝。无新增必填 Docker 参数或卷。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64 | vet、全量 Go race | **通过；gallery 包 race 410.477 秒** |
| 本地 Docker / Linux arm64 | HTTP／媒体、安全、生命周期、一致性 | **125、66、272、259 项通过** |
| 独立远程 Debian 13 / x86_64 | 源码 vet、全量 Go test、回收站 race、build | **通过；gallery 包 test 59.281 秒、定向 race 24.598 秒** |
| 同一远程 Linux 构建 | HTTP／媒体、安全、生命周期、一致性 | **125、70、272、259 项通过** |
| Chrome + 本机原生／Docker／远程 Linux | 新增 CSP 缩略图浏览器回归 | **各 8 组通过** |
| Chrome + 本机原生 | 目录性能、生命周期界面回归 | **10、24 组通过** |
| 本地 Buildx | amd64、arm64、arm/v7 三平台镜像构建 | **通过** |

新增浏览器回归覆盖图片、PDF、视频、文件夹封面，以及 503 退避、403／超大响应拒绝、导航／滚动取消和回收站“不限容量”显示。本机与 Docker 对比缓存文件身份、大小、修改时间确认回退复用；远程浏览器检查通过回环 SSH 隧道连接独立资料，明确跳过浏览器主机无法读取的远程缓存文件身份检查。

生命周期新增 28 项检查：原有正容量拒绝超额删除且保留原文件；默认不限容量下回收一个 11 GiB + 17 字节稀疏文件，重建服务后恢复并核对 inode、大小和首尾标记；另检查显式 0 配置及已有回收记录保留。稀疏文件实际分配空间小于 1 MiB，没有传输或写满 11 GiB。

89 个产品、构建和 Go 测试文件与全量 race 运行时逐字节一致。随后只完善测试编排、证据采集和 CI／文档；容量与上述 CSP、远程 HTTP 报告的源码／测试指纹为 `28263c8ee0e64e11550a32c5d08f4c86d7320e706b3a9a6cf6fbe80826a0ee73`。补齐 CSP 测试失败报告的临时凭据脱敏后，指纹为 `f3537028fe76df460b1188052606dbc450ba685ec39725890d1d7d7e3525eba7`；实际输入超时反例确认报告和控制台均已脱敏。本地三平台镜像索引摘要为 `sha256:cde18e802f199e0a08294b3b337212cfb9e4b2cd0afb0f729bb6b87ae49df322`。证据位于 `test-results/thumbnail-trash/`、`thumbnail-csp/`、`thumbnails-trash/`；旧版对照失败及首次测试等待条件错误均保留，后者不计为产品缺陷。

首次 CI 的取消检查偶发出现两次 fetch；受控分批交付 128 + 113 项后确认，跨越虚拟列表阈值会在进入目录时正常取消并重建卡片。测试现改为快照滚动前仍在途的请求，要求它实际取消且之后没有新 fetch／图片回退；原生 bundled Chromium 的普通和受控分批两轮均通过 8 组。另以受控等待确认并修复测试代理在下游关闭后仍创建上游连接的窗口，未据此断言 CI 90 秒等待的唯一原因。最终测试指纹为 `5156d730c4d448f81878e2a10906362ef7fe47dbfe3a5c20748a6022d34c5149`，产品代码保持不变。

本轮没有更新生产容器或发布 Docker Hub 镜像；测试结果不表示不存在未知问题。

## 文件完整性与跨功能一致性（0.2.4）

系统检查覆盖认证／会话、来源与 CSRF、账户和环境配置、请求正文、路径与过滤、两种上传、归档、回收站、媒体缓存、浏览器异步状态及容器启动／停机。确认并集中修复七类行为问题：文本编码／BOM／换行字节损坏；普通 `preview-` 条目被隐藏；返回文件链接与应用路由冲突；Linux 非 UTF-8 文件名和目录上传组件无法正常往返；设置保存／重复加载覆盖较新输入；密码配置与登录大小边界不一致；图片位深／通道数误报。没有把这些问题全部归为可远程利用的安全漏洞，也未在本轮检查范围内确认新的越权或远程代码执行问题。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64，Go 1.27.4 | vet、全量 race、Go 依赖扫描（本机及 Linux/amd64 目标） | **通过；gallery 包 race 401.918 秒；两种目标扫描均未发现已知 Go 漏洞** |
| 本地 Docker / Linux arm64 | HTTP／媒体、安全、生命周期、一致性、停机、环境部署、单资料挂载、Compose | **125、66、244、259、2、22、22 项通过；Compose 检查通过** |
| 独立远程 Debian 13 / x86_64，Go 1.27.4 | 在测试机直接执行源码 vet、全量 test、全量 race、build | **通过；gallery 包 test 63.726 秒、race 586.151 秒** |
| 同一远程 Linux 构建 | 真实 HTTP／媒体、安全、生命周期、一致性、停机 | **125、70、244、259、2 项通过** |
| 本机 Chrome + 原生程序 | 完整界面／设置、上传队列、大目录／缩略图、续传生命周期 | **36、10、10、24 项通过** |
| 本机 Chrome + Docker | 文本字节／保存时序、确认请求／响应丢失恢复 | **16、2 组通过** |
| 本机 Chrome + SSH 隧道内远程 Linux | 文本字节／保存时序、确认请求／响应丢失恢复 | **16、2 组通过，独立生成测试资料** |

259 项一致性回归串联普通特殊文件名的上传、双目录列表、下载、复制／移动、ZIP 和回收／恢复，并检查路由冲突链接、编码拒绝、图片实际属性与权限。Go 回归另覆盖两种上传、非法 UTF-8 的原生 Linux 文件系统反例、ZIP 预检不覆盖已有资料、密码所有配置来源／编码／边界，以及旧元数据缓存失效。合法中文、Emoji、引号、百分号、空格与内嵌点继续可用。

停机测试保留了首次远程未收全 32 MiB 的失败记录，原测试人为把已连接 socket 的接收缓冲从小值再放大。相同程序在默认 TCP 接收下成功；原窗口版本的复测也成功，因此不将单次失败宣称为新的产品缺陷。最终测试去除人为接收窗口调整，仍在停止信号前和 0.25 秒后验证服务端审计尚未完成，再读取完整内容并要求正常退出。最终远程下载／上传分别约 0.565／0.571 秒，大小和 SHA-256 一致；产品 20 秒期限未改变，超过期限仍会中断。

产品冻结后仅调整停机测试客户端／失败日志、远程浏览器就绪等待和 CI 接入，88 个产品及 Go 测试文件与全量 race 运行时逐字节一致。初始源码／测试指纹为 `d41f17f6bfc8bb4c60f17ad5926c6afe41f8c7299ad9cf5bca19e393cd61e687`；停机脚本调整后重跑的运行报告为 `6054feb845d5956aa2849871720292bb31f5001f271b2ef1d595fbd366b60ef2`；远程浏览器就绪等待版本为 `d7d7d5b58ca5d4487207c9556bfb723a5dc089572f00430e776a480248ff58f8`。最终 CI 明确安装并运行完整 Chrome 界面套件，最终构建／测试文件指纹为 `390b2e8b62804323056bfce81ef2ee0e8ddc8ffb228cb75426a80b91026dc62a`。这些指纹包含测试和 CI 文件，测试编排调整会改变指纹；产品逐字节比较记录在 `product-unchanged-after-race.json`。旧结果和首次失败保存在 `pre-harness/` 与 `remote/test-results/initial-run/`。

远程确认恢复的前两次组合运行分别在等待上传行和等待完成时超时，未计为通过。增加等待真实文件卡片呈现，并在独立新建的 fixture 上执行仓库脚本后，两种丢失恢复均通过，服务端记录完整 9 MiB 下载，SHA-256 匹配；此前超时未被宣称为已确认的产品缺陷。正式本地及 CI 完整界面门禁使用 Chrome；额外尝试的本机内置 Chromium 渠道在自动选择文件夹时超时，未纳入通过结果。

本地最终镜像：`sha256:01c014ad0e58289425be7a52ddc841e54739aff0bdd5f0303cfa60ee9710df0f`；本机程序：`b15cbb48e8a4fe4285d5f2afbab7ead40d8a3c67a2ea63d9d69007c43b60a28c`；远程程序：`f0454f1c190cd7ef674a81091839375684861557748f305afdf26fa778005c4f`。证据位于 `test-results/system-review/`；各问题旧版失败对照和交叉审查在 `system-frontend/`、`system-storage/`、`system-auth-media/`。交叉审查中发现的文本符号链接写入回归已恢复原拒绝门禁，并经独立反例复验；最初一次 vet 因 ignored 目录中临时复现 `.go` 被当成新包而失败，保留为 `.go.txt` 后最终 vet 通过。

没有新增必填 Docker 参数或卷，上传两项限额仍由原环境变量控制。单卷检查配置两项 1 GiB，并实际传输两次 17 MiB 文件；本轮不声称完成了整文件 1 GiB 传输。没有访问生产资料或部署生产容器，也没有发布 Docker Hub 镜像。新增跨功能回归已纳入 CI，`make verify` 提供顺序执行的完整本地检查入口；远程验证和 GitHub 托管 CI 的实际状态另行核对。

## 文本保存、正常停机与 ZIP 文件名（0.2.3）

文本保存按文件串行提交，完成响应仅更新对应编辑器和内容快照；保存期间继续编辑、切换文件、排队保存及失败重试保留正确的未保存状态。程序收到 SIGTERM／SIGINT 后同步等待在途请求，最多 20 秒，截止时关闭剩余连接。ZIP 成员、普通上传和续传记录共用安全文件名组件规则；`report..txt`、`a#b.txt`、Unicode、空格与尾点可保持原名，真正的父目录穿越、绝对路径、保护名称和过滤限制仍拒绝。新建／重命名界面原名称规则保持。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64，Go 1.27.4 | vet、全量 race、govulncheck | **通过；gallery 包 race 383.434 秒；扫描未发现已知 Go 依赖漏洞** |
| 本地 Docker / Linux arm64 | HTTP／媒体、安全、生命周期、单资料挂载 | **125 / 125、66 / 66、244 / 244、22 / 22 通过** |
| 独立远程 Debian 13.7 / x86_64，Go 1.27.4 | 源码 vet、全量 test、定向 race、build；HTTP／媒体、安全、生命周期 | **通过；gallery 包 test 57.392 秒；关机／文件名 race 1.101 / 9.209 秒；125 / 125、70 / 70、244 / 244 通过** |
| 本机 Chrome + 原生程序 | 原有界面、生命周期／确认重试 | **31 / 31、24 / 24 通过** |
| 本机 Chrome + Docker／SSH 隧道内远程 Linux | 文本保存时序和失败恢复 | **各 6 / 6 组通过**；旧版 ba78642 运行同一最终脚本在继续编辑用例明确失败 |
| 原生 macOS、Docker、远程 Linux | 真实 SIGTERM 后继续下载／上传 | **各 2 / 2 组通过**；32 MiB 下载与 9 MiB 上传大小和 SHA-256 一致，进程正常退出 |

停机下载检查同时核对请求 ID 的审计：发信号前及暂停 0.25 秒后，服务端请求仍未完成；客户端恢复接收后，服务端记录完整发送 33,554,432 字节。上传在仅发送 1 MiB、暂存文件已增长时发信号，其余内容和表单尾部随后才发送。短期限 Go 用例另外验证超时关闭、请求取消和监听失败；不承诺超过 20 秒的传输完整结束。

新增文件名流程有 62 项真实 HTTP 检查，包含 9 MiB 特殊文件名续传及重启、生成 ZIP 后原样解压、原文件／解压文件摘要一致，以及危险成员导致整次预检拒绝且不覆盖已有文件。Docker 与远程生命周期均无跳过。

保留了两次测试问题的记录：首次远程下载测试一直使用 16 KiB 接收窗口，服务端审计确认在 20.003 秒截止，客户端未收完；最终仅调整测试，在确认请求仍活跃后恢复接收窗口，产品的 20 秒期限未修改。首次 Docker 浏览器运行进入站点前超时，服务日志仅观察到健康检查；清理该测试 Chrome 进程后，最终脚本重跑 6 / 6 通过，未将超时计为成功。证据分别在 `fix13/remote/test-results/shutdown.log`、`fix13/remote-shutdown-diagnostic.json` 和 `fix13/docker-editor.log`。

最终 14 份 HTTP、浏览器及停机报告的源码／测试指纹统一为 `a70664d18550e1b06212ff264d3a69971ea358f3194fb899d60fbf98afe2635d`。Go 全量检查后只调整了测试同步／接收窗口及文档，Go 产品代码没有再改变。本地镜像 `gallery:editor-shutdown-zip`：`sha256:7709042a68403af223f0e1457255a133d07179b1aaa16f51f7ed7c43e1d36865`；远程程序：`d13b1fd5b512f9f199b07830f4a803d03f1ee2b277b03d5d6c1316fa377e6dba`。主要证据位于 `test-results/fix13/` 的 `*-final.*`、`remote-editor.json` 与 `remote/test-results/`；旧版浏览器反例位于 `test-results/fix13-editor/baseline.log`。

没有新增必填 Docker 参数或卷。上传两项限额继续由环境变量控制；单卷检查保持两项 1 GiB 参数并实际传输两次 17 MiB 文件，本轮未传输完整 1 GiB。测试使用独立生成资料，未部署生产容器或发布 Docker Hub 镜像。

## 上传确认重试、ZIP 路径与封面枚举（0.2.2）

上传完成后先持久化独立的待确认回执，再移除旧续传记录，随后串行确认。请求／响应丢失、页面重载、存储写失败、404／410 和到期情况均有验证；保留未确认记录保护，不通过任意逐出恢复凭据释放名额。追加的受控微任务用例覆盖 drain 收尾时新完成项入队，确认后续唤醒不会绕过失败退避。ZIP 共同父目录按严格祖先计算，父子项选择反序仍保留相同路径、内容与预算。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64，Go 1.27.4 | vet、Go 全量 race、govulncheck | **通过；race 378.681 秒，扫描未发现已知 Go 依赖漏洞** |
| 本地 Docker / Linux arm64 | HTTP／媒体、安全、生命周期、单资料挂载 | **125 / 125、66 / 66、182 / 182、22 / 22 通过** |
| 独立远程 Debian 13.7 / x86_64，Go 1.27.4 | 源码 vet、全量 test、定向 race、build；HTTP／媒体、安全、生命周期 | **通过；test 56.213 秒、race 25.295 秒；125 / 125、70 / 70、182 / 182 通过** |
| 本机 Chrome + 原生程序 | 原有界面、生命周期及确认重试 | **31 / 31、24 / 24 通过**；后者含 19 项 Chrome 流程、3 项调度检查、2 组 hash 向量 |
| 本机 Chrome + Docker 服务／SSH 隧道内的远程 Linux 服务 | 确认请求丢失、确认响应丢失后重载恢复 | **各 2 / 2 组通过**；对应 ID 的待确认项清除、没有新上传初始化、保存文件 SHA-256 一致 |

256 回执边界采用一次真实浏览器上传与确认中断，再通过真实 API 完成 255 个零字节上传，不编辑服务端私有记录。达到上限后新初始化返回 429；刷新补发已观察完成的确认后，初始化恢复成功，其他 255 条未确认记录仍保留。存储故障由浏览器 Storage 方法的受控异常注入，微任务竞争由实际 app.js 函数的受控调度验证，不将它们描述为线上事故。

封面优先尝试指定图片，fallback 每批 128 项，命中后停止；权限校验、目录作用域和解码错误保持。macOS arm64 上对 5000 个文件、热缓存首选封面的进程内 `ServeHTTP` 进行 30 次基准：修改前 **6.677 ms/op、2,031,159 B/op**，修改后 **0.124 ms/op、25,427 B/op**。B/op 是累计分配量，不是峰值 RSS；基线用 overlay 替换为修改前的 media.go，其他代码一致。Linux 的路径授权仍可能读取目录名称索引，这些本机样本不构成所有平台或生产负载的固定加速保证。

最终 HTTP、浏览器及运行时报告的源码／测试指纹均为 `68015f4298cc90caae2e39d9917f32c73b19a5fa95fae653e6fffcb589bddb26`。Docker 镜像 `gallery:ack-zip-preview`：`sha256:ce329b4919070363dc97f71079d08f046d9c8eda0b84d5d83586272eab42ec65`；远程程序：`4668e569d5dd904833e0ddc23bb3781c6ba8b29ca3df8944dc069cb8665c19a8`。之后仅更新本文档。

证据位于 `test-results/fix12/`、`test-results/fix12-preview/` 和 `test-results/audit12-storage/fixed-browser-final.*`。第一次 Docker 回收冲突检查在宿主机直接重建文件后得到 403，而非期望的 409；底层原因未确定，失败日志 `fix12/docker-lifecycle.log` 保留。最终测试通过服务 API 建立冲突，仍严格断言 409 和原内容不变，回收站产品逻辑未更改。

没有新增 Docker 配置或卷。单卷测试保持两项 1 GiB 参数、实际传输两次 17 MiB 文件；本轮未重新传输完整 1 GiB。测试均使用生成的独立资料，未部署生产服务或发布 Docker Hub 镜像。

## 私有记录编码预算与文件直链权限（0.2.1）

回收站及续传记录的读写统一按编码后的 JSON 限制为 128 KiB。验证旧版可生成的超 16 KiB 合法记录仍能读取，覆盖 JSON 转义、完成状态增长、重名后缀、重启与恢复；超限写入保留原文件或旧记录。续传初始化同时校验子用户根路径长度，避免写出超出读取约束的记录。文件直链现在与 `/api/file` 共用 `allow_file` 和方法检查；允许用户的 HEAD、Range、过滤和根目录隔离保持有效。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64，Go 1.27.4 | vet、全量 race、govulncheck | **通过；race 389.427 秒，扫描未发现已知 Go 依赖漏洞** |
| 本地 Docker / Linux arm64 | HTTP／媒体、安全回归、单资料挂载、生命周期 | **125 / 125、66 / 66、22 / 22、168 / 168 通过** |
| 独立远程 Debian 13.7 / x86_64，Go 1.27.4 | 源码 vet、全量 test、修复定向 race、build；HTTP／媒体、安全回归、生命周期 | **通过；test 55.003 秒、race 32.322 秒；125 / 125、70 / 70、168 / 168 通过** |
| 本机真实 Chrome | 原有界面、回收站及断点续传 | **31 / 31、15 / 15 通过** |

Docker 和远程 Linux 均通过真实 HTTP 创建 28 层、每层 100 个 `&` 的路径，确认私有记录实际超过 16 KiB，再执行重建、继续上传、确认、删除、再次重建、列出及恢复，下载字节完全一致；两份生命周期报告均无跳过。macOS Docker 的宿主机共享目录在此路径上连容器内直接 `cat`、`dd` 都报 `File name too long`；因此权限回归仍用原 bind mount，长路径全流程改用测试专用 Linux volume，结束后删除。原生 macOS 脚本明确跳过长路径落盘部分，不能替代上述两项 Linux 验证。

源码／测试指纹：`55b4ab70084799c6c94b132850e375b6c5f55784d944d66becee50667c93c2ec`；最终 Docker、远程与浏览器报告均匹配。镜像 `gallery:record-fixes`：`sha256:a72180691b03059c1f7a9c6ab0d94c1d60e42320921f161895404d3566031659`；远程程序 SHA-256：`3445c4f05fef140e15b5e17756037863170e188cad45f7f16f3fd585f5604a95`。之后仅更新本文档。

证据位于 `test-results/fix11/`：`go-race-final.log`、`govulncheck-final.log`、`docker-http-final.json`、`docker-security.json`、`single-mount.json`、`docker-lifecycle-final.json`、`ui.json`、`lifecycle-ui.json` 和 `remote/test-results/`。保留首次共享目录失败日志 `docker-lifecycle.log`，没有把失败计入通过结果。

上传文件及请求上限继续由原环境变量控制；单卷测试保持两项 1 GiB 参数，实际传输两次 17 MiB 文件，本轮未重复传输完整 1 GiB。没有更新生产容器或发布 Docker Hub 镜像；这些测试不证明不存在未知漏洞。

## 每账号会话配额与媒体缓存版本

每账号最多保留 32 个有效会话，第 33 个新建请求返回 429；已有会话、有效 Basic 凭据和同账号会话轮换继续可用。跨账号 Cookie 不能绕过目标账号配额，退出、过期和配置代次变化会释放名额。全站 10000 会话上限保留，不驱逐其他账号已有会话。

Linux／macOS 媒体版本包含设备、inode 和 ctime；同名、同大小、同 mtime 的文件替换，以及原地改写后恢复 mtime，都会使旧缩略图、元数据与原图 ETag 失效。原图和缩略图使用 ETag 重验证，不再使用不可靠的 mtime 日期条件；无法取得版本标记时不持久缓存派生内容或发可复用 ETag。版本标记不是内容散列，不宣称消除特殊文件系统低精度时间或宿主机并发改写的全部竞态。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64，Go 1.27.4 | vet、全量 race、编译、真实 HTTP 安全回归 | **通过；race 341.120 秒，安全 70 / 70** |
| 本地 Docker / Linux arm64，UID 33 | 完整 HTTP／媒体、真实安全回归 | **125 / 125、66 / 66 通过** |
| 单管理员、单资料挂载 Docker | 环境变量、权限、请求边界、上传摘要 | **22 / 22 通过** |
| 独立远程 Debian 13.7 / x86_64，Go 1.27.4 | 源码 vet、全量 test、会话／媒体定向 race、build，HTTP／媒体与 UID 33 安全回归 | **通过；test 44.885 秒、race 53.091 秒，HTTP 125 / 125、安全 70 / 70** |
| 本机真实 Chrome | 界面、上传队列、目录和缩略图回归 | **31 / 31、10 / 10、10 / 10 通过** |

部署回归经真实登录接口创建 32 个只读账号会话，确认第 33 个被拒绝而另一个管理员仍可新登录；还验证同账号轮换、跨账号拒绝不丢失旧会话、退出后回收。Go 回归补充 Unicode 别名、过期／代次回收、64 并发创建最多成功 32 个，以及全站满时的会话轮换。部署回归没有填满全站 10000 名额。

媒体回归上传并解压两张不同尺寸、均为 4096 字节且 ZIP 时间均为 2020-01-01 的 PNG。覆盖后 inode 改变，原图摘要、缩略图摘要和元数据尺寸均更新，旧 ETag 返回 200，新 ETag 返回 304，无需清理缓存。Go 回归另覆盖原地修改、原子替换、HEAD、Range／If-Range、日期条件、正常缓存复用和缺失版本元数据的回退。

最终源码／测试指纹：`4ac521c03287eea1e1c83bf3b21a859a2dbed34ee963e66450f7d49228d18a96`，上述部署及浏览器报告全部一致。本机被测程序 SHA-256：`4e97dd6cd380187e1ea4cca3e2ed9037c2dd3b3524bf2a6a7c5d5b056c273777`；远程程序：`944adaebd4005766231cd3dde28a134f60a062bc58bee64150e8cb44e217c8c4`；镜像 `gallery:session-cache`：`sha256:fec7771fbf3e33fff0f0783f6c324b632a15447b066eb5ad8319bab189deb1d7`。

证据：`test-results/fix11-go-race.log`、`fix11-{native-security,docker-http,docker-security,single-mount}.json`、`fix11-remote/test-results/`、`fix11-auth/`、`fix11-media-*.log` 和三个浏览器 JSON 报告。远程 SSH 输出连接曾断开，重连后取回完整完成日志与报告，再核对指纹，没有将断线视为通过。本机旧审计临时 Go 文件误纳入全量检查后，已保留为文本证据再重新完成 vet/race。

本轮未改上传配置，单挂载检查仍使用两个 1 GiB 参数并实际传输两次 17 MiB 文件，没有传输完整 1 GiB 文件。未更新生产容器或发布 Docker Hub 镜像。

## 缓存读取授权、文件名别名与 ZIP 下载资源

缩略图及元数据缓存命中前重新打开源文件并核对文件身份；源文件撤销读取权限后，缓存、条件请求、HEAD 和 Range 均不能继续绕过该权限。路径过滤同时检查文件系统实际记录的名称，覆盖大小写与 Unicode 别名、祖先目录和写入目标；Linux 使用有界的请求内目录索引，超过索引预算时退回分批扫描，不禁止大目录。ZIP 下载最多同时保留 4 个任务，临时输出总预算为有效单归档上限的两倍（最低 64 MiB，默认 4 GiB），响应写入连续 60 秒无进展后释放任务及临时文件。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64，Go 1.27.4 | vet、全量 race、原生编译、新增安全检查 | **通过；race 278.890 秒，安全检查 32 / 32** |
| 本地 Docker / Linux arm64 | 最终源码构建、完整 HTTP／媒体、新增安全检查 | **125 / 125、30 / 30 通过** |
| 本地单管理员、单资料挂载 Docker | 环境变量、UID 33、请求边界、上传内容摘要 | **22 / 22 通过** |
| 独立远程 Debian 13.7 / x86_64，Go 1.27.4 | 测试机源码 vet、全量 test、修复定向 race、build、HTTP／媒体、新增安全检查 | **通过；test 43.408 秒、race 40.064 秒，HTTP 125 / 125、安全 33 / 33** |
| 本机真实 Chrome | 原有界面、上传队列、目录与缩略图 | **31 / 31、10 / 10、10 / 10 通过** |

权限撤销检查实际以非 root 身份运行；远程服务使用 UID 33。路径回归分别验证 macOS、Linux 大小写敏感目录及 Docker 挂载的 Mac 大小写不敏感目录，并保留独立大小写文件、相对符号链接、FIFO、索引逐出与超预算回退的兼容性检查。

Docker 和远程 Linux 分别保持 4 个真实暂停接收正文的 ZIP 连接，第 5 个请求返回 503 和 `Retry-After`，期间健康检查正常。每个源文件 8 MiB，最大观测临时输出总量均为 33,558,196 字节；关闭其中 3 个连接后，剩余任务分别在约 **60.592 秒、60.060 秒**无进展后清理，随后新 Range 下载成功。Docker 测试客户端位于容器回环网络，避免 Docker Desktop 端口转发预读正文影响慢接收验证。小型 Go 用例另验证总字节预算、短写退款、启动遗留文件、删除失败保留记账、取消、HTTP/2 及连接复用；没有进行磁盘耗尽实验。

测试中发现并修正了两个假设：Linux 虚拟挂载的 `/proc/self/fd` 名称可能保留调用者别名，因此改用实际目录条目；同一 Linux 文件系统时间刻度内新增文件可能不改变目录时间戳，因此索引未命中时再刷新一次，并将预算测试与缓存一致性测试分开。最终源码重新完成上述全部验证。

上传仍由 `GALLERY_UPLOAD_MAX_FILESIZE` 和 `GALLERY_MAX_REQUEST_BYTES` 控制。单挂载检查使用两个 1 GiB 参数，实际传输两次 17 MiB 文件并核对摘要；没有实际传输完整 1 GiB 文件。未新增必填 Docker 参数。

所有部署与浏览器报告的源码／测试指纹：`328ca16bc024db59c85e52983980cc14f87a8d9928f7f1a115a4065704595636`。本机程序 SHA-256：`2aa3b66035a350bfe04979b57a09c6e48e852e7c40af41ceede5cb7dc8e248d8`；远程程序：`9d8ae0cf7c10ba57e7761f0e28bedeaa6897ddbbb493c9142e92443f55f226c9`；本地镜像 `gallery:cache-path-zip`：`sha256:583e8bc52e5dc75e2cc08b4dd2b9b9ec561dadd9b878d27a791b9f376243f56d`。随后仅更新文档。

证据：`test-results/cache-path-zip-go-final-exact.log`、`cache-path-zip-native-security.json`、`cache-path-zip-docker-http.json`、`cache-path-zip-docker-security.json`、`cache-path-zip-single-mount.json`、`cache-path-zip-remote/test-results/`、`audit9-files/` 及三个浏览器 JSON 报告。远程最终验证完成于 2026-11-12 UTC。没有更新生产容器或发布 Docker Hub 镜像；这些结果不证明不存在未知漏洞，也不覆盖宿主机并发改名的全部竞态或多个进程共享 state 的资源协调。

## 请求审计、普通正文超时与管理员用户名

本轮补齐服务端请求 ID、尝试登录账号、实际文件操作结果与已知响应中断记录；重名上传记录最终落盘路径，批量操作区分成功、失败、未执行和可能的部分修改。普通 JSON／表单正文受 30 秒空闲与 2 分钟读取总期限约束，读完即清除期限；提前拒绝未完整正文时关闭连接。管理员配置与登录使用同一 100 个 UTF-8 字节上限，保存非法设置不会覆盖现有有效凭据或会话。

文件上传仍由 `GALLERY_UPLOAD_MAX_FILESIZE` 和 `GALLERY_MAX_REQUEST_BYTES` 控制，并保留独立上传空闲期限；没有固定成 1 GiB，也没有新增普通请求超时配置项。

| 环境 | 实际执行 | 结果 |
| --- | --- | --- |
| 本机 macOS / arm64，Go 1.27.4 | `go vet ./...`、全量 `go test -race -count=1 ./...`、原生编译 | 通过，race 261.060 秒 |
| 本地 Docker / Linux arm64 | 从最终源码构建，真实 HTTP 与图片／PDF／视频检查 | **125 / 125 通过** |
| 本地单管理员、单资料挂载 Docker | 环境变量配置、UID 33、表单与 multipart 边界、落盘摘要 | **22 / 22 通过** |
| 独立远程 Debian 13.7 / x86_64，Go 1.27.4 | 上传源码后在测试机执行 vet、全量 test、修复定向 race、build，再运行完整 HTTP／媒体检查 | **125 / 125 通过**；全量 test 39.336 秒、定向 race 39.437 秒 |
| 本机真实 Chrome | 原有界面、上传队列、目录与缩略图回归 | **31 / 31、10 / 10、10 / 10 通过** |

Docker 和远程 Linux 各只建立一个未完成的登录请求，分别在 30.010 和 30.020 秒返回 HTTP 408；等待期间另一健康检查正常返回。带错误 Basic 凭据的未完成正文立即返回 401。实际服务日志按响应中的请求 ID 关联两个重名上传的最终路径，核对失败登录账号、408 结果以及未记录随机测试密码、token 和文件正文。独立启动检查实际拒绝 101 字节的管理员环境变量。Go 回归另覆盖 chunked 正文、持续缓慢发送的总期限、完整请求连接复用、批量部分失败及流式写入／flush 中断。

单挂载验证使用两项 1 GiB 环境变量，并实际传输两次 17 MiB 文件（标准和混合大小写 multipart），核对落盘大小与 SHA-256；没有传输完整 1 GiB 文件。两个上限相同时，multipart 开销会占用整个请求额度。

Docker、远程和三个浏览器报告的源码与测试指纹一致：`c7c13f24a0635578b63278d63e57ae86031dd7dbcead0a03d9aeb45aa85874b0`。本机程序 SHA-256：`6e6816a472360c9dca855a8ee07893d65ef42be107f4b6458ada41fb31493c48`；远程原生程序：`eec67fe7deeb737483cf14f1f222c86250d86f249bd57cb484c3944b6ff62737`；本地镜像 `gallery:audit-fixes`：`sha256:2c895b154749a9c42894ab9432d0481fdde9bef0f5e44776ebec0d6e422263cd`。后续仅补充文档，未改变该指纹范围内的源码或测试。

证据：`test-results/audit-fixes-go-final.log`、`audit-fixes-docker.json`、`audit-fixes-single-mount.log`、`audit-fixes-remote/test-results/`、`ui.json`、`upload-queue.json`、`browse-performance.json`。部署验证完成于 2026-11-12 UTC。远程运行在专用测试目录，未使用生产资料；本轮未部署生产容器或发布 Docker Hub 镜像。测试通过不等于没有未知漏洞，响应写入字节数也不能证明客户端已保存资料。

## 目录分批加载、可视区域渲染与缩略图调度

页面改为读取轻量 NDJSON 目录流，图片元数据在打开预览时获取；六种布局在超过 200 项后仅保留可视区域附近的卡片。完整列表仍用于搜索、排序和多选，未读完整时禁用全选。生成型缩略图最多 4 个并发，按位置优先加载，离屏或导航时取消，临时失败最多尝试 3 次并遵守 `Retry-After`。无需新增 Docker 参数。

使用 `main@0ae30e822d4d4b7b3be96dfd24af405a6c1083e1` 单独构建的程序作为基线，两版依次运行相同的生成资料。Chrome 157.0.8103.51 实测：

| 1505 项目录 | 基线 | 本轮 |
| --- | --- | --- |
| 六种布局首屏 DOM 卡片数 | 每种 1505 | 16～36 |
| 大目录初始 HTML | 453665 字节 | 13054 字节 |
| 列表附带图片元数据条目 | 4 | 0，打开图片后按需读取 |
| 首张卡片可见时间样本 | 263 ms | 326 ms |
| 目录读取完成时间样本 | 595 ms | 365 ms |

HTML 数量只统计认证后的 `/?dir=big` 响应，不包含后续 API 或媒体请求。时间为一次本机样本，首卡时间并未改善，不能推导固定倍数提速或生产效果。服务端仍遍历完整目录，浏览器仍保留当前目录的轻量条目。

- `go vet ./...` 与全量 `go test -race ./... -count=1` 通过（238.057 秒）。目录流定向检查覆盖授权、过滤、取消、错误、写超时和按需元数据。
- 浏览器新增 **10 / 10 组通过**：六布局、手机布局、跨屏搜索／排序／全选／Shift 选择、首批可见与中途取消、特殊合法文件名、按需元数据、缩略图并发／重试／取消。另以 201 张横竖 PNG 验证图片加载后的瀑布流重排、手机网格与瀑布流，无可见卡片重叠、横向溢出，末图可达。
- 同一最终程序的原有界面回归 **31 / 31 通过**，上传队列回归 **10 / 10 通过**，报告 `test-results/ui.json`、`upload-queue.json`，日志 `browse-perf-final-ui.log`、`browse-perf-final-upload-queue.log`。与最终性能报告匹配同一源码及测试指纹和程序摘要。
- 受控暂停目录响应时首批 128 项已显示；缩略图观测峰值并发 4，持续 503 总计 3 次，403 仅 1 次，`Retry-After: 1` 实际等待 1008 ms。受控等待验证调度行为，不作为网络吞吐量测试。
- 最终 Docker / Linux arm64 构建的完整 HTTP 与媒体检查 **105 / 105 通过**；单管理员、单资料挂载检查 **22 / 22 通过**，含两种 MIME 的 17 MiB 上传摘要核对，未传输完整 1 GiB 文件。

复核补齐了合法长 `.url` 的批次字节边界：文件和预览事件同时受 128 项及编码后 2 MiB 限制。6 个约 60 KiB 的链接文件可使旧批次超过前端 4 MiB 行缓冲；修复后完整保留 URL 字段并拆批，定向测试与 race 通过。它是此次流协议的兼容性边界，不是已证明的入侵漏洞。

Docker 报告的源码与测试指纹：`e3487cfe64205b40b17e4f3ff3b180320dbb15ddfc889c52cd064469b2f55a34`。之后仅将新增浏览器测试中的手机刷新操作从折叠侧栏按钮改为可见菜单，最终浏览器报告指纹为 `cd767dc0d0bb3a48c74ffe508c09e6d853f2ee3865c9dccff0a97dafbfb008c1`；业务源码不变。原生程序 SHA-256：`8715697208b16fd29ddcfb7954305a942d6fd71e81a4faaeb498d053edea9172`；镜像 `gallery:browse-performance`：`sha256:765fe1f2d6bf54a93626935621710182aacff7df5d432e2ea0f5f3f4f4cdd0ad`。基线程序 SHA-256：`17c0f9f5e6927413b317c003f0cca6bc6ebe4790e7a478ca9c2d3a7322e5a6e3`。

证据：`test-results/browse-performance.json`、`browse-performance-*.png`、`browse-perf-browser.log`、`browse-perf-final-go.log`、`browse-perf-final-docker.json`、`browse-perf-final-single-mount.json`、`browse-stream-bounded-events-tests.log`、`browse-stream-bounded-events-race.log`。首次手机测试的选择器失败保留在 `browse-picture-mobile-selector-*`，修正测试后完整复测通过。本轮未更新生产服务或发布 Docker Hub 镜像。

## 退出保护、请求类型与上传整合复查

真实 Chrome 复现了一个低影响的退出 CSRF：已登录用户访问同站不同源的测试页面时，图片 GET 请求会携带应用的 host-only Cookie 并撤销会话；对方页面没有收到 Cookie。只证明强制退出，没有证明账户接管或资料泄露。现已将退出改为受同源与 CSRF 校验保护的 POST，GET/HEAD 在认证处理前返回 405，前端正常退出随之更新。

另确认合法的 `Multipart/Form-Data` 因大小写被误套普通表单限额：修复前 17 MiB 上传返回 HTTP 400，请求过大；改为规范 MIME 类型解析后通过，并核对实际落盘大小和 SHA-256。登录和其他 JSON 请求也使用规范类型判断，普通表单的参数包含 `application/json` 时不会再误入 JSON 分支。这是兼容性缺陷，不是已证明的权限绕过。

- `go vet ./...` 和全量 `go test ./... -count=1` 通过（32.711 秒）；退出与登录类型定向测试通过（2.598 秒），定向 race 通过（13.046 秒）。
- Chrome 全流程 **31 / 31 通过**，包括携带实际 Cookie 的同站不同源 GET 被拒绝且会话保留、无 token 的 POST 被拒绝且界面显示错误、正常退出后再次登录。测试在返回后端真实响应后再放行浏览器跳转，避免把 CDP 在导航后丢失响应体当作业务失败。
- 最终程序的上传队列浏览器检查 **10 / 10 通过**，报告 `test-results/upload-queue.json` 与最终 UI 测试指纹一致。一次并行启动浏览器的运行停在页面发请求前，已终止该测试自己的进程；顺序运行通过，不将该次挂起解释为服务漏洞。
- 本地 Docker / Linux arm64 完整 HTTP 与媒体检查 **98 / 98 通过**，单管理员、单资料挂载检查 **22 / 22 通过**；含标准与混合大小写 MIME 的两次 17 MiB 上传核对，未实际传输完整 1 GiB 文件。

生产代码冻结时的源码与测试指纹为 `d22f92b0d5740945b909b81b8395180a2f9a4344830f5118d8a5204d86505546`，两份 Docker 报告匹配此值。之后仅调整 UI 测试的响应读取同步，指纹为 `9ad54c9e59746c4f0d537626e3658a9a3265bd5f77ce0dbaf07bb7148a9ba844`，浏览器报告匹配该值；生产代码没有随之改变。原生程序 SHA-256：`b9d63526979bedaa1de267921c80bd942276d94674b8a0e3ac5a4f42bf4a09aa`；Docker 镜像 `gallery:security-upload`：`sha256:df68adbf58f7e786db192d2923572405295ac1ac49f176ee39c72e55265db849`。

证据：`test-results/auth-logout-browser-before-fix.json`、`upload-media-type-before.log`、`upload-media-type-after.log`、`auth-logout-tests.log`、`auth-logout-race.log`、`security-upload-final-go.log`、`ui.json`、`security-upload-final-docker.json`、`security-upload-final-single-mount.json`。Docker 首次执行曾在正常 ZIP 解压 Rename 时返回 ENOENT，同一镜像完整复测通过；保留失败日志 `security-upload-final-docker.log` 与成功日志 `security-upload-docker-recheck.log`。现有证据无法确定源文件还是目标父目录不可解析，不能据此归因于 Docker 或认定安全漏洞；本轮未修改解压实现。

本轮没有部署生产容器或发布 Docker Hub 镜像。本地容器测试不冒充独立远程测试机验证；检查通过不表示未知漏洞不存在。

## 上传字段预算与并发队列

补齐 multipart 非文件字段的计费：最多 32 个字段、字段名最多 256 字节、名称与值合计最多 1 MiB，空值与重复字段同样计入。此前只累计字段值，不能限制留存在参数表中的名称和条目数量；仍受整个请求限额约束，本轮没有证明实际内存耗尽。文件流式上传及两个 1 GiB 部署参数不变。

浏览器上传从串行改为最多 3 个并发，并遵守服务端实际并发容量；同一逻辑目标保持选择顺序，包括从根目录上传文件夹后进入子目录追加同名文件的情况。没有新增配置开关。

- `go vet ./...`、全量 `go test ./... -count=1` 通过（30.628 秒）。上传字段 15 个边界子用例通过，定向 race 通过（20.488 秒）；有效并发容量的页面输出测试通过。
- Chrome 原有界面检查 **28 / 28 通过**，新增上传队列检查 **10 / 10 通过**，覆盖追加、补位、同目标覆盖顺序、暂停、继续、取消与重试。
- 受控等待条件下，6 个小文件以 3 并发完成需要 2 轮放行，服务端限制为 1 并发时需要 6 轮。这是调度行为验证，不是实际网络吞吐量或固定倍数提速的测量。
- 本地 Docker / Linux arm64 的 HTTP 与真实媒体检查 **94 / 94 通过**；单管理员、单资料挂载检查 **20 / 20 通过**，含 17 MiB multipart 上传与内容摘要核对。没有实际传输完整 1 GiB 文件。

源码指纹：`f4783e1faf9c11a2e0dd053a612608ee95a811b3df2a65043236302fc1270de6`。上述四份浏览器与 Docker 报告均匹配此指纹。macOS 程序 SHA-256：`453fbb4b7f7d3146fb874331b1bbcbda552c046dba0370ee67e4c1196a8a0eb8`；镜像 `gallery:upload-upgrade`：`sha256:87ef1ca9f65833b999f27aa30db10e524fcbe58760453c82a46f8725803d01b9`。

报告与日志：`test-results/upload-queue.json`、`ui.json`、`upload-upgrade-docker.json`、`upload-upgrade-single-mount.json`、`upload-upgrade-go.log`、`upload-fields-race.log`。本轮尚未更新生产容器或发布 Docker Hub 镜像；本地 Docker 验证不等同于此前独立远程测试机的验证。

## 符号链接组件解析修复

读取与未来写入目标共用按组件解析的物理路径，避免提前折叠链接目标中的 `..`。复制、移动链接也使用实际源目标和实际目的父目录。保护在程序内部生效，不增加部署参数；Docker 命令及两个 1 GiB 上传限额保持不变。源码指纹：`004ad4e159e71082955674582bf86b3fc96cd53402a16653d36f1c4924b842b2`。

- `go vet ./...`、全量 `go test ./... -count=1` 通过（32.700 秒）。
- 新增路径解析与重定位定向测试通过（0.885 秒），定向 race 通过（2.388 秒）。小型生成目录覆盖与文件系统身份一致、保护路径和过滤拒绝、未来目标、非法父目录、越根、循环，以及普通和嵌套目的目录下的复制／移动。
- 本地 Docker / Linux arm64 完整 HTTP 与媒体检查 **91 / 91 通过**，单管理员、单资料挂载检查 **20 / 20 通过**，包含 17 MiB 上传和内容摘要核对。

证据为 `test-results/fix-path-go.log`、`fix-path-docker.json`、`fix-path-single-mount.json`；两份 Docker 报告均匹配上述源码指纹。镜像 `gallery:path-resolution`：`sha256:eda05d71e1615e7fd26860f6d6b091bfd387fd43071e94bedced3724549213bd`。测试针对修复后的实现；本轮没有访问生产资料、更新远程服务或发布 Docker Hub 镜像，也不声称消除了宿主机其他进程并发修改文件导致的全部竞态。

## 普通表单独立限额修复

URL 编码表单在 `ParseForm` 读取前按 `min(max_request_bytes, 16 MiB)` 限制，超限返回 413。multipart 上传保持原有流式处理，单文件与整个请求的 1 GiB 部署配置不变。源码指纹：`4c7618f4e9d68980b08960105dd87bef9dfee8608a2ad87a5d13fb1280e95c3b`。

- `go vet ./...`、全量 `go test ./... -count=1` 通过；新增普通表单测试的定向 race 检查通过。
- Go 回归覆盖 16 MiB 整边界、超出一字节、chunked 未知长度、较小请求总限、已登录只读用户、认证前拒绝、表单 CSRF 和畸形编码。
- 本地 Docker / Linux arm64 完整 HTTP 与媒体检查 **91 / 91 通过**；单管理员、UID/GID 33、单资料挂载测试 **20 / 20 通过**。
- 单挂载容器中 16 MiB 表单成功，超出一字节返回 413；17 MiB multipart 文件上传成功，落盘大小与 SHA-256 一致。该边界测试已加入原有 CI Docker 检查。

两份 Docker 报告 `test-results/fix-form-limit-docker.json` 和 `fix-form-limit-single-mount.json` 均匹配上述源码指纹。测试镜像 `gallery:form-limit`：`sha256:d7619ec92e881240fd839251930f2751aec4e3ce4de25c4698432b5cc3b3dbb7`。没有实际传输完整 1 GiB 文件，也没有进行内存耗尽实验、更新远程服务或发布 Docker Hub 镜像。

## ZIP 解析前限量修复

本轮将 ZIP 中央目录大小与实际条目数检查移到标准库完整解析之前。元数据快照上限为 16 MiB，规范化尾记录使标准库只能解析已检查的目录；文件数据仍从原文件流式读取。源码指纹：`a066cc874d5633b3c0bc63e83e25acfa06499e74bf35708fc6e3299d3c08f9c7`。本次工作区同时保留此前的 XML 修复。

- `go vet ./...`、全量 `go test ./... -count=1` 通过（Go 测试 30.322 秒）。
- ZIP 预检、解压安全边界与选中文件归档定向 `go test -race` 通过（1.806 秒）。小型用例覆盖实际条目限量、声明不一致、元数据上限前置拒绝、取消、快照冻结、跨区读取及超限时保留原文件。
- 普通 Store/Deflate、中文路径、目录和注释、空 ZIP/ZIP64、两种自解压前缀均通过小型兼容测试。另通过真实 HTTP 上传和解压 Go 标准库自带的 `zip64.zip`、`zip64-2.zip`、`test-prefix.zip`，逐文件内容比对一致。
- 本地 Docker / Linux arm64 完整 HTTP 和媒体检查 **91 / 91 通过**。镜像 `gallery:zip-preflight`：`sha256:717de2036f03b21521105e444f5a7509c626c19bf85896859587e05fe0a3c248`。

证据为 `test-results/fix-zip-preflight-go.log`、`fix-zip-preflight-race.log`、`fix-zip-preflight-docker.json`、`fix-zip-preflight-stdlib.json`；两份 JSON 均匹配上述源码指纹。测试没有进行资源耗尽实验或证明进程内存峰值，也未更新远程服务或发布镜像。目录不一致、多卷或中央目录超过 16 MiB 的归档会明确拒绝。

## XML 文件响应隔离修复

本轮修复未知扩展名 XML 可以作为网站同源文档执行脚本的问题。原始文件内联类型改为精确 MIME 白名单，其余强制下载并附加 CSP 沙箱；保留危险扩展名优先下载，并更新原始文件 ETag 使旧策略缓存失效。源码指纹：`02c3ee36c3f40f8a02d3f7faf0aaa4d1763b36766b02348b8b05011d6aa93da3`。

- `go vet ./...` 通过；文件响应、缓存重验证、Range 和缩略图缓存定向测试在 `go test -race` 下通过。
- Chrome 浏览器 **28 / 28**：真实上传未知扩展名及无扩展名 XML，API 和直接路径均触发下载，文件内容完整，无害标题脚本未执行；原有界面流程通过。PDF 检查覆盖内联响应和查看器 iframe，不单独证明 PDF 页面内容渲染。
- 本地 Docker / Linux arm64 **91 / 91**：包含两个 XML 上传样本的两种文件路由隔离、原有文件操作及真实图片、视频、PDF 缩略图检查。
- Go 回归额外覆盖 XML 衍生 MIME、未知 MIME、危险扩展名、HEAD、206、304、旧 ETag 重新返回 200，以及图片、音视频、PDF、文本的内联响应和显式下载。

浏览器和 Docker 报告匹配上述源码指纹，分别为 `test-results/fix-file-isolation-ui.json` 与 `test-results/fix-file-isolation-docker.json`；Go 日志为 `test-results/fix-file-isolation-go.log`。Docker 测试镜像 `gallery:file-isolation` 的 ID 为 `sha256:6ab72d79ca480c07c0146f321dd86ca6363d0147fe61ee41d2aa405bdbbae807`。本轮仅验证本机及本地 Docker，没有更新远程服务或发布镜像；此前 ZIP 解析阶段的资源限制缺口不在本次修复范围。

## 第二轮安全修复

修复 AUTH-03、FILES-03、FILES-04、MEDIA-02，代码及测试冻结后的源码指纹为：

```text
82bd5c72d2e1594e63cf8a9537aec5894d818eb882a2781575e8684b8a3e7526
```

- 账号身份统一为 Unicode SimpleFold 等价规则；配置、持久化、创建和改名均拒绝碰撞。缓存预热使用确切账号并验证密码与散列匹配。
- 新建、复制、移动、ZIP 创建及解压等写路径统一检查尚不存在的目标、隐式父目录及相对符号链接解析后的路径。
- 普通文件操作、上传提交和 ZIP 响应在释放全局锁后发送；下载清单与 ZIP 遍历去重并共享整请求数量预算。
- 媒体任务最多 32 个等待者，最多等待 10 秒；排队时不持有源文件，同一缓存键协调生成并在获槽后重新验证文件、复查缓存。原生图片头信息保持快速路径。

| 最终产物验证 | 结果 | 完成时间（UTC） |
| --- | --- | --- |
| macOS / arm64：vet、全量 Go race、原生 HTTP 与媒体 | **通过；race 451.334 秒；HTTP 85 / 85** | 2026-11-11T09:15:01Z |
| Chrome 真实浏览器全流程 | **27 / 27 通过** | 2026-11-11T09:15:36.937Z |
| 远程 Debian 13 / x86_64：原地编译、vet、全部 Go 单元测试、真实 HTTP 与媒体 | **通过；HTTP 85 / 85** | 2026-11-11T09:09:31Z |
| Docker / Linux arm64：HTTP 与真实媒体预览 | **85 / 85 通过** | 2026-11-11T09:07:59Z |
| 单资料 bind 挂载、单管理员模式 | **16 / 16 通过** | 2026-11-11T09:08:04Z |
| 环境变量部署、可选 state 初始化兼容模式 | **22 / 22 通过** | 2026-11-11T09:08:14Z |
| Compose secret/config 与运行权限 | **通过** | 同一最终镜像 |
| Docker builder 内本轮定向安全回归 | **全部通过，26.443 秒** | 2026-11-11T09:09:47Z |

Docker 镜像 ID：`sha256:95d2e4ecdc07c64e16be3ce6703bdebf996a73b75ca8c8c113ca24f38c48a141`。远程 Linux 程序 SHA-256：`08dd6d8d73fd3b31d2495d8eff6b8465e4324913b6cdcf00ec55dc1b3f3c11d0`。macOS 程序 SHA-256：`8f19e4b678698f3f0995721e678af479bba65ce67050bc905479c2eb852f96d8`。HTTP 和两种 Docker 部署报告均匹配上述源码指纹与对应产物。

关键回归使用真实 HTTP 验证 Unicode 登录与账户拒绝、有效 multipart 的拒绝/允许对照、慢 TCP 清单接收期间另一管理员仍能写入。同一视频 8 个并发请求只生成一次缩略图；关闭缓存时仍分别生成。媒体队满、取消、超时、替换源文件及慢响应均有回归。文件描述符测试在独立子进程将上限降至 128，32 个等待请求及超额请求不会导致管理员目录浏览失败；该测试不是生产容量阈值测量。

报告位于 `test-results/*-round2-final.json`，日志为 `vet-round2-final.log`、`race-round2-final.log`、`remote-linux-round2-final.log`、`docker-regressions-round2-final.log` 与 `compose-round2-final.log`。测试只使用独立生成资料和已授权的测试服务器，没有访问生产数据或发布 Docker Hub 镜像。本轮不包含此前观察到的 ZIP 中央目录先解析后限量问题，也不表示第三方系统库告警已经清零。

本机和 Linux/amd64 目标的 `govulncheck -show verbose` 均为 **No vulnerabilities found**，报告为 `test-results/govulncheck-round2-final.txt`、`govulncheck-linux-round2-final.txt`。

## 安全修复与独立标识（上一轮）

本轮修复匿名会话挤占、共享代理地址认证锁定、目录重命名绕过过滤、慢上传占用全局锁、16 位图片内存预算不足；还修复了浏览器表单延迟焦点可能抢回正在填写字段的问题。新增独立 SVG Logo、六尺寸 ICO 和 Apple Touch 图标，接入登录页与文件页。

`GALLERY_IMAGE_RESIZE_MEMORY_LIMIT=256` 已进入首选单挂载 Docker 命令，单位为 MiB；仅约束主要图片处理缓冲，不能解释为容器 RSS 硬上限。保留单管理员、UID/GID 33、容器内 state 和两个 1024 MiB 上传限额。

本机 `go vet ./...`、`go test -race -count=1 ./...` 通过；远程 Linux 从源码执行 `go vet`、`go test -p 1 -count=1` 后原地编译通过。专项回归覆盖凭据撤销、匿名签名与容量、同代理地址失败洪泛、上传空闲超时与取消清理、过滤子树迁移、16 位图片/缩放/锐化/方向与预算溢出。

| 最终产物验证 | 结果 | 完成时间（UTC） |
| --- | --- | --- |
| macOS / arm64 原生 HTTP，要求媒体工具 | **85 / 85 通过** | 2026-11-11T08:11:21Z |
| 远程 Debian 13 / x86_64 原生 HTTP，要求媒体工具 | **85 / 85 通过** | 2026-11-11T08:11:35Z |
| Chrome 实际浏览器，包括 Logo/favicon 与表单焦点 | **27 / 27 通过** | 2026-11-11T08:11:18Z |
| Docker / Linux arm64，完整 HTTP 与媒体预览 | **85 / 85 通过** | 2026-11-11T08:13:49Z |
| 单资料 bind 挂载、单管理员、256 MiB 图片预算 | **16 / 16 通过** | 2026-11-11T08:13:50Z |
| 可选 state 卷与 root 初始化兼容模式 | **22 / 22 通过** | 2026-11-11T08:13:53Z |
| Compose secret/config、非 root 与只读根文件系统 | **通过** | 同一最终镜像 |

最终源码指纹：`5330dd29f7c2f6c52041d9a10ef65275127d19d322ab503e5edb463346324aef`。此次指纹新增纳入 UI 测试与标识生成脚本；全部内嵌资源与 Go 测试仍在范围内。

- macOS 程序 SHA-256：`edf75e908818b9b130dd756d14f83f8434e7c21145008004d941ee670cac53bd`。
- 远程 Linux 程序 SHA-256：`010da20514acd73f8d66e69bc45ca344f6e4f79466010c6f5b926efeacae7fa4`。
- Docker 镜像 ID：`sha256:488f1b997c59c0fcb0ede30179dd782b9897c2d61f505055d178c208e7a8967e`。
- 报告：`test-results/native-http-security.json`、`linux-http-security.json`、`ui-security.json`；三份源码指纹一致，浏览器报告与 macOS 程序摘要一致。
- Docker 报告：`test-results/docker-http-security.json`、`single-mount-security.json`、`env-docker-security.json`；三份匹配同一最终源码指纹和镜像 ID。
- 浏览器截图：`test-results/login-brand.png`、`desktop.png`、`mobile.png`。已检查登录页、深色文件页和图标资源。

依赖更新至 `golang.org/x/crypto v0.58.1-0.20261009181718-2f1f834330b2`。本机与 Linux/amd64 目标的 `govulncheck -show verbose` 均报告 **No vulnerabilities found**，此前未导入 OpenPGP 的模块层提示也已消除。报告为 `test-results/govulncheck-security.txt`、`govulncheck-linux-security.txt`；不将此结果解释为不存在未知漏洞。

最终镜像重新导出并使用 Trivy 0.76.2 扫描 OS 包。`zlib1g` 已更新为 `1:1.3.dfsg+really1.3.1-1+deb13u1`，此前三个 zlib 匹配条目已消除。仍有 **1218 个包/CVE 匹配（412 个不同 CVE）**，本次数据库中均没有 Debian `FixedVersion`；它们不是 412 个已证实可从网站利用的漏洞，也不能因此认定安全。继续跟踪第三方媒体解析器及发行版更新。

报告 `test-results/trivy-os-security.json` 的 ImageID 为镜像配置摘要 `sha256:823645a74b06da9941733565b35d45feb2f37363e33e6d71cf542a05fa7af292`，已核对它属于上述最终镜像导出的 archive。Docker Image ID 与配置摘要是不同对象；汇总证据见 `test-results/security-final-summary.json`。所有本轮测试只使用生成资料，未发布 Docker Hub 镜像、未更改生产容器，也未传输完整 1 GiB 文件。

以下各轮均为历史记录，不替代本轮结果。

## 单挂载、单管理员部署验证（上一轮）

本轮去掉镜像的自动卷声明，首选命令只挂载资料目录；以 UID/GID 33 直接运行，私有缓存位于容器内 `/tmp/gallery-state`。管理员由环境变量提供，网页设置和用户管理关闭。文件上传与整个请求限额均为 **1024 MiB（1073741824 字节）**。

| 本次验证 | 结果 | 完成时间（UTC） |
| --- | --- | --- |
| 单一资料 bind 挂载、单管理员模式 | **15 / 15 通过** | 2026-11-11T06:30:10Z |
| 新镜像原有 HTTP 业务与安全回归 | **85 / 85 通过** | 2026-11-11T06:30:16Z |
| 显式 state 卷与 root 初始化兼容模式 | **22 / 22 通过** | 2026-11-11T06:30:21Z |
| 原 Compose secret/config 部署 | **通过** | 与上述新镜像同轮执行 |

源码指纹：`46d6e3059b3ec9cfa8fbf2dc63a791a5928731f7bb927460cb7badf40212ebd6`。镜像 ID：`sha256:19aa55c381d7289400c55637cf512077601e9e4f4222ee4d62052626cb3477fa`。报告位于 `test-results/single-mount-docker.json`、`test-results/docker-http-single.json`、`test-results/env-docker-single.json`，三份指纹一致。

单挂载测试使用本次创建的临时宿主目录，确认镜像没有 `VOLUME` 声明，容器只有 `/data` 一个 bind 挂载，没有匿名卷或 state 卷。验证了 UID 33、原目录权限保留、管理员认证、匿名访问拒绝、网页创建用户与设置管理拒绝、小文件上传落盘，以及容器内私有 state 可写。核对了客户端的 1024 MiB 文件限额和进程的 1024 MiB 请求环境变量；**没有实际传输完整 1 GiB 文件**。请求限额包括 multipart 开销，恰好 1024 MiB 的文件会超过同大小的请求限额。

本轮没有修改 Go 服务源码；未重复执行原生远程 Linux 测试，下方保留上一轮记录。本轮测试没有访问生产资料，也没有发布 Docker Hub 镜像。

## 环境变量部署更新验证（上一轮）

本节对应后续新增的环境变量配置与 Docker 状态卷初始化功能；下方“独立重写基线”保留此前的验证，不将旧结果视为当前代码已经验证。

| 本次验证 | 结果 | 完成时间（UTC） |
| --- | --- | --- |
| 无 JSON/密码文件的环境变量 Docker 部署 | **22 / 22 通过** | 2026-11-11T06:19:33Z |
| 新镜像原有 HTTP 业务与安全回归 | **85 / 85 通过** | 2026-11-11T06:19:39Z |
| 原 Compose secret/config 部署 | **通过** | 与上述新镜像同轮执行 |
| macOS / arm64：go vet、Go race 测试、原生 HTTP | **通过；HTTP 85 / 85** | 2026-11-11T06:21:09Z |
| 远程 Debian 13 / x86_64：原地编译、go vet、Go 单元测试、HTTP | **通过；HTTP 85 / 85** | 2026-11-11T06:21:10Z |

此次源码指纹（新增入口脚本和环境变量测试也纳入）：

```text
4b184b36dfddf049992776e769f422349218040fb6ea8f538959d980388863e2
```

镜像 ID：`sha256:d7030c8c5ab1aac968f4890becd8188eb82f2a5877a1c9bd1ada866070aab0af`。本次工作区报告分别为 `test-results/env-docker.json`、`test-results/docker-http-env.json`、`test-results/native-http-env.json`、`test-results/linux-http-env.json`；四份报告均匹配上述源码指纹。旧 `docker-http.json` 保留作下方基线证据。

实际环境变量测试验证了：

- 原资料目录 UID/GID 33、模式 0755，文件模式 0644；启动和重启后原文件所有者/权限不变，另一个 UID 44 文件也未被递归改属主。
- 新的独立 state 命名卷自动初始化为 33:33、模式 0700；运行时状态文件由 UID 33 写入并在重启后保留。
- Go 服务进程的真实/有效/保存 UID/GID 均为 33；补充组为空，inheritable/permitted/effective/bounding/ambient 五类 capabilities 全为 0，`NoNewPrivs=1`。
- 只通过环境变量设置认证、写权限、数字上传限额和字符串配置；Web 设置不能覆盖环境变量锁定的选项。
- 同一个资料卷同时挂到 `/data` 和 `/state` 时，在修改属主之前拒绝启动，原资料权限保持不变。
- 使用最小的 `CHOWN`、`SETUID`、`SETGID`、`SETPCAP` 四项初始化 capabilities，降权后的 Go 服务不保留它们；默认 USER 10001 的原 Compose 模式仍能正常启动和写入。

入口只初始化状态卷顶层，不递归处理已有 state 内容，也不更改用户 `/data`。同 inode 检查不等于识别任意宿主挂载拓扑；部署应使用专用 state 命名卷。所有测试仅使用本次生成的测试卷，验证后已移除。

## 独立重写基线：源码验证

| 环境 | 实际执行 | 结果 | 完成时间（UTC） |
| --- | --- | --- | --- |
| macOS / arm64，Go 1.27.4 | `go vet`、`go test -race -count=1`、编译与真实 HTTP | **85 / 85 通过** | 2026-11-11T05:32:17Z |
| 本机 Docker 29.1.3，容器 Linux / arm64，Go 1.27.4 构建 | 从最终源码构建镜像；非 root、只读根文件系统的真实 HTTP | **85 / 85 通过** | 2026-11-11T05:35:58Z |
| 远程 Debian 13.7 / x86_64，Go 1.27.4 | 远程 `go vet`、`go test -p 1`、`go build -p 1` 后运行真实 HTTP | **85 / 85 通过** | 2026-11-11T05:33:15Z |

HTTP 测试包含文件浏览、目录树、Range 下载、中文路径、文本读写、文件与目录上传、重名处理、重命名/复制/移动、ZIP 创建/解压/目录下载/选中项下载、删除、图片/PDF/视频预览、浏览器 Cookie 登录/退出/CSRF、用户目录隔离/权限/撤销、JSON 设置持久化、诊断与维护、实际隐藏文件拒读、越界路径与符号链接、ZIP slip、大小限制、跨域写入、脚本惰性存储和嵌入式前端交付。

最终 HTTP 配置没有覆盖 `download_dir`，因此目录 ZIP 下载验证的是服务默认行为。PDF 与视频测试同时携带 `resize` 参数，覆盖前端实际请求组合。三个平台均要求媒体工具成功生成预览，没有使用“缺少工具也算通过”的最小模式。

Compose 实测通过：密码 secret 登录、named volume 写入、JSON 配置挂载、UID/GID 10001、只读根文件系统、删除全部 capabilities、仅绑定 127.0.0.1。测试使用唯一项目名称，清理仅针对该项目生成的容器和卷。

## 源码与构建产物

下方三个基线 HTTP 报告对应当时的源码指纹（不是本次环境变量部署更新的指纹）：

```text
b691c016dc4561e736b849901888814550d8da9b72ab1de61c6ca9646e089bf1
```

该基线指纹覆盖 `go.mod`、`go.sum`、`cmd/`、`internal/`（含嵌入式前端与 Go 测试）、两个 Python 部署测试脚本、Dockerfile 与 Compose；不包含文档和生成的测试输出。该基线按当时 `scripts/test-deployment.py` 的 `source_fingerprint()` 定义计算；本次更新已将新增入口和环境变量测试脚本加入指纹范围。

| 构建产物 | SHA-256 / Docker image ID |
| --- | --- |
| macOS 原生程序 | `a39cac35d9792139ce701e5c48f54e8953a65f4f855a1568c977cab9121d84ff` |
| gallery:local 镜像 | `sha256:56b1218458cb27ae8c3a035f5198e98616c2c392e774d82f2fb1e180709e79ea` |
| 远程 Linux 原生程序 | `c92a2f73dfbfe87e58680fef2ff6b126aad76b4806f2f6324c157f697403c947` |

## 真实浏览器

独立重写基线的 Google Chrome + Playwright 测试通过 **26 项**，完成时间 `2026-11-11T05:32:54.218Z`，浏览器报告源码指纹与上述三份 HTTP 报告一致。实际检查项目如下：

- browser login and initial listing
- Unicode file search
- six layout modes
- sorting controls
- theme toggle
- image preview, zoom, rotation and information
- PDF viewer
- video and audio load in native players
- text editing persists to disk
- create directory
- create file and open editor
- multipart upload from browser
- folder upload preserves nested paths
- rename through context menu
- open file in isolated new window
- copy to directory
- directory ZIP download with default configuration
- ZIP creation
- ZIP extraction to selected directory
- multi-selection ZIP download
- itemized delete confirmation
- administrator JSON settings
- create scoped read-only user and enforce UI permissions
- mobile navigation and viewport fit
- logout
- no JavaScript errors or external runtime requests

本次工作区生成的证据：

- [浏览器报告](../test-results/ui.json)
- [桌面截图](../test-results/desktop.png)
- [移动端截图](../test-results/mobile.png)
- [本机 HTTP 报告](../test-results/native-http.json)
- [Docker HTTP 报告](../test-results/docker-http.json)
- [远程 Linux HTTP 报告](../test-results/linux-http.json)

这些文件位于被 Git 忽略的 `test-results/`；复现命令见 [testing.md](testing.md)。远程测试从传输的源码直接编译，不是上传 Mac 上交叉编译的程序后运行。

## Go 漏洞扫描

已升级到 Go 1.27.4、`golang.org/x/crypto v0.58.0`、`golang.org/x/image v0.48.0`。使用 Go 1.27.4 构建的 `govulncheck v1.9.0` 分别扫描本机目标及 Linux/amd64 目标，结果均为 **0 条可达漏洞、0 条已导入包漏洞**。

扫描另外提示一个仅存在于所依赖模块中的条目 `GO-2026-5932`，涉及 `golang.org/x/crypto/openpgp`。本程序使用 `bcrypt`，没有导入或调用这个已废弃的 OpenPGP 包。模块层提示保留在报告中；扫描结果不等于不存在任何漏洞的保证。

- [本机详细扫描报告](../test-results/govulncheck.txt)
- [Linux/amd64 扫描报告](../test-results/govulncheck-linux.txt)

## 证据范围

自动化验证覆盖以上生成资料和流程。没有用线上真实资料进行迁移，也没有执行公网部署、容量压测或任意格式媒体的穷举测试。RAW/HEIF 等格式仍取决于镜像内可用解码器；浏览器播放能力取决于编码格式。ZIP 对符号链接的处理限制见 [features.md](features.md)。

GitHub Actions 已配置 Go vet/race/govulncheck、两种架构构建、Docker HTTP、Compose 和环境变量部署测试；本记录不代表远端 GitHub 工作流已经触发或通过。
