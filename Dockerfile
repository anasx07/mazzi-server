# Stage 1: Build single static Go binary with embedded Web UI
FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY web ./web
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o mazzi-server .

# Stage 2: Minimal runtime with ffmpeg + yt-dlp for optional VPS downloads
FROM alpine:3.20
RUN apk add --no-cache ffmpeg python3 py3-pip ca-certificates \
    && pip3 install --no-cache-dir --break-system-packages yt-dlp

WORKDIR /app
COPY --from=builder /app/mazzi-server /app/mazzi-server
RUN mkdir -p /data/tracks

ENV PORT=8787
ENV MAZZI_DATA_DIR=/data
ENV MAZZI_DOWNLOAD_WORKERS=1

EXPOSE 8787
VOLUME ["/data"]

CMD ["/app/mazzi-server"]
