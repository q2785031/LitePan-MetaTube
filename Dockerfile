# syntax=docker/dockerfile:1

ARG DEBIAN_IMAGE=debian:bookworm-slim

FROM golang:1.26-bookworm AS build

WORKDIR /src

# fly 构建机在海外，使用官方 proxy.golang.org；goproxy.cn 在海外经常超时。
# 镜像 tags 用主版本 1.26，避免精确补丁标签不存在导致 pull 失败。
ENV GOTOOLCHAIN=local \
    CGO_ENABLED=0 \
    GOPROXY=https://proxy.golang.org,direct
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
