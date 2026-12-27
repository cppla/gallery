/* Gallery: an independently authored, dependency-free file manager. */
(() => {
  "use strict";
  const C = globalThis.__GALLERY__ || {};
  C.dirs = Object.assign(Object.create(null), C.dirs || {});
  const $ = (id) => document.getElementById(id);
  const NS = "http://www.w3.org/2000/svg";
  const paths = {
    folder:
      "M3 7V5a1 1 0 0 1 1-1h6l2 3h8a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V7Zm0 1h18",
    file: "M14 3H5v18h14V8l-5-5Zm0 0v6h5",
    image: "M3 4h18v16H3V4Zm0 12 5-5 4 4 3-3 6 6M15 8h.01",
    video: "M3 5h13v14H3V5Zm13 5 5-3v10l-5-3",
    audio:
      "M9 18V5l11-2v13M9 8l11-2M9 18c0 3-6 4-6 1s6-4 6-1Zm11-2c0 3-6 4-6 1s6-4 6-1Z",
    archive: "M4 3h16v18H4V3Zm6 0v4h4v4h-4v4h4v4h-4",
    code: "m8 7-5 5 5 5m8-10 5 5-5 5m-3-13-2 20",
    search: "m16 16 5 5M10 3a7 7 0 1 0 0 14 7 7 0 0 0 0-14Z",
    grid: "M3 3h7v7H3V3Zm11 0h7v7h-7V3ZM3 14h7v7H3v-7Zm11 0h7v7h-7v-7Z",
    list: "M8 5h13M8 12h13M8 19h13M3 5h.01M3 12h.01M3 19h.01",
    "image-list": "M3 4h6v6H3ZM3 14h6v6H3ZM13 7h8M13 17h8",
    rows: "M3 4h18v6H3V4Zm0 10h18v6H3v-6Zm8-10v6m4 4v6",
    columns: "M3 3h7v18H3V3Zm11 0h7v18h-7V3ZM3 11h7m4 3h7",
    blocks: "M3 3h8v8H3V3Zm10 0h8v8h-8V3ZM3 13h8v8H3v-8Zm10 0h8v8h-8v-8Z",
    sidebar: "M3 3h18v18H3V3Zm6 0v18M5 7h2m-2 4h2",
    refresh: "M20 8a8 8 0 1 0 0 8M20 3v5h-5",
    plus: "M12 4v16M4 12h16",
    upload: "M12 16V3m-5 5 5-5 5 5M4 15v6h16v-6",
    download: "M12 3v13m-5-5 5 5 5-5M4 16v5h16v-5",
    close: "m6 6 12 12M6 18 18 6",
    more: "M5 12h.01M12 12h.01M19 12h.01",
    left: "m15 5-7 7 7 7",
    right: "m9 5 7 7-7 7",
    "arrow-down": "M12 3v18m-6-6 6 6 6-6",
    shuffle: "M3 6h2c6 0 8 12 14 12h2m-3-3 3 3-3 3M3 18h2c2 0 3.5-1.5 5-3.5m4-5C15.5 7.5 17 6 19 6h2m-3-3 3 3-3 3",
    sun: "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8ZM12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5",
    moon: "M20 15A9 9 0 0 1 9 4a9 9 0 1 0 11 11Z",
    maximize: "M8 3H3v5m13-5h5v5M3 16v5h5m8 0h5v-5",
    info: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18Zm0 7v7m0-10h.01",
    settings:
      "m9 3-1 3-3 1-2 3 2 2-1 3 2 3 3-1 3 3 3-2 3 1 2-3-1-3 2-3-3-2-1-3-4 1-2-2Zm3 5a4 4 0 1 0 0 8 4 4 0 0 0 0-8Z",
    rename: "m4 16 12-12 4 4L8 20H4v-4Zm10-10 4 4M13 20h8",
    copy: "M8 8h13v13H8V8ZM16 8V3H3v13h5",
    move: "M12 2v20M2 12h20M8 6l4-4 4 4M8 18l4 4 4-4M6 8l-4 4 4 4m12-8 4 4-4 4",
    trash: "M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7",
    link: "m9 15 6-6M8 16l-2 2a3 3 0 0 1-4-4l5-5a3 3 0 0 1 4 0m2 6a3 3 0 0 0 4 0l5-5a3 3 0 0 0-4-4l-2 2",
    share: "M12 15V3m-4 4 4-4 4 4M7 10H4v11h16V10h-3",
    check: "m4 12 5 5L20 6",
    play: "m8 4 12 8-12 8V4Z",
    pause: "M7 4v16M17 4v16",
    zoom: "M10 3a7 7 0 1 0 0 14 7 7 0 0 0 0-14Zm6 13 5 5M10 6v8m-4-4h8",
    rotate: "M4 9a8 8 0 1 1 0 7M4 3v6h6",
    save: "M3 3h15l3 3v15H3V3Zm4 0v6h10V3M7 21v-8h10v8",
    activity: "M2 12h5l3-9 4 18 3-9h5",
    home: "m3 10 9-7 9 7M5 9v12h5v-7h4v7h5V9",
    globe: "M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0ZM2 12h20M12 2c5 5 5 15 0 20-5-5-5-15 0-20Z",
    external: "M14 3h7v7m0-7L10 14M10 5H3v16h16v-7",
    select: "M3 3h18v18H3V3Zm4 9 4 4 7-8",
    unzip: "M4 3h16v18H4V3Zm8 0v9m-3-3 3 3 3-3M8 16h8",
  };
  function icon(name) {
    const svg = document.createElementNS(NS, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("class", "icon");
    svg.setAttribute("aria-hidden", "true");
    const p = document.createElementNS(NS, "path");
    p.setAttribute("d", paths[name] || paths.file);
    svg.append(p);
    return svg;
  }
  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }
  function btn(text, iconName, fn, cls = "button") {
    const b = el("button", cls);
    b.type = "button";
    if (iconName) b.append(icon(iconName));
    if (text) b.append(document.createTextNode(text));
    if (fn) b.addEventListener("click", () => run(fn));
    return b;
  }
  function ibtn(name, label, fn) {
    const b = btn("", name, fn, "icon-button");
    b.title = label;
    b.setAttribute("aria-label", label);
    return b;
  }
  document
    .querySelectorAll("[data-icon]")
    .forEach((n) => n.prepend(icon(n.dataset.icon)));
  const storage = {
    get(k, d) {
      try {
        return localStorage.getItem("gallery." + k) || d;
      } catch {
        return d;
      }
    },
    set(k, v) {
      try {
        localStorage.setItem("gallery." + k, v);
      } catch {}
    },
  };
  const english = {
    "你的文件 · 你的空间": "Your files · Your space",
    "Gallery 首页": "Gallery home",
    文件夹导航: "Folder navigation",
    目录树: "Folder tree",
    关闭目录: "Close folders",
    切换目录: "Toggle folders",
    当前位置: "Current location",
    浏览工具: "Browsing tools",
    更多操作: "More actions",
    所选文件操作: "Selected file actions",
    文件列表: "File list",
    文件预览: "File preview",
    上传队列: "Upload queue",
    关闭上传队列: "Close upload queue",
    关闭设置: "Close settings",
    "JSON 设置": "JSON settings",
    文件目录: "FOLDERS",
    设置与用户: "Settings & users",
    "关于 Gallery": "About Gallery",
    "你的文件，你的空间。": "Your files, your space.",
    版本: "Version",
    提交: "Commit",
    构建时间: "Built",
    "支持图片、音视频、文档预览与文件管理。": "Preview photos, audio, videos and documents, and manage your files.",
    搜索当前目录: "Search this folder",
    关闭预览或取消选择: "Close the preview or clear the selection",
    "浏览上一个 / 下一个": "Previous / next item",
    空格: "Space",
    "播放 / 暂停幻灯片": "Play / pause slideshow",
    访客: "Guest",
    已登录: "Signed in",
    登录: "Sign in",
    退出: "Sign out",
    "退出失败，请重试": "Could not sign out. Try again.",
    文件空间: "Library",
    "请求的目录不存在，已返回文件空间": "Folder not found. Returned to your library.",
    上一级: "Parent album",
    查看上级目录: "Show ancestor folders",
    全部文件: "All files",
    收起: "Collapse",
    展开: "Expand",
    操作: "Actions for",
    "{n} 个文件夹": "{n} folders",
    "1 个文件夹": "1 folder",
    "{n} 个文件": "{n} files",
    "1 个文件": "1 file",
    "{n} 项": "{n} items",
    "1 项": "1 item",
    "共 {n} 项": "{n} items",
    "共 1 项": "1 item",
    "匹配 {matched} / {total} 项": "{matched} of {total} matched",
    "正在读取，已读取 {n} 项": "Loading · {n} loaded",
    "正在读取目录 · 已读取 {n} 项": "Loading folder · {n} loaded",
    读取中: "Loading",
    筛选结果持续更新: "Filtering as items load",
    "（部分结果）": " (partial results)",
    "正在读取目录…": "Loading folder…",
    "文件会分批显示，读取完成后可选择全部。": "Items appear as they load. You can select all when loading finishes.",
    目录读取完成后可选择全部: "You can select all when loading finishes",
    请刷新并读取完整目录后再选择全部: "Reload the complete folder before selecting all",
    新建: "New",
    上传文件: "Upload files",
    上传文件夹: "Upload folder",
    搜索当前文件夹: "Search this folder",
    清除搜索: "Clear search",
    包含子相册: "Include subalbums",
    搜索当前及子相册: "Search this album and subalbums",
    子相册搜索结果: "Results in subalbums",
    正在搜索子相册: "Searching subalbums…",
    请输入有效的搜索词: "Search text is too long. Try a shorter search.",
    子相册中没有匹配项: "No matches in subalbums",
    已搜索范围内没有匹配项: "No matches in the part searched",
    当前相册: "Current album",
    全选当前相册的匹配项: "Select matches in the current album",
    "搜索范围已达上限或有目录无法读取。可进入子相册或缩小搜索范围。": "Some results could not be shown. Narrow your search or open a subalbum.",
    "子相册中找到 1 项": "1 match in subalbums",
    "子相册中找到 {n} 项": "{n} matches in subalbums",
    重新搜索: "Retry search",
    查看子相册结果: "View subalbum results",
    返回搜索框: "Back to search",
    "打开所在相册 {album}": "Open containing album {album}",
    搜索结果已移动或删除: "This result has moved or was deleted",
    只看照片: "Photos only",
    全选当前结果: "Select all results",
    清除全部选择: "Clear all selections",
    "已选 {n} 项": "{n} selected",
    恢复所选: "Restore selected",
    永久删除所选: "Permanently delete selected",
    所选回收站项目操作: "Selected recycle bin items",
    "已恢复 {n} 项": "{n} restored",
    "已永久删除 {n} 项": "{n} permanently deleted",
    "已确认 {done} / {total} 项成功，请核对剩余项目。": "Confirmed {done} of {total} items. Review the remaining entries.",
    "无法确认全部操作结果。": "The server did not confirm every requested item.",
    "无法确认操作结果，请核对文件后再重试。": "The result is uncertain. Check your files before trying again.",
    "要删除的项目已变化，请重新核对后再删除。": "The items to delete have changed. Review them before deleting.",
    "要重命名的项目已变化，请重新核对后再重命名。": "The item has changed. Review it before renaming.",
    "项目已变化，请重新核对后再操作。": "The items have changed. Review them before continuing.",
    "以下项目将永久删除，包括所选文件夹里的内容。此操作无法恢复。": "The listed items, including the contents of selected folders, will be permanently deleted. This cannot be undone.",
    "原位置已有同名项目，可在该项的操作中选择保留两份。": "A name is already in use. Use the item's restore action to keep both copies.",
    查看未恢复项: "Show failed restores",
    返回搜索结果: "Back to search results",
    "{n} 项不在当前结果中": "{n} outside current results",
    名称: "Name",
    修改时间: "Modified",
    大小: "Size",
    类型: "Type",
    升序: "Ascending",
    降序: "Descending",
    排序: "Sort",
    切换排序方向: "Reverse sort order",
    随机: "Random",
    网格: "Grid",
    列表: "List",
    缩略列表: "Image list",
    方块: "Blocks",
    横向瀑布流: "Rows",
    纵向瀑布流: "Columns",
    这里还没有文件: "This folder is empty",
    "将文件拖放到这里，或点击上传。": "Drop files here or choose Upload.",
    没有找到匹配的文件: "No matching files",
    没有找到匹配的照片: "No matching photos",
    此文件夹里没有照片: "No photos in this folder",
    显示全部文件: "Show all files",
    重新打乱: "Shuffle again",
    目录读取未完成: "Folder listing incomplete",
    浏览器不支持分批读取目录: "This browser cannot load folders in batches.",
    读取目录失败: "Could not load the folder",
    目录响应格式无效: "Invalid folder listing",
    "目录读取中断，请刷新重试": "The folder stopped loading. Refresh to try again.",
    "读取超时，请重试。": "The request timed out. Please try again.",
    "登录状态已更改，请重新读取相册。": "Your sign-in changed. Reload to open the current account’s gallery.",
    重新读取: "Retry loading",
    "试试其他关键词。": "Try another search.",
    全屏: "Fullscreen",
    切换明暗主题: "Toggle theme",
    深色模式: "Dark mode",
    刷新目录: "Refresh folders",
    目录: "Folders",
    新建文件夹: "New folder",
    新建文本文件: "New text file",
    新建文件: "New file",
    文件名称: "File name",
    请输入名称: "Enter a name",
    "名称不能包含「{part}」": "The name cannot contain “{part}”",
    名称不能以点结尾: "The name cannot end with a period",
    "已有同名文件或相册，请换个名称": "A file or album with this name already exists. Choose another name.",
    创建: "Create",
    创建用户: "Create user",
    打开文件夹: "Open folder",
    打开文件: "Open file",
    上传的文件已移动或删除: "The uploaded file was moved or deleted",
    "上传的文件已变化，请在相册中重新选择。": "The uploaded file has changed. Select it again in the album.",
    "下载结果已移动或删除": "The downloaded item has been moved or removed",
    预览: "Preview",
    打开视频: "Open video",
    静音预览: "Preview muted clip",
    "短片暂时无法播放，轻点封面可打开视频。": "Clip unavailable. Tap the cover to open the video.",
    开启视频自动预览: "Enable automatic video previews",
    关闭视频自动预览: "Disable automatic video previews",
    在新窗口打开: "Open in new window",
    下载: "Download",
    下载原文件: "Download original",
    打开外部链接: "Open external link",
    "这个快捷方式指向一个外部地址。": "This shortcut opens an external site.",
    "此文件暂不支持在线预览。": "No preview is available for this file.",
    打包下载: "Download ZIP",
    此账户未开启批量下载: "Batch downloads are disabled for this account.",
    打包下载失败: "Could not download the ZIP file",
    "无法获取打包下载地址，请刷新页面后重试": "Could not get the ZIP download link. Refresh the page and try again.",
    "无法获取打包下载地址，请重试": "Could not get the ZIP download link. Try again.",
    "一次最多打包下载 1000 项。请分批选择，或用「下载当前文件夹」下载整个相册。": "Select up to 1,000 items per ZIP, or use “Download folder” for the entire album.",
    正在准备: "Preparing",
    更多: "More",
    复制链接: "Copy links",
    "已复制 1 个链接": "Link copied",
    "已复制 {n} 个链接": "{n} links copied",
    分享这张照片: "Share this photo",
    重新加载照片: "Reload photo",
    查看原图: "View original photo",
    重新加载视频: "Reload video",
    "正在加载视频…": "Loading video…",
    "正在缓冲视频…": "Buffering video…",
    当前仅可播放音频: "Only audio is available for playback",
    播放速度: "Playback speed",
    当前浏览器不支持这个播放速度: "This browser does not support this playback speed",
    重新加载音频: "Reload audio",
    "视频未能加载或播放。": "The video could not be loaded or played.",
    "音频未能加载或播放。": "The audio could not be loaded or played.",
    "这张照片加载失败了。": "This photo could not be loaded.",
    "预览生成失败，可以试试原图。": "The preview is unavailable. Try opening the original photo.",
    照片链接: "Photo link",
    已复制照片链接: "Photo link copied",
    照片不存在或无权查看: "Photo unavailable or access denied",
    相册不存在或无权查看: "Album unavailable or access denied",
    编辑文本: "Edit text",
    重命名: "Rename",
    "复制到…": "Copy to…",
    "移动到…": "Move to…",
    创建副本: "Duplicate",
    "压缩为 ZIP": "Compress to ZIP",
    "解压到…": "Extract to…",
    删除: "Delete",
    选择全部: "Select all",
    连续选择到这里: "Select range to here",
    刷新当前目录: "Refresh folder",
    下载当前文件夹: "Download folder",
    复制目录链接: "Copy folder link",
    运行诊断: "Diagnostics",
    清理缓存: "Clear cache",
    缓存占用: "Cache usage",
    "已清理 {n} 个缓存文件": "Removed {n} cached files",
    "已清理 1 个缓存文件": "Removed 1 cached file",
    "缩略图、视频预览片段和媒体信息缓存在资料目录中，重建容器后仍可使用。缓存到期或超过容量上限时自动清理。":
      "Cached thumbnails, video previews and media information stay in the data folder when you rebuild the container. Gallery clears expired entries and enforces any storage limit you set.",
    已使用: "Space used",
    "已统计（扫描未完成）": "Space used so far",
    容量上限: "Storage limit",
    缓存文件: "Cached files",
    保留期限: "Retention period",
    "{n} 小时": "{n} hours",
    "1 小时": "1 hour",
    状态: "Status",
    "扫描未完成，暂停使用缓存": "Cache paused until the scan finishes",
    正常: "Active",
    已关闭: "Off",
    "每分钟检查过期缓存；保留期限从缓存生成时起算。":
      "Gallery checks for expired entries every minute. The retention period starts when each entry is created.",
    查看上传队列: "Upload queue",
    磁力下载: "Magnet downloads",
    磁力下载中: "Downloading",
    查看任务: "View tasks",
    "{n} 项磁力下载失败": "Failed magnet downloads ({n})",
    "{n} 项任务": "{n} tasks",
    关闭磁力下载: "Close magnet downloads",
    磁力链接: "Magnet link",
    保存到: "Save to",
    开始下载: "Start download",
    "每行一条 magnet:? 链接": "One magnet:? link per line",
    "已添加 {added} 项，已有 {existing} 项": "{added} added, {existing} already in the queue",
    "已添加 {added} 项，继续 {resumed} 项，已有 {existing} 项": "{added} added, {resumed} resumed, {existing} already in the queue",
    "已继续原任务，保留已下载的分片": "Resumed the original download with its saved pieces",
    "下载目录已移除，已返回所属相册": "Download folder removed. Returned to its album.",
    已加入下载队列: "Added to the download queue",
    下载任务: "Download tasks",
    获取任务中: "Loading downloads",
    暂无下载任务: "No downloads yet",
    "登录已失效，请重新登录查看下载进度。": "Your session has expired. Sign in to see download progress.",
    "账户或资料目录已更改，请打开当前账户的相册。": "Your account or library changed. Open the current account's gallery.",
    "当前登录状态或权限已更改，请重新登录。": "Your session or permissions changed. Sign in again.",
    "当前账户无权查看下载任务，请打开当前账户的相册。": "This account cannot view downloads. Open the current account's gallery.",
    打开当前账户的相册: "Open current account's gallery",
    "暂时无法读取下载进度，正在重试。": "Download progress is unavailable. Retrying.",
    下载进度待更新: "Waiting for download status",
    "未收到操作结果，请核对最新任务状态。": "No response to the action. Check the latest task status.",
    重新登录: "Sign in again",
    等待下载: "Queued",
    下载中: "Downloading",
    正在获取种子信息: "Fetching torrent metadata",
    暂未连上节点: "No peers connected yet",
    "已连接 {n} 个节点": "Connected peers: {n}",
    等待下载节点: "Waiting for peers",
    等待剩余分片: "Waiting for remaining pieces",
    "剩余 {size}": "{size} left",
    正在保存到相册: "Saving to album",
    正在确认下载完成: "Checking download completion",
    下载完成: "Downloaded",
    下载失败: "Download failed",
    已取消: "Cancelled",
    正在取消: "Cancelling",
    "取消未完成，请重试取消。": "Could not cancel the upload. Try cancelling again.",
    "服务器未确认文件已保存，请重试。": "The server did not confirm that the file was saved. Try again.",
    取消下载: "Cancel download",
    暂停下载: "Pause download",
    已暂停: "Paused",
    "粘贴同一资源的新链接，可为已有任务补充 Tracker。": "Paste another link for the same torrent to add its trackers to an existing download.",
    "已为原任务补充 {n} 个 Tracker": "Added {n} tracker(s) to the existing download",
    "任务已存在，链接中没有新的 Tracker": "This download already has all trackers in the link",
    删除任务: "Delete task",
    移除记录: "Remove from history",
    "下载队列已满，请等待任务完成，或清除不需要的未完成文件": "Download queue is full. Wait for a task to finish or discard unwanted partial files.",
    重试下载: "Retry download",
    继续下载: "Resume download",
    清除未完成文件: "Discard partial files",
    请粘贴磁力链接: "Paste a magnet link",
    "第 {n} 行不是磁力链接，请修改或删除这一行": "Line {n} is not a magnet link. Edit or remove this line.",
    取消: "Cancel",
    确定: "Confirm",
    完成: "Done",
    继续: "Continue",
    关闭: "Close",
    保存设置: "Save settings",
    保存文本: "Save text",
    操作完成: "Operation complete",
    "已将 {n} 项移入回收站": "{n} moved to the recycle bin",
    查看回收站: "View recycle bin",
    回收站: "Recycle bin",
    请先登录再使用回收站删除文件: "Sign in to move files to the recycle bin.",
    "当前账户无法使用回收站。": "The recycle bin is unavailable for this account.",
    "登录已失效，请重新登录查看回收站。": "Sign in again to see your recycle bin.",
    "回收站访问权限已变更。": "Recycle bin access has changed.",
    重新打开文件空间: "Reopen library",
    清空回收站: "Empty recycle bin",
    回收站浏览工具: "Recycle bin tools",
    文件: "File",
    永久清空: "Permanently empty",
    "正在清空…": "Emptying…",
    "正在加载…": "Loading…",
    "此操作无法恢复。请核对清单。": "Review the listed item. This cannot be undone.",
    "将永久删除以下 {n} 项，包括文件夹里的所有内容。此操作无法恢复，请核对清单。": "Review the list below ({n} in total). Each item will be permanently deleted, including the contents of listed folders. This cannot be undone.",
    "无法确认清空结果，请刷新回收站核对。": "The result could not be confirmed. Refresh the recycle bin to check.",
    "清空请求已完成，但列表刷新失败，请刷新核对。": "Emptying completed. Refresh to see the updated list.",
    "清空未完成，已刷新回收站，请核对剩余项目。": "Emptying failed. The list has been refreshed so you can check the remaining items.",
    "确认清单中的项目已不在当前回收站列表中。": "The items you confirmed are no longer listed in the recycle bin.",
    回收站是空的: "The recycle bin is empty",
    "「{path}」已不在回收站。": "“{path}” is no longer in the recycle bin.",
    "回收站内容已变更，请重新核对清单后清空。": "The recycle bin has changed. Review the updated list before emptying it.",
    删除时间: "Date deleted",
    原位置: "Original location",
    删除于: "Deleted",
    到期: "Expires",
    刷新: "Refresh",
    永久删除: "Delete permanently",
    恢复: "Restore",
    搜索名称或原路径: "Search names or original paths",
    切换为网格: "Switch to grid",
    切换为列表: "Switch to list",
    显示更多项目: "Show more items",
    不限容量: "Unlimited capacity",
    "无法加载回收站，请刷新重试。": "Could not load the recycle bin. Refresh to try again.",
    "{n} 项 · {used} / {capacity}。到期自动永久删除；恢复时不会覆盖同名文件。": "{n} items · {used} / {capacity}. Expired items are permanently deleted. Restoring preserves existing files.",
    "已移入「{album}」": "Moved to “{album}”",
    "已复制到「{album}」": "Copied to “{album}”",
    "保存为「{name}」": "Saved as “{name}”",
    "成功 {n} 项": "{n} completed",
    "{n} 项未完成": "{n} failed",
    查看相册: "View album",
    保留两份并恢复: "Restore and keep both",
    "原位置已有同名项目。恢复的项目可以另存为带编号的名称。": "The name is already in use. You can restore the item under a numbered name.",
    "已恢复至 /{path}": "Restored to /{path}",
    文本已保存: "Text saved",
    "已保存 · {time}": "Saved · {time}",
    复制草稿: "Copy draft",
    已复制草稿: "Draft copied",
    "文件已在别处修改。请复制草稿后重新打开文件。": "The file changed elsewhere. Copy your draft before reopening it.",
    "缩放 / 还原": "Zoom / reset",
    顺时针旋转: "Rotate clockwise",
    环视全景: "View panorama",
    请等待图片加载完成: "Wait for the photo to finish loading.",
    当前浏览器不支持全景渲染: "This browser cannot display panoramas.",
    无法启动全景渲染: "Could not open the panorama.",
    返回平面照片: "Return to flat photo",
    "360° 全景 · 拖动环视 · 双指或滚轮缩放": "360° panorama · Drag to look around · Pinch or scroll to zoom",
    文件信息: "File information",
    位置: "Location",
    尺寸: "Dimensions",
    "拍摄信息 / EXIF": "Camera details / EXIF",
    "图片说明 / IPTC": "Image description / IPTC",
    上一个: "Previous",
    下一个: "Next",
    关闭预览: "Close preview",
    选择照片: "Select photo",
    取消选择照片: "Deselect photo",
    选择: "Select",
    已选: "Selected",
    播放幻灯片: "Play slideshow",
    暂停幻灯片: "Pause slideshow",
    幻灯片已暂停: "Slideshow paused",
    "幻灯片开始，按空格暂停": "Slideshow started. Press Space to pause.",
    全局设置: "General settings",
    空间管理: "ADMINISTRATION",
    用户: "Users",
    添加用户: "Add user",
    删除用户: "Delete user",
    重命名用户: "Rename user",
    重命名用户并保存当前修改: "Rename user and save pending changes",
    重命名并保存: "Rename and save",
    用户名: "Username",
    密码: "Password",
    "用户目录（留空使用默认目录）": "User folder (blank uses default)",
    只读账户: "Read-only account",
    背景音乐: "Background music",
    选择背景音乐: "Choose background music",
    语言: "Language",
    目标文件夹: "Destination folder",
    复制到: "Copy to",
    移动到: "Move to",
    解压到: "Extract to",
    "根目录 /": "Root folder /",
    搜索文件夹名称或输入完整路径: "Search folder names or enter a full path",
    搜索文件夹或输入新相册名称: "Search folders or enter a new album name",
    新建相册并移入: "Create album and move here",
    新建相册并复制到这里: "Create album and copy here",
    "已新建相册「{album}」": "Created album “{album}”",
    未找到匹配的文件夹: "No matching folders",
    将使用输入的完整路径: "The entered folder path will be used",
    显示更多文件夹: "Show more folders",
    移动到这里: "Move here",
    复制到这里: "Copy here",
    解压到这里: "Extract here",
    压缩文件: "Compress files",
    压缩包名称: "Archive name",
    压缩: "Compress",
    文件链接: "File links",
    文件夹: "Folder",
    "正在读取文本…": "Loading text…",
    "正在加载照片…": "Loading photo…",
    保存: "Save",
    拖放文件到此处: "Drop files here",
    上传到当前文件夹: "Upload to this folder",
    当前账户没有上传权限: "This account cannot upload files.",
    当前账户不能预览此文件: "This account cannot preview this file.",
    "上传 {done} / {total}": "Upload {done} / {total}",
    "已上传 {n}": "{n} uploaded",
    "失败 {n}": "{n} failed",
    "已取消 {n}": "{n} cancelled",
    "校验 {n}%": "Verifying {n}%",
    "上传失败 ({n})": "Upload failed ({n})",
    "分片上传失败 ({n})": "Chunk upload failed ({n})",
    "有 {n} 个未完成上传。刷新后请在原目录重新选择原文件，校验后继续。":
      "Unfinished uploads ({n}). After refreshing, select the original files in the same folder to resume.",
    "有 {n} 个文件已保存，正在等待确认。连接恢复后可刷新页面重试。":
      "Saved files awaiting confirmation ({n}). Refresh when back online to retry.",
    等待中: "Waiting",
    已完成: "Completed",
    失败: "Failed",
    取消上传: "Cancel upload",
    "校验并保存…": "Verifying and saving…",
    上传队列已更新: "Upload queue updated",
    "一次最多选择 50000 个文件": "Select up to 50,000 files at a time.",
    "连接中断，请重试": "Connection lost. Try again.",
    "连接中断，重试将继续已接收的部分": "Connection lost. Retry to resume the upload.",
    文件超过上传大小限制: "The file exceeds the upload size limit.",
    "文件校验失败，请重试": "File verification failed. Try again.",
    "服务器未确认上传进度，请重试": "The server did not confirm the upload progress. Try again.",
    服务器返回无效上传位置: "The server returned an invalid upload position.",
    "文件已保存，但浏览器暂时无法保存上传确认信息。请勿清除浏览器数据，稍后重试或重新选择原文件。":
      "File saved. Your browser could not save the upload receipt. Keep your browser data and try again later or select the original file again.",
    重试失败: "Retry failed",
    清除已完成: "Clear completed",
    清除已取消: "Clear cancelled",
    清除已完成和已取消: "Clear completed and cancelled",
    重试上传: "Retry upload",
    重试取消: "Retry cancellation",
    "解压会替换目标文件夹内的同名文件。": "Extracting replaces files with the same name in the destination.",
    "删除 {n} 项": "Delete items ({n})",
    "以下文件将移入回收站，到期后自动永久删除。请核对清单。": "These items will move to the recycle bin and be permanently deleted when they expire. Check the list before continuing.",
    "以下文件或文件夹将从存储中永久删除。请核对清单。": "These files and folders will be permanently deleted. Check the list before continuing.",
    "名称不能以点开头": "A name cannot start with a period.",
    "有 {n} 项上传失败": "Failed uploads ({n})",
    "显示匹配的其他项目": "Show other matches",
    暂停: "Pause",
    取消选择: "Clear selection",
    文件已保存: "File saved",
    "文件操作正在进行，请稍后保存。": "A file operation is in progress. Try saving again when it finishes.",
    "相册位置已变更，请复制草稿后重新打开文件。": "The album location changed. Copy your draft before reopening the file.",
    "文件位置已变更，请复制草稿后重新打开文件。": "The file location changed. Copy your draft before reopening the file.",
    "文件位置尚未确认，请复制草稿后重新打开文件。": "The file location could not be confirmed. Copy your draft before reopening the file.",
    文本内容: "Text content",
    无法读取文本文件: "Could not read the text file",
    "文件不是有效的 UTF-8 编码，已禁止在线编辑。请下载原文件后转换编码。":
      "To edit this file online, download it and convert it to UTF-8 first.",
    "混合换行 · 修改后保存将统一为 LF；未修改时保留原文":
      "Mixed line endings · Saving edits converts them to LF. Saving without edits preserves them.",
    "有未保存的修改 · 保存将统一混合换行为 LF · Ctrl / ⌘ + S 保存":
      "Unsaved changes · Saving converts mixed line endings to LF · Ctrl / ⌘ + S to save",
    "有未保存的修改 · Ctrl / ⌘ + S 保存": "Unsaved changes · Ctrl / ⌘ + S to save",
    放弃未保存的修改: "Discard unsaved changes?",
    放弃修改: "Discard changes",
    "当前文本有未保存的修改。继续打开另一个文件？": "Opening another file will discard your changes to this file.",
    "继续浏览会放弃当前文本的修改。": "Continuing to browse will discard your changes to this file.",
    "关闭预览会放弃当前文本的修改。": "Closing the preview will discard your changes to this file.",
    "使用 JSON 配置浏览偏好、文件权限和用户目录。保存后，所有用户都需重新登录。":
      "Use JSON to configure browsing preferences, file permissions and user folders. Everyone must sign in again after you save.",
    "正在清理缓存…": "Clearing cache…",
    "正在保存设置…": "Saving settings…",
    "已保存，正在重新加载…": "Saved. Reloading…",
    "设置保存失败，请重试": "Could not save settings. Try again.",
    设置已保存: "Settings saved",
    "设置必须是 JSON 对象": "Settings must be a JSON object.",
    "JSON 格式有误：{detail}": "Invalid JSON. {detail}",
    放弃未保存的设置: "Discard unsaved settings?",
    "切换配置会放弃尚未保存的修改。": "Switching settings will discard your changes.",
    "关闭设置会放弃尚未保存的修改。": "Closing settings will discard your changes.",
    "添加用户后需要重新登录。请先保存当前设置，或放弃此草稿后继续。":
      "You’ll need to sign in again after adding a user. Save your settings first or discard this draft to continue.",
    放弃草稿并继续: "Discard draft and continue",
    "此账户将无法继续登录，文件会保留。": "This user will lose access. Their files will be kept.",
    "用户已创建，正在重新加载…": "User created. Reloading…",
    "用户已重命名，正在重新加载…": "User renamed. Reloading…",
    "用户已删除，正在重新加载…": "User deleted. Reloading…",
  };
  const language = storage.get("language", C.lang_default || "zh");
  const customLanguages =
    C.lang_custom && typeof C.lang_custom === "object" ? C.lang_custom : {};
  const translation = {
    ...(language.startsWith("en") ? english : {}),
    ...(customLanguages[language]?.translations ||
      customLanguages[language] ||
      {}),
  };
  const localized = key => translation[key] || key;
  function countLabel(pattern, count) {
    const exact = pattern.replace("{n}", count);
    return translation[exact] || localized(pattern).replace("{n}", count);
  }
  const translatedNodes = new WeakMap();
  function translateUI(root = document.body) {
    const skip =
      "script,style,textarea,code,pre,.file-name,.trash-path,.trash-type,.file-subtitle,.file-date,.file-type,.file-size,.tree-name,.tree-count,.directory-path,#folder-name,#breadcrumbs,#viewer-title,#viewer-info,#settings-title,#settings-users,#settings-editor,#session-user,.upload-row-name,.magnet-name,.magnet-path,#magnet-dir,#dialog-content ul";
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let node;
    while ((node = walker.nextNode())) {
      if (
        node.parentElement?.closest(skip) ||
        translatedNodes.get(node) === node.nodeValue
      )
        continue;
      const source = node.nodeValue.trim(),
        value = translation[source];
      if (typeof value === "string" && source && value !== source) {
        node.nodeValue = node.nodeValue.replace(source, value);
        translatedNodes.set(node, node.nodeValue);
      }
    }
    const nodes =
      root instanceof Element
        ? [root, ...root.querySelectorAll("[placeholder],[title],[aria-label]")]
        : [];
    for (const n of nodes) {
      // File and folder names and their tooltips must stay literal.
      if (n.matches(".file-card, .file-name, .file-type, .tree-name")) continue;
      for (const attr of ["placeholder", "title", "aria-label"]) {
        const value = translation[n.getAttribute(attr)];
        if (typeof value === "string") n.setAttribute(attr, value);
      }
    }
  }
  const layouts = {
    list: ["列表", "list"],
    "image-list": ["缩略列表", "image-list"],
    grid: ["网格", "grid"],
    blocks: ["方块", "blocks"],
    rows: ["横向瀑布流", "rows"],
    columns: ["纵向瀑布流", "columns"],
  };
  const initialDir =
    new URLSearchParams(location.search).get("dir") ?? C.start_path ?? "";
  const S = {
    dir: initialDir,
    trash: false,
    files: [],
    visible: [],
    dirs: [],
    expanded: new Set([""]),
    selected: new Map(),
    anchor: null,
    layout: storage.get("layout", C.layout || "grid"),
    sort: storage.get("sort", "name"),
    desc: storage.get("sortDesc", "false") === "true",
    search: "",
    searchSubalbums: false,
    photosOnly: false,
    navigation: 0,
    navigationController: null,
    loading: false,
    loadError: "",
    directoryDirty: false,
    loadedBytes: 0,
    loadedDirectories: 0,
    streamRendered: 0,
    directoryCache: new Map(),
    virtual: null,
    cards: new Map(),
    thumbnailFailures: new Map(),
    renderFrame: 0,
    random: new Map(),
    viewer: null,
    uploadQueue: [],
    uploadRunning: false,
    uploadPaused: false,
    uploadWake: null,
    settings: null,
    settingsUser: "default",
    settingsLoading: false,
    settingsSaving: false,
  };
  if (!layouts[S.layout]) S.layout = "grid";
  const writable =
    C.can_write === true ||
    (C.can_write === undefined && C.is_logged_in === true);
  const can = (action) => {
    if (
      [
        "upload",
        "delete",
        "rename",
        "new_folder",
        "new_file",
        "duplicate",
        "text_edit",
        "zip",
        "unzip",
        "move",
        "copy",
        "settings",
        "tasks",
        "clean_cache",
      ].includes(action) &&
      !writable
    )
      return false;
    const v = C["allow_" + action];
    return v === undefined ? false : !!v;
  };
  function toast(message, error = false, link = null) {
    const n = el("div", "toast" + (error ? " error" : ""), message);
    if (link) n.append(" ", link);
    const region = $("viewer").open ? $("viewer-notices") : $("toast-region");
    region.append(n);
    while (region.children.length > 3) region.firstElementChild.remove();
    setTimeout(() => {
      if (link && document.activeElement === link)
        link.addEventListener("blur", () => n.remove(), { once: true });
      else n.remove();
    }, link ? 12000 : error ? 8000 : 4500);
  }
  async function run(fn) {
    try {
      return await fn();
    } catch (e) {
      if (e?.name !== "AbortError") toast(e?.message || String(e), true);
    }
  }
  function apiURL(action, args = {}) {
    const u = new URL("/api/" + action, location.origin);
    Object.entries(args).forEach(([k, v]) =>
      u.searchParams.set(k, typeof v === "object" ? JSON.stringify(v) : v),
    );
    return u.href;
  }
  async function renewPageSession(response, previous, signal) {
    if (!response.ok || response.headers.get("X-Gallery-Session-Changed") !== "1") return;
    const session = await api("session", { probe: 1 }, "GET", false, signal);
    if (!session.authenticated || session.username !== C.username || session.upload_scope !== C.upload_scope)
      throw Object.assign(new Error(localized("登录状态已更改，请重新读取相册。")), { code: "scope_changed" });
    if (session.csrf_token && C.session_token === previous) C.session_token = session.csrf_token;
  }
  async function api(action, data = {}, method = "POST", textResponse = false, signal) {
    const opts = {
      method,
      credentials: "same-origin",
      headers: { "X-Gallery-CSRF": C.session_token || "" },
      signal,
    };
    if (C.upload_scope && (action.startsWith("trash_") || ["dirs", "files", "search_subalbums", "file_metadata", "load_text_file"].includes(action)))
      opts.headers["X-Gallery-Scope"] = C.upload_scope;
    if (method === "POST") {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(data);
    }
    const response = await fetch(
      apiURL(action, method === "POST" ? {} : data),
      opts,
    );
    if (opts.headers["X-Gallery-Scope"])
      await renewPageSession(response, opts.headers["X-Gallery-CSRF"], signal);
    const type = response.headers.get("Content-Type") || "";
    let body;
    if (method === "HEAD") body = response.headers.get("X-Gallery-Entry-Version");
    else if (type.includes("json")) body = await response.json();
    else if (textResponse && response.ok) {
      // Response.text() replaces invalid UTF-8 and drops a leading BOM. Both
      // would silently change the source when the user next saves the editor.
      const encoded = await response.arrayBuffer();
      try {
        body = new TextDecoder("utf-8", {fatal: true, ignoreBOM: true}).decode(encoded);
      } catch {
        throw new Error("文件不是有效的 UTF-8 编码，已禁止在线编辑。请下载原文件后转换编码。");
      }
    }
    else body = await response.text();
    if (!response.ok || body?.success === false) {
      const error = new Error(
        body?.error ||
          (typeof body === "string" && body.length < 200
            ? body
            : "请求失败 (" + response.status + ")"),
      );
      error.status = response.status;
      error.code = body?.code;
      if (action === "file_metadata" || action === "load_text_file") clearListingForChangedSession(error);
      throw error;
    }
    if (textResponse) return {
      text: typeof body === "string" ? body : JSON.stringify(body),
      version: response.headers.get("X-Gallery-Text-Version") || "",
    };
    return body;
  }
  const mediaURL = (action, args) => apiURL(action, C.upload_scope ? { ...args, page_scope: C.upload_scope } : args);
  const fileURL = (f, extra = {}) =>
    mediaURL("file", { file: typeof f === "string" ? f : f.path, ...extra });
  const versionedPhotoURL = (f, extra = {}) =>
    fileURL(f, f.image_version ? { v: f.image_version, ...extra } : extra);
  // Browsers may reuse buffered video ranges without revalidating the URL.
  const versionedVideoURL = (f, extra) =>
    fileURL(f, { v: f.entry_version || f.mtime, ...extra });
  const downloadURL = (f) =>
    mediaURL(
      f.is_dir ? "download_dir_zip" : "download",
      f.is_dir ? { dir: f.path } : { file: f.path },
    );
  const item = (f) => ({ path: f.path, is_dir: !!f.is_dir });
  const fileVersion = f => f.image_version || f.entry_version;
  const basename = (p) => p.split("/").filter(Boolean).pop() || localized("全部文件");
  function bytes(n) {
    n = Number(n) || 0;
    if (n === 0) return "0 B";
    const u = ["B", "KB", "MB", "GB", "TB"],
      i = Math.min(4, Math.floor(Math.log(n) / Math.log(1024)));
    return (
      (n / 1024 ** i).toLocaleString("zh-CN", {
        maximumFractionDigits: i > 0 ? 1 : 0,
      }) +
      " " +
      u[i]
    );
  }
  function date(n, full = false) {
    if (!n) return "—";
    return new Date(Number(n) * 1000).toLocaleString(
      "zh-CN",
      full ? {} : { year: "numeric", month: "2-digit", day: "2-digit" },
    );
  }
  function kind(f) {
    if (f.is_dir) return "folder";
    if (f.url) return "link";
    const m = f.mime || "",
      x = (f.ext || "").toLowerCase();
    if (
      m.startsWith("image/") ||
      [
        "jpg",
        "jpeg",
        "jfif",
        "jpe",
        "png",
        "gif",
        "webp",
        "bmp",
        "svg",
        "heic",
        "heif",
        "tif",
        "tiff",
        "psd",
        "avif",
        "jp2",
        "jxl",
        "raw",
        "cr2",
        "nef",
        "dng",
      ].includes(x)
    )
      return "image";
    if (
      m.startsWith("video/") ||
      [
        "mp4",
        "webm",
        "mkv",
        "mov",
        "m4v",
        "avi",
        "mpeg",
        "mpg",
        "ogv",
        "ts",
        "m2ts",
        "m3u8",
      ].includes(x)
    )
      return "video";
    if (
      m.startsWith("audio/") ||
      [
        "mp3",
        "wav",
        "ogg",
        "oga",
        "flac",
        "aac",
        "m4a",
        "opus",
        "aiff",
      ].includes(x)
    )
      return "audio";
    if (["zip", "rar", "7z", "gz", "tar", "bz2"].includes(x)) return "archive";
    if (
      m.startsWith("text/") ||
      [
        "txt",
        "csv",
        "tsv",
        "json",
        "yaml",
        "yml",
        "xml",
        "md",
        "markdown",
        "log",
        "conf",
        "config",
        "ini",
        "toml",
        "properties",
        "env",
        "go",
        "py",
        "js",
        "ts",
        "tsx",
        "jsx",
        "css",
        "scss",
        "html",
        "htm",
        "sh",
        "bash",
        "zsh",
        "bat",
        "ps1",
        "php",
        "c",
        "cpp",
        "h",
        "rs",
        "sql",
        "vue",
        "svelte",
        "java",
        "kt",
        "swift",
        "rb",
        "lua",
        "pl",
        "r",
        "tex",
        "rst",
        "nfo",
        "srt",
        "vtt",
        "lrc",
        "dockerfile",
      ].includes(x)
    )
      return "code";
    return "file";
  }
  function previewURL(f) {
    if (C.load_images === false || (f.is_dir && C.folder_preview_image === false)) return null;
    if (f.preview || f.custom_preview) {
      if (!can("file")) return null;
      return fileURL(f.preview || decodeURIComponent(f.custom_preview.replace(/^\//, "")));
    }
    if (f.is_dir) {
      if (C.image_resize_enabled === false || C.allow_preview === false) return null;
      return mediaURL("preview", { dir: f.path });
    }
    const custom = C.custom_previews?.[f.ext];
    if (custom) return custom;
    if (!can("file")) return null;
    const k = kind(f);
    const resize = C.image_resize_dimensions || 480;
    if (C.image_resize_enabled === false)
      return k === "image" &&
        (!C.load_images_max_filesize ||
          f.filesize <= C.load_images_max_filesize)
        ? versionedPhotoURL(f)
        : null;
    if (k === "image" && f.ext !== "svg")
      return fileURL(f, {
        resize,
        ...([
          "jpg",
          "jpeg",
          "png",
          "webp",
          "gif",
          "bmp",
          "tif",
          "tiff",
        ].includes((f.ext || "").toLowerCase())
          ? {}
          : { convert: 1 }),
      });
    if (k === "video" && C.ffmpeg && f.ext?.toLowerCase() !== "m3u8")
      return fileURL(f, { resize, video_thumb: 1 });
    if (f.ext === "pdf" && C.pdf_preview)
      return fileURL(f, { resize, pdf_thumb: 1 });
    return null;
  }
  const compactNavigation = window.matchMedia("(max-width: 800px)");
  function syncSidebar() {
    const classes = document.documentElement.classList;
    const mobile = compactNavigation.matches;
    if (!mobile) classes.remove("sidebar-open");
    const open = mobile ? classes.contains("sidebar-open") : !classes.contains("sidebar-collapsed");
    const returnFocus = !open && $("sidebar").contains(document.activeElement);
    $("sidebar").inert = !open;
    $("main").inert = mobile && open;
    $("sidebar-toggle").setAttribute("aria-expanded", String(open));
    if (returnFocus) $("sidebar-toggle").focus({ preventScroll: true });
  }
  function closeMobileSidebar() {
    const classes = document.documentElement.classList;
    if (!classes.contains("sidebar-open")) return;
    classes.remove("sidebar-open");
    syncSidebar();
    $("sidebar-toggle").focus({ preventScroll: true });
  }
  compactNavigation.addEventListener("change", () => {
    syncSidebar();
    updateBreadcrumbs();
  });
  let fullBreadcrumbWidth = 0;
  new ResizeObserver(([entry]) => {
    if (compactNavigation.matches || !fullBreadcrumbWidth) return;
    const showingCompact = !!entry.target.querySelector(".breadcrumb-up");
    if (showingCompact !== (entry.target.clientWidth < fullBreadcrumbWidth)) updateBreadcrumbs();
  }).observe($("breadcrumbs"));
  function updateBreadcrumbs() {
    const nav = $("breadcrumbs");
    nav.replaceChildren();
    if (S.trash) {
      fullBreadcrumbWidth = 0;
      const label = translation["回收站"] || "回收站";
      const current = el("span", "", label);
      current.setAttribute("aria-current", "page");
      nav.append(btn(translation["文件空间"] || "文件空间", "home", () => navigate(""), ""), icon("right"), current);
      document.title = label + " · Gallery";
      return;
    }
    const trail = [{ label: translation["文件空间"] || "文件空间", path: "" }];
    for (const label of S.dir.split("/").filter(Boolean)) {
      const parent = trail[trail.length - 1].path;
      trail.push({ label, path: parent ? parent + "/" + label : label });
    }
    const ancestors = trail.slice(0, -1);
    const current = trail[trail.length - 1];
    const here = el("span", "", current.label);
    if (!current.path) here.prepend(icon("home"));
    here.setAttribute("aria-current", "page");
    fullBreadcrumbWidth = 0;
    if (!compactNavigation.matches) {
      for (const { label, path } of ancestors)
        nav.append(btn(label, path ? null : "home", () => navigate(path), ""), icon("right"));
      nav.append(here);
      if (ancestors.length > 1) {
        // The last label can already be ellipsized when the sidebar or window narrows.
        fullBreadcrumbWidth = Math.ceil(here.getBoundingClientRect().left - nav.getBoundingClientRect().left + here.scrollWidth);
      }
    }
    if (ancestors.length && (compactNavigation.matches || nav.clientWidth < fullBreadcrumbWidth)) {
      nav.replaceChildren();
      const parent = ancestors[ancestors.length - 1];
      nav.append(btn(translation["上一级"] || "上一级", "left", () => navigate(parent.path), "breadcrumb-up"));
      if (ancestors.length > 1) {
        const more = ibtn("more", "查看上级目录", () => menu(
          ancestors.map(({ label, path }) => ({ label, className: "directory-path", icon: path ? "folder" : "home", fn: () => navigate(path) })),
          more,
        ));
        more.setAttribute("aria-haspopup", "menu");
        nav.append(more);
      }
    }
    if (!here.parentNode) nav.append(here);
    $("folder-name").textContent = basename(S.dir);
    document.title = basename(S.dir) + " · Gallery";
  }
  let directorySessionError, retryDirectoryOnReconnect = false;
  // A proxy can stop forwarding bytes without closing its connection. Limit
  // idle time, not the duration of a large album that is still making progress.
  function watchRead(controller, initial = 30000) {
    const expire = () => controller.abort(new DOMException(localized("读取超时，请重试。"), "TimeoutError"));
    let timer = setTimeout(expire, initial);
    return {
      progress() {
        clearTimeout(timer);
        timer = setTimeout(expire, 30000);
      },
      stop() { clearTimeout(timer); },
    };
  }
  function directoryProgress() {
    const filtered = S.search.trim() || S.photosOnly;
    const searchingSubalbums = !!S.search.trim() && S.searchSubalbums;
    const total = S.files.length;
    const partial = !S.loading && S.loadError && total ? localized("（部分结果）") : "";
    $("directory-error").hidden = !S.loadError;
    if (S.loadError) $("directory-error").querySelector("h2").textContent =
      localized(directorySessionError ? "登录状态已更改，请重新读取相册。" : "目录读取未完成");
    $("retry-directory").disabled = S.loading;
    const summary = [countLabel("{n} 个文件夹", S.loadedDirectories),
      countLabel("{n} 个文件", total - S.loadedDirectories), bytes(S.loadedBytes)];
    const matches = (searchingSubalbums ? localized("当前相册") + " · " : "") +
      localized("匹配 {matched} / {total} 项").replace("{matched}", S.visible.length).replace("{total}", total);
    if (S.loading) summary.push(countLabel("正在读取，已读取 {n} 项", total));
    else if (filtered) summary.push(matches);
    $("folder-summary").textContent = summary.join(" · ") + partial;
    $("footer-count").textContent = S.loading
      ? countLabel("正在读取目录 · 已读取 {n} 项", total) +
        (filtered ? " · " + localized("筛选结果持续更新") : "")
      : (filtered ? matches : countLabel("共 {n} 项", total)) + partial;
    $("select-all").disabled = S.loading || !!S.loadError || !S.visible.length;
    const selectLabel = searchingSubalbums ? "全选当前相册的匹配项" : "全选当前结果";
    $("select-all").setAttribute("aria-label", translation[selectLabel] || selectLabel);
    $("select-all").title = localized(S.loading ? "目录读取完成后可选择全部" :
      S.loadError ? "请刷新并读取完整目录后再选择全部" : selectLabel);
  }
  function scheduleRender() {
    if (S.renderFrame) return;
    S.renderFrame = requestAnimationFrame(() => {
      S.renderFrame = 0;
      render();
    });
  }
  function rememberDirectory(dir, directory) {
    // Retain only complete listings and bound both directory count and entries.
    S.directoryCache.delete(dir);
    if (!directory.directory_version || directory.files.length > 20000) return;
    S.directoryCache.set(dir, directory);
    let count = [...S.directoryCache.values()].reduce((n, d) => n + d.files.length, 0);
    while (S.directoryCache.size > 5 || count > 20000) {
      const key = S.directoryCache.keys().next().value;
      count -= S.directoryCache.get(key).files.length;
      S.directoryCache.delete(key);
    }
  }
  async function readDirectory(dir, signal, token, progressive, cached, deadline) {
    const previous = C.session_token;
    const response = await fetch(apiURL("files_stream"), {
      method: "POST", credentials: "same-origin", signal,
      headers: { "Content-Type": "application/json", "X-Gallery-CSRF": C.session_token || "", "X-Gallery-Scope": C.upload_scope || "" },
      body: JSON.stringify({ dir, known_version: cached?.directory_version }),
    });
    deadline.progress();
    await renewPageSession(response, previous, signal);
    if (response.status === 204 && cached) return cached;
    if (!response.ok) {
      const body = await response.json().catch(() => null);
      const error = new Error(body?.error || "读取目录失败 (" + response.status + ")");
      error.status = response.status;
      error.code = body?.code;
      throw error;
    }
    if (!response.body) throw new Error("浏览器不支持分批读取目录");
    const reader = response.body.getReader(), decoder = new TextDecoder();
    const previews = new Map(), byName = new Map();
    let pending = "", complete = false, directory = {};
    const receive = (line) => {
      if (!line.trim()) return;
      const message = JSON.parse(line);
      if (message.type === "error") throw new Error(message.error || "读取目录失败");
      if (message.type === "directory") directory = message.directory || {};
      else if (message.type === "files") {
        const batch = message.files || [];
        for (const file of batch) {
          if (byName.has(file.basename)) continue;
          byName.set(file.basename, file);
          if (previews.has(file.basename)) file.custom_preview = previews.get(file.basename);
          if (!progressive) continue;
          S.files.push(file);
          S.random.set(file.path, shuffleRank(file.basename));
          if (file.is_dir) S.loadedDirectories++;
          else S.loadedBytes += file.filesize || 0;
        }
        // Geometric checkpoints avoid re-sorting an ever-growing directory
        // after every fixed-size batch. Progress labels still update each batch.
        if (progressive) {
          const preview = !S.viewer && history.state?.preview;
          if (!S.streamRendered || S.files.length >= Math.max(256, S.streamRendered * 2) ||
              (preview && batch.some(file => file.path === preview))) scheduleRender();
        }
      } else if (message.type === "previews") {
        for (const [name, url] of Object.entries(message.previews || {})) {
          previews.set(name, url);
          const file = byName.get(name);
          if (file) {
            file.custom_preview = url;
            const card = progressive && S.cards.get(file.path);
            if (card) { disposeCard(card); card.remove(); S.cards.delete(file.path); }
          }
        }
        if (progressive) scheduleViewport();
      } else if (message.type === "done") complete = true;
      if (progressive) directoryProgress();
    };
    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (signal.aborted || token !== S.navigation) throw new DOMException("Cancelled", "AbortError");
        if (value?.length) deadline.progress();
        pending += decoder.decode(value, { stream: !done });
        let newline;
        while ((newline = pending.indexOf("\n")) >= 0) {
          receive(pending.slice(0, newline));
          pending = pending.slice(newline + 1);
        }
        if (pending.length > 4 * 1024 * 1024) throw new Error("目录响应格式无效");
        if (done) { if (pending.trim()) receive(pending); break; }
      }
      if (!complete) throw new Error("目录读取中断，请刷新重试");
      return { ...directory, files: progressive ? S.files : [...byName.values()] };
    } finally {
      await reader.cancel().catch(() => {});
      reader.releaseLock();
    }
  }
  // History restores an exact visit. Breadcrumbs use the most recent visit to that path.
  const directoryViews = new Map();
  function recentDirectoryView(dir) {
    let recent;
    for (const view of directoryViews.values()) if (view.dir === dir) recent = view;
    return recent;
  }
  let directoryVisit, shuffleSeed;
  function shuffleRank(name) {
    // Stable within this album visit, independent of listing order or newly added files.
    let hash = shuffleSeed;
    for (let i = 0; i < name.length; i++) hash = Math.imul(hash ^ name.charCodeAt(i), 16777619);
    // Mix the bits again so sequential camera filenames also scatter through the album.
    hash = Math.imul(hash ^ (hash >>> 16), 0x85ebca6b);
    hash = Math.imul(hash ^ (hash >>> 13), 0xc2b2ae35);
    return (hash ^ (hash >>> 16)) >>> 0;
  }
  const lastAlbumViewKey = "gallery.lastAlbumView." + C.upload_scope;
  // A reload keeps the history visit but discards the in-memory album views.
  try {
    const saved = JSON.parse(sessionStorage.getItem(lastAlbumViewKey));
    const entry = history.state;
    if (saved && entry && !entry.preview && saved.dir === entry.dir && saved.visit === entry.visit)
      directoryViews.set(saved.visit, saved);
  } catch {}
  const pickPrefix = "gallery.picks." + C.upload_scope + ".";
  const unsavedPicks = new Map();
  let pendingPicks = new Map();
  function readPicks(dir) {
    const picks = new Map();
    try {
      const saved = unsavedPicks.get(dir) ?? JSON.parse(sessionStorage.getItem(pickPrefix + dir) || "[]");
      const prefix = dir ? dir + "/" : "";
      // Old name-only records cannot distinguish a replacement from the original.
      for (const pair of saved) {
        if (!Array.isArray(pair)) continue;
        const [name, version] = pair;
        if (typeof name === "string" && name && !name.includes("/") && typeof version === "string" && version)
          picks.set(prefix + name, version);
      }
    } catch {}
    return picks;
  }
  function savePicks(dir = S.dir, picks = [...pendingPicks, ...S.selected]) {
    const offset = dir ? dir.length + 1 : 0;
    const saved = [];
    for (const [path, version] of picks) if (version) saved.push([path.slice(offset), version]);
    try {
      if (saved.length) sessionStorage.setItem(pickPrefix + dir, JSON.stringify(saved));
      else sessionStorage.removeItem(pickPrefix + dir);
      unsavedPicks.delete(dir);
    } catch {
      // Browsing within the tab still works when its storage is unavailable.
      unsavedPicks.set(dir, saved);
    }
  }
  const parentOf = path => path.split("/").slice(0, -1).join("/");
  const pendingPathChanges = new Set();
  function pathChangePending(path) {
    for (const includes of pendingPathChanges) if (includes(path)) return true;
    return false;
  }
  function relocateAlbumPicks(changes) {
    const destinations = new Set([...changes.values()].filter(Boolean));
    const dirs = new Set([S.dir, ...unsavedPicks.keys()]);
    try {
      for (const key of Object.keys(sessionStorage)) {
        if (key.startsWith(pickPrefix)) dirs.add(key.slice(pickPrefix.length));
      }
    } catch {}
    const moved = new Map();
    let activeAlbumChanged = false;
    for (const dir of dirs) {
      for (let ancestor = dir; ancestor; ancestor = parentOf(ancestor)) {
        if (!changes.has(ancestor) && !destinations.has(ancestor)) continue;
        if (dir === S.dir) activeAlbumChanged = true;
        const target = changes.get(ancestor);
        if (target) {
          const picks = Array.from(readPicks(dir), ([path, version]) => [target + path.slice(ancestor.length), version]);
          moved.set(target + dir.slice(ancestor.length), picks);
        }
        // Clear both the departed album and any stale record at the destination.
        savePicks(dir, []);
        break;
      }
    }
    for (const [dir, picks] of moved) savePicks(dir, picks);
    return activeAlbumChanged;
  }
  function unselectPaths(paths) {
    for (const dir of new Set(Array.from(paths, parentOf))) {
      const current = dir === S.dir;
      const picks = current ? new Map([...pendingPicks, ...S.selected]) : readPicks(dir);
      const count = picks.size;
      for (const path of picks.keys()) {
        if (!paths.has(path)) continue;
        picks.delete(path);
        if (current) {
          S.selected.delete(path);
          pendingPicks.delete(path);
        }
      }
      if (current && paths.has(S.anchor)) S.anchor = null;
      if (picks.size !== count) savePicks(dir, picks);
    }
  }
  function renamePick(file, to, version) {
    const from = file.path;
    const dir = parentOf(from);
    if (dir !== S.dir) {
      const picks = readPicks(dir);
      if (picks.get(from) === fileVersion(file) && picks.delete(from)) {
        if (version) picks.set(to, version);
        savePicks(dir, picks);
      }
      return;
    }
    // A replacement may already have been selected while the reply was in flight.
    const picked = S.selected.has(from) ? S.selected : pendingPicks;
    if (picked.get(from) !== fileVersion(file) || !picked.delete(from)) return;
    if (S.anchor === from) S.anchor = to;
    // Reconcile the new name against the incoming listing before offering actions on it.
    if (version) pendingPicks.set(to, version);
    savePicks();
  }
  function clearSelection() {
    pendingPicks.clear();
    S.selected.clear();
    S.anchor = null;
    savePicks();
    updateSelection();
  }
  function currentDirectoryView() {
    return { visit: directoryVisit, shuffleSeed, search: S.search, searchSubalbums: S.searchSubalbums, photosOnly: S.photosOnly, top: window.scrollY };
  }
  function saveDepartingView(push) {
    if (directoryVisit === undefined) return;
    const view = { dir: S.dir, ...currentDirectoryView() };
    directoryViews.delete(directoryVisit);
    directoryViews.set(directoryVisit, view);
    if (directoryViews.size > 64) directoryViews.delete(directoryViews.keys().next().value);
    if (push) history.replaceState({ ...history.state, view }, "");
  }
  function rememberAlbumView() {
    const entry = history.state;
    if (!entry || entry.preview || entry.dir !== S.dir || entry.visit !== directoryVisit) return;
    try {
      sessionStorage.setItem(lastAlbumViewKey, JSON.stringify({ dir: S.dir, ...currentDirectoryView() }));
    } catch {}
  }
  async function navigate(dir, push = true, { restoreParentView = true } = {}) {
    closeMobileSidebar();
    if (S.trash) setTrashView(false);
    if (push && dir === S.dir && directoryVisit !== undefined) {
      return;
    }
    if (dir !== S.dir && albumFormOpen) closeForm();
    cancelResultPreview();
    const entry = history.state || {};
    const goingUp = dir !== S.dir && (!dir || S.dir.startsWith(dir + "/"));
    let view;
    if (!push) {
      const saved = directoryViews.get(entry.visit);
      view = saved?.dir === dir ? saved : entry.view;
    } else if (goingUp && restoreParentView) view = recentDirectoryView(dir);
    saveDepartingView(push);
    directoryVisit = push ? Math.random() : entry.visit ?? Math.random();
    shuffleSeed = view?.shuffleSeed ?? (push ? undefined : entry.shuffleSeed) ?? Math.floor(directoryVisit * 2 ** 32);
    if (S.renderFrame) cancelAnimationFrame(S.renderFrame);
    S.renderFrame = 0;
    clearCards();
    S.thumbnailFailures.clear();
    S.virtual = null;
    S.selected.clear();
    pendingPicks = readPicks(dir);
    S.anchor = null;
    S.search = view?.search || "";
    S.searchSubalbums = view?.searchSubalbums === true;
    S.photosOnly = view?.photosOnly === true;
    S.dir = dir;
    S.files = [];
    S.random.clear();
    S.loadedBytes = S.loadedDirectories = S.streamRendered = 0;
    S.loadError = "";
    S.loading = true;
    $("search").value = S.search;
    scheduleSubalbumSearch(view?.top);
    $("files").setAttribute("aria-busy", "true");
    updateBreadcrumbs();
    render();
    let parent = "";
    S.expanded.add("");
    dir.split("/").filter(Boolean).forEach((part) => {
      parent += (parent ? "/" : "") + part;
      S.expanded.add(parent);
    });
    renderTree();
    if (push) {
      const url = new URL(location.href);
      url.search = "";
      if (dir) url.searchParams.set("dir", dir);
      history.pushState({ dir, visit: directoryVisit, shuffleSeed }, "", url);
    } else if (entry.visit === undefined) history.replaceState({ ...entry, visit: directoryVisit }, "");
    window.scrollTo(0, 0);
    // Revalidate restored picks against a fresh listing before offering bulk operations.
    await loadDirectory(dir, { fromCache: !pendingPicks.size, restoreView: view });
  }
  function reconcileDirectoryPicks() {
    if (!pendingPicks.size && !S.selected.size) return;
    const picks = new Map([...pendingPicks, ...S.selected]);
    pendingPicks.clear();
    S.selected.clear();
    for (const file of S.files) {
      const version = picks.get(file.path);
      if (version && version === fileVersion(file)) {
        S.selected.set(file.path, version);
        picks.delete(file.path);
        if (!picks.size) break;
      }
    }
    // A new listing can arrive before an operation reports the final location.
    for (const [path, version] of picks) if (pathChangePending(path)) pendingPicks.set(path, version);
    if (picks.has(S.anchor) && !pendingPicks.has(S.anchor)) S.anchor = null;
    if (picks.size !== pendingPicks.size) savePicks();
  }
  function markDirectorySessionChanged(error) {
    if (error.status !== 401 && error.code !== "scope_changed") return false;
    if (!directorySessionError) {
      directorySessionError = error;
      S.directoryCache.clear();
      S.dirs = [];
      renderTree();
    }
    return true;
  }
  function clearListingForChangedSession(error) {
    if (!markDirectorySessionChanged(error)) return false;
    if (!S.trash) run(() => loadDirectory(S.dir, { preserveView: true }));
    return true;
  }
  async function loadDirectory(dir, { fromCache = false, preserveView = false, restoreView } = {}) {
    const token = ++S.navigation;
    S.navigationController?.abort();
    const controller = S.navigationController = new AbortController();
    const deadline = watchRead(controller);
    retryDirectoryOnReconnect = false;
    let scroll, menuFile;
    try {
      if (directorySessionError) throw directorySessionError;
      const cached = fromCache ? S.directoryCache.get(dir) : undefined;
      const data = await readDirectory(dir, controller.signal, token, !preserveView, cached, deadline);
      if (token !== S.navigation) return;
      if (data === cached || preserveView) {
        const previous = preserveView ? new Map(S.files.map((file) => [file.path, file])) : null;
        if (preserveView) {
          // Keep the old listing usable until the complete replacement arrives.
          // Capture the current view here so interactions during the read win.
          scroll = { left: window.scrollX, top: window.scrollY, behavior: "instant" };
          const triggerCard = menuState?.trigger.closest("#files .file-card");
          if (triggerCard) menuFile = previous.get(triggerCard.dataset.path);
          clearCards();
          S.thumbnailFailures.clear();
        }
        const random = new Map();
        S.loadedBytes = S.loadedDirectories = 0;
        S.files = data.files;
        for (const file of S.files) {
          random.set(file.path, S.random.get(file.path) ?? shuffleRank(file.basename));
          const old = previous?.get(file.path);
          if (old?.previewRatio && old.image_version === file.image_version &&
              old.mtime === file.mtime && old.filesize === file.filesize && old.custom_preview === file.custom_preview)
            file.previewRatio = old.previewRatio;
          if (file.is_dir) S.loadedDirectories++;
          else S.loadedBytes += file.filesize || 0;
        }
        S.random = random;
        if (!random.has(S.anchor)) S.anchor = null;
      }
      reconcileDirectoryPicks();
      S.loadError = "";
      rememberDirectory(dir, data);
    } catch (error) {
      if (controller.signal.reason?.name === "TimeoutError") error = controller.signal.reason;
      if (token !== S.navigation || error.name === "AbortError") return;
      retryDirectoryOnReconnect = error.name === "TimeoutError" || error instanceof TypeError || error.status >= 500;
      // A denied or missing album can no longer back its old cards or actions.
      // Keep the last usable listing on a transient network or stream failure.
      if (markDirectorySessionChanged(error) || [400, 403, 404].includes(error.status)) {
        S.directoryCache.delete(dir);
        if (menuState && $("folder-view").contains(menuState.trigger)) hideMenu();
        if (albumFormOpen) closeForm();
        clearCards();
        clearSubalbumResults();
        S.files = [];
        S.random.clear();
        S.anchor = null;
        S.loadedBytes = S.loadedDirectories = 0;
        S.thumbnailFailures.clear();
        reconcileDirectoryPicks();
        protectChangedViewer("文件位置尚未确认，请复制草稿后重新打开文件。");
      }
      S.loadError = error.message || "读取目录失败";
      throw error;
    } finally {
      deadline.stop();
      if (token === S.navigation) {
        S.loading = false;
        if (S.renderFrame) cancelAnimationFrame(S.renderFrame);
        S.renderFrame = 0;
        $("files").removeAttribute("aria-busy");
        render();
        if (preserveView && !S.loadError) refreshViewedPhoto();
        if (scroll) window.scrollTo(scroll);
        else if (restoreView?.top && restoreView.search === S.search && !!restoreView.photosOnly === S.photosOnly && !S.loadError && !window.scrollY)
          window.scrollTo(0, restoreView.top);
        if (menuFile && menuState) restoreFileMenu(menuFile);
        syncClipMenu();
        run(restorePreview);
        if (pendingResultPreview) run(revealResultFile);
      }
    }
  }
  function reloadCurrentDirectory() {
    if (S.trash) return Promise.resolve();
    // A second refresh can arrive while the first has temporarily removed the results.
    const results = $("subalbum-results");
    const inResults = !results.hidden && results.getBoundingClientRect().top < innerHeight;
    scheduleSubalbumSearch(inResults ? window.scrollY : subalbumRequest?.restoreTop);
    S.loading = true;
    $("files").setAttribute("aria-busy", "true");
    directoryProgress();
    return loadDirectory(S.dir, { preserveView: true });
  }
  async function refresh({ activeAlbumChanged = false } = {}) {
    S.directoryCache.clear();
    // A move can finish after the user has entered the source or destination.
    // Forget its old cards and restore only the picks now belonging to this URL.
    const reopen = activeAlbumChanged && !S.trash;
    if (reopen) saveDepartingView(false);
    await Promise.all([reopen ? navigate(S.dir, false) : reloadCurrentDirectory(), loadTree()]);
  }
  let treeRequest = 0;
  async function loadTree() {
    if (directorySessionError) return;
    const token = ++treeRequest;
    let data;
    try {
      data = await api("dirs");
    } catch (error) {
      if (token !== treeRequest || directorySessionError) return;
      if (clearListingForChangedSession(error)) return;
      throw error;
    }
    if (token !== treeRequest || directorySessionError) return;
    S.dirs = Array.isArray(data) ? data : Object.values(data);
    if (!S.dirs.some((d) => d.path === ""))
      S.dirs.unshift({ path: "", basename: "全部文件", is_dir: true });
    renderTree();
  }
  function renderTree() {
    const nav = $("directory-tree");
    const focused = document.activeElement;
    const focusedPath = focused.closest(".tree-row")?.dataset.path;
    nav.replaceChildren();
    const dirs = S.dirs.length
      ? S.dirs
      : [{ path: "", basename: "全部文件", is_dir: true }];
    // Index every ancestor once, even if an intermediate folder is missing.
    const parents = new Set();
    for (const d of dirs) {
      let parent = d.path;
      while (parent) {
        const slash = parent.lastIndexOf("/");
        parent = slash < 0 ? "" : parent.slice(0, slash);
        if (parents.has(parent)) break;
        parents.add(parent);
      }
    }
    for (const d of dirs) {
      const p = d.path || "";
      const ancestors = p.split("/");
      const depth = p ? ancestors.length : 0;
      ancestors.pop();
      let anc = "",
        visible = true;
      for (const part of ancestors) {
        anc += (anc ? "/" : "") + part;
        if (!S.expanded.has(anc)) {
          visible = false;
          break;
        }
      }
      if (p && !S.expanded.has("")) visible = false;
      if (!visible) continue;
      const active = !S.trash && S.dir === p;
      const row = el("div", "tree-row" + (active ? " active" : ""));
      row.dataset.path = p;
      row.style.paddingLeft = "min(" + (8 + depth * 13) + "px, 40%)";
      const hasChildren = parents.has(p);
      const toggle = btn(
        "",
        hasChildren ? "right" : null,
        () => {
          S.expanded.has(p) ? S.expanded.delete(p) : S.expanded.add(p);
          renderTree();
        },
        "tree-toggle" + (S.expanded.has(p) ? " expanded" : ""),
      );
      const displayName = p ? d.basename || basename(p) : localized("全部文件");
      toggle.setAttribute("aria-label", localized(S.expanded.has(p) ? "收起" : "展开") + " " + displayName);
      toggle.setAttribute("aria-expanded", String(S.expanded.has(p)));
      toggle.style.visibility = hasChildren ? "visible" : "hidden";
      const open = btn("", p ? "folder" : "home", () => navigate(p), "tree-open");
      open.setAttribute("aria-current", active ? "page" : "false");
      const name = el("span", "tree-name", displayName);
      name.title = displayName;
      open.append(name);
      if (d.files_count !== undefined)
        open.append(el("span", "tree-count", String(d.files_count)));
      row.append(toggle, open);
      nav.append(row);
      if (focusedPath === p)
        (hasChildren && focused.classList.contains("tree-toggle") ? toggle : open).focus({ preventScroll: true });
    }
  }
  function searchableName(text) {
    // Mirror subalbum search regardless of the device language or word boundary.
    return text.normalize("NFKC").toLowerCase().replaceAll("ς", "σ");
  }
  let subalbumTimer, subalbumRequest, subalbumFolderRequest;
  function updateSubalbumLinks() {
    const hidden = $("subalbum-results").hidden || !S.visible.length;
    $("jump-subalbums").hidden = hidden;
    $("back-to-search").hidden = hidden;
  }
  function clearSubalbumResults() {
    clearTimeout(subalbumTimer);
    subalbumRequest?.controller.abort();
    subalbumRequest = null;
    subalbumFolderRequest?.abort();
    $("subalbum-summary").hidden = true;
    $("subalbum-results").hidden = true;
    $("subalbum-list").replaceChildren();
    updateSubalbumLinks();
  }
  function bindSearch(input, apply) {
    let composing = false;
    input.addEventListener("compositionstart", () => { composing = true; });
    // The final input event may precede or follow compositionend.
    input.addEventListener("compositionend", () => {
      composing = false;
      apply(input.value);
    });
    input.addEventListener("input", event => {
      if (!composing && !event.isComposing) apply(input.value);
    });
  }
  function clearSearch(input) {
    input.value = "";
    input.focus();
    input.dispatchEvent(new Event("input", { bubbles: true }));
  }
  function scheduleSubalbumSearch(restoreTop = 0) {
    clearSubalbumResults();
    if (S.trash || directorySessionError) return;
    const enabled = S.searchSubalbums, query = S.search.trim();
    $("search-subalbums").checked = enabled;
    const placeholder = enabled ? "搜索当前及子相册" : "搜索当前文件夹";
    $("search").placeholder = $("search").ariaLabel = localized(placeholder);
    $("subalbum-summary").hidden = !enabled || !query;
    $("retry-subalbum-search").hidden = true;
    if (!enabled || !query) return;
    $("subalbum-status").textContent = translation["正在搜索子相册"] || "正在搜索子相册";
    const controller = new AbortController();
    const request = subalbumRequest = { controller, restoreTop };
    const dir = S.dir, photosOnly = S.photosOnly;
    if (restoreTop > 0) {
      const moved = event => {
        const activating = event.type === "pointerdown" || event.type === "touchstart" ||
          event.key === "Enter" || event.key === " ";
        if (!activating || !event.target.closest?.("#refresh-tree, #retry-directory, #retry-subalbum-search")) request.restoreTop = 0;
      };
      for (const event of ["touchstart", "wheel", "keydown", "pointerdown"])
        window.addEventListener(event, moved, { once: true, passive: true, signal: controller.signal });
    }
    subalbumTimer = setTimeout(async () => {
      const deadline = watchRead(controller);
      try {
        const result = await api("search_subalbums", { dir, query, photos_only: photosOnly }, "POST", false, controller.signal);
        controller.signal.throwIfAborted();
        const key = result.files.length ? "子相册中找到 {n} 项" :
          result.partial ? "已搜索范围内没有匹配项" : "子相册中没有匹配项";
        let summary = countLabel(key, result.files.length);
        if (result.partial) {
          const hint = "搜索范围已达上限或有目录无法读取。可进入子相册或缩小搜索范围。";
          summary += " · " + (translation[hint] || hint);
        }
        $("subalbum-status").textContent = summary;
        $("subalbum-list").replaceChildren(...result.files.map(file => subalbumResult(file, dir)));
        $("subalbum-results").hidden = !result.files.length;
        updateSubalbumLinks();
        if (request.restoreTop > 0 && !S.viewer) window.scrollTo(0, request.restoreTop);
        request.restoreTop = 0;
      } catch (error) {
        if (request !== subalbumRequest) return;
        if (controller.signal.reason?.name === "TimeoutError") error = controller.signal.reason;
        else if (controller.signal.aborted || clearListingForChangedSession(error)) return;
        $("subalbum-status").textContent = error.message;
        $("retry-subalbum-search").hidden = error.status === 400 && error.message === "请输入有效的搜索词";
      } finally {
        deadline.stop();
      }
    }, 300);
  }
  async function searchAlbumAvailable(dir) {
    subalbumFolderRequest?.abort();
    const { signal } = subalbumFolderRequest = new AbortController();
    S.directoryCache.delete(dir);
    try {
      await api("files", { dir, metadata_only: true }, "POST", false, signal);
    } catch (error) {
      if (signal.aborted || clearListingForChangedSession(error)) return false;
      if (error.status !== 400 && error.status !== 404) throw error;
      if (!S.viewer) toast("搜索结果已移动或删除", true);
      return false;
    }
    return !signal.aborted && !S.viewer;
  }
  function subalbumResult(file, origin) {
    const dir = file.path.slice(0, file.path.lastIndexOf("/"));
    const row = el("div", "subalbum-result");
    const open = btn("", file.is_dir ? "folder" : file.photo ? "image" : "file", async () => {
      if (file.is_dir) {
        if (!await searchAlbumAvailable(file.path)) return;
        return navigate(file.path);
      }
      // The photo has its own album context, but Back should return directly to
      // the search. A single preview entry also survives a reload on the photo.
      history.replaceState({ ...history.state, view: currentDirectoryView() }, "");
      const view = { search: S.search, photosOnly: S.photosOnly };
      history.pushState(
        { dir, preview: file.path, fromSearch: true, view }, "",
        file.photo ? sharedURL("photo", file.path) : albumURL(dir),
      );
      S.directoryCache.delete(dir);
      try {
        await navigate(dir, false);
      } catch (error) {
        if (history.state?.fromSearch && history.state.preview === file.path) history.back();
        throw error;
      }
    }, "subalbum-file");
    const name = basename(file.path);
    if (file.photo && can("file") && C.load_images !== false && C.image_resize_enabled !== false) {
      const ext = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1).toLowerCase() : "";
      const thumb = previewURL({ path: file.path, ext, mime: "image/" });
      if (thumb?.startsWith(location.origin + "/api/file?")) {
        const img = el("img", "subalbum-thumb");
        img.alt = "";
        img.loading = "lazy";
        img.decoding = "async";
        img.addEventListener("error", () => img.replaceWith(icon("image")), { once: true });
        img.src = thumb;
        open.firstElementChild.replaceWith(img);
      }
    }
    open.append(el("bdi", "file-name", name));
    const relative = origin ? dir.slice(origin.length + 1) : dir;
    const albumLink = btn("", "folder", () => locateSearchResult(file, dir), "subalbum-location");
    const key = "打开所在相册 {album}";
    albumLink.setAttribute("aria-label", (translation[key] || key).replace("{album}", () => relative));
    albumLink.append(el("bdi", "directory-path", relative));
    row.append(open, albumLink);
    return row;
  }
  async function locateSearchResult(file, dir) {
    if (!await searchAlbumAvailable(dir)) return;
    const listing = navigate(dir);
    const navigation = S.navigation;
    await listing;
    if (S.navigation !== navigation || S.viewer || S.search || S.photosOnly) return;
    const index = S.visible.findIndex(entry => entry.path === file.path);
    if (index < 0) return toast("搜索结果已移动或删除", true);
    if (S.virtual && !S.cards.has(file.path)) {
      const position = S.virtual.positions[index];
      const center = $("files").getBoundingClientRect().top + scrollY + position.y + position.h / 2;
      window.scrollTo({ top: center - innerHeight / 2, behavior: "instant" });
      updateViewport();
    }
    const card = S.cards.get(file.path);
    card.scrollIntoView({ block: "center", behavior: "instant" });
    card.classList.add("located-result");
    card.focus({ preventScroll: true });
    card.addEventListener("blur", () => card.classList.remove("located-result"), { once: true });
  }
  const fileCollator = new Intl.Collator("zh-CN", { numeric: true, sensitivity: "base" });
  function compareFiles(a, b, sort, desc) {
    if (!!a.is_dir !== !!b.is_dir) return a.is_dir ? -1 : 1;
    let n = 0;
    switch (sort) {
      case "date":
        n = (a.mtime || 0) - (b.mtime || 0);
        break;
      case "size":
        n = (a.filesize || a.dirsize || 0) - (b.filesize || b.dirsize || 0);
        break;
      case "type":
        n = fileCollator.compare(a.ext || "", b.ext || "");
        break;
      case "random":
        n = S.random.get(a.path) - S.random.get(b.path);
        break;
    }
    if (!n) n = fileCollator.compare(a.basename, b.basename);
    // Numeric collation also considers names such as track1 and track01 equal.
    if (!n && a.basename !== b.basename) n = a.basename < b.basename ? -1 : 1;
    return desc ? -n : n;
  }
  function sortDirectionLabel(desc) {
    const direction = desc ? "降序" : "升序";
    return translation[direction] || direction;
  }
  function updateSortHeadings(heading, sort, desc) {
    for (const button of heading.querySelectorAll("button[data-sort]")) {
      if (button.dataset.sort === sort) {
        button.dataset.direction = desc ? "desc" : "asc";
        button.setAttribute("aria-description", sortDirectionLabel(desc));
      } else {
        delete button.dataset.direction;
        button.removeAttribute("aria-description");
      }
    }
  }
  function setSort(key, desc) {
    stopVideoPreview();
    S.sort = key;
    S.desc = desc;
    storage.set("sort", key);
    storage.set("sortDesc", String(desc));
    render();
  }
  function sortedFiles() {
    const query = searchableName(S.search).trim();
    const terms = query ? query.split(/\s+/) : [];
    const matches = f => {
      if (!terms.length) return true;
      const name = searchableName(f.basename);
      return terms.every(term => name.includes(term));
    };
    const files = S.files.filter(f => (!S.photosOnly || kind(f) === "image") && matches(f));
    const hasOtherMatches = !S.loading && S.photosOnly &&
      !files.length && S.files.some(matches);
    files.sort((a, b) => compareFiles(a, b, S.sort, S.desc));
    return { files, hasOtherMatches };
  }
  // Mouse and touch share one silent clip, independent of the full player.
  const hoverPlayback = window.matchMedia("(any-hover: hover) and (any-pointer: fine)");
  const touchPlayback = window.matchMedia("(hover: none) and (pointer: coarse)");
  const allowMotion = window.matchMedia("(prefers-reduced-motion: no-preference)");
  let touchPreviews = storage.get("touchPreviews", "true") !== "false";
  let videoPreview, touchTimer, finishedTouchCard;
  let previewTouch, scrollTouchX;
  function stopVideoPreview() {
    clearTimeout(touchTimer);
    if (!videoPreview) return;
    const { timer, video, progress } = videoPreview;
    videoPreview = null;
    clearTimeout(timer);
    if (!video) return;
    video.pause();
    video.removeAttribute("src");
    video.load();
    video.remove();
    progress.remove();
  }
  function allowAutomaticClips() {
    return allowMotion.matches && !navigator.connection?.saveData;
  }
  function canAutoPreview() {
    return touchPreviews && touchPlayback.matches && allowAutomaticClips() &&
      !previewTouch && !document.hidden && !S.loading && !S.loadError && !S.trash && !S.viewer &&
      !S.selected.size && !menuState && !document.querySelector("dialog[open]") &&
      !document.documentElement.classList.contains("sidebar-open") && $("drop-overlay").hidden &&
      !document.activeElement?.matches("input:not([type=checkbox]), textarea, select, [contenteditable=true]");
  }
  function centeredVideo() {
    // Check mounted posters only, once scrolling has settled. The scroll finger
    // breaks ties between columns without taking over taps or long presses.
    let best, distance = Infinity, column = Infinity;
    for (const job of thumbnailJobs.values()) {
      if (!job.videoCover || !job.visible || job.status === "failed" || job.status === "exhausted") continue;
      const cover = job.img.parentElement;
      const r = cover.getBoundingClientRect();
      const visible = Math.min(r.bottom, innerHeight) - Math.max(r.top, 0);
      if (!r.width || !r.height || visible < 0.7 * Math.min(r.height, innerHeight)) continue;
      const x = r.left + r.width / 2, y = r.top + r.height / 2;
      const dy = Math.abs(y - innerHeight / 2), dx = Math.abs(x - (scrollTouchX ?? innerWidth / 2));
      if (dy > distance || (dy === distance && dx >= column)) continue;
      if (!cover.contains(document.elementFromPoint(x, y))) continue;
      best = job;
      distance = dy;
      column = dx;
    }
    return best;
  }
  function scheduleTouchPreview() {
    clearTimeout(touchTimer);
    if (!touchPlayback.matches || !touchPreviews || videoPreview || previewTouch || S.loading || !thumbnailJobs.size) return;
    touchTimer = setTimeout(() => {
      if (videoPreview || !canAutoPreview()) return;
      const job = centeredVideo();
      if (!job || finishedTouchCard === job.card) return;
      queueVideoPreview(job.card);
    }, 900);
  }
  function bindVideoPreview(card, preview) {
    thumbnailJobs.get(card).videoCover = true;
    // A stationary mouse, a pen and a touch must never trigger a hover.
    let finished = false;
    preview.onpointerleave = preview.onpointercancel = e => {
      if (e.pointerType !== "mouse") return;
      finished = false;
      if (videoPreview?.card === card && !videoPreview.touch) stopVideoPreview();
    };
    preview.onpointermove = e => {
      if (finished || e.pointerType !== "mouse" || e.buttons) return;
      if (videoPreview?.card === card && !videoPreview.touch) {
        videoPreview.x = e.clientX;
        videoPreview.y = e.clientY;
        return;
      }
      if (!hoverPlayback.matches || !allowAutomaticClips() || menuState || document.hidden) return;
      queueVideoPreview(card, { pointer: e, onFinish: () => { finished = true; } });
    };
  }
  function queueVideoPreview(card, { pointer, onFinish, manual = false } = {}) {
    stopVideoPreview();
    const task = videoPreview = {
      card, touch: !pointer, x: pointer?.clientX, y: pointer?.clientY, layout: S.layout, search: S.search,
    };
    const start = () => {
      if (videoPreview !== task) return;
      const job = thumbnailJobs.get(card);
      if (!card?.isConnected || !job?.videoCover || job.status === "failed" || job.status === "exhausted" ||
          S.loadError || document.hidden || menuState || document.querySelector("dialog[open]") ||
          (!manual && !allowAutomaticClips())) return stopVideoPreview();
      const preview = job.img.parentElement;
      if (task.touch) {
        if (!manual && task.resume && (!canAutoPreview() || centeredVideo() !== job)) return stopVideoPreview();
      } else if (!hoverPlayback.matches || !preview.contains(document.elementFromPoint(task.x, task.y))) {
        return stopVideoPreview();
      }
      // A streamed directory can still replace the automatic poster with
      // a hand-picked cover. Resume on completion, without polling.
      if (S.loading || job.status !== "ready") {
        task.resume = start;
        return;
      }
      task.resume = null;
      const video = task.video = el("video", "video-preview");
      const progress = task.progress = el("span", "video-preview-progress");
      video.muted = video.defaultMuted = true;
      video.playsInline = true;
      video.disablePictureInPicture = true;
      video.setAttribute("aria-hidden", "true");
      progress.setAttribute("aria-hidden", "true");
      const stop = () => {
        if (videoPreview !== task) return;
        // Only a natural end suppresses replay. Scrolling can cancel a pending
        // request before the first frame, or interrupt a clip midway through.
        if (task.touch && video.ended) finishedTouchCard = card;
        onFinish?.();
        stopVideoPreview();
      };
      const failed = () => {
        if (manual && videoPreview === task) toast(localized("短片暂时无法播放，轻点封面可打开视频。"));
        stop();
      };
      video.onended = video.onpause = stop;
      video.onerror = failed;
      // A phone can lose its connection without a media error. Don't leave
      // a spinner (or a frozen frame) covering the poster indefinitely.
      const watchPlayback = () => {
        if (task.touch && videoPreview === task && !task.timer) task.timer = setTimeout(failed, 15000);
      };
      video.onwaiting = watchPlayback;
      video.onplaying = () => {
        if (!video.videoWidth) return failed();
        clearTimeout(task.timer);
        task.timer = null;
        video.dataset.ready = "true";
      };
      video.ontimeupdate = () => {
        // A growing MP4 can report its buffered time as the duration.
        // After a restart a cached poster may have no timing hint. Keep
        // the bar hidden until we have a duration instead of guessing.
        const seekable = video.seekable.length && video.seekable.end(0) > 0;
        const seconds = seekable && video.networkState === HTMLMediaElement.NETWORK_IDLE
          ? video.duration : job.previewSeconds || (seekable ? video.duration : 0);
        if (seconds > 0) progress.style.transform = "scaleX(" + Math.min(1, video.currentTime / seconds) + ")";
      };
      preview.append(video, progress);
      video.src = versionedVideoURL(job.file, { video_preview: 1, stream: 1 });
      watchPlayback();
      video.play().catch(failed);
    };
    if (task.touch) start();
    else task.timer = setTimeout(start, 400);
  }
  hoverPlayback.addEventListener("change", stopVideoPreview);
  touchPlayback.addEventListener("change", stopVideoPreview);
  allowMotion.addEventListener("change", stopVideoPreview);
  document.addEventListener("touchstart", e => {
    previewTouch = { x: e.touches[0]?.clientX };
    stopVideoPreview();
  }, { passive: true, capture: true });
  function releaseTouch(e) {
    if (e.touches.length) return;
    previewTouch = null;
    if (e.type === "touchend") scheduleTouchPreview();
  }
  document.addEventListener("touchend", releaseTouch, { passive: true, capture: true });
  document.addEventListener("touchcancel", releaseTouch, { passive: true, capture: true });
  navigator.connection?.addEventListener?.("change", () => {
    if (navigator.connection.saveData) stopVideoPreview();
    scheduleViewport();
  });
  document.addEventListener("visibilitychange", () => {
    previewTouch = null;
    stopVideoPreview();
    if (!document.hidden) scheduleTouchPreview();
  });
  document.addEventListener("close", scheduleTouchPreview, true);
  document.addEventListener("pointerdown", stopVideoPreview, true);
  document.addEventListener("keydown", stopVideoPreview, true);
  window.addEventListener("pagehide", stopVideoPreview);
  const thumbnailJobs = new Map();
  const thumbnailRetentionBudget = 32 * 1024 * 1024;
  const detachedThumbnails = new Map();
  let detachedThumbnailBytes = 0;
  let thumbnailActive = 0, thumbnailTimer = 0, viewportFrame = 0, ratioTimer = 0;
  const blockedThumbnailSchemes = new Set();
  document.addEventListener("securitypolicyviolation", (event) => {
    if (event.disposition !== "enforce" || event.effectiveDirective !== "img-src") return;
    const scheme = event.blockedURI.split(":", 1)[0];
    if (scheme === "blob" || scheme === "data") blockedThumbnailSchemes.add(scheme);
  });
  function releaseThumbnail(job) {
    job.controller?.abort();
    job.img.removeAttribute("src");
    job.img.hidden = true;
    delete job.img.dataset.ready;
    if (job.objectURL) URL.revokeObjectURL(job.objectURL);
    job.objectURL = null;
  }
  function takeDetachedThumbnail(file) {
    const job = detachedThumbnails.get(file);
    if (job) {
      detachedThumbnails.delete(file);
      detachedThumbnailBytes -= job.retainedBytes;
    }
    return job;
  }
  function disposeCard(card, keepThumbnail = false) {
    if (videoPreview?.card === card) stopVideoPreview();
    if (finishedTouchCard === card) finishedTouchCard = null;
    const job = thumbnailJobs.get(card);
    if (!job) return;
    job.disposed = true;
    thumbnailJobs.delete(card);
    if (keepThumbnail && job.status === "ready" && !job.img.hidden &&
        job.retainedBytes > 0 && job.retainedBytes <= thumbnailRetentionBudget) {
      job.img.remove();
      job.card = null;
      detachedThumbnails.set(job.file, job);
      detachedThumbnailBytes += job.retainedBytes;
    } else releaseThumbnail(job);
  }
  function clearCards() {
    stopVideoPreview();
    scrollTouchX = undefined;
    for (const card of S.cards.values()) disposeCard(card);
    for (const job of detachedThumbnails.values()) releaseThumbnail(job);
    detachedThumbnails.clear();
    detachedThumbnailBytes = 0;
    S.cards.clear();
    $("files").replaceChildren();
  }
  function thumbnailRetryDelay(response, attempt) {
    const value = response?.headers.get("Retry-After");
    let requested = 0;
    if (value) requested = /^\d+(?:\.\d+)?$/.test(value)
      ? Number(value) * 1000 : Date.parse(value) - Date.now();
    return Math.max(500 * 2 ** (attempt - 1), Number.isFinite(requested) ? requested : 0);
  }
  async function fetchThumbnail(url, signal) {
    const options = { mode: "same-origin", credentials: "same-origin", signal };
    // Read the browser's existing copy without sending a request. It can only
    // be displayed after Gallery authorizes this request and confirms its ETag.
    let cached;
    try { cached = await fetch(url, { ...options, cache: "only-if-cached" }); }
    catch (error) { if (signal.aborted) throw error; } // Cache miss or unsupported cache mode.
    const tag = cached?.headers.get("ETag");
    if (cached?.status !== 200 || !tag?.startsWith('"')) {
      await cached?.body?.cancel();
      return fetch(url, options);
    }
    // HEAD carries no image body even if a proxy drops If-None-Match.
    let current;
    try {
      current = await fetch(url, { ...options, method: "HEAD", cache: "no-store" });
    } catch (error) {
      await cached.body?.cancel();
      throw error;
    }
    if (current.status === 200 && current.headers.get("ETag") === tag &&
        !/\bno-store\b/i.test(current.headers.get("Cache-Control") || "")) return cached;
    await cached.body?.cancel();
    if (!current.ok && current.status !== 405 && current.status !== 501) return current;
    return fetch(url, { ...options, cache: "reload" });
  }
  async function thumbnailBlob(response, signal, deadline) {
    // Generated thumbnails are small. Bound buffers even if a proxy returns a
    // surprising body; original/custom images keep the native image path.
    const limit = 16 * 1024 * 1024;
    if (Number(response.headers.get("Content-Length")) > limit) {
      await response.body?.cancel();
      throw new Error("Thumbnail response is too large");
    }
    const reader = response.body.getReader(), chunks = [];
    let total = 0;
    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (signal.aborted) throw new DOMException("Cancelled", "AbortError");
        if (done) break;
        if (value.byteLength) deadline.progress();
        total += value.byteLength;
        if (total > limit) throw new Error("Thumbnail response is too large");
        chunks.push(value);
      }
      return new Blob(chunks, { type: response.headers.get("Content-Type") || "image/jpeg" });
    } finally {
      await reader.cancel().catch(() => {});
      reader.releaseLock();
    }
  }
  function loadThumbnailImage(job, src, signal) {
    return new Promise((resolve, reject) => {
      const cleanup = () => {
        job.img.onload = job.img.onerror = null;
        signal.removeEventListener("abort", aborted);
      };
      const aborted = () => { cleanup(); reject(new DOMException("Cancelled", "AbortError")); };
      job.img.onload = () => { cleanup(); resolve(); };
      job.img.onerror = () => { cleanup(); reject(new Error("Thumbnail image could not be decoded")); };
      signal.addEventListener("abort", aborted, { once: true });
      if (signal.aborted) { aborted(); return; }
      job.img.src = src;
    });
  }
  function thumbnailDataURL(blob, signal) {
    return new Promise((resolve, reject) => {
      signal.throwIfAborted();
      const reader = new FileReader();
      const abort = () => reader.abort();
      signal.addEventListener("abort", abort, { once: true });
      reader.onloadend = () => {
        signal.removeEventListener("abort", abort);
        if (reader.error) reject(reader.error);
        else resolve(reader.result);
      };
      reader.readAsDataURL(blob);
    });
  }
  async function displayThumbnail(job, blob, signal) {
    if (!blockedThumbnailSchemes.has("blob")) {
      job.objectURL = URL.createObjectURL(blob);
      try {
        await loadThumbnailImage(job, job.objectURL, signal);
        return;
      } catch (error) {
        if (signal.aborted) throw error;
        URL.revokeObjectURL(job.objectURL);
        job.objectURL = null;
      }
    }
    // Some CSPs allow data: but block blob:. Decode the same bounded body
    // locally before falling back to a same-origin image request.
    if (!blockedThumbnailSchemes.has("data")) {
      const src = await thumbnailDataURL(blob, signal);
      try {
        await loadThumbnailImage(job, src, signal);
        return;
      } catch (error) { if (signal.aborted) throw error; }
    }
    await loadThumbnailImage(job, job.url, signal);
  }
  async function startThumbnail(job) {
    thumbnailActive++;
    job.status = "loading";
    job.attempts++;
    const controller = job.controller = new AbortController();
    let deadline;
    try {
      const url = new URL(job.url, location.href);
      const generated = url.origin === location.origin &&
        (url.pathname === "/api/preview" ||
          (url.pathname === "/api/file" && ["resize", "video_thumb", "pdf_thumb", "convert"].some((key) => url.searchParams.has(key))));
      // A converter may spend up to 120 seconds generating the first byte.
      const simpleResize = generated && url.searchParams.has("resize") &&
        !["video_thumb", "pdf_thumb", "convert"].some(key => url.searchParams.has(key));
      deadline = watchRead(controller, simpleResize ? 30000 : 150000);
      let emptyFolderPreview = false;
      if (generated) {
        let response;
        try {
          response = await fetchThumbnail(url, controller.signal);
          deadline.progress();
        } catch (error) {
          if (error.name !== "AbortError") error.retryable = true;
          throw error;
        }
        if (!response.ok) {
          if (response.status === 401 || response.headers.get("X-Gallery-Scope-Changed") === "1") {
            await response.body?.cancel();
            if (!job.disposed) clearListingForChangedSession({ status: response.status, code: "scope_changed" });
            return;
          }
          const error = new Error("Thumbnail request failed");
          // A source replaced during generation returns 409; a fresh request
          // opens the new version and goes through the same permissions check.
          error.retryable = [409, 429, 502, 503, 504].includes(response.status);
          error.delay = thumbnailRetryDelay(response, job.attempts);
          await response.body?.cancel();
          throw error;
        }
        if (url.pathname === "/api/preview") {
          // Cached responses from earlier versions only have the placeholder ETag.
          emptyFolderPreview = response.headers.get("X-Gallery-Empty-Preview") === "1" ||
            response.headers.get("ETag")?.replace(/^W\//, "") === '"empty-folder"';
        }
        if (url.searchParams.has("video_thumb")) {
          const seconds = Number(response.headers.get("X-Gallery-Preview-Seconds"));
          job.previewSeconds = seconds > 0 && seconds <= 20 ? seconds : 0;
        }
        let blob;
        try { blob = await thumbnailBlob(response, controller.signal, deadline); }
        catch (error) {
          if (error instanceof TypeError) error.retryable = true;
          throw error;
        }
        if (controller.signal.aborted) throw new DOMException("Cancelled", "AbortError");
        await displayThumbnail(job, blob, controller.signal);
        // Estimate decoded pixels plus the encoded source retained by the img.
        job.retainedBytes = /\bno-store\b/i.test(response.headers.get("Cache-Control") || "") ? 0 :
          job.img.naturalWidth * job.img.naturalHeight * 4 + blob.size * 3;
      } else {
        // External/custom images retain their native browser loading policy.
        await loadThumbnailImage(job, job.url, controller.signal);
      }
      if (job.disposed || controller.signal.aborted) return;
      job.status = "ready";
      if (job.videoCover) syncClipMenu();
      if (videoPreview?.card === job.card) videoPreview.resume?.();
      S.thumbnailFailures.delete(job.url);
      if (!emptyFolderPreview) {
        job.img.hidden = false;
        job.img.dataset.ready = "true";
        const ratio = job.img.naturalWidth / Math.max(1, job.img.naturalHeight);
        job.file.previewRatio = Math.min(3, Math.max(0.3, ratio));
        job.card.style.setProperty("--image-ratio", String(job.file.previewRatio));
        job.card.style.setProperty("--row-width", Math.round(190 * Math.min(2.5, Math.max(0.7, job.file.previewRatio))) + "px");
        if (["rows", "columns"].includes(S.layout) && S.virtual && !ratioTimer)
          ratioTimer = setTimeout(() => {
            ratioTimer = 0;
            if (S.virtual) { buildVirtualLayout(true); updateViewport(); }
          }, 200);
      }
    } catch (error) {
      if (job.disposed) return;
      const timedOut = controller.signal.reason?.name === "TimeoutError";
      if (error.name === "AbortError" && !timedOut) {
        job.attempts = Math.max(0, job.attempts - 1);
        job.status = "queued";
      } else if (error.retryable || timedOut) {
        job.status = job.attempts < 3 ? "queued" : "exhausted";
        job.retryAt = Date.now() + (error.delay || thumbnailRetryDelay(null, job.attempts));
      } else job.status = "failed";
      if (job.status !== "queued" && videoPreview?.card === job.card) stopVideoPreview();
      if (error.name !== "AbortError" || timedOut)
        S.thumbnailFailures.set(job.url, { status: job.status, attempts: job.attempts, retryAt: job.retryAt });
      if (job.objectURL) URL.revokeObjectURL(job.objectURL);
      job.objectURL = null;
      job.img.removeAttribute("src");
    } finally {
      deadline?.stop();
      job.controller = null;
      thumbnailActive--;
      scheduleViewport();
    }
  }
  function resumeThumbnail(job) {
    job.status = "queued";
    job.attempts = 0;
    S.thumbnailFailures.set(job.url, { status: job.status, attempts: 0, retryAt: job.retryAt });
  }
  window.addEventListener("online", () => {
    if (retryDirectoryOnReconnect && !S.loading && !S.trash && !directorySessionError)
      run(reloadCurrentDirectory);
    for (const job of thumbnailJobs.values()) {
      if (job.status === "exhausted") resumeThumbnail(job);
    }
    scheduleViewport();
  });
  function pumpThumbnails() {
    clearTimeout(thumbnailTimer);
    thumbnailTimer = 0;
    const candidates = [], offscreen = [];
    const preload = navigator.connection?.saveData ? 0 : Math.max(320, innerHeight);
    let nextRetry = Infinity;
    for (const job of thumbnailJobs.values()) {
      const rect = job.card.getBoundingClientRect();
      const distance = Math.max(0, rect.top - innerHeight, -rect.bottom);
      const visible = distance === 0;
      if (!visible && finishedTouchCard === job.card) finishedTouchCard = null;
      if (visible && !job.visible && job.status === "exhausted") resumeThumbnail(job);
      job.visible = visible;
      if (distance > preload) {
        if (job.status === "loading") job.controller?.abort();
        if (job.status === "ready")
          offscreen.push({ job, distance });
        continue;
      }
      if (job.status !== "queued") continue;
      if (job.retryAt > Date.now()) {
        nextRetry = Math.min(nextRetry, job.retryAt);
        continue;
      }
      candidates.push({ job, distance });
    }
    // Prefer nearby mounted cards, then recently detached thumbnails from
    // this listing. Both share the same offscreen memory budget.
    let remaining = thumbnailRetentionBudget;
    offscreen.sort((a, b) => a.distance - b.distance);
    for (const { job } of offscreen) {
      if (job.retainedBytes > 0 && job.retainedBytes <= remaining) {
        remaining -= job.retainedBytes;
      } else {
        releaseThumbnail(job);
        job.status = "queued";
        job.attempts = 0;
      }
    }
    while (detachedThumbnailBytes > remaining || detachedThumbnails.size > 128) {
      const oldestFile = detachedThumbnails.keys().next().value;
      releaseThumbnail(takeDetachedThumbnail(oldestFile));
    }
    candidates.sort((a, b) => a.distance - b.distance);
    for (const { job } of candidates) {
      if (thumbnailActive >= 4) break;
      void startThumbnail(job);
    }
    if (Number.isFinite(nextRetry))
      thumbnailTimer = setTimeout(scheduleViewport, Math.min(2147483647, Math.max(1, nextRetry - Date.now())));
  }
  function fileRatio(file) {
    const md = file.image || {};
    return Math.max(0.3, Math.min(3, file.previewRatio || (md.width || md[0] || 1) / (md.height || md[1] || 1)));
  }
  function buildVirtualLayout(ratiosChanged = false) {
    const container = $("files"), width = Math.max(1, container.clientWidth), positions = [];
    // Both a new column count and newly decoded thumbnail dimensions can
    // move photos above the viewport while the user is looking at a card.
    let anchor, oldScroll, atBottom = false;
    if (S.virtual && (ratiosChanged || S.virtual.width !== width)) {
      const top = -container.getBoundingClientRect().top;
      oldScroll = window.scrollY;
      atBottom = oldScroll > 0 && oldScroll + innerHeight >= document.documentElement.scrollHeight - 1;
      if (top > 0 && !atBottom) {
        for (const [path, card] of S.cards) {
          const p = S.virtual.positions[Number(card.dataset.index)];
          if (!p || S.visible[p.index]?.path !== path || p.y + p.h <= top || p.y >= top + innerHeight) continue;
          if (!anchor || Math.abs(p.y - top) < Math.abs(anchor.y - top)) anchor = p;
        }
      }
    }
    const mobile = innerWidth <= 800;
    let height = 0, maxHeight = 1;
    const add = (index, x, y, w, h, preview) => {
      positions.push({ index, x, y, w, h, preview });
      height = Math.max(height, y + h);
      maxHeight = Math.max(maxHeight, h);
    };
    if (["list", "image-list"].includes(S.layout)) {
      const h = S.layout === "list" ? 43 : 68;
      S.visible.forEach((_, i) => add(i, 0, i * (h + 1), width, h));
    } else if (S.layout === "columns") {
      const gap = 12, columns = Math.max(1, Math.floor((width + gap) / ((mobile ? 150 : 220) + gap)));
      const w = (width - gap * (columns - 1)) / columns, bottoms = Array(columns).fill(0);
      S.visible.forEach((file, i) => {
        const col = bottoms.indexOf(Math.min(...bottoms));
        const preview = Math.min(430, Math.max(100, w / fileRatio(file)));
        const h = preview + 59;
        add(i, col * (w + gap), bottoms[col], w, h, preview);
        bottoms[col] += h + gap;
      });
    } else if (S.layout === "rows") {
      const gap = 9, preview = mobile ? 145 : 190, h = preview + 34;
      // Leave separate hit areas for the checkbox and menu, including card borders.
      const minCardWidth = 96;
      let row = [], total = 0, y = 0;
      const flush = (last) => {
        const room = Math.max(1, width - gap * (row.length - 1));
        const scale = last ? Math.min(room / total, 500 / Math.max(...row.map((entry) => entry.w))) : room / total;
        let x = 0;
        for (const entry of row) {
          const w = Math.min(width, entry.w * scale);
          add(entry.index, x, y, w, h, preview);
          x += w + gap;
        }
        y += h + gap;
        row = []; total = 0;
      };
      S.visible.forEach((file, index) => {
        const w = Math.min(width, preview * Math.max(0.7, Math.min(2.5, fileRatio(file))));
        const scale = (width - gap * row.length) / (total + w);
        if (row.length && scale < 1 &&
            (w * scale < minCardWidth || row.some(entry => entry.w * scale < minCardWidth)))
          flush(false);
        row.push({ index, w }); total += w;
        if (total + gap * (row.length - 1) >= width) flush(false);
      });
      if (row.length) flush(true);
    } else {
      const blocks = S.layout === "blocks";
      const gap = blocks ? 7 : innerWidth <= 800 ? 10 : innerWidth <= 1100 ? 11 : 14;
      const minimum = blocks ? (mobile ? 150 : 180) : innerWidth >= 1700 ? 190 : innerWidth <= 800 ? 140 : innerWidth <= 1100 ? 150 : 165;
      const columns = !blocks && innerWidth <= 420 ? 2 : Math.max(1, Math.floor((width + gap) / (minimum + gap)));
      const w = (width - gap * (columns - 1)) / columns;
      const preview = blocks ? w : innerWidth <= 420 ? 125 : innerWidth <= 1100 ? 130 : innerWidth >= 1700 ? 165 : 145;
      const h = blocks ? w : preview + 61;
      S.visible.forEach((_, i) => add(i, (i % columns) * (w + gap), Math.floor(i / columns) * (h + gap), w, h, preview));
    }
    S.virtual = { positions, height, maxHeight, width };
    container.style.height = height + "px";
    if (atBottom) window.scrollTo({ top: document.documentElement.scrollHeight, behavior: "instant" });
    else if (anchor && positions[anchor.index].y !== anchor.y)
      window.scrollTo({ top: oldScroll + positions[anchor.index].y - anchor.y, behavior: "instant" });
  }
  function updateViewport() {
    if (S.trash) return;
    const container = $("files"), wanted = new Map();
    if (S.virtual) {
      const { positions, maxHeight } = S.virtual;
      const top = -container.getBoundingClientRect().top - 400;
      const bottom = top + innerHeight + 800;
      let lo = 0, hi = positions.length;
      while (lo < hi) {
        const mid = (lo + hi) >>> 1;
        if (positions[mid].y < top - maxHeight) lo = mid + 1;
        else hi = mid;
      }
      for (let i = lo; i < positions.length && positions[i].y <= bottom; i++) {
        const position = positions[i];
        if (position.y + position.h < top) continue;
        const file = S.visible[position.index];
        wanted.set(file.path, position);
        if (wanted.size >= 400) break;
      }
      // Preserve the focused element while a user scrolls with the keyboard.
      const focused = document.activeElement?.closest(".file-card");
      if (focused && container.contains(focused)) {
        const path = focused.dataset.path;
        let index = Number(focused.dataset.index);
        if (S.visible[index]?.path !== path) index = S.visible.findIndex(f => f.path === path);
        if (index !== -1) wanted.set(path, positions[index]);
      }
    } else S.visible.forEach((file, index) => wanted.set(file.path, { index }));
    for (const [key, card] of S.cards) {
      if (wanted.has(key)) continue;
      disposeCard(card, !!S.virtual); card.remove(); S.cards.delete(key);
    }
    let next = container.firstElementChild;
    for (const [key, position] of [...wanted].sort((a, b) => a[1].index - b[1].index)) {
      const file = S.visible[position.index];
      let card = S.cards.get(key);
      if (!card) { card = fileCard(file); S.cards.set(key, card); }
      card.dataset.index = String(position.index);
      card.setAttribute("aria-posinset", String(position.index + 1));
      card.setAttribute("aria-setsize", String(S.visible.length));
      if (S.virtual) {
        card.style.left = position.x + "px";
        card.style.top = position.y + "px";
        card.style.width = position.w + "px";
        card.style.setProperty("--virtual-card-width", position.w + "px");
        card.style.height = position.h + "px";
        if (position.preview !== undefined)
          card.style.setProperty("--virtual-preview-height", position.preview + "px");
        else card.style.removeProperty("--virtual-preview-height");
      }
      if (card !== next) container.insertBefore(card, next);
      next = card.nextElementSibling;
    }
    pumpThumbnails();
  }
  function scheduleViewport() {
    if (viewportFrame) return;
    viewportFrame = requestAnimationFrame(() => {
      viewportFrame = 0;
      updateViewport();
    });
  }
  function render() {
    if (S.trash) return;
    if (videoPreview && (videoPreview.layout !== S.layout || videoPreview.search !== S.search)) stopVideoPreview();
    const { files, hasOtherMatches } = sortedFiles();
    S.visible = files;
    updateSubalbumLinks();
    S.streamRendered = S.files.length;
    const container = $("files");
    const virtual = S.visible.length > 200;
    // Only the plain list omits thumbnails. All other layouts can reuse
    // decoded images and pending requests as their cards change shape.
    if ((S.renderLayout === "list") !== (S.layout === "list")) clearCards();
    else if (S.virtual && !virtual) {
      // A stream batch or a filter can cross the 200-card threshold. Keep
      // matching cards, their decoded images and any in-flight requests.
      for (const card of S.cards.values()) {
        for (const key of ["left", "top", "width", "height", "--virtual-card-width", "--virtual-preview-height"])
          card.style.removeProperty(key);
      }
    }
    S.renderLayout = S.layout;
    container.className = "files layout-" + S.layout + (virtual ? " virtual-files" : "");
    $("list-heading").hidden = !files.length || !["list", "image-list"].includes(S.layout);
    if (virtual) buildVirtualLayout();
    else { S.virtual = null; container.style.removeProperty("height"); }
    const hasSearch = !!S.search.trim();
    $("empty-state").hidden = !!S.loadError || S.visible.length !== 0 || (hasSearch && S.searchSubalbums);
    const reveal = $("show-other-matches");
    reveal.hidden = !hasOtherMatches || !!S.loadError;
    if (!reveal.hidden) {
      // A scoped search replaces the local empty state with its search summary.
      reveal.textContent = localized(hasSearch ? "显示匹配的其他项目" : "显示全部文件");
      const host = $(hasSearch && S.searchSubalbums ? "subalbum-summary" : "empty-state");
      if (reveal.parentElement !== host) host.append(reveal);
    }
    $("empty-state").querySelector("h2").textContent = S.loading ? "正在读取目录…" :
      S.photosOnly ? (hasSearch ? "没有找到匹配的照片" : "此文件夹里没有照片") :
      hasSearch ? "没有找到匹配的文件" : "这里还没有文件";
    $("empty-state").querySelector("p").textContent = S.loading ? "文件会分批显示，读取完成后可选择全部。" :
      hasOtherMatches ? "" : hasSearch ? "试试其他关键词。" :
      can("upload") ? "将文件拖放到这里，或点击上传。" : "";
    $("photos-only").setAttribute("aria-pressed", String(S.photosOnly));
    directoryProgress();
    const layoutButton = $("layout-button");
    layoutButton.replaceChildren(icon(layouts[S.layout][1]), document.createTextNode(layouts[S.layout][0]));
    $("sort").value = S.sort;
    const direction = $("sort-direction"), shuffle = S.sort === "random";
    const action = localized(shuffle ? "重新打乱" : "切换排序方向");
    direction.title = action;
    direction.setAttribute("aria-label", action);
    direction.style.transform = shuffle || S.desc ? "" : "rotate(180deg)";
    if (shuffle) direction.removeAttribute("aria-description");
    else direction.setAttribute("aria-description", sortDirectionLabel(S.desc));
    const symbol = shuffle ? "shuffle" : "arrow-down";
    if (direction.dataset.icon !== symbol) {
      direction.dataset.icon = symbol;
      direction.replaceChildren(icon(symbol));
    }
    updateSortHeadings($("list-heading"), S.sort, S.desc);
    updateViewport();
    videoPreview?.resume?.();
    updateSelection();
    scheduleTouchPreview();
    if (S.loading && !S.viewer && history.state?.preview) run(restorePreview);
    else if (S.viewer && S.files.some((file) => file.path === S.viewer.file.path)) {
      S.viewer.order = S.visible.filter(canPreview);
      if (!S.viewer.order.some((file) => file.path === S.viewer.file.path)) S.viewer.order.push(S.viewer.file);
      S.viewer.index = S.viewer.order.findIndex((file) => file.path === S.viewer.file.path);
      $("viewer-position").textContent = viewerPosition(S.viewer);
      $("viewer-prev").hidden = $("viewer-next").hidden = S.viewer.order.length < 2;
      updateSlideshowButton(S.viewer);
    }
  }
  function fileCard(f) {
    const isPhoto = kind(f) === "image";
    const card = el(
      "article",
      "file-card" +
        (f.is_dir ? " is-folder" : "") +
        (S.selected.has(f.path) ? " selected" : ""),
    );
    card.dataset.path = f.path;
    card.tabIndex = 0;
    card.setAttribute("aria-label", f.basename);
    card.setAttribute("aria-selected", S.selected.has(f.path));
    const ratio = fileRatio(f);
    card.style.setProperty(
      "--image-ratio",
      String(Math.min(3, Math.max(0.3, ratio))),
    );
    card.style.setProperty(
      "--row-width",
      Math.round(190 * Math.min(2.5, Math.max(0.7, ratio))) + "px",
    );
    const checkLabel = el("label", "file-check"),
      check = document.createElement("input");
    check.type = "checkbox";
    check.checked = S.selected.has(f.path);
    check.setAttribute("aria-label", localized("选择") + " " + f.basename);
    checkLabel.append(check);
    checkLabel.addEventListener("click", (e) => e.stopPropagation());
    check.addEventListener("click", (e) => {
      toggleSelection(f, e.shiftKey);
    });
    const preview = el("div", "file-preview");
    preview.append(icon(kind(f)));
    const thumb = S.layout === "list" ? null : previewURL(f);
    if (thumb) {
      let job = takeDetachedThumbnail(f);
      if (job && job.url === thumb) {
        job.card = card;
        job.disposed = false;
      } else {
        if (job) releaseThumbnail(job);
        const img = document.createElement("img");
        img.decoding = "async";
        img.alt = "";
        img.hidden = true;
        job = {
          card, file: f, img, url: thumb, status: "queued", attempts: 0,
          retryAt: 0, controller: null, objectURL: null, disposed: false,
          ...(S.thumbnailFailures.get(thumb) || {}),
        };
      }
      thumbnailJobs.set(card, job);
      preview.append(job.img);
    }
    if (kind(f) === "video") {
      const mark = el("span", "play-mark");
      mark.append(icon("play"));
      preview.append(mark);
      if (thumb && !f.preview && !f.custom_preview && !C.custom_previews?.[f.ext])
        bindVideoPreview(card, preview);
    }
    if (!f.is_dir && f.ext)
      preview.append(el("span", "file-kind", f.ext.toUpperCase()));
    const details = el("div", "file-details");
    const name = el("span", "file-name", f.basename);
    name.title = f.basename;
    if (f.is_dir && thumb) name.prepend(icon("folder"));
    details.append(name);
    const sub = el("span", "file-subtitle");
    sub.append(
      el(
        "span",
        "",
        f.is_dir ? (f.files_count == null ? "" : countLabel("{n} 项", f.files_count)) : bytes(f.filesize),
      ),
      el("span", "", date(f.mtime)),
    );
    details.append(sub);
    const menu = ibtn("more", localized("操作") + " " + f.basename, () =>
      showFileMenu(f, menu),
    );
    menu.classList.add("file-menu-button");
    menu.setAttribute("aria-haspopup", "menu");
    menu.addEventListener("click", (e) => e.stopPropagation());
    const category = f.is_dir ? "文件夹" : "文件";
    const type = el("span", "file-type", f.ext?.toUpperCase() || localized(category));
    if (f.ext) type.title = type.textContent;
    card.append(
      checkLabel,
      preview,
      details,
      el("span", "file-date", date(f.mtime)),
      type,
      el("span", "file-size", f.is_dir ? "—" : bytes(f.filesize)),
      menu,
    );
    card.addEventListener("click", (e) => {
      if (e.ctrlKey || e.metaKey || e.shiftKey || (!isPhoto && S.selected.size)) {
        toggleSelection(f, e.shiftKey);
        return;
      }
      run(() => openFile(f));
    });
    card.addEventListener("dblclick", (e) => {
      if (e.target.closest(".file-check, .file-menu-button")) return;
      if (!isPhoto && S.selected.size) {
        e.preventDefault();
        run(() => openFile(f));
      }
    });
    card.addEventListener("contextmenu", (e) => {
      e.preventDefault();
      showFileMenu(f, menu, { left: e.clientX, top: e.clientY, bottom: e.clientY });
    });
    card.addEventListener("keydown", (e) => {
      if (e.target !== card) return;
      if (e.key === "Enter") {
        e.preventDefault();
        run(() => openFile(f));
      } else if (e.key === " ") {
        e.preventDefault();
        if (e.repeat) return;
        toggleSelection(f, e.shiftKey);
        card.scrollIntoView({ block: "nearest" });
      } else if (!e.altKey && !e.ctrlKey && !e.metaKey && ["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) {
        e.preventDefault();
        const current = S.visible.findIndex((file) => file.path === f.path);
        const next = e.key === "Home" ? 0 : e.key === "End" ? S.visible.length - 1 :
          Math.max(0, Math.min(S.visible.length - 1, current + (e.key === "ArrowDown" ? 1 : -1)));
        const path = S.visible[next].path;
        if (S.virtual && !S.cards.has(path)) {
          const top = $("files").getBoundingClientRect().top + scrollY + S.virtual.positions[next].y;
          window.scrollTo(0, Math.max(0, top - 100));
          updateViewport();
        }
        const target = S.cards.get(path);
        target?.focus({ preventScroll: true });
        target?.scrollIntoView({ block: "nearest" });
      }
    });
    return card;
  }
  function toggleSelection(f, range = false) {
    const index = range ? S.visible.findIndex((file) => file.path === f.path) : -1;
    const anchor = range && S.selected.has(S.anchor) ? S.visible.findIndex((file) => file.path === S.anchor) : -1;
    if (range && anchor >= 0 && index >= 0) {
      if (S.loading || S.loadError) {
        updateSelection(); // Undo a native checkbox click without changing the saved picks.
        return toast(localized("目录读取未完成"), true);
      }
      const lo = Math.min(index, anchor),
        hi = Math.max(index, anchor);
      for (const file of S.visible.slice(lo, hi + 1)) {
        pendingPicks.delete(file.path);
        S.selected.set(file.path, fileVersion(file));
      }
    } else {
      pendingPicks.delete(f.path);
      S.selected.has(f.path)
        ? S.selected.delete(f.path)
        : S.selected.set(f.path, fileVersion(f));
      S.anchor = S.selected.has(f.path) ? f.path : null;
    }
    savePicks();
    updateSelection();
  }
  const selectedFiles = () => S.files.filter((f) => S.selected.has(f.path));
  function sameFileTarget(file, current) {
    return current && current.path === file.path && current.is_dir === file.is_dir && current.image_version === file.image_version &&
      current.entry_version === file.entry_version && current.mtime === file.mtime && current.filesize === file.filesize;
  }
  function targetsStillMatch(targets, listing) {
    // A refresh can change the order, or replace a file at the same path.
    const remaining = new Map(targets.map(file => [file.path, file]));
    for (const current of listing) {
      const file = remaining.get(current.path);
      if (!file) continue;
      if (!sameFileTarget(file, current)) return false;
      remaining.delete(current.path);
      if (!remaining.size) return true;
    }
    return false;
  }
  function selectVisibleFiles(checked = true) {
    if (S.loading || S.loadError) {
      toast(S.loading ? "目录读取完成后可选择全部" : "请刷新并读取完整目录后再选择全部");
      return;
    }
    for (const file of S.visible) {
      if (checked) S.selected.set(file.path, fileVersion(file));
      else {
        S.selected.delete(file.path);
        if (S.anchor === file.path) S.anchor = null;
      }
    }
    savePicks();
    updateSelection();
  }
  function rememberSelectionFocus(toolbar, list, search) {
    if (!toolbar.contains(document.activeElement)) return;
    // Find the previous pick before its checkbox is reset. A tap should not
    // scroll to an offscreen row or open the keyboard when there are no matches.
    const keyboard = document.activeElement.matches(":focus-visible");
    const pick = list.querySelector("input:checked") || list.querySelector("input");
    if (pick) return () => pick.focus({ preventScroll: !keyboard });
    if (keyboard) return () => search.focus();
  }
  function updateSelection() {
    updateViewerSelection();
    const n = S.selected.size;
    if (n && touchPlayback.matches) stopVideoPreview();
    const toolbar = $("selection-toolbar");
    if (!n && !toolbar.hidden) scheduleTouchPreview();
    const restoreFocus = n ? null : rememberSelectionFocus(toolbar, $("files"), $("search"));
    const visibleSelected = n && (S.search.trim() || S.photosOnly)
      ? S.visible.reduce((count, file) => count + Number(S.selected.has(file.path)), 0) : n;
    const hiddenCount = n - visibleSelected;
    toolbar.hidden = n === 0;
    $("selection-count").textContent = (translation["已选 {n} 项"] || "已选 {n} 项").replace("{n}", n);
    $("selection-hidden").textContent = hiddenCount
      ? (translation["{n} 项不在当前结果中"] || "{n} 项不在当前结果中").replace("{n}", hiddenCount) : "";
    $("selection-hidden").hidden = !hiddenCount;
    $("select-all").checked = visibleSelected > 0 && visibleSelected === S.visible.length;
    $("select-all").indeterminate = visibleSelected > 0 && visibleSelected < S.visible.length;
    $("files").classList.toggle("selection-mode", n > 0);
    $("files").querySelectorAll(".file-card").forEach((card) => {
      const yes = S.selected.has(card.dataset.path);
      card.classList.toggle("selected", yes);
      card.setAttribute("aria-selected", yes);
      card.querySelector("input").checked = yes;
    });
    restoreFocus?.();
    const actions = $("selection-actions");
    const fs = n ? selectedFiles() : [];
    const previous = menuState?.selection;
    if (previous) {
      // Keep the open menu and its trigger together only for the same picks.
      if (previous.length === fs.length && targetsStillMatch(previous, fs)) return;
      hideMenu();
    }
    actions.replaceChildren();
    if (n) {
      const entries = operationEntries(fs).filter(
        (x) =>
          x &&
          ["download", "copy", "move", "zip", "delete", "links"].includes(
            x.key,
          ),
      );
      const compact = window.matchMedia("(max-width: 800px)").matches;
      const more = [];
      for (const a of entries) {
        if (compact && a.key !== "move" && a.key !== "download") {
          more.push(a);
          continue;
        }
        const b = btn(a.label, a.icon, () => a.fn());
        if (a.danger) b.classList.add("danger-text");
        b.title = a.label;
        if (a.key === "download" && fs.length > 1) b.id = "selection-download-zip";
        actions.append(b);
      }
      updateZipButton(fs);
      if (more.length) {
        const button = btn("更多", "more", () => {
          menu(more, button);
          if (menuState) menuState.selection = fs;
        });
        button.setAttribute("aria-haspopup", "menu");
        actions.append(button);
      }
    }
  }
  let menuState;
  function menu(entries, trigger, point) {
    stopVideoPreview();
    if (!point && menuState?.trigger === trigger) {
      hideMenu(true);
      return;
    }
    if (menuState) hideMenu();
    const anchor = point || trigger.getBoundingClientRect();
    const m = $("context-menu");
    m.replaceChildren();
    entries.filter(Boolean).forEach((entry) => {
      if (entry.separator) {
        m.append(el("div", "menu-separator"));
        return;
      }
      if (entry.heading) {
        m.append(el("div", "menu-heading", entry.heading));
        return;
      }
      const b = btn(
        entry.label,
        entry.icon,
        () => {
          if (b.getAttribute("aria-disabled") === "true") return;
          hideMenu(true);
          return entry.fn();
        },
        entry.danger ? "danger-text" : entry.className || "",
      );
      b.setAttribute("role", "menuitem");
      if (entry.disabled) b.setAttribute("aria-disabled", "true");
      b.tabIndex = -1;
      if (entry.active) {
        b.classList.add("active");
        b.setAttribute("aria-current", "true");
        b.append(icon("check"));
      }
      m.append(b);
    });
    // Translate before measuring so longer menu labels also fit at the right edge.
    if (Object.keys(translation).length) translateUI(m);
    m.hidden = false;
    const rect = m.getBoundingClientRect();
    m.style.left =
      Math.max(7, Math.min(anchor.left, innerWidth - rect.width - 7)) + "px";
    const fitsAbove = anchor.bottom + rect.height + 11 > innerHeight &&
      anchor.top >= rect.height + 11;
    m.style.top = (fitsAbove ? anchor.top - rect.height - 4 :
      Math.max(7, Math.min(anchor.bottom + 4, innerHeight - rect.height - 7))) + "px";
    m.scrollTop = 0;
    const current = m.querySelector("button.active");
    current?.scrollIntoView({ block: "nearest" });
    (current || m.querySelector("button"))?.focus({ preventScroll: true });
    trigger.setAttribute("aria-expanded", "true");
    menuState = { trigger, x: window.scrollX, y: window.scrollY, width: innerWidth, height: innerHeight };
  }
  function hideMenu(restoreFocus = false) {
    const trigger = menuState?.trigger;
    $("context-menu").hidden = true;
    menuState = null;
    trigger?.setAttribute("aria-expanded", "false");
    if (restoreFocus) trigger?.focus({ preventScroll: true });
    scheduleTouchPreview();
  }
  function clipReady(job) {
    return job?.videoCover && job.status === "ready" && !S.loading && !S.loadError && !S.selected.size;
  }
  function syncClipMenu() {
    // Keep the two actions in place while the poster loads, including when a
    // refresh replaces the trigger card underneath an open menu.
    const button = menuState && $("context-menu").querySelector(".preview-clip");
    if (!button) return;
    const job = thumbnailJobs.get(menuState.trigger.closest(".file-card"));
    if (clipReady(job)) button.removeAttribute("aria-disabled");
    else button.setAttribute("aria-disabled", "true");
  }
  function canPreview(f) {
    if (f.is_dir) return false;
    if (C.allow_file && C.allow_load_text_file !== false) return true;
    if (kind(f) === "code") return C.allow_load_text_file !== false;
    return can("file") || !!f.url;
  }
  function operationEntries(fs) {
    const one = fs.length === 1,
      f = fs[0];
    const touchVideo = one && touchPlayback.matches && kind(f) === "video";
    const job = touchVideo && thumbnailJobs.get(S.cards.get(f.path));
    return [
      one && (f.is_dir || canPreview(f)) && {
        label: f.is_dir ? "打开文件夹" : touchVideo ? "打开视频" : "预览",
        icon: f.is_dir ? "folder" : "external",
        fn: () => openFile(f),
      },
      job?.videoCover && !S.selected.size && {
        label: "静音预览",
        icon: "play",
        className: "preview-clip",
        disabled: !clipReady(job),
        fn: () => queueVideoPreview(S.cards.get(f.path), { manual: true }),
      },
      one && (f.is_dir || can("file")) && {
        label: "在新窗口打开",
        icon: "external",
        fn: () => {
          const url = f.is_dir
            ? new URL("/?dir=" + encodeURIComponent(f.path), location.origin)
                .href
            : kind(f) === "video" ? versionedVideoURL(f) : fileURL(f);
          window.open(url, "_blank", "noopener,noreferrer");
        },
      },
      can("download") &&
        (fs.length === 1 || can("mass_download")) &&
        (!fs.some((x) => x.is_dir) || can("mass_download")) && {
          key: "download",
          label: fs.length > 1 ? "打包下载" : "下载",
          icon: "download",
          fn: () => downloadFiles(fs),
        },
      (one || can("mass_copy_links")) && {
        key: "links",
        label: "复制链接",
        icon: "link",
        fn: () => copyLinks(fs),
      },
      one &&
        kind(f) === "code" &&
        canPreview(f) &&
        can("text_edit") && {
          label: "编辑文本",
          icon: "code",
          fn: () => openFile(f, true),
        },
      { separator: true },
      one &&
        can("rename") && {
          label: "重命名",
          icon: "rename",
          fn: () => renameFile(f),
        },
      can("copy") && {
        key: "copy",
        label: "复制到…",
        icon: "copy",
        fn: () => transfer("copy", fs),
      },
      can("move") && {
        key: "move",
        label: "移动到…",
        icon: "move",
        fn: () => transfer("move", fs),
      },
      can("duplicate") && {
        label: "创建副本",
        icon: "copy",
        fn: () => operate("duplicate", fs),
      },
      can("zip") && {
        key: "zip",
        label: "压缩为 ZIP",
        icon: "archive",
        fn: () => zipFiles(fs),
      },
      one &&
        f.ext === "zip" &&
        can("unzip") && {
          label: "解压到…",
          icon: "unzip",
          fn: () => transfer("unzip", fs),
        },
      can("delete") && {
        key: "delete",
        label: "删除",
        icon: "trash",
        danger: true,
        fn: () => deleteFiles(fs),
      },
    ];
  }
  function restoreFileMenu(file) {
    // Refresh replaces the card nodes and may clamp scroll at the end of an album.
    // Keep the menu under the user's finger only while its target still matches.
    if (S.virtual) updateViewport();
    const card = S.cards.get(file.path);
    const current = card && S.visible[card.dataset.index];
    if (!sameFileTarget(file, current)) {
      hideMenu();
      return;
    }
    menuState.trigger = card.querySelector(".file-menu-button");
    menuState.trigger.setAttribute("aria-expanded", "true");
    menuState.x = window.scrollX;
    menuState.y = window.scrollY;
  }
  function showFileMenu(f, trigger, point) {
    const entries = operationEntries([f]);
    const start = S.anchor;
    const canExtend = () => start && start !== f.path && start === S.anchor &&
      S.selected.has(start) && !S.loading && !S.loadError &&
      S.visible.some(file => file.path === start) && S.visible.some(file => file.path === f.path);
    if (canExtend()) entries.splice(1, 0, {
      label: "连续选择到这里", icon: "select",
      fn: () => { if (canExtend()) toggleSelection(f, true); },
    });
    menu(entries, trigger, point);
  }
  function albumResultLink(dir) {
    const link = el("a", "toast-link", "查看相册");
    link.href = albumURL(dir);
    link.addEventListener("click", e => {
      if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      run(async () => {
        if (!await leaveViewerForAlbum(dir)) return;
        link.closest(".toast")?.remove();
        await navigate(dir, true, { restoreParentView: false });
      });
    });
    return link;
  }
  function showTransferResult(action, files, dir, result) {
    const album = dir || translation["根目录 /"] || "根目录 /";
    const key = action === "move" ? "已移入「{album}」" : "已复制到「{album}」";
    const details = [(translation[key] || key).replace("{album}", () => album)];
    if (files.length > 1)
      details.push((translation["成功 {n} 项"] || "成功 {n} 项").replace("{n}", result.success));
    else if (result.filename && result.filename !== files[0].basename)
      details.push((translation["保存为「{name}」"] || "保存为「{name}」").replace("{name}", () => result.filename));
    if (result.fail)
      details.push((translation["{n} 项未完成"] || "{n} 项未完成").replace("{n}", result.fail));
    toast(details.join(" · "), !!result.fail, albumResultLink(dir));
  }
  function protectChangedViewer(message) {
    if (!S.viewer) return;
    if (!S.viewer.dirty) return run(closeViewer);
    // Leave the draft in the editor for copying and retain the discard confirmation.
    const editor = $("viewer-stage").querySelector(".text-editor");
    if (editor) editor.readOnly = true;
    const save = $("viewer-tools").querySelector(".editor-save");
    if (save) save.disabled = true;
    $("viewer-status").textContent = localized(message);
  }
  async function fileOperation(action, files, extra) {
    const params = { items: files.map(file => ({ ...item(file), version: fileVersion(file) })), ...extra };
    if (!["move", "delete", "rename"].includes(action)) return api(action, params);
    const paths = new Set(files.map(file => file.path));
    const albums = new Set(files.filter(file => file.is_dir).map(file => file.path));
    if (action === "rename") {
      const destination = [parentOf(files[0].path), extra.name].filter(Boolean).join("/");
      paths.add(destination);
      if (files[0].is_dir) albums.add(destination);
    } else if (files.some(file => !file.is_dir)) params.report_file_changes = true;
    // A move with "keep both" creates a new destination. Its siblings keep their paths.
    const includes = path => {
      if (paths.has(path)) return true;
      if (albums.size) {
        for (let dir = parentOf(path); dir; dir = parentOf(dir)) if (albums.has(dir)) return true;
      }
      return false;
    };
    pendingPathChanges.add(includes);
    try {
      // Already requested writes belong to the old location and must finish first.
      const writes = [...editorSaves].filter(([path]) => includes(path)).map(([, saving]) => saving);
      if (writes.length) await Promise.allSettled(writes);
      return await api(action, params);
    } catch (error) {
      if ((!error.status || error.status >= 500) && S.viewer && includes(S.viewer.file.path))
        protectChangedViewer("文件位置尚未确认，请复制草稿后重新打开文件。");
      throw error;
    } finally {
      pendingPathChanges.delete(includes);
    }
  }
  async function operate(action, fs, extra = {}) {
    let result;
    try {
      result = await fileOperation(action, fs, extra);
    } catch (error) {
      // A write can finish before its response is lost. Reconcile the listing
      // and picks after fileOperation releases its pending paths. Never replay a write.
      if (S.trash && action === "delete") run(refreshTrashWhenReady);
      await run(refresh);
      if (error.code === "item_changed") {
        const message = action === "delete" ? "要删除的项目已变化，请重新核对后再删除。" :
          action === "rename" ? "要重命名的项目已变化，请重新核对后再重命名。" : "项目已变化，请重新核对后再操作。";
        throw new Error(localized(message), { cause: error });
      }
      if (!error.status || error.status >= 500)
        throw new Error(localized("无法确认操作结果，请核对文件后再重试。"), { cause: error });
      throw error;
    }
    const viewing = S.viewer?.file.path;
    let activeAlbumChanged = false, viewerFileChanged = false;
    if (action === "rename" && result.path) {
      unselectPaths(new Set([result.path]));
      if (fs[0].is_dir) {
        activeAlbumChanged = relocateAlbumPicks(new Map([[fs[0].path, result.path]]));
      } else viewerFileChanged = viewing === fs[0].path || viewing === result.path;
      renamePick(fs[0], result.path, result.version);
      relocateUploadRows(new Map([[fs[0].path, result.path]]));
    }
    if (result.album_changes) {
      const changes = new Map(Object.entries(result.album_changes));
      // A vacated destination can still be selected in its parent's saved view.
      unselectPaths(new Set([...changes.keys(), ...changes.values()].filter(Boolean)));
      activeAlbumChanged = relocateAlbumPicks(changes);
      relocateUploadRows(changes);
    }
    if (result.file_changes) {
      const paths = new Set(Object.entries(result.file_changes).flat().filter(Boolean));
      unselectPaths(paths);
      relocateUploadRows(new Map(Object.entries(result.file_changes)));
      viewerFileChanged = paths.has(viewing);
    }
    if (action === "move" || action === "copy") {
      showTransferResult(action, fs, extra.dir, result);
    } else if (action === "new_folder" && result.path) {
      const key = "已新建相册「{album}」";
      toast((translation[key] || key).replace("{album}", () => result.filename), false, albumResultLink(result.path));
    } else if (action === "delete" && result.trashed) {
      const key = "已将 {n} 项移入回收站";
      let message = (translation[key] || key).replace("{n}", result.trashed);
      if (result.fail)
        message += " · " + (translation["{n} 项未完成"] || "{n} 项未完成").replace("{n}", result.fail);
      toast(message, !!result.fail, btn("查看回收站", null, openTrash, "toast-link"));
      if (S.trash) run(refreshTrashWhenReady);
    } else if (result.fail)
      toast(
        "完成 " +
          result.success +
          " 项，" +
          result.fail +
          " 项未完成，请刷新核对。",
        true,
      );
    else toast("操作完成");
    if (activeAlbumChanged) protectChangedViewer("相册位置已变更，请复制草稿后重新打开文件。");
    else if (viewerFileChanged) protectChangedViewer("文件位置已变更，请复制草稿后重新打开文件。");
    await refresh({ activeAlbumChanged });
    return result;
  }
  let dialogResolve = null,
    dialogValidate = null,
    albumFormOpen = false;
  function closeForm(value = null) {
    if (!$("form-dialog").open) return;
    $("form-dialog").close();
    const resolve = dialogResolve;
    dialogResolve = null;
    dialogValidate = null;
    albumFormOpen = false;
    resolve?.(value);
  }
  function formDialog(
    title,
    build,
    { submit = "确定", danger = false, validate = null, selectEnd, albumScoped = false } = {},
  ) {
    return new Promise((resolve) => {
      if (dialogResolve) closeForm();
      $("dialog-title").textContent = title;
      $("dialog-content").replaceChildren();
      $("dialog-submit").disabled = false;
      const value = build($("dialog-content"));
      $("dialog-submit").textContent = submit;
      $("dialog-submit").className =
        "button " + (danger ? "danger" : "primary");
      dialogResolve = resolve;
      albumFormOpen = albumScoped;
      dialogValidate = () =>
        validate
          ? validate(value)
          : typeof value === "function"
            ? value()
            : value;
      $("form-dialog").showModal();
      $("dialog-content")
        .querySelector("input,textarea,select,button")
        ?.focus();
      const input = $("dialog-content").querySelector("input");
      if (selectEnd !== undefined) input.setSelectionRange(0, selectEnd);
      else input?.select();
    });
  }
  // These dialogs use the server's operation name rules, distinct from file uploads.
  function filenameError(value) {
    const name = value.trim();
    if (!name) return translation["请输入名称"] || "请输入名称";
    const match = name.match(/[<>:"'/\\|?*#\x00\r\n]|\.\./);
    if (match) {
      const key = "名称不能包含「{part}」";
      return (translation[key] || key).replace("{part}", () => match[0]);
    }
    if (name.startsWith(".")) return localized("名称不能以点开头");
    if (name.endsWith(".")) return translation["名称不能以点结尾"] || "名称不能以点结尾";
    return "";
  }
  function newFilenameError(value) {
    if (S.files.some(file => file.basename === value.trim()))
      return translation["已有同名文件或相册，请换个名称"] || "已有同名文件或相册，请换个名称";
    return filenameError(value);
  }
  async function promptText(title, label, value = "", { checkName, skipUnchanged, ...options } = {}) {
    return formDialog(
      title,
      (box) => {
        const l = el("label", "", label),
          input = document.createElement("input");
        input.value = value;
        input.required = true;
        input.maxLength = 255;
        if (checkName) {
          const validateName = () => input.setCustomValidity(checkName(input.value));
          input.addEventListener("input", validateName);
          validateName();
        }
        l.append(input);
        box.append(l);
        // An existing name may have meaningful surrounding whitespace.
        return () => skipUnchanged && input.value === value ? null : input.value.trim();
      },
      options,
    );
  }
  async function confirmItems(
    title,
    files,
    description,
    submit = "确定",
    danger = false,
    options = {},
  ) {
    return formDialog(
      title,
      (box) => {
        box.append(el("p", "", description));
        const ul = el("ul");
        files.forEach((f) => ul.append(el("li", "", f.basename || f.path)));
        box.append(ul);
        return true;
      },
      { submit, danger, ...options },
    );
  }
  async function renameFile(f) {
    const dot = f.basename.lastIndexOf(".");
    const hasExtension = !f.is_dir && dot > 0 && dot < f.basename.length - 1;
    const name = await promptText("重命名", "文件名称", f.basename, {
      albumScoped: true,
      skipUnchanged: true,
      checkName: value => value === f.basename || value.trim() === f.basename ? "" : newFilenameError(value),
      selectEnd: hasExtension ? dot : f.basename.length,
    });
    if (!name || name === f.basename) return;
    if (!targetsStillMatch([f], S.files))
      return toast(localized("要重命名的项目已变化，请重新核对后再重命名。"), true);
    await operate("rename", [f], { name });
  }
  async function createFile(isDir) {
    const dir = S.dir;
    const initialName = isDir ? localized("新建文件夹") : localized("新建文件") + ".txt";
    const name = await promptText(
      isDir ? "新建文件夹" : "新建文件",
      "名称", initialName,
      {
        submit: "创建", checkName: newFilenameError, albumScoped: true,
        selectEnd: isDir ? undefined : initialName.lastIndexOf("."),
      },
    );
    if (name) {
      const result = await operate(
        isDir ? "new_folder" : "new_file",
        [{ path: dir, is_dir: true }],
        { name },
      );
      if (!isDir && can("text_edit")) {
        const created = S.files.find((f) => f.path === result.path);
        if (created) await openFile(created, true);
      }
    }
  }
  async function deleteFiles(fs) {
    if (C.trash_enabled && !C.is_logged_in) { toast("请先登录再使用回收站删除文件", true); return; }
    const ok = await confirmItems(
      countLabel("删除 {n} 项", fs.length),
      fs,
      C.trash_enabled ? "以下文件将移入回收站，到期后自动永久删除。请核对清单。" : "以下文件或文件夹将从存储中永久删除。请核对清单。",
      C.trash_enabled ? "删除" : "永久删除",
      true,
      { albumScoped: true },
    );
    if (!ok) return;
    if (!targetsStillMatch(fs, S.files)) return toast(localized("要删除的项目已变化，请重新核对后再删除。"), true);
    await operate("delete", fs);
  }
  async function chooseDirectory(action, files) {
    if (!S.dirs.length) {
      const visit = directoryVisit;
      await loadTree();
      if (visit !== directoryVisit) return;
    }
    const paths = new Set(S.dirs.map(d => d.path));
    paths.add("");
    let parent = "";
    for (const part of S.dir.split("/").filter(Boolean)) {
      parent += (parent ? "/" : "") + part;
      paths.add(parent);
    }
    for (const f of S.files) if (f.is_dir) paths.add(f.path);
    const sourceFolders = files.filter(f => f.is_dir).map(f => f.path);
    const eligible = path => action === "unzip" ||
      (path !== S.dir && !sourceFolders.some(src => path === src || path.startsWith(src + "/")));
    const candidates = [...paths].filter(eligible);
    const submit = { move: "移动到这里", copy: "复制到这里", unzip: "解压到这里" }[action];
    const confirm = $("dialog-submit");
    // Loading more results or selecting an extraction path moves focus to a new action.
    const ignoreHeldEnter = e => {
      if (e.key === "Enter" && e.repeat && !e.isComposing) e.preventDefault();
    };
    $("dialog-form").addEventListener("keydown", ignoreHeldEnter);
    return formDialog(
      { copy: "复制到", move: "移动到", unzip: "解压到" }[action],
      (box) => {
        const label = el("label", "", "目标文件夹"),
          input = document.createElement("input"),
          list = el("div", "directory-picker");
        const canCreate = (action === "move" || action === "copy") && can("new_folder");
        input.type = "search";
        input.autocomplete = "off";
        input.placeholder = canCreate ? "搜索文件夹或输入新相册名称" : "搜索文件夹名称或输入完整路径";
        label.append(input);
        let notice;
        if (action === "unzip") {
          notice = "解压会替换目标文件夹内的同名文件。";
        } else if (S.visible.length < S.files.length) {
          // A card menu acts only on its own file, even when other picks are hidden.
          const hidden = new Set(files.map(file => file.path));
          for (const file of S.visible) hidden.delete(file.path);
          if (hidden.size) notice = countLabel("已选 {n} 项", files.length) + " · " +
            countLabel("{n} 项不在当前结果中", hidden.size);
        }
        if (notice) {
          const warning = el("p", "lifecycle-note", notice);
          warning.id = action === "unzip" ? "extract-warning" : "transfer-selection";
          input.setAttribute("aria-describedby", warning.id);
          box.append(warning);
        }
        box.append(label, list);
        let destination = null;
        let newAlbum = null;
        const create = btn(action === "copy" ? "新建相册并复制到这里" : "新建相册并移入",
          "plus", () => closeForm(newAlbum), "button create-destination-album");
        const newPathLabel = el("span", "directory-path");
        const createError = el("p", "form-error");
        createError.id = "destination-album-name-error";
        createError.setAttribute("role", "status");
        create.setAttribute("aria-describedby", createError.id);
        create.append(newPathLabel);
        if (canCreate) box.append(create, createError);
        function renderMatches() {
          const query = input.value.replace(/^\/+|\/+$/g, "");
          const needle = query.toLowerCase();
          const rootName = translation["根目录 /"] || "根目录 /";
          const fromRoot = input.value.startsWith("/");
          const matches = candidates.filter(path => fromRoot
            ? path.toLowerCase().startsWith(needle)
            : (path || rootName).toLowerCase().includes(needle));
          destination = null;
          if (input.value.includes("/")) {
            // Submit the path as written, even when it is outside the sidebar tree.
            // Partial path matches remain available by tapping a suggestion.
            if (eligible(query)) destination = query;
          } else if (query && paths.has(query)) {
            // A bare name can refer to both a top-level album and a nested one.
            const ambiguous = matches.some(path => path !== query && basename(path).toLowerCase() === needle);
            if (eligible(query) && !ambiguous) destination = query;
          } else if (query && matches.length === 1 && basename(matches[0]) === query) {
            // A partial search result must never become an implicit destination.
            destination = matches[0];
          }
          if (canCreate) {
            // A name creates a child here. A path names the parent from the account root.
            const written = input.value.trim();
            const slash = written.lastIndexOf("/");
            const dir = slash < 0 ? S.dir : written.slice(0, slash).replace(/^\/+/, "");
            const name = written.slice(slash + 1);
            const path = dir ? dir + "/" + name : name;
            newAlbum = name && !paths.has(path) && eligible(path)
              ? { dir, name } : null;
            create.hidden = !newAlbum;
            newPathLabel.textContent = newAlbum ? "/" + path : "";
            // The same field can also search for existing albums with names we cannot create.
            const error = newAlbum ? (dir === S.dir ? newFilenameError(name) : filenameError(name)) : "";
            // A bare name can mean either an existing album elsewhere or a new one here.
            if (newAlbum && !error && slash < 0) destination = null;
            create.disabled = !!error;
            createError.textContent = error;
            createError.hidden = !error;
          }
          confirm.disabled = destination === null;
          list.replaceChildren();
          list.scrollTop = 0;
          if (!matches.length) {
            list.append(el("p", "", destination === null ? "未找到匹配的文件夹" : "将使用输入的完整路径"));
            return;
          }
          let offset = 0;
          function appendPage() {
            const chunk = matches.slice(offset, offset + 80);
            for (const path of chunk) {
              const b = btn("", path ? "folder" : "home", () => {
                if (action !== "unzip") return closeForm({ dir: path });
                input.value = "/" + path;
                renderMatches();
                confirm.focus();
              }, "");
              b.append(el("span", path ? "directory-path" : "", path || "根目录 /"));
              list.append(b);
            }
            offset += chunk.length;
            if (offset < matches.length) {
              const more = btn("显示更多文件夹", null, () => {
                const first = offset;
                more.remove();
                appendPage();
                list.children[first].focus();
              }, "");
              list.append(more);
            }
          }
          appendPage();
        }
        input.addEventListener("input", renderMatches);
        function pickerKeydown(e) {
          if (e.isComposing) return;
          if (e.target === input && e.key === "Enter" && action === "unzip") {
            // A typed path needs the same explicit confirmation as a clicked result.
            e.preventDefault();
            if (!e.repeat && destination !== null) confirm.focus();
            return;
          }
          if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
          if (e.target !== input && !(e.target.parentElement === list && e.target.matches("button"))) return;
          if (e.key === "ArrowDown") {
            e.preventDefault();
            const next = e.target === input ? list.querySelector("button") : e.target.nextElementSibling;
            next?.focus();
          } else if (e.key === "ArrowUp" && e.target !== input) {
            e.preventDefault();
            (e.target.previousElementSibling || input).focus();
          }
        }
        input.addEventListener("keydown", pickerKeydown);
        list.addEventListener("keydown", pickerKeydown);
        renderMatches();
        return () => destination === null ? null : { dir: destination };
      },
      { submit, danger: action === "unzip", albumScoped: true },
    ).finally(() => $("dialog-form").removeEventListener("keydown", ignoreHeldEnter));
  }
  async function transfer(action, fs) {
    const target = await chooseDirectory(action, fs);
    if (!target) return;
    if (!targetsStillMatch(fs, S.files))
      return toast(localized("项目已变化，请重新核对后再操作。"), true);
    let dir = target.dir;
    let created;
    try {
      if (target.name) {
        created = await api("new_folder", { items: [{ path: dir, is_dir: true }], name: target.name });
        dir = created.path;
      }
      const options = action === "unzip" ? { dir } : { dir, conflict: "keep_both" };
      await operate(action, fs, options);
    } catch (error) {
      if (!target.name) throw error;
      const prefix = created ? (translation["已新建相册「{album}」"] || "已新建相册「{album}」").replace("{album}", () => dir) + " · " : "";
      toast(prefix + error.message, true);
      if (!created) await refresh();
    }
  }
  async function zipFiles(fs) {
    const archiveName = name => /\.zip$/i.test(name) ? name : name + ".zip";
    const name = await promptText(
      "压缩文件",
      "压缩包名称",
      fs.length === 1 ? fs[0].basename + ".zip" : "archive.zip",
      { submit: "压缩", checkName: value => filenameError(value) || newFilenameError(archiveName(value.trim())), albumScoped: true },
    );
    if (name) await operate("zip", fs, { name: archiveName(name) });
  }
  function triggerDownload(url, name = "") {
    const a = document.createElement("a");
    a.href = url;
    a.download = name;
    document.body.append(a);
    a.click();
    a.remove();
  }
  const preparingZips = new Set();
  function isPreparingZip(files) {
    for (const paths of preparingZips) {
      if (paths.size === files.length && files.every(file => paths.has(file.path))) return true;
    }
    return false;
  }
  function updateZipButton(files) {
    const button = $("selection-download-zip");
    if (!button) return;
    const pending = preparingZips.size > 0 && isPreparingZip(files || selectedFiles());
    if (button.disabled === pending) return;
    button.disabled = pending;
    const label = pending ? "正在准备" : "打包下载";
    button.lastChild.textContent = translation[label] || label;
    button.title = translation[label] || label;
  }
  async function downloadFiles(fs) {
    if (fs.length === 1) {
      triggerDownload(
        downloadURL(fs[0]),
        fs[0].basename + (fs[0].is_dir ? ".zip" : ""),
      );
      return;
    }
    if (!can("mass_download")) throw new Error("此账户未开启批量下载");
    if (fs.length > 1000)
      throw new Error(localized("一次最多打包下载 1000 项。请分批选择，或用「下载当前文件夹」下载整个相册。"));
    if (isPreparingZip(fs)) return;
    const paths = new Set(fs.map(file => file.path));
    preparingZips.add(paths);
    updateZipButton();
    try {
      await prepareZipDownload(fs);
    } finally {
      preparingZips.delete(paths);
      updateZipButton();
    }
  }
  async function prepareZipDownload(fs) {
    const response = await fetch(apiURL("download_selection_zip"), {
      method: "POST",
      credentials: "same-origin",
      headers: { Accept: "application/json" },
      body: new URLSearchParams({
        prepare: "1",
        items: JSON.stringify(fs.map(item)),
        session_token: C.session_token || "",
      }),
    });
    // Older servers return the ZIP itself. Leave large files to the download manager.
    if (!response.headers.get("Content-Type")?.includes("application/json")) {
      await response.body?.cancel();
      throw new Error("无法获取打包下载地址，请刷新页面后重试");
    }
    const { url, error } = await response.json();
    if (!response.ok) throw new Error(error || "打包下载失败");
    if (typeof url !== "string" || !url.startsWith("/api/download_selection_zip?ticket="))
      throw new Error("无法获取打包下载地址，请重试");
    triggerDownload(url);
  }
  function albumURL(dir) {
    const url = new URL("/", location.origin);
    url.searchParams.set("dir", dir);
    return url.href;
  }
  function sharedURL(type, path) {
    const url = new URL("/", location.origin);
    url.searchParams.set(type, [C.photo_share_root, path].filter(Boolean).join("/"));
    return url.href;
  }
  async function sharePhoto(file) {
    pauseSlideshow(S.viewer);
    const signal = S.viewer.metadataController.signal;
    const url = sharedURL("photo", file.path);
    if (navigator.share) {
      try {
        await navigator.share({ title: file.basename, url });
        return;
      } catch (error) {
        if (error.name === "AbortError") return;
      }
    }
    if (!signal.aborted) await copyLinkText(url, "已复制照片链接", "照片链接", 1, signal);
  }
  async function copyLinks(fs) {
    const links = fs
      .map((f) =>
        f.is_dir
          ? sharedURL("album", f.path)
          : apiURL("file", { file: f.path }),
      )
      .join("\n");
    await copyLinkText(links, countLabel("已复制 {n} 个链接", fs.length), "文件链接", fs.length);
  }
  async function copyLinkText(links, message, title, count, signal) {
    try {
      await navigator.clipboard.writeText(links);
      if (!signal?.aborted) toast(message);
    } catch {
      if (signal?.aborted) return;
      const closed = formDialog(
        title,
        (box) => {
          const t = el("textarea");
          t.value = links;
          t.rows = Math.min(10, count + 2);
          t.setAttribute("aria-label", title);
          t.readOnly = true;
          box.append(t);
          setTimeout(() => t.select(), 20);
          return true;
        },
        { submit: "完成" },
      );
      if (!signal) return closed;
      const resolveLinkForm = dialogResolve;
      const dismiss = () => { if (dialogResolve === resolveLinkForm) closeForm(); };
      signal.addEventListener("abort", dismiss, { once: true });
      try { await closed; }
      finally { signal.removeEventListener("abort", dismiss); }
    }
  }
  async function openFile(f, edit = false) {
    stopVideoPreview();
    if (f.is_dir) {
      await navigate(f.path);
      return;
    }
    if (!canPreview(f)) return toast(localized("当前账户不能预览此文件"), true);
    if (
      S.viewer?.dirty &&
      !(await confirmItems(
        "放弃未保存的修改",
        [S.viewer.file],
        "当前文本有未保存的修改。继续打开另一个文件？",
        "放弃修改",
      ))
    )
      return;
    const order = S.visible.filter(canPreview);
    if (!order.some((x) => x.path === f.path)) order.push(f);
    if (!S.viewer)
      S.viewer = {
        file: f,
        directoryURL: new URLSearchParams(location.search).has("photo") ? albumURL(S.dir) : location.href,
        order,
        index: 0,
        zoom: 1,
        rotate: 0,
        x: 0,
        y: 0,
        dirty: false,
        slide: null,
        panorama: null,
      };
    S.viewer.order = order;
    S.viewer.index = order.findIndex((x) => x.path === f.path);
    const keyboardOpen = document.activeElement?.matches(":is(.file-card, .file-menu-button):focus-visible");
    if (!$("viewer").open) {
      $("viewer-info").hidden = true;
      $("viewer").showModal();
      if (kind(f) === "image") $("viewer").focus({ preventScroll: true });
    }
    await renderViewer(f, edit);
    if (keyboardOpen && S.viewer?.file === f)
      $("viewer-stage").querySelector("video, audio")?.focus({ preventScroll: true });
  }
  function videoSpeedControl(media, signal) {
    const select = el("select", "video-speed");
    select.title = "播放速度";
    select.setAttribute("aria-label", select.title);
    for (const rate of [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2])
      select.add(new Option(rate + "×", String(rate)));
    const key = "videoSpeed." + C.upload_scope;
    const saved = Number(storage.get(key, "1"));
    // Loading a new source resets playbackRate to defaultPlaybackRate.
    if (Number.isFinite(saved) && saved > 0) {
      try {
        media.playbackRate = saved;
        media.defaultPlaybackRate = saved;
      } catch {}
    }
    function sync() {
      const rate = media.playbackRate;
      if (rate <= 0 || !Number.isFinite(rate)) return;
      select.value = String(rate);
      if (!select.value) {
        // The native player can offer rates outside the Gallery menu.
        select.add(new Option(rate + "×", String(rate)));
        select.value = String(rate);
      }
      storage.set(key, String(rate));
    }
    sync();
    select.addEventListener("change", () => {
      try { media.playbackRate = Number(select.value); }
      catch { toast("当前浏览器不支持这个播放速度", true); }
      sync();
    });
    media.addEventListener("ratechange", sync, { signal });
    media.addEventListener("error", () => select.remove(), { once: true, signal });
    return select;
  }
  // Keep the original session key when sharing the player's sound settings with audio.
  const mediaSoundKey = "gallery.videoSound." + C.upload_scope;
  let mediaSound;
  try { mediaSound = JSON.parse(sessionStorage.getItem(mediaSoundKey)); } catch {}
  function rememberMediaSound(media, signal) {
    if (mediaSound) {
      media.muted = mediaSound.muted === true;
      const volume = mediaSound.volume;
      if (Number.isFinite(volume) && volume >= 0 && volume <= 1 && media.volume !== volume) {
        // Mobile browsers can reserve volume control for the device buttons.
        try { media.volume = volume; } catch {}
      }
    }
    const save = () => {
      if (mediaSound?.muted === media.muted && mediaSound.volume === media.volume) return;
      mediaSound = { muted: media.muted, volume: media.volume };
      try { sessionStorage.setItem(mediaSoundKey, JSON.stringify(mediaSound)); } catch {}
    };
    media.addEventListener("volumechange", save, { signal });
    signal.addEventListener("abort", save, { once: true });
  }
  function rememberVideoPosition(media, file, signal) {
    const key = "gallery.videoPosition." + C.upload_scope + "." + file.path;
    media.addEventListener("loadedmetadata", () => {
      try {
        const saved = JSON.parse(sessionStorage.getItem(key));
        if (saved && saved.mtime === file.mtime && saved.size === file.filesize && saved.version === file.entry_version &&
            Number.isFinite(media.duration) && Number.isFinite(saved.time) &&
            saved.time > 0 && saved.time < media.duration)
          media.currentTime = saved.time;
      } catch {}
    }, { once: true, signal });
    function save() {
      if (media.readyState < 1 || !Number.isFinite(media.duration)) return;
      try {
        if (media.ended || media.currentTime <= 0 || media.currentTime >= media.duration)
          sessionStorage.removeItem(key);
        else
          sessionStorage.setItem(key, JSON.stringify({ time: media.currentTime, mtime: file.mtime, size: file.filesize, version: file.entry_version }));
      } catch {}
    }
    for (const event of ["seeked", "pause", "ended"])
      media.addEventListener(event, save, { signal });
    // A phone can unload a background tab before another playback event is delivered.
    document.addEventListener("visibilitychange", () => { if (document.hidden) save(); }, { signal });
    window.addEventListener("pagehide", save, { signal });
    signal.addEventListener("abort", save, { once: true });
  }
  function destroyMedia() {
    const v = S.viewer;
    if (!v) return;
    v.request = null;
    v.metadataController?.abort();
    v.metadataController = null;
    v.panorama?.close();
    v.panorama = null;
    $("viewer-stage")
      .querySelectorAll("video,audio")
      .forEach((m) => {
        m.pause();
        m.removeAttribute("src");
        m.load();
      });
    $("viewer-stage").replaceChildren();
    $("viewer-notices").replaceChildren();
  }
  const touchViewerLayout = window.matchMedia("(max-width: 800px), (pointer: coarse)");
  function placeViewerControls() {
    const stage = $("viewer-stage"), footer = $("viewer-status").parentElement;
    const prev = $("viewer-prev"), select = $("viewer-select"), next = $("viewer-next");
    if (touchViewerLayout.matches && prev.parentElement !== footer) {
      footer.prepend(prev);
      footer.append(select, next);
    } else if (!touchViewerLayout.matches && prev.parentElement === footer) {
      stage.before(prev);
      stage.after(select, next);
    }
  }
  touchViewerLayout.addEventListener("change", placeViewerControls);
  function updateViewerSelection() {
    const file = S.viewer?.file;
    const button = $("viewer-select");
    button.hidden = !file || kind(file) !== "image";
    if (button.hidden) return;
    button.disabled = !S.files.some((item) => item.path === file.path);
    const selected = S.selected.has(file.path);
    const label = selected ? "取消选择照片" : "选择照片";
    button.setAttribute("aria-pressed", String(selected));
    button.setAttribute("aria-label", label);
    button.title = label;
    $("viewer-select-label").textContent = selected ? "已选" : "选择";
  }
  function photoPlaceholder(file) {
    const job = thumbnailJobs.get(S.cards.get(file.path));
    // A custom cover may depict something else. Only reuse this photo's decoded pixels.
    if (job?.file === file && job.status === "ready" && !job.img.hidden &&
        !file.preview && !file.custom_preview && !C.custom_previews?.[file.ext]) {
      const source = job.img;
      const canvas = el("canvas", "photo-placeholder");
      const scale = Math.min(1, 1024 / Math.max(source.naturalWidth, source.naturalHeight));
      canvas.width = Math.max(1, Math.round(source.naturalWidth * scale));
      canvas.height = Math.max(1, Math.round(source.naturalHeight * scale));
      const ctx = canvas.getContext("2d");
      if (ctx) {
        // The card may leave the viewport and revoke its blob while the large image loads.
        ctx.drawImage(source, 0, 0, canvas.width, canvas.height);
        canvas.setAttribute("aria-hidden", "true");
        return canvas;
      }
    }
    return el("span", "viewer-loading", "正在加载照片…");
  }
  function refreshViewedPhoto() {
    const viewed = S.viewer?.file;
    if (!viewed || S.viewer.closing || kind(viewed) !== "image") return;
    const current = S.files.find(file => file.path === viewed.path);
    if (!current || kind(current) !== "image") {
      run(closeViewer);
    } else if (!current.image_version || current.image_version !== viewed.image_version) {
      run(() => renderViewer(current, false, current.image_version ? "auto" : "retry"));
    }
  }
  function viewerPosition(v) {
    return v.index + 1 + " / " + v.order.length + (S.loading ? " · " + localized("读取中") : "");
  }
  async function renderViewer(f, edit = false, mode = "auto") {
    const v = S.viewer;
    if (!v) return;
    destroyMedia();
    v.file = f;
    placeViewerControls();
    updateViewerSelection();
    // One history entry per open viewer, including after flipping through an album.
    v.historyEntry = { dir: S.dir, preview: f.path, edit, visit: directoryVisit, view: currentDirectoryView() };
    const viewerURL = kind(f) === "image" ? sharedURL("photo", f.path) : v.directoryURL;
    if (history.state?.preview) history.replaceState(v.historyEntry, "", viewerURL);
    else history.pushState(v.historyEntry, "", viewerURL);
    v.zoom = 1;
    v.rotate = 0;
    v.x = 0;
    v.y = 0;
    v.dirty = false;
    v.textDocument = null;
    const request = Symbol();
    v.request = request;
    const stage = $("viewer-stage");
    $("viewer-title").textContent = f.basename;
    $("viewer-position").textContent = viewerPosition(v);
    $("viewer-prev").hidden = v.order.length < 2;
    $("viewer-next").hidden = v.order.length < 2;
    $("viewer-status").textContent =
      bytes(f.filesize) + " · " + date(f.mtime, true);
    $("viewer-tools").replaceChildren();
    const tools = $("viewer-tools");
    const controller = v.metadataController = new AbortController();
    // An explicit retry must also recover from a cached, incomplete response.
    const retryQuery = mode !== "auto" ? { retry: Date.now() } : {};
    const k = kind(f),
      isImage = k === "image",
      isText = k === "code" || edit;
    if (!isImage && v.slide) stopSlideshow(v);
    const common = () => {
      if (isImage)
        tools.append(ibtn("share", "分享这张照片", () => sharePhoto(f)));
      if (can("download"))
        tools.append(ibtn("download", "下载", () => downloadFiles([f])));
      const panel = $("viewer-info");
      const info = ibtn("info", "文件信息", () => {
        if (panel.hidden) pauseSlideshow(v);
        panel.hidden = !panel.hidden;
        info.setAttribute("aria-expanded", String(!panel.hidden));
      });
      info.setAttribute("aria-controls", panel.id);
      info.setAttribute("aria-expanded", String(!panel.hidden));
      tools.append(info);
    };
    renderMetadata(f);
    if (isImage) {
      const img = document.createElement("img");
      img.alt = f.basename;
      img.draggable = false;
      const ext = (f.ext || "").toLowerCase();
      const needsConversion = [
        "heic",
        "heif",
        "tif",
        "tiff",
        "psd",
        "jp2",
        "jxl",
        "raw",
        "dng",
        "cr2",
        "nef",
      ].includes(ext);
      const smallSize = C.image_resize_dimensions_retina || C.image_resize_dimensions || 480;
      const viewerSize = C.image_resize_dimensions_viewer || 2048;
      const photoURL = size => versionedPhotoURL(f, size ? { ...retryQuery, resize: size, convert: 1 } : retryQuery);
      const sizes = [];
      const convert = needsConversion && mode !== "original" &&
        C.load_images !== false && C.image_resize_enabled !== false;
      const nativeFallback = convert && ["heic", "heif", "tif", "tiff", "jxl", "jp2"].includes(ext);
      const largeOriginal = C.load_images_max_filesize > 0 && f.filesize > C.load_images_max_filesize;
      if (convert) {
        sizes.push(viewerSize);
        if (viewerSize > smallSize) sizes.push(smallSize);
      }
      // Use the album's size limit before fetching a full original automatically.
      if (!convert || (nativeFallback && !largeOriginal)) sizes.push(0);
      const placeholder = photoPlaceholder(f);
      // Give the photo its own loading document so removing it cancels a slow
      // WebKit transfer without stopping the album's other requests.
      const loader = document.createElement("iframe");
      loader.hidden = true;
      stage.append(loader, placeholder);
      function loadNextPhotoSize() {
        loader.contentDocument?.adoptNode(img);
        img.src = photoURL(sizes.shift());
        // Move the same image back immediately; waiting for load can fetch it twice.
        placeholder.after(img);
      }
      img.classList.add("photo-pending");
      img.addEventListener("load", () => {
        loader.remove();
        placeholder.remove();
        img.classList.remove("photo-pending");
        if (v.slide) startSlideshowTimer(v);
      }, { once: true, signal: controller.signal });
      img.addEventListener("error", () => {
        if (sizes.length) {
          loadNextPhotoSize();
          return;
        }
        zoom.disabled = rotate.disabled = true;
        const reopen = mode => {
          if (controller.signal.aborted) return;
          pauseSlideshow(v);
          // The source may have been replaced since the failed request. Keep
          // the directory snapshot intact while re-reading this photo's details.
          return renderViewer({ ...f, image: null, panorama_resized: null, metadataLoaded: false }, false, mode);
        };
        const offerOriginal = nativeFallback && largeOriginal;
        const box = showUnsupported(f, offerOriginal ? "预览生成失败，可以试试原图。" : "这张照片加载失败了。", () => reopen("retry"));
        if (offerOriginal)
          box.querySelector("button").after(btn("查看原图", "image", () => reopen("original")));
        if (v.slide) startSlideshowTimer(v);
      }, { signal: controller.signal });
      // A retry can follow a file replacement. Give the refreshed details a
      // short head start so the retry normally downloads the right version once.
      // A slow metadata request must never block viewing the photo.
      let retryTimer = null;
      function startPhoto() {
        clearTimeout(retryTimer);
        retryTimer = null;
        loadNextPhotoSize();
        if (v.zoom !== 1 || v.rotate) transformImage();
      }
      controller.signal.addEventListener("abort", () => {
        clearTimeout(retryTimer);
        loader.remove();
        if (!img.complete) img.removeAttribute("src");
      }, { once: true });
      if (mode === "auto" || f.metadataLoaded) startPhoto();
      else retryTimer = setTimeout(startPhoto, 250);
      const slideshow = btn("", null, toggleSlideshow, "icon-button");
      slideshow.id = "viewer-slideshow";
      const rotate = ibtn("rotate", "顺时针旋转", () => {
        // Keep CSS interpolating clockwise through 270° → 360°.
        v.rotate += 90;
        transformImage();
      });
      const zoom = ibtn("zoom", "缩放 / 还原", () => {
        if (v.panorama) return v.panorama.toggleZoom();
        v.zoom = v.zoom === 1 ? 2 : 1;
        v.x = v.y = 0;
        transformImage();
      });
      tools.append(zoom, rotate, slideshow);
      updateSlideshowButton(v);
      common();
      bindPhotoGestures(stage, img, v, controller.signal);
      if (Array.isArray(C.watermark_files) && C.watermark_files.length) {
        const watermark = document.createElement("img");
        watermark.src = C.watermark_files[0];
        watermark.alt = "";
        watermark.className = "watermark";
        stage.append(watermark);
      }

      // The photo and its controls are usable while optional EXIF data loads.
      if (!f.metadataLoaded) {
        const metadata = await api("file_metadata", { file: f.path }, "POST", false, controller.signal)
          .catch(() => null);
        if (controller.signal.aborted) return;
        if (metadata) {
          const replaced = metadata.image_version
            ? metadata.image_version !== f.image_version
            : (metadata.filesize != null && metadata.filesize !== f.filesize) ||
              (metadata.mtime != null && metadata.mtime !== f.mtime);
          if (replaced) {
            // A retry can learn about a replacement before its new listing arrives.
            if (S.selected.has(f.path) && S.selected.get(f.path) !== metadata.image_version) {
              unselectPaths(new Set([f.path]));
              updateSelection();
            }
            // A listing already in flight can predate the replacement. Start
            // a fresh one and let refreshViewedPhoto reopen any image requested
            // with the old version, including a retry that beat its details.
            S.directoryCache.delete(S.dir);
            run(reloadCurrentDirectory);
            if (retryTimer === null) return;
          }
          for (const key of ["image", "mime", "panorama_resized", "filesize", "mtime", "image_version"]) {
            if (metadata[key] !== undefined) f[key] = metadata[key];
          }
          f.metadataLoaded = true;
          renderMetadata(f);
          if (replaced && v.zoom === 1 && v.rotate % 360 === 0)
            $("viewer-status").textContent = bytes(f.filesize) + " · " + date(f.mtime, true);
        }
        if (retryTimer !== null) startPhoto();
      }
      if (stage.contains(img) && f.image?.width >= 2048 && Math.abs(f.image.width / f.image.height - 2) < 0.02) {
        const pano = btn("360°", null, () => {
          togglePanorama(img);
          const active = !!v.panorama;
          rotate.disabled = active;
          pano.setAttribute("aria-pressed", String(active));
          pano.title = active ? "返回平面照片" : "环视全景";
          pano.setAttribute("aria-label", pano.title);
        }, "text-button");
        pano.setAttribute("aria-pressed", "false");
        pano.title = "环视全景";
        pano.setAttribute("aria-label", pano.title);
        if (img.complete && img.naturalWidth) tools.append(pano);
        else img.addEventListener("load", () => tools.append(pano), { once: true, signal: controller.signal });
      }
    } else if (
      k === "video" ||
      k === "audio" ||
      (f.url &&
        /\.(mp4|webm|m4v|mov|m3u8|mp3|ogg|m4a|wav)(?:[?#]|$)/i.test(f.url))
    ) {
      const audio =
        k === "audio" ||
        (f.url && /\.(mp3|ogg|m4a|wav)(?:[?#]|$)/i.test(f.url));
      const media = document.createElement(audio ? "audio" : "video");
      media.controls = true;
      media.preload = "metadata";
      rememberMediaSound(media, controller.signal);
      if (!audio) {
        media.setAttribute("playsinline", "");
        const cover = thumbnailJobs.get(S.cards.get(f.path));
        if (cover?.file === f && cover.status === "ready" && !cover.img.hidden &&
            !f.url && !f.preview && !f.custom_preview && !C.custom_previews?.[f.ext]) {
          media.poster = cover.img.currentSrc;
          media.addEventListener("loadeddata", () => media.removeAttribute("poster"), { once: true, signal: controller.signal });
        }
        const status = $("viewer-status"), details = status.textContent;
        status.textContent = "正在加载视频…";
        const reload = ibtn("refresh", "重新加载视频", () => {
          const time = media.currentTime;
          media.addEventListener("loadedmetadata", () => {
            if (time > 0 && time < media.duration) media.currentTime = time;
          }, { once: true, signal: controller.signal });
          media.defaultPlaybackRate = media.playbackRate;
          reload.hidden = true;
          status.textContent = "正在加载视频…";
          media.src = f.url || versionedVideoURL(f, { retry: Date.now() });
          return media.play();
        });
        reload.hidden = true;
        tools.append(reload);
        let stalledAt;
        const updateVideoStatus = (event) => {
          // WebKit can stop advancing while it still reports buffered frames.
          const time = media.currentTime;
          if (event.type === "stalled") stalledAt = time;
          if (event.type === "timeupdate" && (stalledAt === undefined || stalledAt === time)) return;
          if (time !== stalledAt) stalledAt = undefined;
          if (media.readyState < media.HAVE_METADATA) return;
          if (!media.paused && (media.readyState < media.HAVE_FUTURE_DATA ||
              (stalledAt !== undefined && media.readyState < media.HAVE_ENOUGH_DATA))) {
            status.textContent = "正在缓冲视频…";
            reload.hidden = false;
          } else {
            reload.hidden = true;
            status.textContent = media.videoWidth ? details : "当前仅可播放音频";
          }
        };
        for (const event of ["loadedmetadata", "resize", "waiting", "stalled", "timeupdate", "canplay", "playing", "pause"])
          media.addEventListener(event, updateVideoStatus, { signal: controller.signal });
        media.addEventListener("error", () => {
          reload.remove();
          status.textContent = details;
        }, { once: true, signal: controller.signal });
        tools.append(videoSpeedControl(media, controller.signal));
        if (!f.url) rememberVideoPosition(media, f, controller.signal);
      }
      media.src = f.url || (audio ? fileURL(f, retryQuery) : versionedVideoURL(f, retryQuery));
      media.addEventListener("error", () => {
        if (v.request === request)
          showUnsupported(
            f,
            audio ? "音频未能加载或播放。" : "视频未能加载或播放。",
            () => { if (!controller.signal.aborted) return renderViewer(f, false, "retry"); },
            audio ? "重新加载音频" : "重新加载视频",
          );
      }, { signal: controller.signal });
      stage.append(media);
      common();
    } else if (f.ext === "pdf") {
      const iframe = document.createElement("iframe");
      iframe.src = fileURL(f);
      iframe.title = f.basename;
      stage.append(iframe);
      common();
    } else if (isText) {
      stage.append(el("span", "viewer-loading", "正在读取文本…"));
      common();
      const focusBeforeLoad = document.activeElement;
      let loaded;
      try {
        loaded = await api("load_text_file", { file: f.path }, "POST", true, controller.signal);
      } catch (error) {
        if (S.viewer && v.request === request)
          showUnsupported(f, error.status === 422
            ? "文件不是有效的 UTF-8 编码，已禁止在线编辑。请下载原文件后转换编码。"
            : error.message || "无法读取文本文件");
        return;
      }
      if (!S.viewer || v.request !== request) return;
      stage.replaceChildren();
      const source = v.textDocument = textDocument(loaded.text, loaded.version);
      const editor = el("textarea", "text-editor");
      editor.value = source.value;
      editor.spellcheck = false;
      editor.readOnly = !can("text_edit");
      editor.setAttribute("aria-label", "文本内容");
      editor.addEventListener("input", () => {
        v.dirty = true;
        $("viewer-status").textContent = editorDirtyStatus(v);
      });
      editor.addEventListener("keydown", (e) => {
        if (e.key === "Tab" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey && !editor.readOnly) {
          const caret = editor.selectionStart;
          if (caret !== editor.selectionEnd) return;
          e.preventDefault();
          editor.setRangeText("  ", caret, caret, "end");
          editor.dispatchEvent(new Event("input"));
        }
      });
      stage.append(editor);
      if (source.mixed) $("viewer-status").textContent = "混合换行 · 修改后保存将统一为 LF；未修改时保留原文";
      if (can("text_edit")) {
        const save = ibtn("save", "保存文本", saveEditor);
        save.classList.add("editor-save");
        tools.prepend(save);
        if (edit && document.activeElement === focusBeforeLoad)
          editor.focus({ preventScroll: true });
      }
    } else {
      showUnsupported(
        f,
        f.url ? "这个快捷方式指向一个外部地址。" : "此文件暂不支持在线预览。",
      );
      common();
    }
  }
  function wheelZoom(value, increase, fit) {
    const next = increase ? value * 1.1 : value / 1.1;
    // Both double-click and the toolbar recognize an exact fit after round trips.
    return Math.abs(next - fit) < 1e-12 ? fit : next;
  }
  function bindPhotoGestures(stage, img, v, signal) {
    const pointers = new Map();
    let start, lastTap, pointerType, usedMultipleFingers = false;
    function zoomAt(e, zoom) {
      const rect = stage.getBoundingClientRect();
      const dx = e.clientX - rect.left - rect.width / 2;
      const dy = e.clientY - rect.top - rect.height / 2;
      const factor = zoom / v.zoom;
      v.x = zoom <= 1 ? 0 : dx + (v.x - dx) * factor;
      v.y = zoom <= 1 ? 0 : dy + (v.y - dy) * factor;
      v.zoom = zoom;
      transformImage();
    }
    img.addEventListener("dblclick", e => {
      // Touch double taps are handled below, including on browsers that also emit dblclick.
      if (pointerType !== "touch") zoomAt(e, v.zoom === 1 ? 2 : 1);
    }, { signal });
    img.addEventListener("wheel", e => {
      e.preventDefault();
      if (e.deltaY) zoomAt(e, Math.max(0.25, Math.min(8, wheelZoom(v.zoom, e.deltaY < 0, 1))));
    }, { passive: false, signal });
    const bounds = new ResizeObserver(() => {
      if (!v.panorama && (v.x || v.y)) positionPhoto(stage, img, v);
    });
    bounds.observe(stage);
    bounds.observe(img);
    signal.addEventListener("abort", () => {
      bounds.disconnect();
      stage.classList.remove("photo-gesture");
    }, { once: true });
    // Chromium can consume the next toolbar tap to stop a native fling.
    // The panorama canvas handles gestures with its own pointer map.
    stage.addEventListener("touchmove", e => {
      if (e.cancelable && (pointers.size || v.panorama)) e.preventDefault();
    }, { passive: false, signal });
    function pinchGeometry(a, b) {
      return {
        x: (a.clientX + b.clientX) / 2,
        y: (a.clientY + b.clientY) / 2,
        distance: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY),
      };
    }
    function anchorGesture() {
      stage.classList.toggle("photo-gesture", pointers.size > 0);
      start = null;
      if (!pointers.size) {
        usedMultipleFingers = false;
        return;
      }
      const [a, b] = pointers.values();
      if (!b) {
        start = { x: a.clientX, y: a.clientY, imageX: v.x, imageY: v.y, zoom: v.zoom };
        return;
      }
      usedMultipleFingers = true;
      if (pointers.size !== 2) return;
      const center = img.getBoundingClientRect();
      const pinch = pinchGeometry(a, b);
      start = { ...pinch, imageX: v.x, imageY: v.y, zoom: v.zoom,
        offsetX: pinch.x - (center.left + center.width / 2),
        offsetY: pinch.y - (center.top + center.height / 2) };
    }
    stage.addEventListener("pointerdown", (e) => {
      if (v.panorama || e.button !== 0 || e.target.closest("button,a")) return;
      pointerType = e.pointerType;
      if (e.pointerType !== "touch" && (pointers.size || v.zoom <= 1 || e.target !== img)) return;
      if (pointers.size && pointers.values().next().value.pointerType !== e.pointerType) return;
      pointers.set(e.pointerId, e);
      if (pointers.size === 2 || v.zoom > 1) pauseSlideshow(v);
      // A failed request can remove the image before the finger lifts.
      (e.pointerType === "touch" ? stage : e.target).setPointerCapture(e.pointerId);
      anchorGesture();
      if (pointers.size === 1 && e.pointerType === "touch" && e.target === img) start.tapTime = e.timeStamp;
      else lastTap = null;
    }, { signal });
    stage.addEventListener("pointermove", (e) => {
      if (!pointers.has(e.pointerId) || v.panorama || !stage.contains(img)) return;
      pointers.set(e.pointerId, e);
      if (!start) return;
      if (start.tapTime != null && Math.hypot(e.clientX - start.x, e.clientY - start.y) > 12) start.tapTime = null;
      if (pointers.size === 2) {
        const pinch = pinchGeometry(...pointers.values());
        v.zoom = Math.max(1, Math.min(8, start.zoom * pinch.distance / Math.max(1, start.distance)));
        // Keep the same point of the rotated image between the two fingers.
        const factor = v.zoom / start.zoom;
        v.x = v.zoom === 1 ? 0 : start.imageX + pinch.x - start.x + (1 - factor) * start.offsetX;
        v.y = v.zoom === 1 ? 0 : start.imageY + pinch.y - start.y + (1 - factor) * start.offsetY;
      } else {
        if (v.zoom <= 1) return;
        v.x = start.imageX + e.clientX - start.x;
        v.y = start.imageY + e.clientY - start.y;
      }
      transformImage();
    }, { signal });
    function finish(e) {
      if (!pointers.delete(e.pointerId)) return;
      if (e.type === "pointerup" && !usedMultipleFingers && start?.tapTime != null &&
          e.timeStamp - start.tapTime <= 350 && Math.hypot(e.clientX - start.x, e.clientY - start.y) <= 12) {
        if (lastTap && e.timeStamp - lastTap.time <= 350 &&
            Math.hypot(e.clientX - lastTap.x, e.clientY - lastTap.y) <= 24) {
          lastTap = null;
          zoomAt(e, v.zoom === 1 ? 2 : 1);
        } else {
          lastTap = { time: e.timeStamp, x: e.clientX, y: e.clientY };
        }
      } else lastTap = null;
      if (e.type === "pointerup" && e.pointerType === "touch" && !usedMultipleFingers &&
          !v.panorama && start && (!stage.contains(img) || (start.zoom === 1 && v.zoom === 1)) && v.order.length > 1) {
        const dx = e.clientX - start.x, dy = e.clientY - start.y;
        if (Math.abs(dx) >= 48 && Math.abs(dx) > Math.abs(dy) * 1.5)
          run(() => stepViewer(dx < 0 ? 1 : -1));
      }
      anchorGesture();
    }
    for (const event of ["pointerup", "lostpointercapture", "pointercancel"])
      stage.addEventListener(event, finish, { signal });
  }
  function positionPhoto(stage, img, v) {
    const turned = v.rotate % 180 !== 0;
    img.classList.toggle("quarter-turn", turned);
    if (v.x || v.y) {
      // A large photo can pan up to either edge. A smaller one can move within the stage.
      const width = turned ? img.clientHeight : img.clientWidth;
      const height = turned ? img.clientWidth : img.clientHeight;
      const maxX = Math.abs(width * v.zoom - stage.clientWidth) / 2;
      const maxY = Math.abs(height * v.zoom - stage.clientHeight) / 2;
      v.x = v.zoom <= 1 ? 0 : Math.max(-maxX, Math.min(maxX, v.x));
      v.y = v.zoom <= 1 ? 0 : Math.max(-maxY, Math.min(maxY, v.y));
    }
    img.style.transform = `translate(${v.x}px,${v.y}px) rotate(${v.rotate}deg) scale(${v.zoom})`;
    const placeholder = stage.querySelector(".photo-placeholder");
    if (placeholder) placeholder.style.transform = img.style.transform;
  }
  function transformImage() {
    const v = S.viewer, stage = $("viewer-stage"), img = stage.querySelector("img:not(.watermark)");
    if (!v || !img) return;
    pauseSlideshow(v);
    positionPhoto(stage, img, v);
    img.classList.toggle("zoomed", v.zoom > 1);
    $("viewer-status").textContent =
      Math.round(v.zoom * 100) +
      "% · " +
      (v.rotate % 360) +
      "° · " +
      bytes(v.file.filesize);
  }
  function showUnsupported(f, message, retry, retryLabel = "重新加载照片") {
    const stage = $("viewer-stage");
    stage.replaceChildren();
    const box = el("div", kind(f) === "image" ? "unsupported photo-error" : "unsupported");
    box.append(icon(kind(f)), el("p", "", message));
    if (retry) box.append(btn(retryLabel, "refresh", retry, "button primary"));
    if (f.url) {
      try {
        const u = new URL(f.url);
        if (["http:", "https:"].includes(u.protocol)) {
          const a = el("a", "button", "打开外部链接");
          a.href = u.href;
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          box.append(a);
        }
      } catch {}
    }
    if (can("download"))
      box.append(btn("下载原文件", "download", () => downloadFiles([f])));
    stage.append(box);
    return box;
  }
  function renderMetadata(f) {
    const panel = $("viewer-info");
    panel.replaceChildren();
    const section = (title, values, label = key => key) => {
      if (!values || !Object.keys(values).length) return;
      panel.append(el("h3", "", localized(title)));
      const dl = el("dl");
      Object.entries(values).forEach(([key, val]) => {
        const dt = el("dt", "", label(key)),
          dd = el("dd");
        if (
          key === "gps" &&
          Array.isArray(val) &&
          val.length === 2 &&
          val.every((n) => Number.isFinite(Number(n)))
        ) {
          const a = el(
            "a",
            "",
            val.map((n) => Number(n).toFixed(6)).join(", "),
          );
          a.href =
            "https://www.openstreetmap.org/?mlat=" +
            encodeURIComponent(val[0]) +
            "&mlon=" +
            encodeURIComponent(val[1]) +
            "#map=15/" +
            encodeURIComponent(val[0]) +
            "/" +
            encodeURIComponent(val[1]);
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          dd.append(a);
        } else
          dd.textContent =
            typeof val === "object"
              ? JSON.stringify(val, null, 2)
              : String(val);
        dl.append(dt, dd);
      });
      panel.append(dl);
    };
    section("文件信息", {
      名称: f.basename,
      位置: f.path,
      大小: bytes(f.filesize),
      修改时间: date(f.mtime, true),
      类型: f.mime || f.ext || "—",
      ...(f.image ? { 尺寸: f.image.width + " × " + f.image.height } : {}),
    }, localized);
    section("拍摄信息 / EXIF", f.image?.exif);
    section("图片说明 / IPTC", f.image?.iptc);
  }
  // Keep writes to the same file in the order the user requested them, even
  // when an earlier editor was closed or a response arrives slowly.
  const editorSaves = new Map();
  function textDocument(text, version) {
    const bom = text.startsWith("\ufeff") ? "\ufeff" : "";
    const content = text.slice(bom.length);
    let newline = "", mixed = false;
    for (let i = 0; i < content.length; i++) {
      let ending = content[i];
      if (ending !== "\r" && ending !== "\n") continue;
      if (ending === "\r" && content[i + 1] === "\n") { ending = "\r\n"; i++; }
      if (newline && newline !== ending) { mixed = true; break; }
      newline = ending;
    }
    return {text, version, bom, value: content.replace(/\r\n|\r/g, "\n"),
      newline: !mixed && newline ? newline : "\n", mixed};
  }
  function editorDirtyStatus(v) {
    return v.textDocument?.mixed
      ? "有未保存的修改 · 保存将统一混合换行为 LF · Ctrl / ⌘ + S 保存"
      : "有未保存的修改 · Ctrl / ⌘ + S 保存";
  }
  async function saveEditor() {
    const v = S.viewer,
      editor = $("viewer-stage").querySelector(".text-editor");
    if (!v || !editor || editor.readOnly || !v.textDocument || !can("text_edit")) return;
    if (pathChangePending(v.file.path)) return toast(localized("文件操作正在进行，请稍后保存。"));
    const target = item(v.file), value = editor.value, request = v.request;
    const source = v.textDocument;
    // textarea normalizes every CRLF and CR to LF. A no-op save retains the
    // exact source; edited text retains its BOM and uniform newline style.
    // Mixed line endings are explicitly described as normalized in the UI.
    const text = value === source.value ? source.text
      : source.bom + value.replace(/\n/g, source.newline);
    const previous = editorSaves.get(target.path) || Promise.resolve();
    const saving = previous.catch(() => {}).then(result =>
      api("text_edit", { items: [target], text, text_version: result?.text_version || source.version }),
    );
    editorSaves.set(target.path, saving);
    let result;
    try {
      result = await saving;
    } catch (error) {
      if (error.code !== "text_changed") throw error;
      S.directoryCache.clear();
      S.directoryDirty = true;
      if (S.viewer === v && v.request === request) {
        const message = localized("文件已在别处修改。请复制草稿后重新打开文件。");
        $("viewer-status").textContent = message;
        const copy = localized("复制草稿");
        toast(message, true, btn(copy, null, () =>
          copyLinkText(editor.value, localized("已复制草稿"), copy, 6, v.metadataController.signal), "toast-link"));
      }
      return;
    } finally {
      if (editorSaves.get(target.path) === saving) editorSaves.delete(target.path);
    }
    S.directoryCache.clear();
    S.directoryDirty = true;
    // An atomic save replaces the file. Carry a pick forward only from the
    // exact version the server edited, never from a namesake.
    if (result.previous_version && result.version && S.selected.get(target.path) === result.previous_version) {
      S.selected.set(target.path, result.version);
      savePicks();
    }
    // A save confirms only the submitted snapshot. Do not clear newer edits
    // or replace another file's status when its predecessor finishes saving.
    if (S.viewer === v && v.request === request &&
        $("viewer-stage").querySelector(".text-editor") === editor) {
      v.textDocument = textDocument(text, result.text_version || "");
      v.dirty = editor.value !== value || editorSaves.has(target.path);
      $("viewer-status").textContent = v.dirty
        ? editorDirtyStatus(v)
        : localized("已保存 · {time}").replace("{time}", new Date().toLocaleTimeString(language === "en" ? "en" : undefined));
      if (!v.dirty) toast("文本已保存");
    }
  }
  async function stepViewer(delta) {
    const v = S.viewer;
    if (!v || v.order.length < 2) return;
    if (
      v.dirty &&
      !(await confirmItems(
        "放弃未保存的修改",
        [v.file],
        "继续浏览会放弃当前文本的修改。",
        "放弃修改",
      ))
    )
      return;
    v.index = (v.index + delta + v.order.length) % v.order.length;
    await renderViewer(v.order[v.index]);
  }
  function nextSlideOffset(v) {
    for (let offset = 1; offset < v.order.length; offset++) {
      if (kind(v.order[(v.index + offset) % v.order.length]) === "image") return offset;
    }
    return 0;
  }
  function stopSlideshow(v) {
    clearInterval(v.slide);
    v.slide = null;
  }
  function startSlideshowTimer(v) {
    clearInterval(v.slide);
    const stage = $("viewer-stage");
    v.slide = setInterval(() => {
      if (document.hidden || stage.classList.contains("photo-gesture") || stage.querySelector(".photo-pending")) return;
      const offset = nextSlideOffset(v);
      if (offset) run(() => stepViewer(offset));
    }, Math.max(2, Number(C.slideshow_interval) || 5) * 1000);
  }
  function pauseSlideshow(v) {
    if (!v?.slide) return;
    stopSlideshow(v);
    updateSlideshowButton(v);
  }
  function updateSlideshowButton(v) {
    const button = $("viewer-slideshow");
    if (!button) return;
    button.disabled = !nextSlideOffset(v);
    if (button.disabled && v.slide) stopSlideshow(v);
    const name = v.slide ? "pause" : "play";
    if (button.dataset.icon === name) return;
    button.dataset.icon = name;
    button.title = v.slide ? "暂停幻灯片" : "播放幻灯片";
    button.setAttribute("aria-label", button.title);
    button.replaceChildren(icon(name));
  }
  function toggleSlideshow() {
    const v = S.viewer;
    if (!v || !$("viewer-slideshow") || $("viewer-slideshow").disabled) return;
    if (v.slide) {
      stopSlideshow(v);
      toast("幻灯片已暂停");
    } else {
      startSlideshowTimer(v);
      toast("幻灯片开始，按空格暂停");
    }
    updateSlideshowButton(v);
  }
  async function confirmViewerClose(v) {
    if (!v || v.closing) return false;
    v.closing = true;
    if (
      v.dirty &&
      !(await confirmItems(
        "放弃未保存的修改",
        [v.file],
        "关闭预览会放弃当前文本的修改。",
        "放弃修改",
      ))
    ) {
      v.closing = false;
      return false;
    }
    v.dirty = false;
    return true;
  }
  async function closeViewer() {
    if (await confirmViewerClose(S.viewer)) history.back();
  }
  function dismissViewer() {
    stopSlideshow(S.viewer);
    destroyMedia();
    S.viewer = null;
    $("viewer").close();
  }
  async function leaveViewerForAlbum(dir) {
    if (!S.viewer) return true;
    if (!await confirmViewerClose(S.viewer)) return false;
    dismissViewer();
    if (dir === S.dir) {
      // A listing reload restores its history preview. Give the result its album entry first.
      history.pushState({ dir, visit: directoryVisit, view: currentDirectoryView() }, "", albumURL(dir));
    }
    return true;
  }
  async function restorePreview() {
    if (S.trash) return;
    const entry = history.state;
    if (!entry?.preview || entry.dir !== S.dir || S.viewer || S.loadError) return;
    const shared = new URLSearchParams(location.search).has("photo");
    const file = S.files.find((f) => !f.is_dir && f.path === entry.preview);
    if (S.loading && (!file || kind(file) !== "image")) return;
    if (file && (!shared || kind(file) === "image")) await openFile(file, entry.edit);
    else {
      if (shared) toast("照片不存在或无权查看", true);
      else if (entry.fromSearch) toast("搜索结果已移动或删除", true);
      history.back();
    }
  }
  async function followHistory() {
    if (menuState) hideMenu();
    const entry = history.state;
    const dir = entry?.dir ?? new URLSearchParams(location.search).get("dir") ?? "";
    const v = S.viewer;
    if (v && entry?.dir === S.dir && entry.preview === v.file.path) return;
    if (v?.dirty) {
      // Keep the draft in history. Back dismisses an existing discard prompt
      // before its original action can navigate to a different destination.
      history.pushState(v.historyEntry, "", v.directoryURL);
      if (v.closing) {
        closeForm();
        return;
      }
      await closeViewer();
      return;
    }
    if (v) dismissViewer();
    if (requestedTrashView()) return openTrash(false);
    const dirty = S.directoryDirty;
    S.directoryDirty = false;
    if (S.trash || dir !== S.dir || (entry?.visit !== undefined && entry.visit !== directoryVisit)) await navigate(dir, false);
    else if (dirty) await loadDirectory(dir, { preserveView: true });
    else await restorePreview();
  }
  function togglePanorama(img) {
    const v = S.viewer;
    pauseSlideshow(v);
    if (v.panorama) {
      v.panorama.close();
      v.panorama = null;
      return;
    }
    if (!img.complete || !img.naturalWidth)
      throw new Error("请等待图片加载完成");
    const canvas = document.createElement("canvas");
    canvas.className = "panorama";
    const gl = canvas.getContext("webgl");
    if (!gl) throw new Error("当前浏览器不支持全景渲染");
    const compile = (type, source) => {
      const shader = gl.createShader(type);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS))
        throw new Error("无法启动全景渲染");
      return shader;
    };
    const program = gl.createProgram();
    gl.attachShader(
      program,
      compile(
        gl.VERTEX_SHADER,
        "attribute vec2 p;varying vec2 uv;void main(){uv=p;gl_Position=vec4(p,0.,1.);}",
      ),
    );
    gl.attachShader(
      program,
      compile(
        gl.FRAGMENT_SHADER,
        "precision mediump float;varying vec2 uv;uniform sampler2D image;uniform vec2 angle;uniform float ratio;uniform float zoom;void main(){vec3 d=normalize(vec3(uv.x*ratio*zoom,uv.y*zoom,-1.));float c=cos(angle.y),s=sin(angle.y);d=vec3(d.x,c*d.y-s*d.z,s*d.y+c*d.z);c=cos(angle.x);s=sin(angle.x);d=vec3(c*d.x+s*d.z,d.y,-s*d.x+c*d.z);vec2 t=vec2(atan(d.x,-d.z)/6.2831853+.5,.5-asin(clamp(d.y,-1.,1.))/3.1415926);gl_FragColor=texture2D(image,t);}",
      ),
    );
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS))
      throw new Error("无法启动全景渲染");
    gl.useProgram(program);
    const buffer = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(
      gl.ARRAY_BUFFER,
      new Float32Array([-1, -1, 1, -1, -1, 1, -1, 1, 1, -1, 1, 1]),
      gl.STATIC_DRAW,
    );
    const loc = gl.getAttribLocation(program, "p");
    gl.enableVertexAttribArray(loc);
    gl.vertexAttribPointer(loc, 2, gl.FLOAT, false, 0, 0);
    const tex = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, tex);
    const max = gl.getParameter(gl.MAX_TEXTURE_SIZE);
    let source = img;
    if (img.naturalWidth > max || img.naturalHeight > max) {
      const smaller = document.createElement("canvas");
      const ratio = Math.min(max / img.naturalWidth, max / img.naturalHeight);
      smaller.width = Math.floor(img.naturalWidth * ratio);
      smaller.height = Math.floor(img.naturalHeight * ratio);
      smaller
        .getContext("2d")
        .drawImage(img, 0, 0, smaller.width, smaller.height);
      source = smaller;
    }
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGB, gl.RGB, gl.UNSIGNED_BYTE, source);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    const fitZoom = 0.8;
    const clampZoom = value => Math.max(0.2, Math.min(1.8, value));
    let yaw = 0, pitch = 0, zoom = fitZoom;
    const angleLoc = gl.getUniformLocation(program, "angle"),
      ratioLoc = gl.getUniformLocation(program, "ratio"),
      zoomLoc = gl.getUniformLocation(program, "zoom");
    function draw() {
      const pixelRatio = Math.min(devicePixelRatio, 2);
      const width = Math.round(canvas.clientWidth * pixelRatio);
      const height = Math.round(canvas.clientHeight * pixelRatio);
      if (!width || !height) return;
      if (canvas.width !== width) canvas.width = width;
      if (canvas.height !== height) canvas.height = height;
      gl.viewport(0, 0, canvas.width, canvas.height);
      gl.uniform2f(angleLoc, yaw, pitch);
      gl.uniform1f(ratioLoc, canvas.width / canvas.height);
      gl.uniform1f(zoomLoc, zoom);
      gl.drawArrays(gl.TRIANGLES, 0, 6);
    }
    const pointers = new Map();
    let start;
    function geometry() {
      const [a, b] = pointers.values();
      if (!b) return { x: a.clientX, y: a.clientY };
      return { x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2,
        distance: Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY) };
    }
    function anchor() {
      start = pointers.size ? { ...geometry(), yaw, pitch, zoom } : null;
    }
    canvas.addEventListener("pointerdown", (e) => {
      if (e.button !== 0 || pointers.size >= 2) return;
      pauseSlideshow(v);
      pointers.set(e.pointerId, e);
      canvas.setPointerCapture(e.pointerId);
      anchor();
    });
    canvas.addEventListener("pointermove", (e) => {
      if (!pointers.has(e.pointerId)) return;
      pointers.set(e.pointerId, e);
      const point = geometry();
      yaw = start.yaw - (point.x - start.x) * 0.005;
      pitch = Math.max(-1.5, Math.min(1.5, start.pitch + (point.y - start.y) * 0.005));
      if (start.distance > 0)
        zoom = clampZoom(start.zoom * start.distance / Math.max(1, point.distance));
      draw();
    });
    for (const event of ["pointerup", "pointercancel", "lostpointercapture"])
      canvas.addEventListener(event, e => { if (pointers.delete(e.pointerId)) anchor(); });
    canvas.addEventListener(
      "wheel",
      (e) => {
        e.preventDefault();
        if (!e.deltaY) return;
        pauseSlideshow(v);
        zoom = clampZoom(wheelZoom(zoom, e.deltaY > 0, fitZoom));
        anchor();
        draw();
      },
      { passive: false },
    );
    const ro = new ResizeObserver(draw);
    img.hidden = true;
    $("viewer-stage").append(canvas);
    ro.observe(canvas);
    const status = $("viewer-status"), previousStatus = status.textContent;
    v.panorama = {
      toggleZoom() {
        pauseSlideshow(v);
        zoom = zoom === fitZoom ? fitZoom / 2 : fitZoom;
        anchor();
        draw();
      },
      close() {
        ro.disconnect();
        canvas.remove();
        gl.deleteTexture(tex);
        gl.deleteBuffer(buffer);
        gl.deleteProgram(program);
        gl.getExtension("WEBGL_lose_context")?.loseContext();
        img.hidden = false;
        status.textContent = previousStatus;
      },
    };
    status.textContent = "360° 全景 · 拖动环视 · 双指或滚轮缩放";
    draw();
  }
  let completedUploads = 0, cancelledUploads = 0, nextUploadIndex = 0;
  const failedUploads = new Set();
  const blockedUploads = new Map();
  const pendingDrops = new Map();
  const discardingUploads = new Map();
  let uploadBatch = 0;
  function resetUploadCursor() {
    blockedUploads.clear();
    nextUploadIndex = 0;
  }
  function awaitsEarlierDrop(q) {
    for (const [batch, {prefix, names}] of pendingDrops) {
      if (batch < q.batch && q.target.startsWith(prefix) &&
          names.has(q.target.slice(prefix.length).split("/", 1)[0])) return true;
    }
    return false;
  }
  // A folder upload and a file picked inside that folder can share a target.
  // Leave ".." intact for the server's path validation.
  const uploadPathKey = (path) => path.split("/").filter((part) => part && part !== ".").join("/");
  let pendingResultPreview;
  let uploadResultAttempt = 0;
  function cancelResultPreview() {
    pendingResultPreview = null;
    uploadResultAttempt++;
  }
  async function openUploadedFile(q) {
    const path = q.savedPath;
    const dir = parentOf(path);
    cancelResultPreview();
    const attempt = uploadResultAttempt;
    let problem, version;
    try {
      version = await api("file", { file: path, uploaded_file_id: q.fileID, page_scope: C.upload_scope }, "HEAD");
    } catch (error) { problem = error; }
    if (attempt !== uploadResultAttempt || path !== q.savedPath || !q.row.isConnected ||
        $("upload-panel").hidden || document.querySelector("dialog[open]")) return;
    if (problem) {
      if (problem.status === 400 || problem.status === 404) return toast("上传的文件已移动或删除", true);
      if (problem.status === 409) return toast("上传的文件已变化，请在相册中重新选择。", true);
      throw problem;
    }
    if (!version) return toast("上传的文件已变化，请在相册中重新选择。", true);
    $("upload-panel").hidden = true;
    S.directoryCache.delete(dir);
    return loadResultFile(dir, path, "上传的文件已移动或删除", $("upload-panel"), version);
  }
  function loadResultFile(dir, path, missingMessage, uploadPanel, version) {
    const listing = !S.trash && dir === S.dir ? reloadCurrentDirectory() : navigate(dir);
    // Transfers can supersede this read. Open the latest requested file from the listing that renders.
    pendingResultPreview = { path, visit: directoryVisit, missingMessage, uploadPanel, version };
    return listing;
  }
  function revealResultFile() {
    const { path, visit, missingMessage, uploadPanel, version } = pendingResultPreview;
    pendingResultPreview = null;
    if (visit !== directoryVisit || S.loadError || (uploadPanel && !uploadPanel.hidden) || document.querySelector("dialog[open]")) return;
    const file = S.files.find(f => f.path === path && !f.is_dir);
    if (file && version && fileVersion(file) !== version)
      return toast("上传的文件已变化，请在相册中重新选择。", true);
    if (file) return openFile(file);
    toast(missingMessage, true);
  }
  function queueFiles(files, dir = S.dir, batch = ++uploadBatch) {
    if (!can("upload")) {
      toast("当前账户没有上传权限", true);
      return;
    }
    if (!files.length) return;
    // A slow directory read can finish after a later selection. Keep both the
    // visible rows and the overwrite order tied to the original drop.
    const before = batch < uploadBatch ? S.uploadQueue.findIndex(q => q.batch > batch) : -1;
    const later = before < 0 ? null : S.uploadQueue.splice(before);
    const rows = document.createDocumentFragment();
    for (const entry of files) {
      const f = entry.file || entry,
        path = entry.relativePath || f.webkitRelativePath || f.name;
      const q = {
        file: f,
        relativePath: path,
        dir,
        batch,
        target: uploadPathKey(dir + "/" + path),
        status: "waiting",
        progress: 0,
        xhr: null,
      };
      S.uploadQueue.push(q);
      rows.append(createUploadRow(q));
    }
    if (later) S.uploadQueue = S.uploadQueue.concat(later);
    $("upload-list").insertBefore(rows, later?.[0].row ?? null);
    $("upload-panel").hidden = false;
    updateUploadSummary();
    if (!pendingDrops.has(batch)) run(processUploads);
  }
  function createUploadRow(q) {
    q.row = el("div", "upload-row");
    q.statusText = el("span", "upload-row-status", "等待中");
    q.cancelButton = ibtn("close", "取消上传", () => cancelUpload(q));
    const top = el("div");
    top.append(el("span", "upload-row-name", q.relativePath), q.statusText, q.cancelButton);
    const progress = el("div", "upload-progress");
    q.bar = el("span");
    progress.append(q.bar);
    q.row.append(top, progress);
    return q.row;
  }
  function hasUploadQueue() {
    return S.uploadQueue.length > 0 || !$("resume-hint").hidden;
  }
  function showUploadQueue() {
    if (!hasUploadQueue()) return;
    closeMobileSidebar();
    $("upload-panel").hidden = false;
    $("upload-close").focus({ preventScroll: true });
  }
  function closeUploadQueue() {
    const panel = $("upload-panel");
    if (panel.hidden) return;
    cancelResultPreview();
    const focused = panel.contains(document.activeElement);
    panel.hidden = true;
    if (focused) {
      const trigger = hasUploadQueue() ? "more-button" : "upload-button";
      $(S.trash ? "trash-title" : trigger).focus({ preventScroll: true });
    }
  }
  function updateUploadSummary() {
    const total = S.uploadQueue.length, failed = failedUploads.size;
    const finished = !pendingDrops.size && completedUploads + cancelledUploads + failed === total;
    let title = total
      ? localized("上传 {done} / {total}").replace("{done}", completedUploads).replace("{total}", total)
      : localized("上传文件");
    if (finished) {
      S.uploadPaused = false;
      $("upload-pause").textContent = "暂停";
      if (failed && $("upload-panel").hidden) {
        const link = !$("viewer").open && btn("查看上传队列", null, () => {
          link.closest(".toast")?.remove();
          showUploadQueue();
        }, "toast-link");
        toast(countLabel("有 {n} 项上传失败", failed), true, link);
      }
      if (failed || cancelledUploads) {
        const outcomes = [countLabel("已上传 {n}", completedUploads)];
        if (failed) outcomes.push(countLabel("失败 {n}", failed));
        if (cancelledUploads) outcomes.push(countLabel("已取消 {n}", cancelledUploads));
        title = outcomes.join(" · ");
      }
    }
    if ($("upload-title").textContent !== title) $("upload-title").textContent = title;
    const retry = $("upload-retry");
    if (!failed && !retry.hidden && document.activeElement === retry)
      $("upload-close").focus({ preventScroll: true });
    retry.hidden = failed === 0;
    $("upload-pause").hidden = finished;
    const clear = $("upload-clear-completed");
    clear.hidden = !completedUploads && !cancelledUploads;
    const label = cancelledUploads ? (completedUploads ? "清除已完成和已取消" : "清除已取消") : "清除已完成";
    if (clear.textContent !== localized(label)) clear.textContent = localized(label);
  }
  function removeUploadRows(matches) {
    const remaining = [];
    for (const q of S.uploadQueue) {
      if (!matches(q)) {
        remaining.push(q);
        continue;
      }
      if (q.status === "done") completedUploads--;
      if (q.status === "cancelled") cancelledUploads--;
      failedUploads.delete(q);
      q.row.remove();
    }
    S.uploadQueue = remaining;
    // Waiting entries for a busy upload target are indexed in the old array.
    resetUploadCursor();
    updateUploadSummary();
  }
  function clearCompletedUploads() {
    removeUploadRows(q => q.status === "done" || q.status === "cancelled");
    if (!hasUploadQueue()) closeUploadQueue();
    else $("upload-close").focus({ preventScroll: true });
  }
  function setUploadStatus(q, status, error = "") {
    if (q.status === status) return;
    if (q.status === "failed") {
      failedUploads.delete(q);
      if (document.activeElement === q.retryButton)
        $("upload-close").focus({ preventScroll: true });
      q.retryButton.remove();
      q.retryButton = null;
    }
    if (status === "failed") {
      q.retryCancel = q.status === "cancelling";
      failedUploads.add(q);
      q.retryButton = btn(q.retryCancel ? "重试取消" : "重试上传", null, () => {
        if (q.retryCancel) return cancelUpload(q);
        retryUpload(q);
        return processUploads();
      }, "text-button");
      q.cancelButton.after(q.retryButton);
    }
    if (q.status === "cancelled") cancelledUploads--;
    if (status === "cancelled") cancelledUploads++;
    if (status === "done") completedUploads++;
    const summaryChanged = status === "done" || status === "failed" || status === "cancelled" || q.status === "failed";
    q.status = status;
    if (status === "waiting") {
      // An explicit retry or a paused resumable upload can precede the cursor.
      resetUploadCursor();
    }
    q.row.classList.toggle("failed", status === "failed");
    const canCancel = !q.saving && (status === "waiting" || status === "uploading");
    q.cancelButton.hidden = !(canCancel || (status === "failed" && q.resumeID && !q.retryCancel));
    q.statusText.textContent = {
      waiting: "等待中", uploading: Math.round(q.progress) + "%",
      done: "已完成", failed: "失败", cancelling: "正在取消", cancelled: "已取消",
    }[status];
    q.bar.style.width = q.progress + "%";
    q.row.querySelector(".upload-error")?.remove();
    if (error) q.row.append(el("p", "upload-error", error));
    if (summaryChanged) updateUploadSummary();
  }
  function retryUpload(q) {
    q.progress = 0;
    setUploadStatus(q, "waiting");
  }
  function updateUploadProgress(q, percent) {
    if (q.status !== "uploading") return;
    q.progress = percent;
    q.bar.style.width = percent + "%";
    q.statusText.textContent = Math.round(percent) + "%";
  }
  const newUploadID = () => Array.from(crypto.getRandomValues(new Uint8Array(32)), byte => byte.toString(16).padStart(2, "0")).join("");
  function uploadLegacy(q) {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      q.xhr = xhr;
      xhr.open("POST", apiURL("upload"));
      xhr.setRequestHeader("X-Gallery-CSRF", C.session_token || "");
      // Browser-level retransmissions and explicit retries share this row's ID.
      q.uploadID ||= newUploadID();
      xhr.setRequestHeader("X-Gallery-Upload-ID", q.uploadID);
      xhr.withCredentials = true;
      xhr.upload.addEventListener("progress", (e) => {
        if (e.lengthComputable) updateUploadProgress(q, (e.loaded / e.total) * 100);
      });
      xhr.onload = () => {
        let data;
        try {
          data = JSON.parse(xhr.responseText);
        } catch {}
        if (xhr.status < 200 || xhr.status >= 300 || data?.success === false)
          reject(new Error(data?.error || countLabel("上传失败 ({n})", xhr.status)));
        else if (hasUploadReceipt(data)) resolve(data);
        else reject(new Error("服务器未确认文件已保存，请重试。"));
      };
      xhr.onerror = () => reject(new Error("连接中断，请重试"));
      xhr.onabort = () => {
        const e = new Error("上传已取消");
        e.name = "AbortError";
        reject(e);
      };
      const form = new FormData();
      form.append("dir", q.dir);
      form.append("relativePath", q.relativePath);
      form.append("file", q.file, q.file.name);
      xhr.send(form);
    });
  }
  const resumeScope = C.upload_scope || C.username || "guest";
  const resumeStorageKey = "gallery.resume.v1." + resumeScope;
  const acknowledgmentPrefix = "gallery.upload-ack.v1." + resumeScope + ".";
  const pendingAcknowledgments = new Map();
  const maximumAcknowledgments = 256;
  let acknowledgmentDrain, acknowledgmentTimer, acknowledgmentFailures = 0,
    acknowledgmentAfter = 0, acknowledgmentStorageWarning = false;
  function acknowledgmentWarning() {
    if (!acknowledgmentStorageWarning) {
      acknowledgmentStorageWarning = true;
      toast("文件已保存，但浏览器暂时无法保存上传确认信息。请勿清除浏览器数据，稍后重试或重新选择原文件。", true);
    }
  }
  function loadAcknowledgments() {
    const now = Date.now() / 1000;
    try {
      for (const key of Object.keys(localStorage)) {
        if (!key.startsWith(acknowledgmentPrefix)) continue;
        const id = key.slice(acknowledgmentPrefix.length);
        if (!/^[a-f0-9]{64}$/.test(id)) continue;
        let record;
        try { record = JSON.parse(localStorage.getItem(key)); } catch { continue; }
        if (!Number.isSafeInteger(record?.expires_at)) continue;
        if (record.expires_at <= now) {
          localStorage.removeItem(key); pendingAcknowledgments.delete(id); continue;
        }
        // Separate keys avoid replacing another tab's newly queued receipt.
        // Leave excess disk entries untouched; never discard a live receipt.
        if (pendingAcknowledgments.has(id) || pendingAcknowledgments.size < maximumAcknowledgments)
          pendingAcknowledgments.set(id, {id, expires_at:record.expires_at, persisted:true});
      }
    } catch {}
    for (const [id, record] of pendingAcknowledgments)
      if (record.expires_at <= now) pendingAcknowledgments.delete(id);
  }
  function persistAcknowledgment(record) {
    if (record.persisted) return true;
    try {
      localStorage.setItem(acknowledgmentPrefix + record.id, JSON.stringify({expires_at:record.expires_at}));
      record.persisted = true;
      return true;
    } catch { acknowledgmentWarning(); return false; }
  }
  function flushAcknowledgments() {
    if (!C.resumable_uploads || !can("upload")) return Promise.resolve();
    if (acknowledgmentDrain) return acknowledgmentDrain;
    if (Date.now() < acknowledgmentAfter) return Promise.resolve();
    if (acknowledgmentFailures >= 3) acknowledgmentFailures = 0;
    clearTimeout(acknowledgmentTimer);
    loadAcknowledgments();
    acknowledgmentDrain = (async () => {
      let processed = 0;
      for (const record of pendingAcknowledgments.values()) {
        if (++processed > maximumAcknowledgments) break;
        try {
          // A second tab may have already confirmed this receipt while we
          // were offline. Don't send a stale retry or touch its resume data.
          if (record.persisted && localStorage.getItem(acknowledgmentPrefix + record.id) === null) {
            pendingAcknowledgments.delete(record.id);
            continue;
          }
          // Durable completion knowledge must exist before removing a retry
          // record. Otherwise a lost ack response plus receipt eviction can
          // turn an old browser retry record into a duplicate upload.
          if (!persistAcknowledgment(record) || !saveResume({resumeID:record.id}, null)) {
            acknowledgmentWarning(); throw new Error("Upload acknowledgment storage unavailable");
          }
          const controller = new AbortController();
          const timeout = setTimeout(() => controller.abort(), 15000);
          try {
            const result = await api("upload_ack", {id:record.id}, "POST", false, controller.signal);
            if (result?.acknowledged !== true) throw new Error("Invalid upload acknowledgment");
          } catch (error) {
            // This queue contains only uploads whose completion was already
            // observed. Expired/evicted receipts need no retransmission.
            if (error.status !== 404 && error.status !== 410) throw error;
          } finally { clearTimeout(timeout); }
          localStorage.removeItem(acknowledgmentPrefix + record.id);
          pendingAcknowledgments.delete(record.id);
          acknowledgmentFailures = 0;
        } catch (error) {
          acknowledgmentFailures++;
          // Stop on the first failure, rather than sending the entire queue
          // into an outage. At most three automatic attempts per burst; later
          // uploads/online events can retry after the cooldown, or reload now.
          const delay = acknowledgmentFailures >= 3 ? 60000 : acknowledgmentFailures * 2000;
          acknowledgmentAfter = Date.now() + delay;
          if (error.status === 401 || error.status === 403) acknowledgmentAfter = Infinity;
          else if (acknowledgmentFailures < 3)
            acknowledgmentTimer = setTimeout(() => { void flushAcknowledgments(); }, delay);
          break;
        }
      }
    })().finally(() => {
      acknowledgmentDrain = null;
      updateResumeHint();
      // Another completion can enqueue during the resolved drain's final
      // microtask. Give it a new turn without bypassing failure backoff.
      if (pendingAcknowledgments.size && Date.now() >= acknowledgmentAfter)
        acknowledgmentTimer = setTimeout(() => { void flushAcknowledgments(); }, 0);
    });
    return acknowledgmentDrain;
  }
  function resumeRecords(unavailable = []) {
    let raw;
    try { raw = localStorage.getItem(resumeStorageKey); }
    catch { return unavailable; }
    try {
      const value = JSON.parse(raw || "[]");
      return Array.isArray(value) ? value.filter(r => r && /^[a-f0-9]{64}$/.test(r.id) && r.expires_at * 1000 > Date.now()).slice(-32) : [];
    } catch { return []; }
  }
  function saveResume(q, state) {
    // A transient read failure must never overwrite other upload records.
    const previous = resumeRecords(null);
    if (!previous) return false;
    const records = previous.filter(r => r.id !== q.resumeID);
    if (state) records.push({id:q.resumeID, dir:q.dir, path:q.relativePath, size:q.file.size,
      fingerprint:q.fingerprint, expires_at:state.expires_at});
    let persisted = false;
    try { localStorage.setItem(resumeStorageKey, JSON.stringify(records.slice(-32))); persisted = true; } catch {}
    updateResumeHint();
    return persisted;
  }
  async function acknowledgeResume(q, state) {
    if (!hasUploadReceipt(state) || state.completed !== true || state.id !== q.resumeID || !Number.isSafeInteger(state.expires_at))
      throw new Error("服务器未确认文件已保存，请重试。");
    loadAcknowledgments();
    if (!pendingAcknowledgments.has(q.resumeID) && pendingAcknowledgments.size >= maximumAcknowledgments)
      await flushAcknowledgments();
    if (!pendingAcknowledgments.has(q.resumeID) && pendingAcknowledgments.size >= maximumAcknowledgments) {
      acknowledgmentWarning(); return; // Keep the existing resumable record.
    }
    const record = {id:q.resumeID, expires_at:state.expires_at, persisted:false};
    pendingAcknowledgments.set(record.id, record);
    persistAcknowledgment(record); // Failure retains the browser's retry record.
    updateResumeHint();
    await flushAcknowledgments();
  }
  function hasUploadReceipt(result) {
    return result?.success === true && typeof result.path === "string" && result.path.length > 0;
  }
  function updateResumeHint() {
    const hint = $("resume-hint");
    const pending = C.resumable_uploads ? pendingAcknowledgments.size : 0;
    // Saved files can still have a resume record while acknowledgments back off.
    const count = C.resumable_uploads ? resumeRecords().filter(r => !pendingAcknowledgments.has(r.id)).length : 0;
    hint.hidden = !count && !pending;
    hint.textContent = [
      count && countLabel("有 {n} 个未完成上传。刷新后请在原目录重新选择原文件，校验后继续。", count),
      pending && countLabel("有 {n} 个文件已保存，正在等待确认。连接恢复后可刷新页面重试。", pending),
    ].filter(Boolean).join(" ");
    if (hint.hidden && $("upload-list").childElementCount === 0) closeUploadQueue();
  }
  function uploadInterrupted(q) {
    if (q.status === "cancelling" || q.status === "cancelled" || q.pauseRequested) {
      const e = new Error("上传已暂停或取消"); e.name="AbortError"; throw e;
    }
  }
  async function cancelUpload(q) {
    if (q.resumable && q.status === "uploading") {
      // Let the active request settle first. Even a pending init may return a new reservation.
      setUploadStatus(q, "cancelling");
      q.xhr?.abort();
      q.abortHash?.();
      return;
    }
    if (q.resumeID) {
      setUploadStatus(q, "cancelling");
      // A paused or failed upload has left the active map. Reserve its
      // target until cancellation finishes so a re-selection cannot reuse it.
      discardingUploads.set(q.target, (discardingUploads.get(q.target) || 0) + 1);
      try {
        await discardUpload(q);
      } finally {
        const remaining = discardingUploads.get(q.target) - 1;
        if (remaining) discardingUploads.set(q.target, remaining);
        else {
          discardingUploads.delete(q.target);
          run(processUploads);
        }
      }
      return;
    }
    setUploadStatus(q, "cancelled");
    q.xhr?.abort();
  }
  async function discardUpload(q) {
    if (q.resumeID) {
      try {
        // A lost completion response can mean the file is already in the album.
        if (q.saving) {
          const state = await api("upload_status", {id: q.resumeID});
          if (state.completed) {
            await acknowledgeResume(q, state);
            return refreshUploadedPaths([finishUpload(q, state)]);
          }
          q.saving = false;
        }
        await api("upload_cancel", {id: q.resumeID});
      } catch (error) {
        if (error.status !== 404 && error.status !== 410) {
          const hint = "取消未完成，请重试取消。";
          setUploadStatus(q, "failed", (translation[hint] || hint) + " " + error.message);
          return;
        }
      }
      saveResume(q, null);
      q.resumeID = null;
    }
    setUploadStatus(q, "cancelled");
  }
  function hashUpload(q) {
    return new Promise((resolve,reject) => {
      const worker = new Worker(C.upload_hash_worker_url);
      const finish = () => { worker.terminate(); q.abortHash=null; };
      q.abortHash = () => {finish(); const e=new Error("上传已暂停或取消");e.name="AbortError";reject(e);};
      worker.onmessage = ({data}) => {
        if (data.error) {finish();reject(new Error(data.error));}
        else if (data.fingerprint) {finish();resolve(data.fingerprint);}
        else if (q.status === "uploading") q.statusText.textContent = countLabel("校验 {n}%", Math.round(data.progress));
      };
      worker.onerror = () => {finish();reject(new Error("文件校验失败，请重试"));};
      worker.postMessage({file:q.file});
    });
  }
  function sendUploadChunk(q, offset, length) {
    return new Promise((resolve,reject) => {
      const xhr = new XMLHttpRequest(); q.xhr=xhr;
      xhr.open("POST",apiURL("upload_chunk",{id:q.resumeID,offset}));
      xhr.setRequestHeader("Content-Type","application/octet-stream");
      xhr.setRequestHeader("X-Gallery-CSRF", C.session_token || "");
      xhr.withCredentials=true;
      xhr.upload.onprogress = e => {
        if(!e.lengthComputable) return;
        updateUploadProgress(q, Math.min(99, (offset + e.loaded) / q.file.size * 100));
      };
      xhr.onload = () => {
        let result;try{result=JSON.parse(xhr.responseText);}catch{}
        if(xhr.status>=200 && xhr.status<300 && result?.success) resolve(result);
        else reject(new Error(result?.error || countLabel("分片上传失败 ({n})", xhr.status)));
      };
      xhr.onerror = () => reject(new Error("连接中断，重试将继续已接收的部分"));
      xhr.onabort = () => {const e=new Error("上传已暂停或取消");e.name="AbortError";reject(e);};
      xhr.send(q.file.slice(offset,offset+length));
    });
  }
  async function uploadOne(q) {
    if (!C.resumable_uploads || q.file.size <= 8*1024*1024) return uploadLegacy(q);
    q.resumable=true; q.pauseRequested=false;
    await flushAcknowledgments();
    uploadInterrupted(q);
    if(Number(C.upload_max_filesize)>0 && q.file.size>Number(C.upload_max_filesize)) throw new Error("文件超过上传大小限制");
    q.fingerprint ||= await hashUpload(q);
    uploadInterrupted(q);
    if (!q.resumeID) {
      const record = resumeRecords().find(r => r.dir === q.dir && r.path === q.relativePath &&
        r.size === q.file.size && r.fingerprint === q.fingerprint);
      if (record) {
        // Reselecting the same file in this tab resumes the existing transfer.
        // Its stale row must no longer be able to cancel or retry that reservation.
        const previous = S.uploadQueue.find(other => other.resumeID === record.id);
        if (previous?.status === "failed" || previous?.status === "waiting") {
          q.saving = previous.saving;
          if (q.saving) q.cancelButton.hidden = true;
          removeUploadRows(other => other === previous);
        }
        q.resumeID = record.id;
      }
    }
    let state;
    if(q.resumeID) {
      try { state=await api("upload_status",{id:q.resumeID}); }
      catch(e) {
        if(e.status!==404 && e.status!==410) throw e;
      }
    }
    if(!state) {
      uploadInterrupted(q);
      // Persist the proposed reservation before sending it. A lost response or
      // a reload can then recover the same reservation with upload_status.
      q.resumeID ||= newUploadID();
      saveResume(q, {expires_at: Math.floor(Date.now() / 1000) + 7 * 86400});
      try {
        state = await api("upload_init", {id:q.resumeID, dir:q.dir, relativePath:q.relativePath, filename:q.file.name,
          size:q.file.size, fingerprint:q.fingerprint, fingerprint_algorithm:"sha256-chunks-v1"});
      } catch (error) {
        if (error.status) {
          try { await api("upload_status", {id:q.resumeID}); }
          catch (check) {
            if (check.status === 404 || check.status === 410) {
              saveResume(q, null);
              q.resumeID = null;
            }
          }
        }
        throw error;
      }
      if (state?.success !== true || !/^[a-f0-9]{64}$/.test(state.id) || !Number.isSafeInteger(state.expires_at))
        throw new Error("服务器未确认上传进度，请重试");
      if (state.id !== q.resumeID) saveResume(q, null); // Older servers assign their own ID.
      q.resumeID=state.id;saveResume(q,state);
    }
    if (state.completed) {
      q.saving = true;
      q.cancelButton.hidden = true;
      await acknowledgeResume(q,state);
      return state;
    }
    // A failed final response was uncertain until the server confirmed its state.
    q.saving = false;
    q.cancelButton.hidden = q.status !== "uploading";
    uploadInterrupted(q);
    while(state.offset < q.file.size) {
      uploadInterrupted(q);
      const offset=Number(state.offset), chunk=Number(state.chunk_size);
      if(!Number.isSafeInteger(offset)||offset<0||offset>q.file.size||!Number.isSafeInteger(chunk)||chunk<1||chunk>8*1024*1024) throw new Error("服务器返回无效上传位置");
      const next=await sendUploadChunk(q,offset,Math.min(chunk,q.file.size-offset));
      if(Number(next.offset)<=offset) throw new Error("服务器未确认上传进度，请重试");
      state={...state,...next}; saveResume(q,state);
    }
    uploadInterrupted(q);
    q.statusText.textContent = "校验并保存…";
    q.saving = true;
    q.cancelButton.hidden = true;
    const result=await api("upload_complete",{id:q.resumeID});
    await acknowledgeResume(q,result);
    return result;
  }
  function setUploadLink(q, savedPath) {
    q.savedPath = savedPath;
    const prefix = q.dir ? q.dir + "/" : "";
    const name = savedPath.startsWith(prefix) ? savedPath.slice(prefix.length) : savedPath;
    const label = q.fileID && can("file") && can("files")
      ? btn(name, null, () => openUploadedFile(q), "upload-row-name")
      : el("span", "upload-row-name", name);
    label.title = "/" + savedPath;
    q.row.querySelector(".upload-row-name").replaceWith(label);
  }
  function relocateUploadRows(changes) {
    if (!completedUploads) return;
    for (const q of S.uploadQueue) {
      for (let path = q.savedPath; path; path = parentOf(path)) {
        if (!changes.has(path)) continue;
        const target = changes.get(path);
        if (target) setUploadLink(q, target + q.savedPath.slice(path.length));
        break;
      }
    }
  }
  function finishUpload(q, result) {
    q.fileID = result.file_id;
    setUploadLink(q, result.path);
    q.progress = 100;
    setUploadStatus(q, "done");
    return result.path;
  }
  async function refreshUploadedPaths(paths) {
    S.directoryCache.clear();
    const dir = uploadPathKey(S.dir);
    const affectsView = !dir || paths.some((path) => path.startsWith(dir + "/"));
    await Promise.all([loadTree(), affectsView && reloadCurrentDirectory()]);
    if ($("upload-panel").hidden && !failedUploads.size) toast("上传队列已更新");
  }
  function nextWaitingUpload(active) {
    const busy = target => active.has(target) || discardingUploads.has(target);
    // Entries skipped for a busy target precede the cursor. Only compare the
    // first waiting entry for each of those targets to preserve submission order.
    let first = Infinity;
    for (const [target, group] of blockedUploads) {
      if (busy(target)) continue;
      while (group.next < group.indices.length) {
        const index = group.indices[group.next];
        if (S.uploadQueue[index].status === "waiting") {
          first = Math.min(first, index);
          break;
        }
        group.next++;
      }
      if (group.next === group.indices.length) blockedUploads.delete(target);
    }
    if (first !== Infinity) {
      const q = S.uploadQueue[first];
      blockedUploads.get(q.target).next++;
      return q;
    }
    while (nextUploadIndex < S.uploadQueue.length) {
      const index = nextUploadIndex++;
      const q = S.uploadQueue[index];
      if (q.status !== "waiting") continue;
      if (pendingDrops.size && awaitsEarlierDrop(q)) continue;
      if (!busy(q.target)) return q;
      if (!blockedUploads.has(q.target)) blockedUploads.set(q.target, {indices: [], next: 0});
      blockedUploads.get(q.target).indices.push(index);
    }
  }
  async function processUploads() {
    if (S.uploadRunning) {
      S.uploadWake?.();
      return;
    }
    S.uploadRunning = true;
    const configured = Number(C.upload_concurrency);
    const concurrency = Math.min(
      3,
      Number.isInteger(configured) && configured >= 1 && configured <= 64
        ? configured
        : 4,
    );
    const active = new Map();
    const uploadedPaths = new Set();
    try {
      for (;;) {
        while (!S.uploadPaused && active.size < concurrency) {
          // Preserve selection order for uploads to the same destination,
          // including the final contents when overwrite mode is enabled.
          const q = nextWaitingUpload(active);
          if (!q) break;
          const key = q.target;
          setUploadStatus(q, "uploading");
          active.set(
            key,
            (async () => {
              try {
                const result = await uploadOne(q);
                uploadedPaths.add(finishUpload(q, result));
              } catch (e) {
                if (q.status === "cancelling") {
                  await discardUpload(q);
                } else if (e.name === "AbortError") {
                  setUploadStatus(q, q.pauseRequested && q.status !== "cancelled" ? "waiting" : "cancelled");
                } else if (q.status !== "cancelled") {
                  setUploadStatus(q, "failed", e.message);
                }
              } finally {
                q.xhr = null;
                active.delete(key);
              }
            })(),
          );
        }
        if (!active.size) break;
        // A completion frees a slot immediately. Resumable requests pause at
        // the last server-confirmed offset; legacy small uploads may finish.
        const wake = new Promise((resolve) => {
          S.uploadWake = resolve;
        });
        await Promise.race([...active.values(), wake]);
        S.uploadWake?.();
        S.uploadWake = null;
      }
    } finally {
      S.uploadWake = null;
      S.uploadRunning = false;
      if (uploadedPaths.size) await refreshUploadedPaths([...uploadedPaths]);
    }
  }
  async function dropFiles(dataTransfer) {
    // Reading a dropped folder can outlast the visit to its destination album.
    const dir = S.dir;
    const entries = [...dataTransfer.items]
      .filter((x) => x.kind === "file")
      .map((x) => x.webkitGetAsEntry?.());
    if (entries.some(Boolean)) {
      const out = [];
      async function walk(entry, prefix = "") {
        if (out.length >= 50000) throw new Error("一次最多选择 50000 个文件");
        if (entry.isFile) {
          const file = await new Promise((resolve, reject) =>
            entry.file(resolve, reject),
          );
          out.push({ file, relativePath: prefix + file.name });
        } else if (entry.isDirectory) {
          const reader = entry.createReader();
          for (;;) {
            const chunk = await new Promise((resolve, reject) =>
              reader.readEntries(resolve, reject),
            );
            if (!chunk.length) break;
            for (const child of chunk)
              await walk(child, prefix + entry.name + "/");
          }
        }
      }
      // Until enumeration finishes, only the dropped top-level names can
      // collide. Other files and sibling albums can start immediately.
      const batch = ++uploadBatch, root = uploadPathKey(dir);
      const names = new Set(entries.filter(Boolean).map(entry => entry.name));
      pendingDrops.set(batch, {prefix: root ? root + "/" : "", names});
      try {
        for (const entry of entries) if (entry) await walk(entry);
        queueFiles(out, dir, batch);
      } finally {
        pendingDrops.delete(batch);
        if (!pendingDrops.size) updateUploadSummary();
        // Revisit waiting entries even when the folder was empty or unreadable.
        if (batch < uploadBatch) resetUploadCursor();
        run(processUploads);
      }
    } else queueFiles([...dataTransfer.files], dir);
  }
  async function openSettings() {
    if (S.settingsLoading || S.settingsSaving || $("settings-dialog").open) return;
    S.settingsLoading = true;
    try {
      S.settings = await api("settings", { load: true, format: "json" });
      S.settingsUser = "default";
      renderSettings();
      $("settings-dialog").showModal();
      $("settings-editor").parentElement.scrollTop = 0;
    } finally {
      S.settingsLoading = false;
    }
  }
  function setSettingsMessage(text, error = false) {
    const status = $("settings-message");
    status.classList.toggle("error", error);
    status.textContent = text;
    if (text) {
      // A wrapped username can push feedback below the editor. Scroll only
      // this pane, leaving the dialog, page and keyboard focus in place.
      const pane = status.parentElement;
      const box = status.getBoundingClientRect(), view = pane.getBoundingClientRect();
      // The message is last. The scroll limit preserves the pane's bottom padding.
      if (box.bottom > view.bottom) pane.scrollTop += box.top - view.top;
    }
    return status.firstChild;
  }
  function renderSettings() {
    const users = $("settings-users");
    users.replaceChildren();
    Object.keys(S.settings || {})
      .filter((k) => k !== "default")
      .sort()
      .forEach((name) => {
        const b = btn(
          name,
          null,
          () => selectSettings(name),
          "settings-tab" + (S.settingsUser === name ? " active" : ""),
        );
        users.append(b);
      });
    $("settings-global").classList.toggle(
      "active",
      S.settingsUser === "default",
    );
    $("settings-title").textContent =
      S.settingsUser === "default" ? localized("全局设置") : S.settingsUser;
    $("settings-rename-user").hidden = S.settingsUser === "default";
    $("settings-delete-user").hidden = S.settingsUser === "default";
    $("settings-editor").value = JSON.stringify(
      S.settings?.[S.settingsUser] || {},
      null,
      2,
    );
    $("settings-save").disabled = true;
    setSettingsMessage("");
    $("settings-diagnostics").hidden = !can("tests");
    $("settings-cache").hidden = !(can("tasks") || C.clean_cache_allow_manual);
  }
  function settingsDirty() {
    return (
      $("settings-editor").value !==
      JSON.stringify(S.settings?.[S.settingsUser] || {}, null, 2)
    );
  }
  async function selectSettings(name) {
    if (S.settingsSaving || name === S.settingsUser) return;
    if (
      settingsDirty() &&
      !(await confirmItems(
        "放弃未保存的设置",
        [],
        "切换配置会放弃尚未保存的修改。",
        "继续",
      ))
    )
      return;
    S.settingsUser = name;
    renderSettings();
    $("settings-editor").parentElement.scrollTop = 0;
  }
  function parseSettings() {
    let parsed;
    try {
      parsed = JSON.parse($("settings-editor").value);
    } catch (e) {
      throw new Error(localized("JSON 格式有误：{detail}").replace("{detail}", () => e.message));
    }
    if (!parsed || Array.isArray(parsed) || typeof parsed !== "object")
      throw new Error(localized("设置必须是 JSON 对象"));
    return parsed;
  }
  async function writeSettings(data) {
    if (S.settingsSaving) return false;
    S.settingsSaving = true;
    const editor = $("settings-editor"), wasReadOnly = editor.readOnly;
    const controls = [...$("settings-dialog").querySelectorAll("button")]
      .map(node => ({node, disabled: node.disabled}));
    controls.forEach(({node}) => { node.disabled = true; });
    editor.readOnly = true;
    $("settings-dialog").setAttribute("aria-busy", "true");
    setSettingsMessage("正在保存设置…");
    try {
      await api("settings", data);
      // Success invalidates the current session. Keep controls locked until
      // the caller reloads, so no later edits can disappear in that reload.
      return true;
    } catch (error) {
      S.settingsSaving = false;
      controls.forEach(({node, disabled}) => { node.disabled = disabled; });
      editor.readOnly = wasReadOnly;
      $("settings-dialog").removeAttribute("aria-busy");
      setSettingsMessage(error.message || "设置保存失败，请重试", true);
      throw error;
    }
  }
  async function saveSettings() {
    if (S.settingsSaving || !settingsDirty()) return;
    const parsed = parseSettings(), username = S.settingsUser;
    if (!await writeSettings({
      is_default: username === "default",
      username,
      data: JSON.stringify(parsed),
    })) return;
    S.settings[username] = parsed;
    $("settings-editor").value = JSON.stringify(parsed, null, 2);
    setSettingsMessage("已保存，正在重新加载…");
    toast("设置已保存");
    location.reload();
  }
  async function addUser() {
    if (S.settingsSaving) return;
    if (settingsDirty()) {
      if (!await confirmItems("放弃未保存的设置", [],
        "添加用户后需要重新登录。请先保存当前设置，或放弃此草稿后继续。", "放弃草稿并继续")) return;
      renderSettings();
    }
    const values = await formDialog(
      "添加用户",
      (box) => {
        const fields = {};
        for (const [key, label, type] of [
          ["username", "用户名", "text"],
          ["password", "密码", "password"],
          ["root", "用户目录（留空使用默认目录）", "text"],
        ]) {
          const l = el("label", "", label),
            input = document.createElement("input");
          input.type = type;
          input.required = key !== "root";
          l.append(input);
          box.append(l);
          fields[key] = input;
        }
        const read = el("label"),
          check = document.createElement("input");
        check.type = "checkbox";
        check.checked = true;
        read.style.display = "flex";
        read.style.gap = "8px";
        read.append(check, document.createTextNode("只读账户"));
        box.append(read);
        return () => ({
          username: fields.username.value.trim(),
          password: fields.password.value,
          root: fields.root.value.trim(),
          read: check.checked,
        });
      },
      { submit: "创建用户" },
    );
    if (!values) return;
    const config = {
      password: values.password,
      root: values.root,
      allow_all: !values.read,
      allow_download: true,
      allow_mass_download: true,
      allow_settings: false,
    };
    if (!await writeSettings({
      username: values.username,
      new_name: values.username,
      is_new: true,
      data: JSON.stringify(config),
    })) return;
    toast("用户已创建，正在重新加载…");
    location.reload();
  }
  async function renameUser() {
    if (S.settingsSaving) return;
    const old = S.settingsUser, dirty = settingsDirty();
    const name = await promptText(
      dirty ? "重命名用户并保存当前修改" : "重命名用户",
      "用户名", old, { submit: dirty ? "重命名并保存" : "确定" },
    );
    if (!name || name === old) return;
    const parsed = parseSettings();
    if (!await writeSettings({
      username: old,
      new_name: name,
      is_rename: true,
      data: JSON.stringify(parsed),
    })) return;
    S.settings[name] = parsed;
    S.settingsUser = name;
    $("settings-editor").value = JSON.stringify(parsed, null, 2);
    toast("用户已重命名，正在重新加载…");
    location.reload();
  }
  async function removeUser() {
    if (S.settingsSaving) return;
    const name = S.settingsUser;
    if (
      !(await confirmItems(
        "删除用户",
        [{ basename: name }],
        "此账户将无法继续登录，文件会保留。",
        "删除用户",
        true,
      ))
    )
      return;
    if (!await writeSettings({ username: name, remove: true })) return;
    $("settings-editor").value = JSON.stringify(S.settings[name] || {}, null, 2);
    toast("用户已删除，正在重新加载…");
    location.reload();
  }
  function showReport(title, action, renderReport) {
    // Only update this report, never reopen the shared dialog over another form.
    // Keep the full diagnostic output outside the live region.
    const status = el("div", "", "正在加载…"), report = el("div");
    status.setAttribute("role", "status");
    const closed = formDialog(title, box => box.append(status, report), { submit: "完成" });
    const controller = new AbortController();
    api(action, {}, "GET", false, controller.signal).then(data => {
      if (controller.signal.aborted) return;
      status.textContent = "";
      renderReport(report, data);
    }).catch(error => {
      if (!controller.signal.aborted)
        status.replaceChildren(el("p", "form-error", error.message));
    });
    return closed.finally(() => controller.abort());
  }
  function showDiagnostics() {
    return showReport("运行诊断", "tests", (box, data) => {
      const pre = el("pre", "", JSON.stringify(data, null, 2));
      pre.style.whiteSpace = "pre-wrap";
      pre.style.fontSize = "12px";
      box.append(pre);
    });
  }
  async function cleanCache() {
    // Both entry points share one request, even if the menu is reopened.
    const button = $("settings-cache"), settings = $("settings-dialog");
    if (button.hasAttribute("aria-busy")) return;
    button.setAttribute("aria-busy", "true");
    button.setAttribute("aria-disabled", "true");
    const pending = settings.open && setSettingsMessage("正在清理缓存…");
    const report = (message, error = false) => {
      // Saving, switching users or reopening settings replaces the pending text.
      if (pending && !pending.isConnected) return;
      if (pending && settings.open) setSettingsMessage(message, error);
      else toast(message, error);
    };
    try {
      const result = await api("clean_cache", {});
      report(countLabel("已清理 {n} 个缓存文件", result.removed || 0));
    } catch (error) {
      report(error.message, true);
    } finally {
      button.removeAttribute("aria-busy");
      button.removeAttribute("aria-disabled");
      $("context-menu").querySelector(".clean-cache")?.removeAttribute("aria-disabled");
    }
  }
  function showStorage() {
    return showReport("缓存占用", "cache_stats", (box, data) => {
      box.append(el("p","lifecycle-note","缩略图、视频预览片段和媒体信息缓存在资料目录中，重建容器后仍可使用。缓存到期或超过容量上限时自动清理。"));
      const dl=el("dl","storage-stats");
      const values={[data.scan_complete?"已使用":"已统计（扫描未完成）"]:bytes(data.bytes),"容量上限":data.max_bytes>0?bytes(data.max_bytes):"不限容量","缓存文件":String(data.files),
        "保留期限":countLabel("{n} 小时", data.max_age_hours),"状态":!data.scan_complete?"扫描未完成，暂停使用缓存":data.enabled?"正常":"已关闭"};
      Object.entries(values).forEach(([key,value])=>dl.append(el("dt","",key),el("dd","",value)));
      box.append(dl,el("p","lifecycle-note","每分钟检查过期缓存；保留期限从缓存生成时起算。"));
    });
  }
  function setupMagnetDownloads() {
    const dialog = $("magnet-dialog"), input = $("magnet-link"), submit = $("magnet-submit");
    const activity = $("magnet-activity"), progress = $("magnet-activity-progress");
    const list = $("magnet-tasks"), note = $("magnet-list-status"), error = $("magnet-error");
    const login = $("magnet-login"), receipt = $("magnet-receipt"), linkHelp = $("magnet-link-help");
    const pausable = task => task.status === "waiting" || task.status === "downloading";
    const active = task => pausable(task) || task.status === "saving" || task.status === "cancelling";
    const labels = { waiting: "等待下载", downloading: "下载中", paused: "已暂停", saving: "正在保存到相册", done: "下载完成", failed: "下载失败", cancelling: "正在取消", cancelled: "已取消" };
    const pendingActions = new Set();
    const requestTimeout = 15000;
    const runningKey = "gallery.magnetTasks." + C.upload_scope;
    let running = new Set();
    let visibleOutputs = new Map();
    let album, poll, request, resultAttempt = 0;

    try {
      const ids = JSON.parse(sessionStorage.getItem(runningKey));
      if (Array.isArray(ids)) running = new Set(ids);
    } catch {}
    function track(ids) {
      running = new Set(ids);
      try {
        if (running.size) sessionStorage.setItem(runningKey, JSON.stringify([...running]));
        else sessionStorage.removeItem(runningKey);
      } catch {}
    }
    function showError(message = "") {
      error.textContent = message;
      error.hidden = !message;
    }
    function hasPeerCount(task) {
      return Number.isSafeInteger(task.metadata_connections) && task.metadata_connections >= 0;
    }
    function transferringFile(task) {
      return task.status === "downloading" && !hasPeerCount(task) &&
        (task.total_bytes > 0 || task.completed_bytes > 0);
    }
    function taskLabel(task) {
      if (task.status === "downloading" && !transferringFile(task))
        return "正在获取种子信息";
      if (task.status === "saving" && task.files_visible) return "正在确认下载完成";
      return labels[task.status] || task.status;
    }
    function updateActivity(tasks) {
      activity.hidden = tasks.length === 0;
      if (activity.hidden) return;
      const transfer = tasks.find(transferringFile);
      const current = transfer || tasks.find(task => task.status !== "waiting") || tasks[0];
      const label = transfer ? "磁力下载中" : taskLabel(current);
      $("magnet-activity-label").textContent = translation[label] || label;
      const knownProgress = tasks.length === 1 && transfer && transfer.total_bytes > 0;
      progress.hidden = !knownProgress;
      let detail = "";
      if (knownProgress) {
        progress.value = Math.floor(100 * (transfer.completed_bytes || 0) / transfer.total_bytes);
        detail = progress.value + "%";
      } else if (tasks.length > 1) {
        detail = (translation["{n} 项任务"] || "{n} 项任务").replace("{n}", tasks.length);
      }
      $("magnet-activity-detail").textContent = detail;
    }
    function blockDownloads(message, openGallery = false) {
      clearTimeout(poll);
      request?.abort();
      activity.hidden = true;
      showError();
      receipt.hidden = true;
      linkHelp.hidden = true;
      submit.disabled = true;
      list.replaceChildren();
      note.hidden = false;
      note.textContent = message;
      login.href = openGallery ? "/" : apiURL("login", { dir: S.dir });
      login.textContent = openGallery ? "打开当前账户的相册" : "重新登录";
      login.hidden = false;
    }
    function reportRequestError(err, retryList) {
      if (err.status === 401) blockDownloads("登录已失效，请重新登录查看下载进度。");
      else if (err.status === 403 && retryList) blockDownloads("当前账户无权查看下载任务，请打开当前账户的相册。", true);
      else if (err.status === 403) blockDownloads("当前登录状态或权限已更改，请重新登录。");
      else if (retryList) {
        if (!activity.hidden) {
          $("magnet-activity-label").textContent = translation["下载进度待更新"] || "下载进度待更新";
          $("magnet-activity-detail").textContent = "";
          progress.hidden = true;
        }
        list.replaceChildren();
        note.hidden = false;
        note.textContent = "暂时无法读取下载进度，正在重试。";
        retryList();
      } else showError(err.message);
    }
    async function openResult(row, result) {
      const folder = result?.is_dir;
      const dir = folder ? result.path : row.task.dir;
      const origin = directoryVisit, attempt = ++resultAttempt;
      row.querySelector(".magnet-result-error")?.remove();
      let problem;
      try {
        if (result && !folder) await api("file", { file: result.path }, "HEAD");
        else if (folder || dir !== S.dir) await api("files", { dir, metadata_only: true });
      } catch (err) {
        problem = err.status === 404 || err.status === 400 ? "下载结果已移动或删除" : err.message;
      }
      if (attempt !== resultAttempt || !row.isConnected || !dialog.open || origin !== directoryVisit) return;
      if (problem) {
        const notice = el("p", "magnet-task-error magnet-result-error", translation[problem] || problem);
        notice.setAttribute("role", "alert");
        row.querySelector(".magnet-description").append(notice);
        return;
      }
      if (!await leaveViewerForAlbum(dir)) return;
      dialog.close();
      S.directoryCache.clear();
      run(loadTree);
      if (result && !folder) return loadResultFile(dir, result.path, "下载结果已移动或删除");
      return !S.trash && dir === S.dir ? reloadCurrentDirectory() : navigate(dir);
    }
    async function taskAction(row, action) {
      const task = row.task;
      if (!action || pendingActions.has(task.id)) return;
      if (action === "open" || action === "album") return openResult(row, action === "open" ? task.result : null);
      pendingActions.add(task.id);
      for (const button of row.querySelectorAll("button")) button.disabled = true;
      showError();
      const controller = new AbortController();
      const deadline = setTimeout(() => controller.abort(), requestTimeout);
      try {
        const params = { id: task.id };
        if (action === "discard") {
          action = "cancel";
          params.partial_only = true;
        }
        const result = await api("magnet_" + action, params, "POST", false, controller.signal);
        if (result.task && active(result.task)) track([...running, result.task.id]);
      } catch (err) {
        if (controller.signal.aborted) showError("未收到操作结果，请核对最新任务状态。");
        else reportRequestError(err);
      } finally {
        clearTimeout(deadline);
        pendingActions.delete(task.id);
        await loadTasks();
      }
    }
    function renderTasks(tasks) {
      linkHelp.hidden = !tasks.some(task => task.dir === album && (pausable(task) || task.status === "paused"));
      const previous = new Map([...list.children].map(row => [row.dataset.id, row]));
      let next = list.firstElementChild;
      const transferring = [], waiting = [], pausedTasks = [], history = [];
      for (const task of tasks) {
        if (task.status === "waiting") waiting.push(task);
        else if (active(task)) transferring.push(task);
        else if (task.status === "paused") pausedTasks.push(task);
        else history.push(task);
      }
      // The API lists newest first, while workers take the oldest waiting task.
      for (const task of [...transferring, ...waiting.reverse(), ...pausedTasks, ...history]) {
        let row = previous.get(task.id);
        if (!row) {
          row = el("div", "magnet-task");
          row.dataset.id = task.id;
          const description = el("div", "magnet-description");
          description.append(el("strong", "magnet-name"), el("bdi", "magnet-path lifecycle-note"),
            el("span", "magnet-status lifecycle-note"), el("progress", "magnet-progress"), el("p", "magnet-task-error"));
          const actions = el("div", "magnet-actions");
          const main = btn("", null, () => taskAction(row, main.dataset.action));
          const extra = btn("", null, () => taskAction(row, extra.dataset.action), "text-button magnet-secondary");
          actions.append(main, extra);
          row.append(description, actions);
        }
        previous.delete(task.id);
        row.task = task;
        if (row !== next) list.insertBefore(row, next);
        next = row.nextElementSibling;
        row.querySelector(".magnet-name").textContent = task.name || "磁力下载";
        row.querySelector(".magnet-path").textContent = "/" + task.dir;
        const total = Number(task.total_bytes) || 0, completed = Number(task.completed_bytes) || 0;
        const hasConnections = hasPeerCount(task);
        const label = taskLabel(task);
        const status = [translation[label] || label];
        if (task.status === "downloading" && hasConnections) {
          const key = task.metadata_connections ? "已连接 {n} 个节点" : "暂未连上节点";
          status.push((translation[key] || key).replace("{n}", task.metadata_connections));
        }
        const paused = task.status === "paused";
        if ((pausable(task) || paused || task.has_partial) && (total || completed)) {
          status.push(total ? bytes(completed) + " / " + bytes(total) : bytes(completed));
          if (completed < total && completed >= total * 0.99)
            status.push((translation["剩余 {size}"] || "剩余 {size}").replace("{size}", bytes(total - completed)));
        }
        if (task.status === "downloading" && !hasConnections && Number.isSafeInteger(task.download_bytes_per_second) && task.download_bytes_per_second >= 0) {
          status.push(bytes(task.download_bytes_per_second) + "/s");
          const peers = task.transfer_connections;
          if (task.download_bytes_per_second === 0 && completed < total && Number.isSafeInteger(peers) && peers >= 0) {
            if (peers > 0) status.push((translation["已连接 {n} 个节点"] || "已连接 {n} 个节点").replace("{n}", peers));
            const key = peers ? "等待剩余分片" : "等待下载节点";
            status.push(translation[key] || key);
          }
        }
        row.querySelector(".magnet-status").textContent = status.join(" · ");
        const progress = row.querySelector("progress");
        progress.hidden = task.status !== "downloading" && !(paused && total);
        progress.setAttribute("aria-label", paused ? translation["已暂停"] || "已暂停" : translation["下载中"] || "下载中");
        if (total) { progress.max = total; progress.value = completed; }
        else progress.removeAttribute("value");
        const failure = row.querySelector(".magnet-task-error");
        failure.textContent = task.error || "";
        failure.hidden = !task.error;
        const [main, extra] = row.querySelectorAll("button");
        let primary, secondary;
        if (pausable(task)) primary = ["pause", "暂停下载"];
        else if (paused) primary = ["resume", "继续下载"];
        else if (task.status === "failed" && task.retryable) primary = ["retry", task.has_partial ? "继续下载" : "重试下载"];
        else if (task.status === "cancelled") primary = ["delete", "删除任务"];
        else if (task.status === "done" && can("files")) {
          if (task.result?.is_dir) primary = ["open", "打开文件夹"];
          else if (task.result && can("file")) primary = ["open", "打开文件"];
          else primary = ["album", "查看相册"];
        }
        if (pausable(task) || paused) secondary = ["cancel", "取消下载"];
        else if (task.status === "failed" && task.has_partial) secondary = ["discard", "清除未完成文件"];
        else if (task.status === "done" || task.status === "failed") secondary = ["delete", "移除记录"];
        for (const [button, choice] of [[main, primary], [extra, secondary]]) {
          button.hidden = !choice;
          button.disabled = pendingActions.has(task.id);
          if (choice) {
            button.dataset.action = choice[0];
            button.textContent = translation[choice[1]] || choice[1];
          }
        }
      }
      for (const row of previous.values()) row.remove();
    }
    function schedulePoll(delay, checkSession = false) {
      if (!document.hidden && (checkSession || running.size || dialog.open)) poll = setTimeout(loadTasks, delay, checkSession);
    }
    async function refreshChangedAlbums(changed, outputs) {
      await initialAlbumLoad?.catch(() => {});
      S.directoryCache.clear();
      const containing = changed.find(task => task.result?.is_dir &&
        (S.dir === task.result.path || S.dir.startsWith(task.result.path + "/")));
      if (!containing && !changed.some(task => task.dir === S.dir)) {
        if (changed.some(task => task.result?.is_dir !== false)) run(loadTree);
        if (S.searchSubalbums && S.search.trim() && changed.some(task => !S.dir || task.dir.startsWith(S.dir + "/")))
          scheduleSubalbumSearch();
        return;
      }
      run(loadTree);
      const visit = directoryVisit;
      try {
        await reloadCurrentDirectory();
      } catch (err) {
        if (err.status !== 404 || !containing || outputs.has(containing.id) || visit !== directoryVisit ||
            document.querySelector("dialog[open]:not(#magnet-dialog)")) throw err;
        // Cancellation can remove the folder being browsed. Replace the dead history entry
        // and leave the magnet draft available when the user next opens the queue.
        if (dialog.open) dialog.close();
        const dir = containing.dir, view = recentDirectoryView(dir);
        history.replaceState({ dir, visit: view?.visit, view }, "", albumURL(dir));
        await navigate(dir, false);
        toast("下载目录已移除，已返回所属相册");
      }
    }
    async function loadTasks(checkSession = false) {
      clearTimeout(poll);
      request?.abort();
      if (document.hidden || (!checkSession && (!login.hidden || (!dialog.open && !running.size)))) return;
      const controller = request = new AbortController();
      const overdue = new DOMException("Magnet status request timed out", "TimeoutError");
      const deadline = setTimeout(() => controller.abort(overdue), requestTimeout);
      try {
        let renewedToken;
        if (checkSession) {
          const session = await api("session", {probe: 1}, "GET", false, controller.signal);
          if (controller.signal.aborted) return;
          if (!session.authenticated) return blockDownloads("登录已失效，请重新登录查看下载进度。");
          if (session.username !== C.username || !session.upload_scope || session.upload_scope !== C.upload_scope)
            return blockDownloads("账户或资料目录已更改，请打开当前账户的相册。", true);
          renewedToken = session.csrf_token;
        }
        const { tasks } = await api("magnet_list", {}, "POST", false, controller.signal);
        if (controller.signal.aborted) return;
        if (renewedToken) {
          C.session_token = renewedToken;
          login.hidden = true;
          submit.disabled = input.readOnly;
        }
        const changed = tasks.filter(task => running.has(task.id) && task.status === "done");
        if (!dialog.open) {
          const failed = tasks.filter(task => running.has(task.id) && task.status === "failed");
          if (failed.length) {
            const message = translation["{n} 项磁力下载失败"] || "{n} 项磁力下载失败";
            const review = btn("查看任务", null, async () => {
              review.closest(".toast")?.remove();
              await openQueue();
              const row = [...list.children].find(row => row.dataset.id === failed[0].id);
              if (dialog.open && row) {
                row.scrollIntoView({ block: "center" });
                row.querySelector("button:not([hidden])")?.focus({ preventScroll: true });
              }
            }, "toast-link");
            toast(message.replace("{n}", failed.length), true, review);
          }
        }
        const outputs = new Map();
        for (const task of tasks) {
          if (task.files_visible !== true || task.status === "done") continue;
          outputs.set(task.id, task);
          if (!visibleOutputs.has(task.id)) changed.push(task);
        }
        for (const [id, task] of visibleOutputs) if (!outputs.has(id)) changed.push(task);
        visibleOutputs = outputs;
        const activeTasks = tasks.filter(active);
        track(activeTasks.map(task => task.id));
        updateActivity(activeTasks);
        if (dialog.open) {
          renderTasks(tasks);
          note.hidden = tasks.length > 0;
          const message = tasks.length ? "" : translation["暂无下载任务"] || "暂无下载任务";
          if (note.textContent !== message) note.textContent = message;
        }
        // An idle, open queue can still receive tasks from another device.
        schedulePoll(running.size ? 2000 : 10000);
        if (changed.length) run(() => refreshChangedAlbums(changed, outputs));
      } catch (err) {
        if (request !== controller || (controller.signal.aborted && controller.signal.reason !== overdue)) return;
        reportRequestError(err, () => schedulePoll(5000, checkSession));
      } finally { clearTimeout(deadline); }
    }
    $("magnet-form").addEventListener("submit", async event => {
      event.preventDefault();
      if (submit.disabled) return;
      const lines = input.value.split("\n");
      const trimmed = lines.map(line => line.trim());
      const invalid = trimmed.findIndex(link => link && !/^magnet:\?/i.test(link));
      const links = [...new Set(trimmed.filter(Boolean))];
      if (!links.length || invalid >= 0) {
        const locate = lines.length > 1 && invalid >= 0;
        const message = locate ? "第 {n} 行不是磁力链接，请修改或删除这一行" : "请粘贴磁力链接";
        input.setCustomValidity((translation[message] || message).replace("{n}", invalid + 1));
        input.reportValidity();
        if (locate) {
          const start = lines.slice(0, invalid).reduce((offset, line) => offset + line.length + 1, 0);
          input.setSelectionRange(start, start + lines[invalid].length);
          input.scrollTop = invalid * parseFloat(getComputedStyle(input).lineHeight);
          input.scrollLeft = 0;
        }
        return;
      }
      input.readOnly = submit.disabled = true;
      showError();
      receipt.hidden = true;
      const target = album;
      let consumed = 0, added = 0, existing = 0, resumed = 0;
      try {
        for (const magnet of links) {
          const { task, already_exists, trackers_added, resumed: continued } = await api("magnet_add", { dir: target, magnet });
          if (active(task)) track([...running, task.id]);
          if (continued) resumed++;
          else if (already_exists) existing++;
          else added++;
          if (links.length > 1) {
            const message = resumed ? "已添加 {added} 项，继续 {resumed} 项，已有 {existing} 项" : "已添加 {added} 项，已有 {existing} 项";
            receipt.textContent = (translation[message] || message).replace("{added}", added).replace("{resumed}", resumed).replace("{existing}", existing);
          } else if (continued) {
            receipt.textContent = translation["已继续原任务，保留已下载的分片"] || "已继续原任务，保留已下载的分片";
          } else if (already_exists) {
            const message = trackers_added ? "已为原任务补充 {n} 个 Tracker" : "任务已存在，链接中没有新的 Tracker";
            receipt.textContent = (translation[message] || message).replace("{n}", trackers_added);
          } else {
            receipt.textContent = translation["已加入下载队列"] || "已加入下载队列";
          }
          receipt.hidden = false;
          if (links.length > 1 || !already_exists || trackers_added) consumed++;
        }
      } catch (err) {
        reportRequestError(err);
      } finally {
        if (consumed) input.value = links.slice(consumed).join("\n");
        input.readOnly = false;
        submit.disabled = !login.hidden;
        await loadTasks();
      }
    });
    input.addEventListener("input", () => { input.setCustomValidity(""); showError(); receipt.hidden = true; });
    $("magnet-close").onclick = () => dialog.close();
    window.addEventListener("popstate", () => {
      if (dialog.open) dialog.close();
    });
    dialog.addEventListener("close", () => {
      if (!dialog.open && !running.size) {
        clearTimeout(poll);
        request?.abort();
      }
    });
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) {
        clearTimeout(poll);
        request?.abort();
        activity.hidden = true;
      } else loadTasks(true);
    });
    window.addEventListener("online", () => loadTasks(true));
    function openQueue() {
      cancelResultPreview();
      album = S.dir;
      $("magnet-dir").textContent = "/" + album;
      showError();
      receipt.hidden = true;
      linkHelp.hidden = true;
      list.replaceChildren();
      note.hidden = false;
      if (login.hidden) note.textContent = "获取任务中";
      dialog.showModal();
      $("magnet-content").scrollTop = 0;
      return loadTasks(true);
    }
    loadTasks(true);
    return openQueue;
  }
  let trashItems = [], trashMatches = [], trashBusy = false, trashEmptying = false;
  let trashSort = "date", trashDesc = true, trashLayout, trashLimit = 100, trashSearch = "";
  let reviewingRestores = false;
  const reviewActions = el("p", "folder-actions");
  const reviewButton = btn("", null, () => {
    reviewingRestores = !reviewingRestores;
    renderTrash();
    if (reviewingRestores) $("trash-list").querySelector(".trash-actions button")?.focus();
    else $("trash-search").focus();
  });
  reviewActions.hidden = true;
  reviewButton.setAttribute("aria-controls", "trash-list");
  reviewActions.append(reviewButton);
  $("trash-receipt").after(reviewActions);
  let trashVisit = 0, pendingTrashAction, trashListRequest, trashLoaded = false;
  let trashHistoryID, trashRestoreTop = 0;
  const trashHistoryKey = "gallery.trashViews." + C.upload_scope;
  let trashViews = new Map();
  try { trashViews = new Map(JSON.parse(sessionStorage.getItem(trashHistoryKey) || "[]")); } catch {}
  function rememberTrashView() {
    if (!S.trash) return;
    const view = { search: trashSearch, limit: trashLimit, top: trashRestoreTop || window.scrollY,
      sort: trashSort, desc: trashDesc, layout: trashLayout };
    trashViews.delete(trashHistoryID);
    trashViews.set(trashHistoryID, view);
    if (trashViews.size > 64) trashViews.delete(trashViews.keys().next().value);
    try { sessionStorage.setItem(trashHistoryKey, JSON.stringify([...trashViews])); } catch {}
  }
  function requestedTrashView() {
    const url = new URL(location.href);
    if (url.searchParams.get("trash") !== "1") return false;
    if (!$("trash-button").hidden) return true;
    url.searchParams.delete("trash");
    history.replaceState(null, "", url);
    toast("当前账户无法使用回收站。", true);
    return false;
  }
  function setTrashView(show) {
    if (!show) rememberTrashView();
    S.trash = show;
    $("folder-view").hidden = show;
    $("trash-view").hidden = !show;
    if (show) {
      $("trash-button").setAttribute("aria-current", "page");
      $("selection-toolbar").hidden = $("selection-hidden").hidden = true;
    } else {
      $("trash-button").removeAttribute("aria-current");
      trashListRequest?.abort();
      if (albumFormOpen) closeForm();
      clearTrashSelection();
      // Other clients may have recycled or restored entries while this workspace was open.
      S.directoryCache.clear();
      run(loadTree);
    }
    trashVisit++;
  }
  function updateTrashActions() {
    $("trash-view").querySelectorAll("button, input, select").forEach((button) => {
      button.disabled = trashBusy;
    });
    $("trash-empty").disabled = trashBusy || !trashLoaded || !trashItems.length;
    $("trash-empty-label").textContent = trashEmptying ? "正在清空…" : "清空回收站";
    $("trash-headings").hidden = trashLayout !== "list" || !trashMatches.length;
    $("trash-list").setAttribute("aria-busy", String(trashBusy));
    updateTrashSelection();
  }
  function rememberTrashFocus() {
    const control = document.activeElement;
    if (!$("trash-view").contains(control) || !control.matches("button,input,select")) return;
    const row = control.closest(".trash-entry"), visit = trashVisit;
    const list = $("trash-list");
    const rowIndex = row ? Array.from(list.children).indexOf(row) : 0;
    const controlIndex = row ? Array.from(row.querySelectorAll("button,input")).indexOf(control) : -1;
    return () => {
      if (visit !== trashVisit) return;
      const active = document.activeElement;
      if (active !== document.body && active.getClientRects().length) return;
      const sameRow = row && list.querySelector(`[data-id="${CSS.escape(row.dataset.id)}"]`);
      const target = control.getClientRects().length && !control.disabled ? control
        : sameRow?.querySelectorAll("button,input")[controlIndex];
      const nearby = list.children[Math.min(rowIndex, list.children.length - 1)];
      (target || nearby?.querySelector("input") || $("trash-refresh")).focus();
    };
  }
  async function runTrashAction(action) {
    if (trashBusy || !S.trash) return;
    const restoreFocus = rememberTrashFocus();
    $("trash-receipt").hidden = true;
    trashBusy = true;
    updateTrashActions();
    try {
      pendingTrashAction = action(trashVisit);
      await pendingTrashAction;
    } finally {
      trashBusy = false;
      pendingTrashAction = null;
      trashEmptying = false;
      updateTrashActions();
      restoreFocus?.();
    }
  }
  async function openTrash(push = true) {
    if ($("trash-button").hidden) return;
    closeMobileSidebar();
    const switchingVisits = !push && history.state?.trashVisit !== trashHistoryID;
    if (S.trash && trashBusy && !switchingVisits) return;
    if (!S.trash || switchingVisits) {
      if (S.trash) {
        rememberTrashView();
        trashListRequest?.abort();
        selectedTrashIDs.clear();
      }
      if (S.viewer) {
        if (!await confirmViewerClose(S.viewer)) return;
        dismissViewer();
      }
      if (albumFormOpen) closeForm();
      saveDepartingView(push);
      trashHistoryID = (!push && history.state?.trashVisit) || Math.random();
      const view = trashViews.get(trashHistoryID);
      if (push) history.pushState({ trash: true, trashVisit: trashHistoryID }, "", "?trash=1");
      else if (!history.state?.trashVisit) history.replaceState({ trash: true, trashVisit: trashHistoryID }, "");
      directoryVisit = undefined;
      cancelResultPreview();
      S.navigation++;
      S.navigationController?.abort();
      S.loading = false;
      S.virtual = null;
      clearCards();
      hideMenu();
      setTrashView(true);
      scheduleSubalbumSearch();
      updateBreadcrumbs();
      renderTree();
      trashSearch = view?.search || "";
      $("trash-search").value = trashSearch;
      trashLimit = view?.limit || 100;
      trashSort = view?.sort || "date";
      trashDesc = view?.desc ?? true;
      trashLayout = view?.layout || (["list", "image-list"].includes(S.layout) ? "list" : "grid");
      trashRestoreTop = view?.top || 0;
      $("trash-receipt").hidden = true;
      $("trash-summary").textContent = "正在加载…";
      trashItems = [];
      trashLoaded = false;
      renderTrash();
      window.scrollTo(0, 0);
      $("trash-title").focus({ preventScroll: true });
    }
    await refreshTrashWhenReady();
  }
  async function refreshTrashWhenReady() {
    const visit = trashVisit;
    if (pendingTrashAction) await pendingTrashAction.catch(() => {});
    if (!S.trash || visit !== trashVisit) return;
    await runTrashAction(loadTrash);
  }
  async function loadTrash(visit = trashVisit) {
    if (!S.trash || visit !== trashVisit) return;
    const controller = trashListRequest = new AbortController();
    let data;
    try {
      data = await api("trash_list", {}, "POST", false, controller.signal);
    } catch (error) {
      if (visit !== trashVisit) return;
      trashMatches = [];
      trashLoaded = false;
      reviewActions.hidden = true;
      const summary = $("trash-summary");
      if (error.status === 401 || error.status === 403 || error.code === "scope_changed") {
        trashItems = [];
        selectedTrashIDs.clear();
        $("trash-receipt").hidden = true;
        const signIn = error.status === 401;
        const message = signIn ? "登录已失效，请重新登录查看回收站。" :
          error.code === "scope_changed" ? "账户或资料目录已更改，请打开当前账户的相册。" : "回收站访问权限已变更。";
        const link = el("a", "text-button", signIn ? "重新登录" : "重新打开文件空间");
        link.href = signIn ? apiURL("login", { trash: "1" }) : "/?trash=1";
        summary.replaceChildren(translation[message] || message, " ", link);
      } else summary.textContent = "无法加载回收站，请刷新重试。";
      $("trash-list").replaceChildren();
      $("trash-more").hidden = true;
      updateTrashActions();
      throw error;
    } finally {
      trashListRequest = null;
    }
    if (visit !== trashVisit) return;
    trashLoaded = true;
    const previousErrors = new Map(trashItems.filter(entry => entry.restoreError).map(entry => [entry.id, entry]));
    trashItems = data.items.map(entry => {
      const name = basename(entry.path);
      const dot = name.lastIndexOf(".");
      const previous = previousErrors.get(entry.id);
      return { ...entry, basename: name, ext: !entry.is_dir && dot > 0 ? name.slice(dot + 1) : "",
        keepBoth: previous?.keepBoth, restoreError: previous?.restoreError,
        mtime: Date.parse(entry.deleted_at) / 1000, filesize: entry.size };
    });
    if (selectedTrashIDs.size) {
      const present = new Set(trashItems.map(entry => entry.id));
      for (const id of selectedTrashIDs) if (!present.has(id)) selectedTrashIDs.delete(id);
    }
    const capacity = data.max_bytes > 0 ? bytes(data.max_bytes) : (translation["不限容量"] || "不限容量");
    const summary = "{n} 项 · {used} / {capacity}。到期自动永久删除；恢复时不会覆盖同名文件。";
    $("trash-summary").textContent = (translation[summary] || summary)
      .replace("{n}", trashItems.length).replace("{used}", bytes(data.bytes)).replace("{capacity}", capacity);
    renderTrash();
    if (trashRestoreTop) {
      window.scrollTo({ top: trashRestoreTop, behavior: "instant" });
      trashRestoreTop = 0;
    }
    return data.snapshot;
  }
  function renderTrash() {
    if (!S.trash) return;
    const items = trashLoaded ? trashItems : [];
    const failed = items.filter(entry => entry.restoreError);
    if (!failed.length) reviewingRestores = false;
    const terms = searchableName(trashSearch).trim().split(/\s+/).filter(Boolean);
    trashMatches = (reviewingRestores ? failed : items.filter(entry => {
      const path = searchableName("/" + entry.path);
      return terms.every(term => path.includes(term));
    })).sort((a, b) => compareFiles(a, b, trashSort, trashDesc));
    const visible = trashMatches.slice(0, trashLimit);
    const hiddenFailures = failed.length && visible.filter(entry => entry.restoreError).length < failed.length;
    reviewActions.hidden = !reviewingRestores && !hiddenFailures;
    const returnLabel = terms.length ? "返回搜索结果" : "显示全部文件";
    reviewButton.textContent = localized(reviewingRestores ? returnLabel : "查看未恢复项");
    const list = $("trash-list");
    list.className = "files layout-" + trashLayout;
    const layout = $("trash-layout"), next = trashLayout === "list" ? "grid" : "list";
    const label = next === "grid" ? "切换为网格" : "切换为列表";
    layout.title = layout.ariaLabel = translation[label] || label;
    layout.replaceChildren(icon(layouts[trashLayout][1]), document.createTextNode(layouts[trashLayout][0]));
    $("trash-sort").value = trashSort;
    $("trash-sort-direction").style.transform = trashDesc ? "" : "rotate(180deg)";
    $("trash-sort-direction").setAttribute("aria-description", sortDirectionLabel(trashDesc));
    updateSortHeadings($("trash-headings"), trashSort, trashDesc);
    const fragment = document.createDocumentFragment();
    for (const entry of visible) fragment.append(trashCard(entry));
    if (trashLoaded && !trashMatches.length) {
      const empty = el("div", "trash-empty-state");
      empty.append(icon("folder"), el("h2", "", trashItems.length ? "没有找到匹配的文件" : "回收站是空的"));
      fragment.append(empty);
    }
    list.replaceChildren(fragment);
    $("trash-more").hidden = trashLimit >= trashMatches.length;
    updateTrashActions();
  }
  function recordRestoreError(entry, error) {
    // A failed numbered restore must allow a normal retry after the user moves the conflict.
    entry.keepBoth = error.code === "name_conflict";
    if (entry.keepBoth) {
      const key = "原位置已有同名项目。恢复的项目可以另存为带编号的名称。";
      entry.restoreError = translation[key] || key;
    } else entry.restoreError = error.message;
  }
  function refreshAfterRestore(restored) {
    // Only a confirmed destination can replace old picks. A numbered copy leaves the original intact.
    const paths = new Set(), albums = new Map();
    for (const [path, isDir] of restored) {
      if (!path) continue;
      paths.add(path);
      if (isDir) albums.set(path, null);
    }
    unselectPaths(paths);
    const activeAlbumChanged = albums.size > 0 && relocateAlbumPicks(albums);
    run(() => refresh({ activeAlbumChanged }));
  }
  async function reconcileTrashItem(entry, visit) {
    await loadTrash(visit);
    if (!S.trash || visit !== trashVisit || trashItems.some(item => item.id === entry.id)) return false;
    const key = "「{path}」已不在回收站。";
    const receipt = $("trash-receipt");
    receipt.textContent = (translation[key] || key).replace("{path}", () => entry.path);
    receipt.hidden = false;
    return true;
  }
  function trashCard(entry) {
    const row = el("article", "file-card trash-entry" + (entry.is_dir ? " is-folder" : ""));
    row.dataset.id = entry.id;
    row.setAttribute("aria-label", entry.basename);
    const preview = el("div", "file-preview");
    preview.append(icon(kind(entry)));
    const details = el("div", "file-details");
    const name = el("span", "file-name", entry.basename);
    name.title = entry.basename;
    const location = el("div", "trash-location");
    location.title = (translation["原位置"] || "原位置") + " /" + entry.path;
    const originalPath = el("bdi", "trash-path", entry.path);
    originalPath.id = "trash-path-" + entry.id;
    location.append(el("span", "", "原位置"), " /", originalPath);
    details.append(name, location);
    const deleted = el("span", "trash-date");
    const expires = Date.parse(entry.expires_at) / 1000;
    const expiry = el("span", "trash-expiry", (translation["到期"] || "到期") + " " + date(expires));
    expiry.title = date(expires, true);
    const when = el("time", "", date(entry.mtime, true));
    when.dateTime = entry.deleted_at;
    deleted.append(el("span", "trash-date-label", "删除于"), when, expiry);
    const category = entry.is_dir ? "文件夹" : "文件";
    const type = entry.ext.toUpperCase() || translation[category] || category;
    const restoreNote = el("span", "lifecycle-note trash-restore-note", entry.restoreError || "");
    restoreNote.setAttribute("role", "status");
    restoreNote.id = "trash-note-" + entry.id;
    restoreNote.hidden = !entry.restoreError;
    const restore = btn(entry.keepBoth ? "保留两份并恢复" : "恢复", "refresh", () => runTrashAction(async visit => {
      const params = { id: entry.id };
      if (entry.keepBoth) params.conflict = "keep_both";
      let result;
      try {
        result = await api("trash_restore", params);
      } catch (err) {
        recordRestoreError(entry, err);
        if (err.code === "name_conflict") {
          if (visit === trashVisit) renderTrash();
        } else {
          // Another tab may have consumed this record, or the restore reply may have been lost.
          run(refresh);
          await reconcileTrashItem(entry, visit);
        }
        return;
      }
      refreshAfterRestore([[result.path, entry.is_dir]]);
      if (visit !== trashVisit) return;
      const receipt = $("trash-receipt");
      const message = (translation["已恢复至 /{path}"] || "已恢复至 /{path}").replace("{path}", () => result.path);
      const link = albumResultLink(entry.is_dir ? result.path : parentOf(result.path));
      link.className = "button";
      receipt.replaceChildren(el("span", "", message), " ", link);
      receipt.hidden = false;
      await loadTrash(visit);
    }));
    const remove = btn("永久删除", "trash", () => runTrashAction(async visit => {
      const confirmed = await confirmItems("永久删除", [{ path: entry.path }], "此操作无法恢复。请核对清单。",
        "永久删除", true, { albumScoped: true });
      if (!confirmed) return;
      try {
        await api("trash_delete", { id: entry.id });
      } catch (error) {
        if (await reconcileTrashItem(entry, visit)) return;
        throw error;
      }
      await loadTrash(visit);
    }), "button danger-text");
    const actions = el("div", "trash-actions");
    restore.setAttribute("aria-describedby", originalPath.id + " " + restoreNote.id);
    remove.setAttribute("aria-describedby", originalPath.id);
    actions.append(restore, remove);
    row.append(trashSelectionControl(entry), preview, details, deleted, el("span", "trash-type", type),
      el("span", "trash-size", bytes(entry.size)), actions, restoreNote);
    row.onclick = event => {
      if (event.target.closest("button, label") || trashBusy || !window.getSelection().isCollapsed) return;
      row.querySelector("input").click();
    };
    return row;
  }
  async function emptyTrash() {
    await runTrashAction(async visit => {
      const snapshot = await loadTrash(visit);
      if (visit !== trashVisit || !trashItems.length) return;
      const changed = "回收站内容已变更，请重新核对清单后清空。";
      if (!snapshot) throw new Error(translation[changed] || changed);
      const confirmedIDs = new Set(trashItems.map(entry => entry.id));
      const warning = "将永久删除以下 {n} 项，包括文件夹里的所有内容。此操作无法恢复，请核对清单。";
      const confirmed = await confirmItems(
        "清空回收站",
        trashItems.map(entry => ({ path: entry.path })),
        (translation[warning] || warning).replace("{n}", trashItems.length),
        "永久清空",
        true,
        { albumScoped: true },
      );
      if (!confirmed) return;
      trashEmptying = true;
      updateTrashActions();
      let result, failure;
      try {
        result = await api("trash_empty", { snapshot });
      } catch (error) {
        failure = error;
      }
      // A failed request may already have removed some entries. Always reload
      // the actual remaining contents before permitting another operation.
      try {
        await loadTrash(visit);
      } catch {
        const message = failure ? "无法确认清空结果，请刷新回收站核对。" : "清空请求已完成，但列表刷新失败，请刷新核对。";
        throw new Error((translation[message] || message) + (failure ? " " + failure.message : ""));
      }
      if (failure?.code === "trash_changed") throw new Error(translation[changed] || changed);
      if (failure) {
        if (visit !== trashVisit) throw failure;
        if ((!failure.status || failure.status >= 500) && !trashItems.some(entry => confirmedIDs.has(entry.id))) {
          const message = "确认清单中的项目已不在当前回收站列表中。";
          const receipt = $("trash-receipt");
          receipt.textContent = translation[message] || message;
          receipt.hidden = false;
          return;
        }
        const message = "清空未完成，已刷新回收站，请核对剩余项目。";
        throw new Error((translation[message] || message) + " " + failure.message);
      }
      const message = "已永久删除 {n} 项";
      toast((translation[message] || message).replace("{n}", result.deleted));
    });
  }
  const selectedTrashIDs = new Set();
  function trashSelectionControl(entry) {
    const label = el("label", "file-check");
    const check = el("input");
    check.type = "checkbox";
    check.dataset.trashId = entry.id;
    check.setAttribute("aria-label", (translation["选择"] || "选择") + " " + entry.path);
    label.append(check);
    label.onclick = event => event.stopPropagation();
    check.onchange = () => {
      if (check.checked) selectedTrashIDs.add(entry.id);
      else selectedTrashIDs.delete(entry.id);
      updateTrashSelection();
    };
    return label;
  }
  function updateTrashSelection() {
    const count = trashLoaded ? selectedTrashIDs.size : 0;
    const toolbar = $("trash-selection-toolbar");
    const list = $("trash-list");
    const restoreFocus = S.trash && !trashBusy && !count
      ? rememberSelectionFocus(toolbar, list, $("trash-search")) : null;
    list.classList.toggle("selection-mode", count > 0);
    for (const check of list.querySelectorAll("input[data-trash-id]")) {
      check.checked = selectedTrashIDs.has(check.dataset.trashId);
      check.disabled = trashBusy;
      check.closest(".file-card").classList.toggle("selected", check.checked);
    }
    const visibleSelected = count && trashMatches.reduce((n, entry) => n + Number(selectedTrashIDs.has(entry.id)), 0);
    const hidden = count - visibleSelected;
    toolbar.hidden = !count;
    $("trash-selection-count").textContent = (translation["已选 {n} 项"] || "已选 {n} 项").replace("{n}", count);
    $("trash-selection-hidden").hidden = !hidden;
    $("trash-selection-hidden").textContent = hidden
      ? (translation["{n} 项不在当前结果中"] || "{n} 项不在当前结果中").replace("{n}", hidden) : "";
    const selectAll = $("trash-select-all");
    selectAll.checked = visibleSelected > 0 && visibleSelected === trashMatches.length;
    selectAll.indeterminate = visibleSelected > 0 && visibleSelected < trashMatches.length;
    selectAll.disabled = trashBusy || !trashMatches.length;
    restoreFocus?.();
  }
  function selectVisibleTrash(checked) {
    for (const entry of trashMatches) {
      if (checked) selectedTrashIDs.add(entry.id);
      else selectedTrashIDs.delete(entry.id);
    }
    updateTrashSelection();
  }
  function clearTrashSelection() {
    selectedTrashIDs.clear();
    updateTrashSelection();
  }
  async function actOnTrashSelection(action) {
    if (!trashLoaded) return;
    await runTrashAction(async visit => {
      const entries = trashItems.filter(entry => selectedTrashIDs.has(entry.id));
      if (!entries.length) return;
      const restore = action === "trash_restore";
      if (!restore) {
        const confirmed = await confirmItems("永久删除所选", entries.map(entry => ({ path: entry.path })),
          "以下项目将永久删除，包括所选文件夹里的内容。此操作无法恢复。", "永久删除", true, { albumScoped: true });
        if (!confirmed) return;
      }
      // A separately recycled child can only return after its parent directory exists.
      if (restore) entries.sort((a, b) => a.path.split("/").length - b.path.split("/").length);
      const restored = [];
      let completed = 0, firstFailure = "";
      let offset = 0, batchSize = 100;
      while (offset < entries.length) {
        const batch = entries.slice(offset, offset + batchSize);
        try {
          const { results } = await api(action, { ids: batch.map(entry => entry.id) });
          for (const entry of batch) {
            const result = results?.[entry.id];
            if (typeof result?.success !== "boolean") throw new Error(localized("无法确认全部操作结果。"));
            if (result.success) {
              if (restore) restored.push([result.path, entry.is_dir]);
              selectedTrashIDs.delete(entry.id);
              completed++;
            } else {
              const error = { code: result.code, message: result.error };
              if (restore) recordRestoreError(entry, error);
              const conflict = "原位置已有同名项目，可在该项的操作中选择保留两份。";
              firstFailure ||= entry.path + " · " + (error.code === "name_conflict" ? localized(conflict) : error.message);
            }
          }
          offset += batch.length;
        } catch (err) {
          if (err.status === 413 && batch.length > 1) {
            batchSize = Math.ceil(batch.length / 2);
            continue;
          }
          firstFailure ||= err.message;
          break;
        }
      }
      if (restore) refreshAfterRestore(restored);
      if (visit !== trashVisit) return;
      const key = restore ? "已恢复 {n} 项" : "已永久删除 {n} 项";
      let message = (translation[key] || key).replace("{n}", completed);
      if (firstFailure) {
        const partial = "已确认 {done} / {total} 项成功，请核对剩余项目。";
        message = (translation[partial] || partial).replace("{done}", completed).replace("{total}", entries.length) + " " + firstFailure;
      }
      const receipt = $("trash-receipt");
      receipt.textContent = message;
      receipt.hidden = false;
      await loadTrash(visit);
    });
  }
  function trashKeydown(event) {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "a") {
      event.preventDefault();
      selectVisibleTrash(true);
    } else if (event.key === "Escape") clearTrashSelection();
    else if (event.key === "Delete" && selectedTrashIDs.size) {
      event.preventDefault();
      run(() => actOnTrashSelection("trash_delete"));
    }
  }
  async function about() {
    await formDialog(
      "关于 Gallery",
      (box) => {
        box.append(
          el("p", "", "你的文件，你的空间。"),
          el("p", "", localized("版本") + " " + (C.version || "dev")),
          el("p", "build-revision", localized("提交") + " " + (C.revision || "unknown")),
          el("p", "lifecycle-note", localized("构建时间") + " " + (C.build_time || "unknown")),
          el("p", "", "支持图片、音视频、文档预览与文件管理。"),
        );
        const shortcuts = el("ul");
        [
          ["/", "搜索当前目录"],
          ["Ctrl / ⌘ + A", !S.trash && S.searchSubalbums && S.search.trim() ? "全选当前相册的匹配项" : "全选当前结果"],
          ["Esc", "关闭预览或取消选择"],
          ["← / →", "浏览上一个 / 下一个"],
          ["空格", "播放 / 暂停幻灯片"],
          ["Ctrl / ⌘ + S", "保存文本"],
        ].forEach(([key, val]) =>
          shortcuts.append(el("li", "", localized(key) + "　" + localized(val))),
        );
        box.append(shortcuts);
        return true;
      },
      { submit: "完成" },
    );
  }
  function setup() {
    const languageSelect = $("language-select");
    for (const code of new Set(["zh", "en", ...Object.keys(customLanguages), language])) {
      const label = code === "zh" ? "简体中文" : code === "en" ? "English" : code;
      languageSelect.add(new Option(label, code));
    }
    languageSelect.value = language;
    languageSelect.onchange = () => {
      storage.set("language", languageSelect.value);
      location.reload();
    };
    $("trash-select-all").onchange = event => selectVisibleTrash(event.target.checked);
    $("trash-clear-selection").onclick = clearTrashSelection;
    $("trash-restore-selected").onclick = () => run(() => actOnTrashSelection("trash_restore"));
    $("trash-delete-selected").onclick = () => run(() => actOnTrashSelection("trash_delete"));
    const openMagnetDownloads = C.magnet_download_enabled === true && can("upload") && setupMagnetDownloads();
    if (openMagnetDownloads) $("magnet-activity").onclick = () => run(openMagnetDownloads);
    $("session-user").textContent = C.is_logged_in
      ? C.username || localized("已登录")
      : localized("访客");
    $("session-link").textContent = C.is_logged_in ? "退出" : "登录";
    $("session-link").href = C.is_logged_in ? "/logout" : "/?login=1";
    if (C.is_logged_in)
      $("session-link").addEventListener("click", (event) => {
        event.preventDefault();
        run(async () => {
          const response = await fetch("/logout", {
            method: "POST",
            credentials: "same-origin",
            headers: { "X-Gallery-CSRF": C.session_token || "" },
          });
          const body = await response.json().catch(() => null);
          if (!response.ok || body?.success !== true)
            throw new Error(body?.error || "退出失败，请重试");
          location.assign("/");
        });
      });
    $("settings-button").hidden = !can("settings");
    $("trash-button").hidden = !(C.is_logged_in && can("delete") && C.trash_enabled);
    $("storage-button").hidden = !C.deployment_admin;
    loadAcknowledgments();
    updateResumeHint();
    if (!$("resume-hint").hidden) {
      updateUploadSummary();
      $("upload-panel").hidden = false;
    }
    void flushAcknowledgments();
    window.addEventListener("online", () => { void flushAcknowledgments(); });
    $("trash-button").onclick=()=>run(openTrash);
    $("storage-button").onclick=()=>run(showStorage);
    $("trash-refresh").onclick=()=>run(()=>runTrashAction(loadTrash));
    $("trash-empty").onclick=()=>run(emptyTrash);
    bindSearch($("trash-search"), query => {
      if (query === trashSearch) return;
      reviewingRestores = false;
      trashSearch = query;
      trashLimit = 100;
      renderTrash();
    });
    $("trash-layout").onclick = () => {
      trashLayout = trashLayout === "list" ? "grid" : "list";
      renderTrash();
    };
    $("trash-sort").onchange = event => {
      trashSort = event.target.value;
      renderTrash();
    };
    $("trash-sort-direction").onclick = () => { trashDesc = !trashDesc; renderTrash(); };
    $("trash-headings").onclick = event => {
      const button = event.target.closest("button[data-sort]");
      if (!button) return;
      trashDesc = trashSort === button.dataset.sort ? !trashDesc : false;
      trashSort = button.dataset.sort;
      renderTrash();
    };
    $("trash-more").onclick = () => {
      const nextIndex = trashLimit;
      trashLimit += 100;
      renderTrash();
      $("trash-list").children[nextIndex]?.querySelector("input")?.focus();
    };
    $("upload-button").hidden = !can("upload");
    $("create-button").hidden = !(can("new_file") || can("new_folder"));
    if (C.menu_enabled === false)
      document.documentElement.classList.add("sidebar-collapsed");
    syncSidebar();
    $("sidebar-toggle").onclick = () => {
      const mobile = compactNavigation.matches;
      document.documentElement.classList.toggle(mobile ? "sidebar-open" : "sidebar-collapsed");
      syncSidebar();
      if (mobile) ($("sidebar").querySelector('[aria-current="page"]') || $("refresh-tree")).focus();
    };
    $("sidebar-overlay").onclick = closeMobileSidebar;
    // Rebuild account-specific permissions and CSRF state from the document
    // when the user explicitly retries after a sign-out or account switch.
    const manualRefresh = (fn) => directorySessionError ? location.reload() : run(fn);
    $("refresh-tree").onclick = () => manualRefresh(refresh);
    $("retry-directory").onclick = () => manualRefresh(reloadCurrentDirectory);
    const themeButton = $("theme-button");
    function updateThemeButton() {
      const dark = document.documentElement.dataset.theme === "dark";
      themeButton.setAttribute("aria-pressed", String(dark));
      themeButton.replaceChildren(icon(dark ? "moon" : "sun"));
    }
    updateThemeButton();
    themeButton.onclick = () => {
      const theme =
        document.documentElement.dataset.theme === "dark" ? "light" : "dark";
      applyGalleryTheme(theme);
      updateThemeButton();
      storage.set("theme", theme);
    };
    $("fullscreen-button").onclick = () =>
      run(async () => {
        if (document.fullscreenElement) await document.exitFullscreen();
        else await document.documentElement.requestFullscreen();
      });
    for (const button of document.querySelectorAll(".search-clear")) {
      button.onclick = () => clearSearch($(button.getAttribute("aria-controls")));
    }
    bindSearch($("search"), query => {
      if (query === S.search) return;
      S.search = query;
      scheduleSubalbumSearch();
      render();
    });
    $("search").addEventListener("blur", scheduleTouchPreview);
    $("search-subalbums").onchange = e => {
      S.searchSubalbums = e.target.checked;
      scheduleSubalbumSearch();
      render();
    };
    $("retry-subalbum-search").onclick = () => scheduleSubalbumSearch(subalbumRequest?.restoreTop);
    $("jump-subalbums").onclick = () => {
      $("subalbum-heading").scrollIntoView({ block: "start" });
      $("subalbum-heading").focus({ preventScroll: true });
    };
    $("back-to-search").onclick = () => {
      $("search").scrollIntoView({ block: "center" });
      $("search").focus({ preventScroll: true });
    };
    function setPhotosOnly(enabled) {
      S.photosOnly = enabled;
      scheduleSubalbumSearch();
      history.replaceState({ ...history.state, view: currentDirectoryView() }, "");
      render();
    }
    $("photos-only").onclick = () => setPhotosOnly(!S.photosOnly);
    $("show-other-matches").onclick = () => {
      setPhotosOnly(false);
      $("photos-only").focus({ preventScroll: true });
    };
    $("sort").onchange = (e) => setSort(e.target.value, S.desc);
    $("sort-direction").onclick = () => {
      if (S.sort !== "random") return setSort(S.sort, !S.desc);
      shuffleSeed = Math.floor(Math.random() * 2 ** 32);
      for (const file of S.files) S.random.set(file.path, shuffleRank(file.basename));
      history.replaceState({ ...history.state, shuffleSeed, view: currentDirectoryView() }, "");
      render();
    };
    for (const button of $("list-heading").querySelectorAll("button[data-sort]")) {
      button.onclick = () => setSort(button.dataset.sort, button.dataset.sort === S.sort && !S.desc);
    }
    $("layout-button").onclick = () => {
      const items = Object.entries(layouts).map(([key, [label, ic]]) => ({
        label,
        icon: ic,
        active: S.layout === key,
        fn: () => {
          S.layout = key;
          storage.set("layout", key);
          render();
        },
      }));
      if (touchPlayback.matches && allowAutomaticClips() && C.ffmpeg && can("file") &&
          C.load_images !== false && C.image_resize_enabled !== false)
        items.push({ separator: true }, {
          label: touchPreviews ? "关闭视频自动预览" : "开启视频自动预览",
          icon: "video",
          fn: () => {
            touchPreviews = !touchPreviews;
            storage.set("touchPreviews", String(touchPreviews));
            finishedTouchCard = null;
            if (touchPreviews) scheduleTouchPreview();
          },
        });
      menu(items, $("layout-button"));
    };
    $("create-button").onclick = () =>
      menu(
        [
          can("new_folder") && {
            label: "新建文件夹",
            icon: "folder",
            fn: () => createFile(true),
          },
          can("new_file") && {
            label: "新建文本文件",
            icon: "file",
            fn: () => createFile(false),
          },
        ],
        $("create-button"),
      );
    $("upload-button").onclick = () => $("file-input").click();
    $("more-button").onclick = () =>
      menu(
        [
          S.visible.length > 0 && {
            label: S.searchSubalbums && S.search.trim() ? "全选当前相册的匹配项" : "选择全部",
            icon: "select",
            fn: selectVisibleFiles,
          },
          { label: "刷新当前目录", icon: "refresh", fn: () => manualRefresh(refresh) },
          can("download") &&
            can("mass_download") && {
              label: "下载当前文件夹",
              icon: "download",
              fn: () =>
                downloadFiles([
                  { path: S.dir, basename: basename(S.dir), is_dir: true },
                ]),
            },
          {
            label: "复制目录链接",
            icon: "link",
            fn: () => copyLinks([{ path: S.dir, is_dir: true }]),
          },
          openMagnetDownloads && { label: "磁力下载", icon: "download", fn: openMagnetDownloads },
          can("upload") && {
            label: "上传文件夹",
            icon: "folder",
            fn: () => $("folder-input").click(),
          },
          can("upload") && hasUploadQueue() && {
            label: "查看上传队列",
            icon: "list",
            fn: showUploadQueue,
          },
          can("tests") && {
            label: "运行诊断",
            icon: "activity",
            fn: showDiagnostics,
          },
          (can("tasks") || C.clean_cache_allow_manual) && {
            label: "清理缓存",
            icon: "refresh",
            className: "clean-cache",
            disabled: $("settings-cache").hasAttribute("aria-busy"),
            fn: cleanCache,
          },
        ],
        $("more-button"),
      );
    $("select-all").onchange = (e) => selectVisibleFiles(e.target.checked);
    $("clear-selection").onclick = clearSelection;
    $("dialog-close").onclick = () => closeForm();
    $("dialog-cancel").onclick = () => closeForm();
    $("form-dialog").addEventListener("cancel", (e) => {
      e.preventDefault();
      closeForm();
    });
    $("dialog-form").onsubmit = (e) => {
      e.preventDefault();
      try {
        closeForm(dialogValidate?.());
      } catch (err) {
        toast(err.message, true);
      }
    };
    $("viewer-close").onclick = () => run(closeViewer);
    // A tap or Space activates on release. Keep the same photo under the button.
    const pickPhoto = $("viewer-select");
    pickPhoto.onpointerdown = e => { if (e.button === 0) pauseSlideshow(S.viewer); };
    pickPhoto.onkeydown = e => { if (e.key === " ") pauseSlideshow(S.viewer); };
    pickPhoto.onclick = () => {
      pauseSlideshow(S.viewer);
      toggleSelection(S.viewer.file);
    };
    $("viewer-prev").onclick = () => run(() => stepViewer(-1));
    $("viewer-next").onclick = () => run(() => stepViewer(1));
    $("viewer").addEventListener("cancel", (e) => {
      e.preventDefault();
      run(closeViewer);
    });
    for (const input of [$("file-input"), $("folder-input")]) {
      // The active album can change while the picker is open.
      let destination;
      input.onclick = () => { destination = S.dir; };
      input.oncancel = () => { destination = undefined; };
      input.onchange = () => {
        queueFiles([...input.files], destination);
        destination = undefined;
        input.value = "";
      };
    }
    $("upload-pause").onclick = () => {
      S.uploadPaused = !S.uploadPaused;
      if(S.uploadPaused) S.uploadQueue.filter(q=>q.resumable && q.status==="uploading").forEach(q=>{
        q.pauseRequested=true; q.xhr?.abort(); q.abortHash?.();
      });
      $("upload-pause").textContent = S.uploadPaused ? "继续" : "暂停";
      if (!S.uploadPaused) run(processUploads);
    };
    $("upload-close").onclick = closeUploadQueue;
    $("upload-panel").onkeydown = (e) => {
      // Queue controls must not trigger file shortcuts in the album or trash.
      e.stopPropagation();
      if (e.key === "Escape" && !e.isComposing) {
        e.preventDefault();
        closeUploadQueue();
      }
    };
    $("upload-retry").onclick = () => {
      // Only a retry of an upload may resume the queue.
      let resume = false;
      for (const q of [...failedUploads]) {
        if (q.retryCancel) run(() => cancelUpload(q));
        else {
          retryUpload(q);
          resume = true;
        }
      }
      if (!resume) return;
      S.uploadPaused = false;
      $("upload-pause").textContent = "暂停";
      run(processUploads);
    };
    $("upload-clear-completed").onclick = clearCompletedUploads;
    $("settings-button").onclick = () => run(openSettings);
    $("about-button").onclick = () => run(about);
    $("settings-close").onclick = () =>
      run(async () => {
        if (S.settingsSaving) return;
        if (
          settingsDirty() &&
          !(await confirmItems(
            "放弃未保存的设置",
            [],
            "关闭设置会放弃尚未保存的修改。",
            "关闭",
          ))
        )
          return;
        $("settings-dialog").close();
      });
    $("settings-dialog").addEventListener("cancel", (e) => {
      e.preventDefault();
      $("settings-close").click();
    });
    $("settings-global").onclick = () => run(() => selectSettings("default"));
    $("settings-add-user").onclick = () => run(addUser);
    $("settings-rename-user").onclick = () => run(renameUser);
    $("settings-delete-user").onclick = () => run(removeUser);
    $("settings-editor").oninput = () => {
      if (S.settingsSaving) return;
      $("settings-save").disabled = !settingsDirty();
      if (!$("settings-cache").hasAttribute("aria-busy") || $("settings-message").classList.contains("error"))
        setSettingsMessage("");
    };
    $("settings-save").onclick = () =>
      run(async () => {
        try {
          await saveSettings();
        } catch (e) {
          setSettingsMessage(e.message, true);
          throw e;
        }
      });
    $("settings-diagnostics").onclick = () => run(showDiagnostics);
    $("settings-cache").onclick = cleanCache;
    document.addEventListener("pointerdown", (e) => {
      if (
        menuState &&
        !$("context-menu").contains(e.target) &&
        !menuState.trigger.contains(e.target)
      )
        hideMenu();
    });
    window.addEventListener("resize", () => {
      if (videoPreview?.touch) stopVideoPreview();
      if (menuState && (menuState.width !== innerWidth || menuState.height !== innerHeight)) hideMenu();
      scheduleRender();
    });
    window.addEventListener("scroll", () => {
      stopVideoPreview();
      if (previewTouch) {
        scrollTouchX = previewTouch.x;
      } else scheduleTouchPreview();
      // Scrolling a trigger into view can dispatch its scroll event after the click.
      if (menuState && (menuState.x !== window.scrollX || menuState.y !== window.scrollY)) hideMenu();
      scheduleViewport();
    }, { passive: true });
    const selectionBars = [...document.querySelectorAll(".selection-toolbar")];
    const measureSelection = new ResizeObserver(() => {
      const height = Math.max(...selectionBars.map(bar => bar.offsetHeight));
      document.documentElement.style.setProperty("--selection-toolbar-height", height + "px");
    });
    selectionBars.forEach(bar => measureSelection.observe(bar, { box: "border-box" }));
    let observedWidth = $("files").clientWidth;
    new ResizeObserver(() => {
      const width = $("files").clientWidth;
      if (Math.abs(width - observedWidth) > 0.5) {
        observedWidth = width;
        scheduleRender();
      } else scheduleViewport();
    }).observe($("files"));
    history.scrollRestoration = "manual";
    window.addEventListener("pagehide", rememberAlbumView);
    window.addEventListener("pagehide", rememberTrashView);
    window.addEventListener("popstate", () => run(followHistory));
    document.addEventListener("keydown", (e) => {
      const typing =
        e.target.matches("input:not([type=checkbox]),textarea,select") || e.target.isContentEditable;
      if (menuState) {
        if (e.key === "Escape" || e.key === "Tab") {
          if (e.key === "Escape") e.preventDefault();
          hideMenu(true);
        } else if (["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) {
          e.preventDefault();
          const items = Array.from($("context-menu").querySelectorAll("button"));
          const current = items.indexOf(document.activeElement);
          const next = e.key === "Home" ? 0 : e.key === "End" ? items.length - 1 :
            (current + (e.key === "ArrowDown" ? 1 : -1) + items.length) % items.length;
          items[next]?.focus();
        }
        return;
      }
      if ($("form-dialog").open || $("settings-dialog").open || $("magnet-dialog").open) return;
      if (S.viewer) {
        if (e.defaultPrevented) return;
        if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "s" &&
            S.viewer.textDocument && can("text_edit")) {
          e.preventDefault();
          run(saveEditor);
          return;
        }
        if (typing || e.target.closest("audio,video") || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
        if (e.key === "ArrowLeft") {
          e.preventDefault();
          run(() => stepViewer(-1));
        }
        if (e.key === "ArrowRight") {
          e.preventDefault();
          run(() => stepViewer(1));
        }
        if (e.key === " " && !e.target.closest("button,a[href]") && kind(S.viewer.file) === "image") {
          e.preventDefault();
          toggleSlideshow();
        }
        return;
      }
      if (document.documentElement.classList.contains("sidebar-open")) {
        if (e.key === "Escape") {
          e.preventDefault();
          closeMobileSidebar();
        }
        return;
      }
      // Some browsers leave search fields unchanged on Escape. Let the IME handle it while composing.
      if (e.key === "Escape" && !e.isComposing && e.target.matches(".searchbox input") && e.target.value) {
        e.preventDefault();
        clearSearch(e.target);
        return;
      }
      if (typing || (S.trash && trashBusy)) return;
      if (e.key === "/") {
        if (e.defaultPrevented || e.isComposing || e.altKey || e.ctrlKey || e.metaKey) return;
        e.preventDefault();
        const search = $(S.trash ? "trash-search" : "search");
        search.focus();
        search.select();
        return;
      }
      if (S.trash) return trashKeydown(e);
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "a") {
        e.preventDefault();
        selectVisibleFiles();
      } else if (e.key === "Escape") {
        clearSelection();
      } else if (e.key === "Delete" && S.selected.size && can("delete")) {
        e.preventDefault();
        run(() => deleteFiles(selectedFiles()));
      } else if (e.key === "F2" && S.selected.size === 1 && can("rename")) {
        e.preventDefault();
        run(() => renameFile(selectedFiles()[0]));
      }
    });
    const canDropFiles = () => !S.trash && can("upload") && !document.querySelector("dialog[open]");
    const hasDraggedFiles = (e) => [...e.dataTransfer.types].includes("Files");
    let dragDepth = 0;
    document.addEventListener("dragenter", (e) => {
      if (hasDraggedFiles(e)) {
        e.preventDefault();
        dragDepth++;
        if (canDropFiles()) $("drop-overlay").hidden = false;
      }
    });
    document.addEventListener("dragover", (e) => {
      if (hasDraggedFiles(e)) e.preventDefault();
    });
    document.addEventListener("dragleave", () => {
      dragDepth = Math.max(0, dragDepth - 1);
      if (!dragDepth) $("drop-overlay").hidden = true;
    });
    document.addEventListener("drop", (e) => {
      if (!hasDraggedFiles(e)) return;
      e.preventDefault();
      dragDepth = 0;
      $("drop-overlay").hidden = true;
      if (canDropFiles()) run(() => dropFiles(e.dataTransfer));
    });
    window.addEventListener("beforeunload", (e) => {
      if (
        S.viewer?.dirty ||
        ($("settings-dialog").open && settingsDirty()) ||
        S.uploadRunning ||
        S.uploadQueue.some((q) => q.status === "waiting")
      ) {
        e.preventDefault();
        e.returnValue = "";
      }
    });
    if (Array.isArray(C.audio_files) && C.audio_files.length) {
      const box = el("div", "background-audio"),
        audio = document.createElement("audio"),
        select = document.createElement("select");
      audio.controls = true;
      audio.preload = "none";
      audio.src = C.audio_files[0];
      audio.setAttribute("aria-label", "背景音乐");
      select.setAttribute("aria-label", "选择背景音乐");
      C.audio_files.forEach((url, i) => {
        const option = document.createElement("option");
        option.value = String(i);
        try {
          option.textContent = decodeURIComponent(url.split("/").pop());
        } catch {
          option.textContent = url.split("/").pop();
        }
        select.append(option);
      });
      let index = 0;
      const play = () => {
        select.value = String(index);
        audio.src = C.audio_files[index];
        audio.play().catch(() => {});
      };
      select.onchange = () => {
        index = Number(select.value);
        play();
      };
      audio.onended = () => {
        index = (index + 1) % C.audio_files.length;
        play();
      };
      box.append(select, audio);
      $("sidebar").querySelector(".sidebar-bottom").prepend(box);
    }
  }
  setup();
  document.documentElement.lang = language;
  if (Object.keys(translation).length) {
    translateUI();
    let pending = false;
    const uploadPanel = $("upload-panel");
    new MutationObserver((mutations) => {
      if (pending) return;
      if (mutations.every((m) => uploadPanel.contains(m.target))) {
        // A progress tick in a translated UI only changes one row.
        for (const m of mutations) {
          if (m.type === "characterData") translateUI(m.target.parentElement);
          for (const node of m.addedNodes) {
            const root = node.nodeType === Node.ELEMENT_NODE ? node : node.parentElement;
            if (root) translateUI(root);
          }
        }
        return;
      }
      pending = true;
      queueMicrotask(() => {
        pending = false;
        translateUI();
      });
    }).observe(document.body, {
      childList: true,
      subtree: true,
      characterData: true,
    });
  }
  let initialAlbumLoad;
  run(async () => {
    const query = new URLSearchParams(location.search);
    if (requestedTrashView()) {
      await Promise.all([openTrash(false), loadTree()]);
      return;
    }
    const sharedPhoto = query.has("photo"), sharedAlbum = query.has("album");
    const dir = C.query_path_invalid ? "" : (sharedPhoto || sharedAlbum) ? C.start_path : history.state?.dir ?? initialDir;
    if (sharedPhoto) {
      const preview = !C.query_path_invalid && C.shared_photo;
      if (!preview || history.state?.dir !== dir || history.state?.preview !== preview) {
        // Give a fresh link an album entry to close back to. Keep its photo
        // URL current even if the recipient reloads while the album streams.
        const link = location.href;
        history.replaceState({ dir }, "", albumURL(dir));
        if (preview) history.pushState({ dir, preview }, "", link);
        else toast("照片不存在或无权查看", true);
      }
    } else if (C.query_path_invalid && (sharedAlbum || query.has("dir"))) {
      history.replaceState({ dir }, "", albumURL(dir));
      if (sharedAlbum) toast("相册不存在或无权查看", true);
    } else if (history.state?.dir !== dir) history.replaceState({ dir }, "");
    initialAlbumLoad = navigate(dir, false);
    await Promise.all([initialAlbumLoad, loadTree()]);
    if (C.query_path_invalid && !sharedPhoto && !sharedAlbum) toast("请求的目录不存在，已返回文件空间", true);
  });
})();
