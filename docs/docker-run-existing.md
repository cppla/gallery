# 用 Docker 更新已有 Gallery

本例适用于将宿主机资料目录挂载到 `/data`、以 `33:33` 运行、通过环境变量配置管理员的部署。以下命令在 Linux 宿主机的同一个 Bash 会话中执行。更新前按原有方式备份资料，保留当前启动参数。

## 1. 核对现有挂载和账户

填写现有容器名、宿主端口和原管理员用户名。最后一行会提示输入原密码，输入时屏幕没有回显。

```bash
GALLERY_CONTAINER='替换成现有容器名'
GALLERY_HOST_PORT=8884
GALLERY_LOGIN='替换成原管理员用户名'

GALLERY_DATA_DIR=$(docker container inspect --format '{{range .Mounts}}{{if and (eq .Type "bind") (eq .Destination "/data")}}{{.Source}}{{end}}{{end}}' "$GALLERY_CONTAINER")
docker port "$GALLERY_CONTAINER" 8080/tcp
stat -c '%u:%g %n' "${GALLERY_DATA_DIR:?请核对原容器的 /data 宿主机目录挂载}"
IFS= read -rs -p '原 Gallery 管理员密码（输入后回车） ' GALLERY_PASSWORD
```

确认映射端口、资料路径以及 UID/GID 与原部署相符。启动服务的 UID/GID 需要有权读写资料目录。原部署若还有其他环境变量或单独的 state 挂载，也应沿用原参数。

## 2. 拉取已发布的镜像，保留旧容器

```bash
GALLERY_OLD_CONTAINER="${GALLERY_CONTAINER}-old-$(date +%Y%m%d-%H%M%S)"
test -d "${GALLERY_DATA_DIR:?请先核对资料目录}" && \
  test -n "${GALLERY_PASSWORD:?请先输入原管理员密码}" && \
  docker pull cppla/gallery:latest && \
  docker update --restart=no "$GALLERY_CONTAINER" && \
  docker stop --timeout 30 "$GALLERY_CONTAINER" && \
  docker rename "$GALLERY_CONTAINER" "$GALLERY_OLD_CONTAINER" && \
  printf '保留的旧容器为 %s\n' "$GALLERY_OLD_CONTAINER"
```

拉取成功后才会停服。Gallery 最多等待 20 秒让正在处理的 HTTP 请求结束，此处为容器预留 30 秒。记录输出的旧容器名，以便回滚。旧容器已关闭自动重启，宿主机重启时会由新容器占用原端口。

## 3. 启动新容器

```bash
GALLERY_PASSWORD="${GALLERY_PASSWORD:?请先输入原管理员密码}" \
docker run -d --restart=unless-stopped --init \
  --name "$GALLERY_CONTAINER" \
  --user 33:33 \
  -p "${GALLERY_HOST_PORT}:8080" \
  -v "${GALLERY_DATA_DIR:?请先核对资料目录}:/data" \
  -e GALLERY_STATE_DIR=/tmp/gallery-state \
  -e "GALLERY_USERNAME=${GALLERY_LOGIN:?请填写原管理员用户名}" \
  -e GALLERY_PASSWORD \
  -e GALLERY_ALLOW_ALL=true \
  -e GALLERY_ALLOW_SETTINGS=false \
  -e GALLERY_UPLOAD_MAX_FILESIZE=21474836480 \
  -e GALLERY_MAX_REQUEST_BYTES=21474836480 \
  -e GALLERY_UPLOAD_RESUME_MAX_BYTES=21474836480 \
  -e GALLERY_MEDIA_MAX_FILESIZE=21474836480 \
  -e GALLERY_MEDIA_CONCURRENCY=2 \
  -e GALLERY_IMAGE_RESIZE_MEMORY_LIMIT=4096 \
  cppla/gallery:latest && unset GALLERY_PASSWORD
```

这组参数将单文件、单次请求体、全局续传预留额度都设为 **20 GiB**。登录后网页自动对大于 8 MiB 的文件分片，单个 20 GiB 文件需要全部续传额度。普通 multipart 请求还包含表单开销，其中的文件需略小于 20 GiB。视频封面和悬停预览支持最大 20 GiB 的源文件。示例允许同时处理 2 项媒体任务，单个栅格图片任务的内存预算为 4096 MiB。内存较小的主机可以将并发改为 1。其他参数见[功能与配置清单](features.md)。

使用相同的 `/data` 挂载、容器内路径和管理员账户后，原相册、媒体缓存、回收站、续传分片和磁力任务都随资料保留。新容器使用自己的 `/tmp/gallery-state` 保存运行时设置和媒体处理临时文件。此示例由环境变量提供账户，并关闭网页设置和账户管理。升级后需重新登录。

## 4. 检查新容器与 Nginx 入口

```bash
curl --fail --show-error --silent "http://127.0.0.1:${GALLERY_HOST_PORT}/healthz"
docker logs --tail=50 "$GALLERY_CONTAINER"
docker top "$GALLERY_CONTAINER" -eo pid,uid,gid,args
```

健康接口应返回包含 `"status":"ok"` 和版本号的 JSON。在原站点重新登录，打开已有相册确认文件可读。

如果 Nginx 转发到原宿主端口，可沿用 upstream。要让通过代理的请求也能达到 20 GiB，各层 Nginx 的 `client_max_body_size` 应允许 20 GiB，例如 `client_max_body_size 20g;`。HTTPS Cookie 和代理配置见 [README](../README.md#nginx-https-入口)。

原入口若通过 `alias` 直接提供资料文件，应改为由 Gallery 提供。保留独立 Nginx Basic Auth 并使用 Gallery 网页登录时，可在入口认证后清除转发的认证头。使用 Gallery API Basic Auth 的入口需保留该头。

```nginx
proxy_set_header Authorization "";
```

## 5. 需要回滚时恢复旧容器

沿用第 2 步的 `GALLERY_OLD_CONTAINER`。如果已更换 Shell，先重新设置 `GALLERY_CONTAINER`，并将 `GALLERY_OLD_CONTAINER` 设为先前记录的旧容器名。

```bash
restore_gallery() {
  docker container inspect "${GALLERY_OLD_CONTAINER:?请指定保留的旧容器名}" >/dev/null || return 1
  if docker container inspect "${GALLERY_CONTAINER:?请指定原容器名}" >/dev/null 2>&1; then
    local failed_container="${GALLERY_CONTAINER}-new-$(date +%Y%m%d-%H%M%S)"
    docker update --restart=no "$GALLERY_CONTAINER" &&
      docker stop --timeout 30 "$GALLERY_CONTAINER" &&
      docker rename "$GALLERY_CONTAINER" "$failed_container" || return 1
  fi
  docker rename "$GALLERY_OLD_CONTAINER" "$GALLERY_CONTAINER" &&
    docker update --restart=unless-stopped "$GALLERY_CONTAINER" &&
    docker start "$GALLERY_CONTAINER"
}
restore_gallery
```

旧容器会使用原有镜像、参数和容器内的 state。新旧版本共用宿主机资料目录，升级期间的文件修改会保留。需要恢复历史文件内容时，使用资料备份。

## 6. 升级成功后按需清理

确认新容器健康、原相册可读且已无需回滚后，可删除第 2 步保留的旧容器。下面按 ID 比较新旧镜像，仅清理已经没有标签的旧版本。若其他容器仍引用它，Docker 会保留该镜像。

```bash
GALLERY_OLD_IMAGE=$(docker container inspect --format '{{.Image}}' "${GALLERY_OLD_CONTAINER:?请指定保留的旧容器名}") &&
  GALLERY_NEW_IMAGE=$(docker container inspect --format '{{.Image}}' "${GALLERY_CONTAINER:?请指定新容器名}") &&
  docker rm "$GALLERY_OLD_CONTAINER" &&
  if [ "$GALLERY_OLD_IMAGE" != "$GALLERY_NEW_IMAGE" ] &&
     [ "$(docker image inspect --format '{{len .RepoTags}}' "$GALLERY_OLD_IMAGE")" = 0 ]; then
    docker image rm "$GALLERY_OLD_IMAGE"
  fi
```
