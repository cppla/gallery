# syntax=docker/dockerfile:1
ARG GO_VERSION=1.27.5
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-bookworm AS builder
ARG TARGETOS=linux
ARG TARGETARCH
ARG TARGETVARIANT
ARG VERSION
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN version="${VERSION:-$(cat internal/gallery/version.txt)}" \
    && if [ "$TARGETARCH" = arm ]; then goarm="${TARGETVARIANT#v}"; export GOARM="${goarm:-7}"; fi \
    && CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -buildvcs=false \
      -ldflags="-s -w -X main.version=${version} -X main.revision=${VCS_REF} -X main.buildTime=${BUILD_DATE}" -o /out/gallery ./cmd/gallery

FROM debian:trixie-slim AS runtime
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN sed -i 's|http://deb.debian.org|https://deb.debian.org|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get -o Acquire::https::CaInfo=/etc/ssl/certs/ca-certificates.crt update \
    && apt-get -o Acquire::https::CaInfo=/etc/ssl/certs/ca-certificates.crt upgrade -y --no-install-recommends \
    && apt-get -o Acquire::https::CaInfo=/etc/ssl/certs/ca-certificates.crt install -y --no-install-recommends \
      aria2 python3-libtorrent ca-certificates curl ffmpeg imagemagick poppler-utils libimage-exiftool-perl \
      zlib1g \
    && python3 -I -c 'import libtorrent as lt; assert lt.version.startswith("2.")' \
    && dpkg --compare-versions "$(dpkg-query -W -f='${Version}' zlib1g)" ge '1:1.3.dfsg+really1.3.1-1+deb13u1' \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 10001 gallery \
    && useradd --uid 10001 --gid gallery --no-create-home --home-dir /state --shell /usr/sbin/nologin gallery \
    && mkdir -p /data /state /app && chown gallery:gallery /data /state
COPY --from=builder /out/gallery /usr/local/bin/gallery
COPY --chmod=0755 scripts/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
WORKDIR /app
USER 10001:10001
ENV GALLERY_ROOT=/data GALLERY_STATE_DIR=/state GALLERY_LISTEN=:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 CMD curl --fail --silent http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]

ARG VERSION=0.2.6
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown
LABEL org.opencontainers.image.title="Gallery" \
      org.opencontainers.image.source="https://github.com/cppla/gallery" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.created="${BUILD_DATE}"
