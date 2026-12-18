# syntax=docker/dockerfile:1

ARG GO_VERSION=1.23

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
# 国内构建可保留默认值；海外构建可传 --build-arg GOPROXY=https://proxy.golang.org,direct
ARG GOPROXY=https://goproxy.cn,direct
ENV CGO_ENABLED=0 GOPROXY=${GOPROXY}
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/strm-nas ./cmd/strm-nas

FROM alpine:3.20
ARG VERSION=dev
LABEL org.opencontainers.image.title="STRM-nas" \
      org.opencontainers.image.description="Auto scraper for local .strm media libraries on NAS: posters, NFO metadata, incremental watch and cleanup on delete." \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.license="MIT"

RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 1000 -s /sbin/nologin strm \
    && mkdir -p /app/data /media \
    && chown -R strm:strm /app

COPY --from=build /out/strm-nas /app/strm-nas

ENV STRM_ROOT=/media \
    DATA_DIR=/app/data \
    PORT=8666 \
    TZ=Asia/Shanghai

WORKDIR /app
VOLUME ["/app/data"]
EXPOSE 8666
USER strm

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null "http://127.0.0.1:${PORT}/api/status" || exit 1

ENTRYPOINT ["/app/strm-nas"]
