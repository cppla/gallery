# Gallery

使用 Go 编写的自托管文件画廊。前后端均在本项目独立实现，HTML、CSS 和 JavaScript 嵌入一个 Go 程序，运行时无需外部前端服务。支持文件浏览、图片与音视频预览、PDF、上传、编辑、文件管理、ZIP 和多用户目录权限。

账户、设置与文件资料分开存储，媒体缓存保存在资料目录下受保护的隐藏目录。上传的脚本作为普通文件处理；服务使用 `os.Root` 限定文件访问范围。

## Docker 部署：通过环境变量配置

使用 Docker Hub 已发布的镜像时，先拉取：

```sh
docker pull cppla/gallery:latest
```

从源码部署时，在工程目录执行下方[更新说明](#更新)中的构建命令。

下面只挂载宿主机资料目录，示例端口为 `8884`。执行前请替换容器名、宿主机文件保存路径（绝对路径）和管理员密码。

```sh
docker run -d --restart=unless-stopped --init \
  --name '替换成容器名' \
  --user 33:33 \
  -p 8884:8080 \
  -v '替换成宿主机文件保存路径':/data \
  -e GALLERY_STATE_DIR=/tmp/gallery-state \
  -e GALLERY_USERNAME=admin \
  -e GALLERY_PASSWORD='替换成至少12位的强密码' \
  -e GALLERY_ALLOW_ALL=true \
  -e GALLERY_ALLOW_SETTINGS=false \
  -e GALLERY_UPLOAD_MAX_FILESIZE=21474836480 \
  -e GALLERY_MAX_REQUEST_BYTES=21474836480 \
  -e GALLERY_UPLOAD_RESUME_MAX_BYTES=21474836480 \
  -e GALLERY_MEDIA_MAX_FILESIZE=21474836480 \
  -e GALLERY_MEDIA_CONCURRENCY=2 \
  -e GALLERY_IMAGE_RESIZE_MEMORY_LIMIT=4096 \
  cppla/gallery:latest
```

已有同名容器或端口 `8884` 正在使用时，先确认占用情况。替换旧容器可参考[现有容器的切换与回滚步骤](docs/docker-run-existing.md)。

正常停止会先停止接收新连接，等待正在处理的请求完成，最多 20 秒，超时后关闭剩余连接。停止容器时可用 `docker stop --timeout 25 '替换成容器名'` 为程序留出这段时间；超过期限的传输仍可能中断，强制终止也不会等待。

服务直接以 `33:33` 运行，对应原资料的 `www-data` 所有者；其他环境应按资料实际数字 UID/GID 调整。现有资料必须允许该 UID/GID 访问，启动不会改变 `/data` 的所有者。

媒体缓存在宿主机资料目录下的 `.cache/gallery/` 中，重建容器后仍可复用。Gallery 会在文件列表和打包下载中跳过此隐藏目录。运行时设置和临时文件位于容器可写层的 `/tmp/gallery-state`。Linux 容器和 macOS 上，FFmpeg 通过已打开的只读文件定位画面，无需先复制整段视频。缺少 `/dev/fd` 的平台仍会创建有大小限制的临时副本。管理员账户由启动时的 `GALLERY_USERNAME` 和 `GALLERY_PASSWORD` 确定，网页设置和账户管理已关闭。

本例将单文件上限（`GALLERY_UPLOAD_MAX_FILESIZE`）和单次请求体上限（`GALLERY_MAX_REQUEST_BYTES`）都设为 **20 GiB**。登录后可通过网页分片上传恰好 20 GiB 的文件，每片最多 **8 MiB**。普通 multipart 上传的文件和表单开销共用一次请求额度，因此文件需略小于 20 GiB。

普通 URL 编码表单独立限制为 **16 MiB**，超过返回 HTTP `413`；若 `GALLERY_MAX_REQUEST_BYTES` 更小，则使用较小值。此限制不影响 multipart 文件上传，上传继续遵守上述环境变量配置。

登录和普通 JSON／表单正文另有内置读取期限：连续 **30 秒**没有读到数据，或正文读取累计超过 **2 分钟**，返回 HTTP `408` 并关闭未完成的请求。正文读取完成后立即清除期限，不限制后续文件处理或下载时间。提前拒绝的未完整请求也会关闭连接。这不适用于 multipart 文件上传和续传分片；上传大小继续由 `GALLERY_UPLOAD_MAX_FILESIZE` 与 `GALLERY_MAX_REQUEST_BYTES` 配置，上传空闲期限仍由 `GALLERY_UPLOAD_IDLE_TIMEOUT_SECONDS` 控制。

`GALLERY_MEDIA_MAX_FILESIZE=21474836480` 允许为最大 **20 GiB** 的视频生成封面。`GALLERY_IMAGE_RESIZE_MEMORY_LIMIT=4096` 将单个栅格图片处理任务的内存预算设为 **4096 MiB（4 GiB）**。程序在解码前估算源像素、缩放、锐化和输出缓冲所需内存，超出预算时返回错误。整个容器（含 FFmpeg 和 Poppler）的内存硬限制可通过 Docker 的 `--memory` 设置。

上传默认最多并行接收 4 个请求，单次网络读取空闲 60 秒会中止并清理。可分别用 `GALLERY_UPLOAD_CONCURRENCY`、`GALLERY_UPLOAD_IDLE_TIMEOUT_SECONDS` 调整；持续传输的大文件不受固定总上传时长限制。

4 核、24 GiB 内存的主机可以从默认的 `GALLERY_MEDIA_CONCURRENCY=2` 开始。若可用内存较小，可降为 1。图片处理预算按任务计算，增加并发会增加峰值内存和 CPU 占用。

媒体队列按到达顺序分配可用位置，同一缓存项只生成一次。等待中的请求最多 32 个，等候超过 10 秒或队列已满会收到 503，浏览器稍后重试。排队时不持有源文件，生成完成就释放处理位置。

缩略图、视频预览片段和图片元数据命中缓存时仍检查原文件当前是否可读；撤销原文件读取权限后，不再继续提供旧缓存。正常打开仍会复用已有缩略图。

Linux 和 macOS 的媒体缓存键包含文件身份与变更时间；解压覆盖同名、同大小、同修改时间的文件后，旧缩略图和元数据会失效。媒体响应使用 ETag 重验证；仅携带日期条件的客户端会重新获取内容。

每个账号最多保留 32 个有效登录会话，超额新登录返回 `429`。已有会话、同账号会话重新登录及 Basic 认证继续可用；退出或会话过期会释放名额。此限制内置生效，无需新增 Docker 参数。

ZIP 打包下载最多同时处理 4 个请求，包含生成和发送阶段；临时 ZIP 文件总字节预算为 `max(64 MiB, 2 × 有效归档大小限制)`，默认 **4 GiB**。达到并发或空间预算时返回 `503` 与重试提示。ZIP 响应连续 **60 秒**无法继续写入会中止并清理，持续传输不受固定总时长限制。保护内置生效，不需要新增 Docker 参数，也不改变文件上传限额。

浏览页面分批加载基本文件列表，图片详细信息按需读取；大目录的六种布局只渲染可视区域附近的文件卡片。生成的缩略图优先加载可见项，暂时繁忙时自动有限重试，切换目录会取消旧请求。目录读取过程中会显示进度，读取完成后才可全选。这些优化自动生效，无须增加 Docker 参数。

找照片时，输入文件名可以筛选当前相册。勾选「包含子相册」可一起查找下级相册，结果会显示所在目录。两种搜索使用相同的大小写匹配规则。浏览大图时如果网络中断，点「重新加载照片」即可留在当前照片重试。

勾选会记住文件版本。刷新相册后，同名替换的新文件不会继承原来的勾选。重命名、移动、复制和删除前，Gallery 会再次核对所选项目。发现版本变化会先停止整批操作，请核对后再试。升级前仅按名称保存的勾选需要重新选择一次。

### 视频封面与短片预览

Gallery 会尝试避开片头黑场、白场和内嵌专辑图片。升级后，首次浏览时会按需更新旧视频封面，无需清空整个缓存。

- **手机**上打开相册或滑动后停稳约 0.9 秒，靠近屏幕中央的一条视频会在封面内静音预览。同排有多条视频时，优先选手指滑过的那一列。滑动中断的短片可在停稳后重新播放，播完后不会在原地循环。点「…」可直接「打开视频」，封面载入后也可在同一菜单点「静音预览」。在布局菜单里可以关闭自动预览，当前浏览器会记住选择。
- **电脑**上把鼠标停在视频封面约 0.4 秒即可预览，移开即停。

预览只用于自动生成的视频封面，每次播放一条，最长 20 秒。滚动即停，点击封面直接打开原片。预览不会下载原片或改变观看进度。浏览器报告省流模式或减少动态效果时，封面默认保持静止。

Docker 镜像已包含媒体工具。原生部署需要 FFmpeg，建议同时安装 ffprobe 以按片长选帧。预览短片使用 libx264 编码，缺少编码器或浏览器不能播放时仍可查看封面。

### 缓存、回收站与断点续传

媒体缓存默认**不限制总容量**。缩略图和视频预览片段保存在 `.cache/gallery/images/`，图片元数据保存在 `.cache/gallery/metadata/`。例如，设置 `GALLERY_CACHE_MAX_BYTES=10737418240` 可以把三者的合计容量限制在 10 GiB。`GALLERY_CACHE_MAX_BYTES=0` 表示不限容量，正整数仍可自定义字节上限；负数配置会被拒绝。生成后保留 **30 天**，每分钟检查清理；显式设置容量上限后，会淘汰可清理的旧缓存，正在被读取的缓存不会被清理。缓存扫描与跟踪仍最多 100000 项，保留完整计费与整数溢出检查。管理接口提供缓存字节数、文件数、容量、保留期限和最近清理时间。这里的容量是缓存文件的逻辑字节数，不是整个容器的内存或磁盘硬配额。缓存被清理后，需要时重新生成，不修改原资料。

运行进程需要有权限在资料根目录创建并写入 `.cache/gallery/`；程序不会修改现有资料的所有者，也不会将 `.cache` 或 `gallery` 的符号链接当作缓存目录。升级前位于旧 state 目录的缓存不会自动搬迁或删除；新生成的缓存使用上述持久化目录。

在相册内上下滚动时，页面优先加载当前屏幕的缩略图，并提前加载附近的图片。超过 200 项时，页面会移除远离屏幕的卡片，最多保留 128 张已移除卡片的缩略图，滑回时可以直接显示。它们与预加载范围外的其他缩略图共用 32 MiB 的估算内存预算。切换相册或刷新目录会清理这批缩略图。

刷新相册时，如果浏览器有缩略图副本，Gallery 会通过 `HEAD` 请求核对当前账号的读取权限和图片版本（ETag）。版本一致就直接显示本地副本，即使反向代理移除了条件请求头，也只需传输响应头。浏览器缓存已清除或照片已替换时，会重新下载相应的缩略图。

缩略图优先用 `blob:` 显示。如果站点的图片 CSP 禁止 `blob:` 但允许 `data:`，Gallery 会用已读取的同一份图片显示缩略图。如果两者都被禁止，则回退到同源缩略图地址，可能额外产生一次图片请求。

回收站默认开启：删除的文件或文件夹移入当前用户资料根目录的 `.gallery-trash`，默认保留 **30 天**，**不限制总容量**，每个资料根目录最多 **10000 项**。目录作为一项计数，容量累计其中所有文件的逻辑大小；元数据和文件系统开销另占少量空间。回收站与原资料共用现有 `/data` 挂载，重建容器后仍可恢复，无须新增卷。`GALLERY_TRASH_MAX_BYTES=0` 表示不限容量；需要自定义容量上限时可设置正整数，单位为字节。

回收站只显示当前账户在当前资料根目录删除的记录。可以恢复到原路径、逐项永久删除，或点击“清空回收站”，核对清单并确认后一次永久删除当前账户有权限处理的全部内容；清空无法恢复，不影响其他账户的回收记录和正常资料。恢复时如果原位置已有同名照片或相册，可在该条目点「保留两份并恢复」。已有资料保留原名，恢复的项目会自动编号，回收站会显示实际保存路径。原父目录须存在，恢复后的路径和内容仍须符合当前账户权限及过滤规则。回收站满时会拒绝新删除并保留原文件，不会为了腾出空间删除尚未过期的记录。默认资料根目录每分钟清理到期记录；独立子目录用户的回收站在该用户执行回收站操作或删除时清理。每轮最多清理 16 项，积压的到期记录会分批清理且不可恢复。回收站不能代替备份。

`.gallery-trash` 不出现在文件列表中，也不会被打包下载或复制。包含其他用户回收站或其他受保护隐藏目录的父目录不能整体删除、移动或重命名，避免连同隐藏资料一起操作；复制目录时跳过这些受保护内容。开启回收站时，匿名访问者不能执行删除；即使显式开启匿名写入，也需要先登录。部署者设置 `GALLERY_TRASH_ENABLED=false` 后恢复原有永久删除行为，此时回收站操作不可用。

登录用户上传大于 **8 MiB** 的文件时自动使用断点续传，小文件使用普通上传。

普通上传遇到断网，请在原队列中点「重试上传」。如果服务器已保存文件，会返回原回执。每个服务进程最多保留最近 **16,384** 条普通上传回执，最长 **24 小时**。服务重启、回执过期或被移出后，请先核对相册。重新选择文件会发起新上传。点队列中已完成的文件名时，Gallery 会核对文件身份，避免误开同名新文件。

断点续传中断或刷新页面后，重新选择原文件即可从服务器已确认的位置继续。创建任务时，Gallery 按文件总大小预留暂存额度。默认总额度为 **4 GiB**，上面的命令通过 `GALLERY_UPLOAD_RESUME_MAX_BYTES` 将它提高到 **20 GiB**。上传一个完整的 20 GiB 文件需要全部额度，其他未完成的任务须先完成、取消或过期。

未完成上传默认保留 **24 小时**，同时最多 32 个任务、每账户最多 8 个。暂存数据及恢复记录位于 `/data/.gallery-uploads`，使用同一个资料卷；到期任务每分钟清理。已完成的文件不再占用暂存预算，只保留小型完成记录供网络丢包后核对；浏览器确认成功后，这类记录可以提前回收。活跃任务和完成记录合计最多 256 条；若全部都是尚未确认且未过期的记录，会拒绝新任务，不会静默丢弃恢复凭据。

已完成上传的待确认回执与未完成任务分开保存在当前账户／资料根目录的浏览器存储中。确认请求或响应中断时保留重试信息，页面重载或后续上传可继续确认，不会仅为补发确认而重新传输文件；后台重试次数和频率有限。浏览器存储暂时不可写时会提示，并保留已有恢复记录，请勿清除浏览器数据。旧版本已经丢失的本地回执 ID 无法由升级自动找回；对应未确认服务端记录仍按原有到期时间清理。

自定义配置时，网页续传的单文件上限取 `GALLERY_UPLOAD_MAX_FILESIZE` 和 `GALLERY_MAX_REQUEST_BYTES` 中的较小值。匿名上传使用普通上传方式。

以下均为可选的 `docker run` 环境变量，不需要添加新卷；省略时使用表内默认值，修改后重新创建容器：

| 环境变量 | 默认值 | 作用 |
| --- | ---: | --- |
| `GALLERY_CACHE_MAX_BYTES` | `0` | 媒体缓存总字节预算；`0` 不限容量，正数设置上限 |
| `GALLERY_CACHE_MAX_AGE_HOURS` | `720` | 媒体缓存保留小时数 |
| `GALLERY_TRASH_ENABLED` | `true` | 删除是否进入回收站 |
| `GALLERY_TRASH_RETENTION_HOURS` | `720` | 新增回收站记录保留小时数 |
| `GALLERY_TRASH_MAX_BYTES` | `0` | 每资料根目录回收站总字节预算；`0` 不限容量，正数设置上限 |
| `GALLERY_TRASH_MAX_ITEMS` | `10000` | 每资料根目录回收站项数上限 |
| `GALLERY_UPLOAD_RESUME_HOURS` | `24` | 未完成续传保留小时数 |
| `GALLERY_UPLOAD_RESUME_MAX_BYTES` | `4294967296` | 续传全局暂存预留字节预算 |

回收站与续传记录按编码后的 JSON 统一限制为 128 KiB，包含路径转义的开销。合法长路径不会因读写限额不一致而阻断后续操作；0.2.1 可读取旧版本生成的合法超 16 KiB 记录。超过记录预算时会拒绝写入，保留原资料或已有记录。此限额与上传文件大小无关。

媒体缓存、回收站与续传私有目录由单个 Gallery 实例管理，不要让多个实例同时写入同一份 `/data`，也不要通过其他 Web 服务公开这些隐藏目录。采用本文单卷命令时，重建容器会丢失容器内的运行时设置和进程内登录会话；原资料、媒体缓存、回收站以及尚未过期的续传数据保留。备份资料卷时应保留回收站和续传目录；`.cache` 是可重新生成的派生数据，可以按备份需要选择保留。

查看启动状态：

```sh
curl --fail http://127.0.0.1:8884/healthz
docker logs --tail=50 '替换成容器名'
```

打开 `http://服务器地址:8884`，以 `admin` 和设置的密码登录。容器内监听 `8080`。需要沿用原网站 HTTPS 地址时，让 Nginx 转发到该宿主的 `8884`。

### 磁力下载到相册

使用有上传权限的部署管理员账户打开目标相册，选择「更多 → 磁力下载」，粘贴 `magnet:?` 链接并开始下载。可一次粘贴多条，每行一条。中途添加失败时，输入框会保留失败及尚未提交的链接，修正后可继续。关闭页面后，服务器会继续下载。有进行中的任务时，相册顶部会显示状态条，滚动浏览时也可点「查看任务」打开队列。只有一个任务且已知传输总量时显示百分比，获取种子信息、排队和保存阶段显示对应状态。全部任务结束或暂停后，状态条自动收起，历史记录仍可从「更多 → 磁力下载」查看。等待和下载中的任务可以取消。任务显示「已取消」后，点「删除任务」即可从列表移除这条记录。已完成的任务可以点「移除记录」，下载好的文件会保留在相册中。失败任务也可移除，有可续传文件时先选择继续下载或清除未完成文件。使用上面的单目录 Docker 挂载时，新任务取得种子文件清单后，就会在所选相册中建立最终文件或文件夹。同名项目自动编号。下载时分片直接写入这些文件，完成后原地保留。在原标签页可以看到文件出现，以任务显示「下载完成」为准。

想让后面的任务先下载，可以暂停当前任务，已有分片会保留，重建容器后仍保持暂停。点「继续下载」可重新排队。如果找到同一资源带更多 Tracker 的磁力链接，在原相册再次粘贴即可给原任务补充 Tracker。下载中的任务会重新寻找节点，已暂停的任务等你继续后再使用新地址。

磁力链接没有提供名称时，任务先显示一段哈希。取得种子信息后，如果种子包含一个顶层文件或文件夹，列表会换成它的名称，暂停后也能认出是哪一项。传输时可以看到已下载大小、总大小和当前速度。接近完成时还会显示剩余大小。速度为零时，如果引擎提供了节点数，任务会显示当前是否连上节点。即使显示 99%，仍需收到并校验最后的分片才能完成。

遇到连接中断，或下载盘写满后腾出了空间，只要任务还有断点，就可以点「继续下载」。在原相册重新粘贴同一条磁力链接也会继续原任务，复用已收到的分片。如果提示下载文件被移动或替换，请先把原来的文件或文件夹放回原位置，再继续下载。也可以点「清除未完成文件」释放空间，稍后点「重试下载」从头开始。「重试下载」会沿用原链接和目标相册。下载完成后，点「打开文件」可直接预览；种子包含一个文件夹时，点「打开文件夹」可进入下载的目录。遇到同名项目会自动编号，任务显示实际保存的名称。旧任务和包含多个顶层项目的任务仍可点「查看相册」。每个文件都受 `GALLERY_UPLOAD_MAX_FILESIZE` 限制，本例为 **20 GiB**。如果目标目录是另外挂载的文件系统、存储不支持硬链接，或配置了需要检查完整内容的上传类型规则，任务会在校验完成后出现在相册。仅安装 aria2 的原生部署和升级前已经在跑的旧任务，也沿用完成后导入的流程。

Docker 镜像内置 libtorrent，支持带 BTIH 的 BitTorrent v1 和混合种子。每项下载都同时启用 TCP 和 µTP，自动连接种源支持的协议。Gallery 使用链接自带的 Tracker，也会通过 DHT 和节点交换寻找种源。没有 Tracker 的链接可通过多个 DHT 引导服务加入网络。已发现的节点缓存在 `/data/.cache/gallery/`，重建容器后可继续使用。

磁力下载最多同时运行 **10 个任务**，其余按添加顺序排队。运行中的任务暂停、取消或完成后，下一项会自动开始。下载完成后停止做种。升级前留下的 aria2 下载会重新校验已有分片，剩余部分可以通过 TCP 或 µTP 续传。

下载队列最多容纳 64 条任务，任务记录和续传所需的文件保存在受保护的 `/data/.gallery-magnets`。直接下载时，相册文件与续传文件使用硬链接共享同一份磁盘数据。暂停保留半成品，取消会清除本任务的半成品。队列满时会优先移除最早的已结束且没有断点的记录。没有可移除的记录时，添加新链接会提示队列已满，已有分片会保留。保留原有 `/data` 挂载、管理员账户及容器内资料路径，重建容器后会恢复排队和下载。磁力下载与媒体缓存分别存储。

在 Docker 默认桥接网络中，容器可主动发出 UDP 查询并接收回复。上面的 `-p 8884:8080` 发布网页入口；DHT 寻源和 µTP 传输需要容器能向外发送 UDP 并接收回复；使用默认桥接网络时可以沿用原来的端口映射。获取种子信息时，任务面板会在引擎报告后显示已连接的节点数。

### 配置规则

管理员用户名最多 **100 个 UTF-8 字节**，中文等多字节字符按实际编码长度计算。启动和保存网页设置时均检查这一限制，避免配置成功后无法登录；现有合法管理员名称保持兼容。

所有应用配置项都可通过 `GALLERY_` 前缀加大写配置名传入。例如：

```sh
-e GALLERY_LAYOUT=grid \
-e GALLERY_ALLOW_UPLOAD=true \
-e GALLERY_UPLOAD_MAX_FILESIZE=21474836480 \
-e GALLERY_MAX_REQUEST_BYTES=21474836480 \
-e GALLERY_UPLOAD_RESUME_MAX_BYTES=21474836480 \
-e GALLERY_IMAGE_RESIZE_DIMENSIONS_ALLOWED='[320,480,1280]' \
-e GALLERY_USERS='{"viewer":{"password":"替换用户密码","root":"照片","allow_all":false,"allow_download":true}}'
```

以上是可添加到 `docker run` 的选项片段。布尔值使用 `true` / `false`，整数用非负十进制数字，字符串按 shell 规则加引号；允许的额外缩略图尺寸也支持 JSON 数组。`GALLERY_USERS` 仅用于可选的多用户部署；上述单管理员部署不需要它。用户目录相对 `/data`，必须已经存在。一旦提供 `GALLERY_USERS`，完整用户列表由环境管理，网页用户增改删禁用。希望在网页管理用户时，不传该变量并单独开启 `GALLERY_ALLOW_SETTINGS=true`。

全局 `GALLERY_ALLOW_ALL=true` 会统一开启上传、删除、重命名等文件操作，以及下载和批量操作；此时单独设置全局 `GALLERY_ALLOW_DELETE=false` 不会关闭删除。需要分别控制文件权限时，先将 `GALLERY_ALLOW_ALL` 设为 `false`，再设置各项权限。例如从默认权限开始，只增加上传写权限：

```sh
-e GALLERY_ALLOW_ALL=false \
-e GALLERY_ALLOW_UPLOAD=true \
-e GALLERY_ALLOW_DELETE=false
```

其他已经显式开启的写权限也需分别关闭。首个启动命令保留 `ALLOW_ALL=true`，用于管理员完整文件管理；它不会开启网页设置管理，`ALLOW_SETTINGS=false` 保持单管理员的环境变量配置方式。

环境变量指定的值优先于已保存的 Web 设置；Web 设置不能修改对应的全局配置值。需要调整这些值时，以新环境变量重新创建容器，继续挂载同一个资料目录。可选地开启网页设置管理后，没有通过环境变量固定的可编辑设置可在网页中保存。具体配置与权限见 [功能清单](docs/features.md)。

以上部署只需要备份宿主资料目录并妥善保存部署环境变量。若以后需要跨容器重建保留网页设置和用户，可另选独立 state 持久化挂载；媒体缓存已经随资料卷持久化。state 必须在资料目录之外，不能由其他 Web 服务公开。

### Nginx HTTPS 入口

Nginx 与 Docker 位于同一宿主时，在已经配置 TLS 证书的站点中加入：

```nginx
location / {
    proxy_pass http://127.0.0.1:8884;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_cookie_flags gallery_session secure httponly samesite=strict;
    client_max_body_size 20g;
    proxy_request_buffering off;
    proxy_read_timeout 300s;
}
```

示例中的 Nginx 和 Gallery 都允许最大 **20 GiB** 的请求体。调整请求上限时需同步检查各层反向代理。服务部署在站点根路径 `/`。Nginx 在其他服务器时，将 `127.0.0.1` 替换为它能访问的 Docker 宿主地址。

请求日志为 JSON，每次请求生成 `request_id`，并通过响应头 `X-Request-ID` 返回；客户端提供的同名头不会作为服务端 ID。日志区分认证账户与 `attempted_username`，记录请求目标 `targets` 和实际文件操作 `operations`，包括最终落盘路径、成功、失败、未执行项及可能的部分改动。`outcome=incomplete` 表示已知的目录流或响应写入中断，不会把已经提交的文件操作改记为失败。路径和条目有日志预算，截断会明确标记；不记录密码、token、文件正文或完整请求／响应。响应 `bytes` 仅表示写入 HTTP writer 的字节数，不能证明客户端已经完整保存资料。反向代理后的连接 IP 通常是代理地址；保留 Nginx access 日志以关联来源。

### 更新

通过 Docker Hub 部署时，先运行 `docker pull cppla/gallery:latest`。通过源码部署时，在更新后的工程目录重新构建：

```sh
sh scripts/build-image.sh --pull --no-cache --load -t cppla/gallery:latest
```

按[切换与回滚步骤](docs/docker-run-existing.md)重建容器，沿用原来的 `/data` 挂载和管理员凭据。自行构建时，用上面的构建命令替换指南中的 `docker pull`。确认新容器健康且能看到原相册后，再删除保留的旧容器。

### 可选的配置方式

应用仍支持 `-config /path/to/gallery.json` 和 `GALLERY_PASSWORD_FILE`，供需要 JSON 配置或 Docker secret 的部署使用；它们不是上述 `docker run` 的前提；同时指定 `GALLERY_PASSWORD` 与 `GALLERY_PASSWORD_FILE` 时，密码文件优先。[JSON 示例](docs/gallery.example.json) 可用于了解配置结构。仓库的 [compose.yaml](compose.yaml) 提供另一种部署示例，使用前按其中的环境变量与挂载要求配置。

镜像包含 FFmpeg、ImageMagick、Poppler 和 ExifTool。容器健康检查每 30 秒执行一次。

## 本地编译

需要 Go 1.27.5 或更新版本。Python 3 仅用于部署测试脚本。

```sh
make build
mkdir -p data state
GALLERY_USERNAME=admin GALLERY_PASSWORD='替换成至少12位的强密码' \
  GALLERY_ALLOW_SETTINGS=true \
  ./bin/gallery -root ./data -state ./state -listen 127.0.0.1:8080
```

Linux 原生运行时可安装媒体工具：

```sh
apt-get update
apt-get install -y --no-install-recommends ffmpeg imagemagick poppler-utils libimage-exiftool-perl python3-libtorrent aria2
```

原生部署请确保 Gallery 的 `PATH` 中的 `python3` 能运行 `python3 -I -c "import libtorrent"`。安装 libtorrent 2.x 后重启 Gallery，即可使用 TCP 和 µTP。仅安装了 `aria2c` 的旧部署仍可使用 TCP。

## 接口与测试

服务使用自己的 `/api/<action>` HTTP 接口；浏览器登录使用 Session 和 CSRF 校验，自动化可使用 HTTPS Basic Auth。接口和配置详见 [功能清单](docs/features.md) 与 [架构](docs/architecture.md)。

```sh
make check
make docker
make docker-test
```

[测试说明](docs/testing.md) 包含本机 Docker、远程 Linux 源码编译和同一套 HTTP 测试方法。[验证记录](docs/validation.md) 只记录实际执行的结果；[迁移说明](docs/migration.md) 说明如何接入已有资料。

## 标识与安全说明

Logo 为本项目独立绘制的蓝色叠放照片图标，画面包含山景和太阳。登录页和文件页共用 SVG；浏览器图标包含 16–256 像素六种尺寸，另提供 Apple Touch 图标，全部嵌入 Go 程序，无外部资源依赖。[Logo 源文件](internal/gallery/web/logo.svg) · [favicon.ico](internal/gallery/web/favicon.ico)。修改 SVG 后可运行 `node scripts/generate-brand.cjs` 重新生成 PNG/ICO，需要本地 Chrome 和测试用 Playwright。

安全边界与修复说明见 [安全设计](docs/security.md)，实际测试证据见 [验证记录](docs/validation.md)。

## 许可证

本项目使用 [MIT License](LICENSE)。依赖库各自保留其许可证。

## 版本、构建和发布

当前版本由 `internal/gallery/version.txt` 管理，变更记录见 [CHANGELOG.md](CHANGELOG.md)。`gallery -version`、`GET /api/version` 和页面“关于 Gallery”显示版本、提交和构建时间；没有注入的构建信息会明确显示 `unknown`。原生 Go 构建会尝试读取 Go 的 VCS 信息。

推荐通过脚本构建，自动写入 Git 提交和 UTC 构建时间：

```sh
# 本地测试镜像
sh scripts/build-image.sh --load -t gallery:local

# 多架构构建并推送（需要先 docker login）
sh scripts/build-image.sh --platform linux/amd64,linux/arm64,linux/arm/v7 \
  -t "cppla/gallery:$(cat internal/gallery/version.txt)" -t cppla/gallery:latest --push
```

未提交工作区会标记为 `提交号-dirty`。正式发布应使用已提交并测试的版本。直接执行 `docker build` 仍可使用，但应传入 `--build-arg VERSION=... --build-arg VCS_REF=... --build-arg BUILD_DATE=...` 才能准确追踪产物。

GitHub Actions 的 **Release image** 工作流手动触发，默认仅测试和构建、不推送。勾选 `publish` 才会发布，且只能从 `main` 发布；需要仓库 Secrets `DOCKERHUB_USERNAME` 和 `DOCKERHUB_TOKEN`。工作流先执行 Go 检查、本机架构 Docker 集成测试，再构建 `linux/amd64,linux/arm64,linux/arm/v7`，生成版本标签和 `sha-完整提交号` 标签；只有额外勾选 `update_latest` 才更新 `latest`。版本发布后请勿复用同一版本号，下一次发布先更新版本文件与变更记录。

发布摘要记录镜像 digest。需要精确升级或回滚时，将部署命令最后的镜像改为已验证的 `cppla/gallery@sha256:实际摘要`；不要把代码已推送或 CI 通过当作 Docker Hub 镜像已更新。替换容器前备份数据和配置；新旧实例不能同时写入同一数据目录。
