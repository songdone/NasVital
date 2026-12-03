# NasVital (EmmcGuard) —— NAS 系统盘 eMMC 寿命、主机负载与硬盘健康实时监控面板
# 静态 Go 程序 + 内嵌网页 + smartmontools，单一容器。支持 linux/amd64、linux/arm64、linux/arm/v7。
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
WORKDIR /src
COPY . .
ARG VERSION=0.4.3
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
# 在构建机上直接交叉编译，不模拟目标架构，出 arm 版本也很快
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /emmcguard ./cmd/emmcguard

FROM alpine:3.24
ARG VERSION=0.4.3
RUN apk add --no-cache tzdata smartmontools
COPY --from=build /emmcguard /usr/bin/emmcguard
ENV EMMCGUARD_LISTEN=:5000 \
    EMMCGUARD_SYSROOT=/host/sys \
    EMMCGUARD_PROCROOT=/host/proc \
    EMMCGUARD_DATA=/data
VOLUME /data
EXPOSE 5000
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD sh -c 'p="${EMMCGUARD_LISTEN##*:}"; wget -qO- "http://127.0.0.1:${p:-5000}/api/version" >/dev/null || exit 1'
LABEL org.opencontainers.image.title="NasVital (EmmcGuard)" \
      org.opencontainers.image.description="NAS 系统盘 eMMC 寿命、主机实时负载与物理硬盘 SMART 监控面板" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="MIT"
ENTRYPOINT ["/usr/bin/emmcguard"]
