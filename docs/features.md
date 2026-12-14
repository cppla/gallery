# 功能与接口清单

本清单描述本工程提供的能力。运行结果见 [validation.md](validation.md)；接口测试与浏览器交互测试是不同层次的证据。

## 文件与媒体

| 功能 | 接口 | 验证方法 |
| --- | --- | --- |
| 文件列表、中文名称、大小、时间、类型、图片元信息 | `POST /api/files` | HTTP 与 Go 测试 |
| 分批传输轻量目录列表 | `POST /api/files_stream`，NDJSON | HTTP、Go 与浏览器测试 |
| 按文件名搜索子相册 | `POST /api/search_subalbums` | Go 与手机浏览器测试 |
| 按需读取图片详细信息 | `POST /api/file_metadata` | HTTP、Go 与浏览器测试 |
| 目录树、深度限制、排序、符号链接策略 | `POST /api/dirs` | HTTP 与 Go 测试 |
| 文件读取、HTTP Range、缓存验证 | `GET /api/file?file=…` | HTTP 与 Go 测试 |
| 强制下载 | `GET /api/download?file=…` | HTTP 测试 |
| 图片缩略图与方向处理 | `GET /api/file?file=…&resize=320` | HTTP 与 Go 测试 |
| 视频缩略图 | `GET /api/file?file=…&video_thumb=1` | 完整媒体 HTTP 测试；需要 FFmpeg |
| PDF 首页缩略图 | `GET /api/file?file=…&pdf_thumb=1` | 完整媒体 HTTP 测试；需要 Poppler |
| 文件夹封面 | `GET /api/preview?dir=…` | HTTP 与 Go 测试 |
| 文本读取 | `POST /api/load_text_file` | HTTP 与 Go 测试 |
| 多文件、目录上传与重名策略 | `POST /api/upload?dir=…`，multipart | HTTP 与 Go 测试 |
| 新建文件与文件夹 | `POST /api/new_file`、`new_folder` | HTTP 与 Go 测试 |
| 重命名、复制副本、拷贝、移动 | `POST /api/rename`、`duplicate`、`copy`、`move` | HTTP 与 Go 测试 |
| 保存文本 | `POST /api/text_edit` | HTTP 测试 |
| 删除 | `POST /api/delete` | HTTP 与 Go 测试 |
| 回收站列表、恢复、逐项永久删除、一键清空 | `POST /api/trash_list`、`trash_restore`、`trash_delete`、`trash_empty` | Go 与浏览器测试 |
| 创建与解压 ZIP | `POST /api/zip`、`unzip` | HTTP 与 Go 测试 |
| 递归下载清单、目录与选中文件 ZIP | `POST /api/get_downloadables`、`GET /api/download_dir_zip`、`POST /api/download_selection_zip`（兼容 GET、HEAD） | HTTP、Go 与浏览器测试 |

读取 JSON 的示例：

```json
{"dir":"照片"}
```

确认文件夹是否仍在原位时，`POST /api/files` 可附加 `"metadata_only": true`，只读取目录本身的属性，省去扫描其内容。

重命名和创建 ZIP 时，如果其他程序已占用目标名称，操作会报错。支持排他重命名的资料盘可在提交时原子检查名称，创建 ZIP 也可以使用硬链接完成这一步。挂载缺少相应能力时，Gallery 会在普通重命名前再次检查名称，其他程序仍应避开同时写入同一目标。

文件操作通过 `items` 指定路径：

```json
{"items":[{"path":"照片/示例.jpg","is_dir":false}],"name":"新名称.jpg"}
```

路径相对当前用户根目录。拷贝、移动与解压使用目标 `dir`；文本保存使用 `text`。上传的目录结构通过 multipart 字段 `relativePath` 传入，不能越出当前用户根目录。上传的脚本不会执行。

启用回收站时，从相册删除照片后会显示实际移入回收站的数量。点「查看回收站」即可找到刚删除的照片并恢复。

删除前，网页会把列表中的 `image_version` 或 `entry_version` 作为对应项目的 `version` 提交。在能提供可靠文件标识的文件系统上，服务端会在处理整批删除前核对版本。若文件已被同名替换，会返回 409 并保留整批项目，刷新后请重新确认。文件夹版本只反映该目录本身的变化。外部程序仍应避免在操作期间同时改写文件。未提供版本的旧客户端保留原有行为。

一次最多选择 1000 项打包下载。超过时会保留选择，可改为分批下载，或用「下载当前文件夹」获取整个相册。

网页编辑文本时会记录打开时的内容版本。若另一台设备先保存了修改，页面会保留当前草稿并提供「复制草稿」。复制后重新打开文件即可查看最新内容，再决定如何合并。接口客户端可将 `load_text_file` 响应头 `X-Gallery-Text-Version` 作为 `text_edit` 的 `text_version` 传回。保存成功后使用响应中的新版本，版本冲突时返回 409 和 `text_changed`。

`trash_restore` 和 `trash_delete` 保留原有的单项 `id` 请求，也接受 JSON 字段 `ids`，每批 1 至 100 个不同的记录 ID。服务器按提交顺序处理，每项单独校验。批量响应的 `results` 按 ID 给出已处理项的 `success` 和失败原因。请求中断后，页面会刷新回收站以核对剩余记录。

网页清空回收站时会把确认清单对应的 `snapshot` 从 `trash_list` 传给 `trash_empty`。如果确认期间可删除的记录发生变化，接口会返回 HTTP 409 和 `trash_changed`，保留所有记录供重新核对。直接调用 `trash_empty` 并省略 `snapshot` 时，仍会清空执行时可删除的全部记录。

回收站的普通恢复遇到同名项目时返回 HTTP 409 和 `code: "name_conflict"`。选择「保留两份并恢复」后，页面使用 `conflict: "keep_both"` 再次请求 `trash_restore`，成功响应的 `path` 是实际保存路径。「保留两份」需要资料盘支持不会替换目标的原子重命名。挂载不支持时，项目会留在回收站。可先移开同名项目，再按原名恢复。这种挂载上的普通恢复需要其他程序避开同时写入目标路径。

网页复制或移动时使用 `conflict: "keep_both"`。如果目标已有 `IMG_0001.jpg`，移入的照片会保存为 `IMG_0001-2.jpg`，后续冲突继续编号。同名相册也会整目录编号。如果挂载的文件系统无法保证安全写入，操作会报错并保留原件。直接调用复制或移动接口并省略此字段时，仍采用原有的修改时间规则。

移动和删除请求可带 `report_file_changes: true`。有文件操作成功时，响应的 `file_changes` 将成功项的原路径映射到实际目标路径，删除项的目标为空字符串。批次中失败的文件不计入该字段。成功变更的目录通过 `album_changes` 单独返回。

批量下载时，页面通过 POST 表单提交 `prepare=1`、`items`（最多 1000 个选中项的 JSON 数组）和 `session_token`。接口返回绑定当前会话的短期下载地址 `url`，页面直接用它启动浏览器原生下载。省略 `prepare` 的表单仍直接返回 ZIP。

浏览器的多文件上传队列自动同时处理最多 3 个文件；服务器允许的并发更小时按服务器额度执行，无需新增配置。同一目录中的同名目标仍按选择顺序上传。暂停会停止派发新任务，在传文件可继续完成或单独取消。失败的文件可逐个点「重试上传」，也可在队列顶部一次重试全部失败项。队列暂停时，单独重试的文件会等到点「继续」后再上传。实际速度取决于网络和磁盘，单文件上传限额保持原设置。

上传队列底部可以清除已完成和已取消的记录，照片保存在相册里，失败项仍可重试。断点续传中断后，在原相册重新选择同一文件即可继续，队列只保留一条记录。上传的文件夹中有符合当前搜索条件的照片时，「包含子相册」的结果会自动更新。

上传附加字段的内置上限为 32 个、每个字段名 256 字节、名称与值总计 1 MiB；空值和重复字段也计费，详见 [安全说明](security.md#文件操作)。

ZIP 打包遇到可见符号链接会拒绝归档；ZIP 解压拒绝符号链接与特殊对象成员。普通浏览、读取、复制、移动支持通过根目录边界和过滤校验的内部符号链接。需要归档时，可先明确选择实际文件。

ZIP 解压在完整解析前检查实际目录记录数，并限制中央目录元数据最多 16 MiB。支持普通单卷 ZIP、ZIP64 与常见自解压前缀；拒绝不一致目录和超限元数据，具体边界见 [安全说明](security.md#文件操作)。

## 账户与管理

| 能力 | 接口 |
| --- | --- |
| 会话和 CSRF token | `GET /api/session` |
| 登录 | `POST /api/login` |
| 退出 | `POST /logout`，会话认证时须带 `X-Gallery-CSRF`；GET 不改变登录状态 |
| 会话检查 | `POST /api/ping` |
| JSON 设置、用户增改删与目录范围 | `POST /api/settings` |
| 运行诊断 | `GET /api/tests` |
| 缓存清理、维护任务 | `POST /api/clean_cache`、`POST /api/tasks` |
| 存活检查、版本 | `GET /healthz`、`GET /api/version` |

设置读取请求为 `{"load":true}`。修改全局设置使用 `{"is_default":true,"data":{"layout":"grid"}}`。用户设置以用户名标识，支持 `is_new`、`new_name` 和 `remove`；仅拥有 `allow_settings` 的登录用户可以管理。部署级路径、进程与资源限制不能由普通账户绕过配置。

`allow_download` 控制下载操作与界面入口。预览会向浏览器发送资料内容，因此能预览的用户仍能保存这些字节。敏感资料的可见范围应通过登录权限和用户 `root` 限定。

维护任务目前执行缓存清理。`{"test":true}` 为不删除文件的预览。应用升级通过部署新的程序或镜像完成。

## 主要配置

| 类别 | 配置项与语义 |
| --- | --- |
| 服务 | `root`、`state_dir`、`listen`；资料与 state 不得相互嵌套 |
| 账户 | `username`、`password`、`users`；通过 `GALLERY_USERNAME`、`GALLERY_PASSWORD`、`GALLERY_USERS` 提供，无需手动文件 |
| 写操作 | `allow_all` 或单独的 `allow_upload/delete/rename/new_folder/new_file/duplicate/text_edit/zip/unzip/move/copy` |
| 下载与管理 | `allow_download`、`allow_mass_download`、`allow_mass_copy_links`、`allow_settings`、`allow_tests`、`allow_tasks`；`download_dir=zip` 开启目录 ZIP 下载 |
| 访客与演示 | 默认禁止匿名写；`demo_mode` 禁止修改 |
| 上传 | `upload_allowed_file_types`、`upload_max_filesize`、`upload_exists`；重名策略支持 increment、overwrite、fail |
| 路径过滤 | `files_include/exclude`、`dirs_include/exclude` 使用 Go 正则表达式；`allow_symlinks` 控制符号链接 |
| 目录树 | `menu_enabled`、`menu_max_depth`、`menu_sort`、`menu_load_all`、`menu_recursive_symlinks` |
| 图片 | `load_images`、`image_resize_enabled/cache/dimensions/dimensions_retina/dimensions_allowed/quality/sharpen` |
| 图片资源限制 | `image_resize_max_pixels`、`image_resize_memory_limit`（MiB，默认 256，部署级限制；计算源图与缩放等主要缓冲，不是进程 RSS 硬上限） |
| 媒体工具 | `ffmpeg_path`、`imagemagick_path`、`image_resize_use_imagemagick`；工具可执行路径由部署管理 |
| 媒体资源限制 | `media_concurrency`、`media_timeout_seconds`、`media_max_filesize` |
| 封面 | `folder_preview_image`、`folder_preview_default`，默认封面名 `cover.jpg`；指定文件封面命名为 `preview-<完整文件名>.jpg` |
| 请求与归档限制 | `max_request_bytes`、`max_extract_bytes`、`max_extract_files`、`max_text_bytes`、`max_recursive_entries`（默认 100000） |
| 缓存 | `cache`、`cache_key`、`clean_cache_allow_manual`；媒体缓存位于资料根目录 `.cache/gallery/`，`cache_max_bytes=0` 默认不限容量 |
| 会话 | `session_hours` |
| 上传资源限制 | `upload_concurrency`（默认 4，1–64）、`upload_idle_timeout_seconds`（默认 60，最长 3600；持续传输可超过该时长） |

### 使用 docker run -e 配置

上表配置项均可用大写名称和 `GALLERY_` 前缀传入。完整启动命令见 [README](../README.md#docker-部署通过环境变量配置)；下面各行是可追加的 `docker run` 选项，不是独立的 shell 命令：

```sh
-e GALLERY_USERNAME=admin \
-e GALLERY_PASSWORD='替换成至少12位的强密码' \
-e GALLERY_ALLOW_SETTINGS=true \
-e GALLERY_ALLOW_ALL=true \
-e GALLERY_UPLOAD_MAX_FILESIZE=104857600 \
-e GALLERY_MAX_REQUEST_BYTES=115343360 \
-e GALLERY_LAYOUT=grid \
-e GALLERY_IMAGE_RESIZE_DIMENSIONS_ALLOWED='[320,480,1280]' \
-e GALLERY_USERS='{"viewer":{"password":"替换用户密码","root":"照片","allow_all":false,"allow_download":true}}'
```

| 值类型 | 传入方式 | 示例 |
| --- | --- | --- |
| 布尔值 | `true` 或 `false` | `GALLERY_ALLOW_UPLOAD=true` |
| 整数 | 非负十进制数字；单位按配置定义 | `GALLERY_UPLOAD_MAX_FILESIZE=104857600`（字节） |
| 字符串 | 原样读取；包含空格、正则或特殊字符时加 shell 引号 | `GALLERY_START_PATH='家庭照片'` |
| 额外缩略图尺寸 | 逗号分隔字符串或 JSON 整数数组 | `GALLERY_IMAGE_RESIZE_DIMENSIONS_ALLOWED='320,480,1280'` 或 `'[320,480,1280]'` |
| 用户映射 | JSON 对象，用户名映射到各自配置对象 | `GALLERY_USERS='{"viewer":{"password":"替换密码","allow_all":false}}'` |

`GALLERY_ROOT`、`GALLERY_STATE_DIR`、`GALLERY_LISTEN` 分别设置资料目录、私有状态目录和监听地址。镜像默认是 `/data`、`/state`、`:8080`，普通 `docker run` 不必重复传入。目录不得相互嵌套。

只使用环境变量中的一个管理员、且不持久化网页设置时，可以只挂载资料目录，以 `--user 33:33` 和 `GALLERY_STATE_DIR=/tmp/gallery-state` 运行，并设置 `GALLERY_ALLOW_SETTINGS=false`。媒体缓存位于 `/data/.cache/gallery/`，随资料卷保留，重建容器后可复用；容器内 state 仍用于设置和临时处理。管理员由 `GALLERY_USERNAME` / `GALLERY_PASSWORD` 提供。镜像不自动创建匿名卷，完整命令见 README。

`GALLERY_RUN_UID` / `GALLERY_RUN_GID` 是可选的 Docker 入口参数，用于 `--user 0:0` 初始化显式挂载的独立 state 卷后降权；它们不是 Go 应用设置。需要持久化网页账户和设置时才使用此模式，入口不改变 `/data` 的所有者。

### 设置优先级与网页修改

全局 `allow_all=true` 会展开为全部文件操作权限，包括上传、删除、重命名、新建、复制、移动、文本编辑、压缩、解压、下载和批量操作。该展开会覆盖单独设置的全局文件操作 `false`。如果需要分别控制权限，应先设置 `GALLERY_ALLOW_ALL=false`，再配置各个 `GALLERY_ALLOW_<操作>`。例如从默认权限开始，只增加上传写权限：

```sh
-e GALLERY_ALLOW_ALL=false \
-e GALLERY_ALLOW_UPLOAD=true \
-e GALLERY_ALLOW_DELETE=false
```

已有配置中其他显式开启的写权限也需分别关闭。`allow_all` 不会开启设置、诊断或维护权限，这些需要单独配置。子用户默认不继承管理员写权限；子用户配置中明确指定的权限 `false` 优先于该用户的 `allow_all=true`。

- 环境指定的应用配置优先于 JSON 文件和已有 state 中保存的配置；其对应全局值由部署管理，网页不能改成其他值。
- 未被环境固定、且允许从网页编辑的配置仍可在设置页保存。部署级路径、进程与资源限制继续受部署管理规则约束。
- 指定 `GALLERY_USERS` 后，完整用户映射由环境管理，网页用户创建、重命名、修改和删除均禁用；需要网页管理用户时，不传 `GALLERY_USERS`。
- 指定的 `GALLERY_USERNAME` / `GALLERY_PASSWORD` 固定部署管理员凭据。可选的 `GALLERY_PASSWORD_FILE` 从文件读取密码；两者同时提供时，密码文件优先。
- 改变环境配置后需要重新创建容器；`docker restart` 不会更新环境变量。复用相同 state 卷可保留未被环境覆盖的网页设置。

服务自动创建和维护私有状态文件，使用环境配置不要求管理员手动编辑文件。用户 `root` 相对当前资料根目录，目录需预先存在；用户密码会在服务内散列存储。

媒体解码器对具体格式的支持取决于镜像中工具和编解码器。完整 HTTP 测试使用真实 PNG、PDF 和 MP4，不能据此推断任意 RAW/HEIF/损坏媒体都已测试。浏览器音视频播放还取决于浏览器支持的编码格式。

## 前端

前端资源在编译时嵌入。提供目录树与面包屑、列表/缩略列表/网格/方块/横向瀑布流/纵向瀑布流六种布局，当前目录搜索，以及名称/日期/大小/类型/随机排序。

勾选「包含子相册」后，搜索框下方会显示子相册匹配数。当前相册也有匹配时，点「查看子相册结果」可直接跳到下级相册的匹配项，点「返回搜索框」可继续改关键词。点照片可预览，关闭预览可回到原搜索。点所在目录会进入相册，滚动到对应条目并标出位置，方便继续整理。每次最多显示 200 个子相册匹配项。达到扫描或结果上限时，页面会提示缩小搜索范围。

在同一标签页刷新相册、从子相册返回，或在当前目录移动、删除、重命名照片后，页面保留搜索词和浏览位置。手机勾选照片后可在底部操作栏移动或下载，其余可用操作在“更多”中。点“上传文件”直接选择一个或多个文件，目录上传和已关闭的上传队列都可从“更多操作”打开。上传完成后，点队列里的文件名即可预览实际保存的文件。重名编号和子目录都会保留，队列里的其他文件可以继续上传。拖入整个文件夹后可继续浏览其他相册，上传目标以拖入时所在的相册为准。

搜索当前相册时，可以用空格分开几个关键词，文件名中只要都有这些词就能找到，顺序不限。全角和半角数字都能匹配。“只看照片”可与关键词搜索一起使用。开启后，列表、预览翻页和全选都按筛选出的照片工作。筛选保留已经勾选的文件，并显示有多少已选项在当前结果之外。全选和取消全选只影响当前结果，点清除选择可取消全部勾选。单个文件卡片上的文件操作只对该文件生效。要连续挑选，先勾选第一项，再从最后一项的「更多」菜单点「连续选择到这里」。范围按当前排序和筛选计算，原先勾选的其他项目也会保留。已勾选的照片改名后仍然选中。同一标签页里，返回相册或刷新会找回该账户仍可见的勾选项。在手机的列表和缩略列表中，点左侧勾选框选择照片，点照片预览，点右侧「更多」可重命名或移动。顶部的「上一级」可返回父相册，上级目录菜单会换行显示完整相册名。

点「打包下载」后，当前选中的这一组文件会显示「正在准备」，直到浏览器收到下载地址。等待时也可以选择另一组文件并下载。

移动、复制和解压时，输入目标文件夹名称或部分路径即可缩小候选范围，同名相册通过完整路径区分。点中候选相册会立即执行操作。输入 `/周末原片` 这样的完整路径并确认，会使用填写的位置。移动或复制完成后，点「查看相册」可直接打开目标。单项重名时会显示实际保存名，批量操作会显示完成数量，有失败时也会列出失败数量。超出目录树显示深度的文件夹也可以输入完整路径并确认。有新建文件夹权限时，移动或复制窗口都能直接新建目标相册。用复制整理精选集，原照片和当前勾选会保留。新名称含有禁用字符，或与当前相册里的文件重名时，可以在窗口里直接改正。输入单个名称会在当前相册下创建，输入完整路径可以在指定的已有父目录下创建。从「新建文件夹」创建相册后，可在完成提示中点「查看相册」，即使当前列表只显示照片也能直接进入。重命名文件时默认选中最后一个扩展名前的部分，扩展名仍可手动编辑。

手机看照片时，照片按屏幕可用宽度和高度等比例显示。翻页和勾选按钮在照片下方，横竖屏都能看清画面边缘。左右滑动可翻页，双指捏合可缩放，放大后单指拖动可查看局部，拖到照片边缘就会停住。打开「文件信息」后仍可翻页，信息会随照片更新。旋转照片后会按预览区域重新适配，缩放还原时可完整看到旋转后的照片。幻灯片从当前照片加载完成时开始计时。缩放、旋转、查看文件信息、进入全景或分享都会暂停自动翻页，点播放即可继续。加载大图时可以先看到这张照片已经载入的缩略图。照片损坏或无法预览时，仍可左右滑到相邻照片。大图中的分享按钮会打开系统分享面板，浏览器不支持时可复制链接。复制成功后，提示会直接显示在照片预览中。整册分享可用「复制目录链接」或文件夹菜单中的「复制链接」。照片和相册的分享链接都以资料库为基准，登录后按接收者的权限定位。原有 `?dir=` 链接仍相对当前账户的根目录导航。

HEIC、TIFF、JPEG 2000（`.jp2`）等照片使用大图专用尺寸 `image_resize_dimensions_viewer`，默认长边 2048 像素。服务器生成不了预览时，浏览器会尝试直接显示小原图。超过 `load_images_max_filesize` 的原图可点「查看原图」按需加载。关闭预览图生成时，点开照片会直接使用原图。能显示哪些原图取决于浏览器的解码能力。

双击照片的某个细节可在指尖位置放大，再双击恢复全图。用鼠标滚轮缩放时，指针所在的细节也会留在原位。点「360°」进入全景后，单指拖动可以环视，双指捏合或点缩放按钮可以看细节。再次点「360°」会回到原来的平面照片。

在同一标签页关闭视频预览、切换到其他文件或刷新后，再打开相册里的同一视频会停在上次观看的位置。点播放即可继续，已播完的视频从头开始。手机横竖屏都会按可用空间等比显示视频。工具栏可以选择 0.5× 到 2× 播放速度，切换视频或刷新后，这个浏览器会沿用当前账户在该资料库的速度。同一标签页也会沿用视频的静音设置，以及浏览器支持调节的播放器音量。遇到加载失败，可以在预览里点「重新加载视频」重试。

页面先加载基本目录信息，再分批接收文件条目；图片详细信息在打开预览时读取。大目录的六种布局只为可视区域附近的文件创建卡片，搜索、排序和选择仍以目录数据为依据。读取中显示进度，全部读取成功后才启用全选；失败不会把不完整结果当作完整目录缓存。切换目录会取消旧读取，完整结果使用有界目录缓存。

程序生成的缩略图按可见位置调度，并限制浏览器同时请求的数量；暂时繁忙时有限重试，切换目录或卡片移出加载范围时取消不再需要的请求。已有服务端缓存与同图生成协调继续生效，原文件、自定义封面及跨源预览保留浏览器原生图片加载方式。

目录读取中断时，已经显示的照片仍可浏览。点「重新读取」可在当前相册重试，并保留搜索、照片筛选和仍然存在的已选项目。

分批传输让条目在目录读取完成前可见，可视区域渲染减少同时存在的页面元素；这不代表目录无需扫描，也不代表全部内存使用变成常量：浏览器仍需保留当前目录的轻量条目以支持完整搜索、排序和多选。旧的 `/api/files` JSON 接口保持原有完整返回语义。

预览界面提供图片缩放、拖动、旋转、幻灯片、EXIF/IPTC、全景视图，浏览器音视频播放器、PDF 和文本编辑。文件管理提供多选、菜单、在新窗口打开、拖放上传、目录上传、进度/暂停/取消/重试、目录选择、批量操作，以及账户和 JSON 设置界面。前端不代替服务端权限判断。实际浏览器测试范围单独记录在验证文档中。

在线文本编辑支持有效 UTF-8，保留 UTF-8 BOM 和原有统一的 LF、CRLF 或 CR 换行。未修改就保存时保留原始字节；混合换行文件会明确提示，实际修改后保存统一为 LF。GBK、带 BOM 的 UTF-16、截断 UTF-8 等非 UTF-8 内容不能在线编辑或直接通过文本保存接口覆盖，仍可下载原文件后转换编码再上传。

`preview-` 前缀本身不保留：普通文本与目录照常显示。只有符合自定义封面名称规则的普通图片文件隐藏为封面，孤立封面保持隐藏；封面及目标均须通过当前用户的路径过滤。文件 API 返回的资料链接使用 `/api/file?file=...`，因此与应用资源或路由同名的资料也能正确打开；原有无冲突的文件直链仍可用。

## 受信任的界面自定义

部署管理员可在 state 目录中放置以下文件。它们与用户资料分开，普通上传无法覆盖；HTML、CSS 和 JavaScript 只应由受信任的部署管理员维护。

| state 相对位置 | 用途 |
| --- | --- |
| `include/head.html`、`include/footer.html` | 页面头部与页尾插入内容 |
| `css/custom.css`、`js/custom.js` | 自定义样式与脚本 |
| `lang/<语言代码>.json` | 界面文本翻译映射 |
| `watermark/` | 图片预览水印 |
| `previews/<文件扩展名>.jpg` | 按类型提供自定义封面 |
| `audio/` | 可选择的背景音乐与自动下一首 |

自定义静态文件通过受限制的 `/_gallery_custom/` 路由提供；账户数据库和其他 state 文件不对外提供。浏览器本身不支持的音视频编码仍需下载后使用相应播放器。
