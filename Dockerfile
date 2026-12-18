# syntax=docker/dockerfile:1.7

FROM --platform=$BUILDPLATFORM node:24.24.0-alpine AS web-builder
WORKDIR /src/internal/api/web

COPY internal/api/web/package.json internal/api/web/package-lock.json ./
RUN npm ci

COPY internal/api/web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.0-alpine AS go-builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . ./
COPY --from=web-builder /src/internal/api/web/dist ./internal/api/web/dist

# TAGS must stay identical to the Makefile's TAGS. with_mihomo is
# deliberately absent: compiling it in would make
# GET /api/v1/system/capabilities report mihomo as built while every mihomo node
# still fails with ENGINE_NOT_BUILT.
ARG TAGS="with_quic with_grpc with_utls with_wireguard with_gvisor with_openvpn with_openconnect http2legacy"
ARG VERSION=dev
ARG GIT_COMMIT=unknown
ARG BUILD_TIME=unknown
ARG TARGETOS
ARG TARGETARCH

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
  -tags "${TAGS}" \
  -ldflags="-s -w \
  -X prism/internal/buildinfo.Version=${VERSION} \
  -X prism/internal/buildinfo.GitCommit=${GIT_COMMIT} \
  -X prism/internal/buildinfo.BuildTime=${BUILD_TIME} \
  -X prism/internal/buildinfo.Tags=$(printf '%s' "${TAGS}" | tr ' ' ',')" \
  -o /out/prism ./cmd/prism

FROM --platform=$TARGETPLATFORM alpine:3.24 AS runtime-base

FROM --platform=$BUILDPLATFORM alpine:3.24 AS runtime-rootfs
ARG TARGETARCH
RUN mkdir -p /runtime-root
COPY --from=runtime-base /etc/apk/keys /target-keys
COPY --from=runtime-base /etc/apk/repositories /target-repositories
COPY docker/build-runtime-rootfs.sh /usr/local/bin/build-runtime-rootfs
RUN /bin/sh /usr/local/bin/build-runtime-rootfs /runtime-root "${TARGETARCH}" /target-keys /target-repositories

FROM scratch
# NOTE: Keep this runtime stage in sync with .github/Dockerfile.release.
# GHCR release images are built from .github/Dockerfile.release, not this file.
COPY --from=runtime-rootfs /runtime-root/ /
COPY --chmod=755 --from=go-builder /out/prism /usr/local/bin/prism
COPY --chmod=755 docker/entrypoint.sh /usr/local/bin/docker-entrypoint.sh

# Pin the data directories to the volumes declared below. The entrypoint exports
# the same values, so overriding one of these with -e keeps working; this ENV
# exists so the image is correct even if the entrypoint is bypassed.
ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    PRISM_CACHE_DIR=/var/cache/prism \
    PRISM_STATE_DIR=/var/lib/prism \
    PRISM_LOG_DIR=/var/log/prism

EXPOSE 2260
VOLUME ["/var/cache/prism", "/var/lib/prism", "/var/log/prism"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD wget -qO- "http://127.0.0.1:${PRISM_PORT:-2260}/healthz" >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["/usr/local/bin/prism"]
