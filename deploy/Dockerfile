# syntax=docker/dockerfile:1
# 多阶段构建：先编译前端，再交叉编译 Go 服务，最后放入精简运行镜像。

FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH
ARG APP_VERSION=
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=web-builder /src/server/internal/webui/dist ./internal/webui/dist
RUN LDFLAGS="-s -w"; \
    if [ -n "${APP_VERSION}" ]; then \
      CLEAN_VER="${APP_VERSION#v}"; \
      LDFLAGS="${LDFLAGS} -X github.com/synapwiki/synapwiki/server/internal/version.Current=${CLEAN_VER}"; \
    fi; \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="${LDFLAGS}" -o /out/synapwiki ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates git tzdata \
 && adduser -D -u 10001 synapwiki \
 && mkdir -p /data \
 && chown 10001:10001 /data

COPY --from=go-builder /out/synapwiki /usr/local/bin/synapwiki

ENV HTTP_ADDR=:8080 \
    DATA_DIR=/data

VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

USER synapwiki
ENTRYPOINT ["/usr/local/bin/synapwiki"]
