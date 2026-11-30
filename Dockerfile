# syntax=docker/dockerfile:1

ARG DEBIAN_IMAGE=debian:bookworm-slim

FROM golang:1.26.6-bookworm AS build

WORKDIR /src

# 与原版 LitePan 可部署配置保持一致：go.mod 要求 go 1.26.6，
# GOTOOLCHAIN=local 不会自动下载 toolchain，因此镜像必须是精确的 1.26.6。
# goproxy.cn 是原版验证过在 fly 构建机可用的代理。
ENV GOTOOLCHAIN=local \
    CGO_ENABLED=0 \
    GOPROXY=https://goproxy.cn,direct
ARG BUILD_TAGS=fuse

COPY go.mod go.sum ./
RUN go mod download

# 前端构建产物已提交到 internal/api/web，与 Windows exe 使用同一份资源；
# 部署阶段不再跑 npm，避免 rtf.js / Vite / Node 版本等构建期问题。
COPY . .

RUN go build -tags "${BUILD_TAGS}" -trimpath -ldflags="-s -w" -o /out/litepan ./cmd/litepan


FROM ${DEBIAN_IMAGE} AS runtime

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

RUN mkdir -p /app/data/log /app/strm /app/mounts

COPY --from=build /out/litepan /app/litepan

ENV LITEPAN_DATA_DIR=/app/data \
    LITEPAN_STRM_DIR=/app/strm \
    LITEPAN_LISTEN=:5211 \
    LITEPAN_LOG_LEVEL=info \
    TZ=Asia/Shanghai

EXPOSE 5211 42069/tcp 42069/udp

VOLUME ["/app/data", "/app/strm", "/app/mounts"]

ENTRYPOINT ["/app/litepan"]
