# Stage 1: Build embedded Web UI
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci --no-audit --no-fund || npm install --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: Build static pure-Go binary (zero CGO, embeds web/dist)
FROM golang:1.24-bookworm AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /src/web/dist ./web/dist
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X github.com/muxarr/muxarr/internal/config.Version=${VERSION}" \
    -o /out/muxarr ./cmd/muxarr

# Stage 3: Minimal media-optimized runtime with jellyfin-ffmpeg7
# Supports Intel QSV/Arc/VAAPI (/dev/dri), NVIDIA NVENC (--gpus all), AMD VAAPI, SVT-AV1, and VMAF.
FROM ubuntu:24.04
ARG DEBIAN_FRONTEND=noninteractive

RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl gnupg tzdata mesa-va-drivers vainfo \
    && mkdir -p /etc/apt/keyrings \
    && curl -fsSL https://repo.jellyfin.org/jellyfin_team.gpg.key \
         | gpg --dearmor -o /etc/apt/keyrings/jellyfin.gpg \
    && printf 'Types: deb\nURIs: https://repo.jellyfin.org/ubuntu\nSuites: noble\nComponents: main\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jellyfin.gpg\n' "$(dpkg --print-architecture)" \
         > /etc/apt/sources.list.d/jellyfin.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends jellyfin-ffmpeg7 \
    && ln -sf /usr/lib/jellyfin-ffmpeg/ffmpeg /usr/local/bin/ffmpeg \
    && ln -sf /usr/lib/jellyfin-ffmpeg/ffprobe /usr/local/bin/ffprobe \
    && apt-get purge -y --auto-remove curl gnupg \
    && rm -rf /var/lib/apt/lists/*

COPY --from=go-builder /out/muxarr /usr/local/bin/muxarr

ENV MUXARR_MODE=all-in-one \
    MUXARR_LISTEN=:8265 \
    MUXARR_DATA_DIR=/data \
    MUXARR_SCRATCH_DIR=/scratch \
    MUXARR_FFMPEG=/usr/lib/jellyfin-ffmpeg/ffmpeg \
    MUXARR_FFPROBE=/usr/lib/jellyfin-ffmpeg/ffprobe \
    NVIDIA_VISIBLE_DEVICES=all \
    NVIDIA_DRIVER_CAPABILITIES=compute,video,utility

VOLUME ["/data", "/scratch", "/media"]
EXPOSE 8265

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/bin/sh", "-c", "exec 3<>/dev/tcp/127.0.0.1/8265 || exit 1"]

ENTRYPOINT ["/usr/local/bin/muxarr"]
