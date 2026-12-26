# API de Animes — Project Anime (puchflix-go) · Creado por Puchet — https://github.com/Puchet0
# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/puchflix-go .

FROM alpine:3.22
# ffmpeg para JKPlayer (HLS -> MP4) y certificados para HTTPS (AniList / sitios)
RUN apk add --no-cache ca-certificates tzdata ffmpeg
COPY --from=build /out/puchflix-go /usr/local/bin/puchflix-go
ENV ADDR=:8090 \
    FFMPEG_PATH=/usr/bin/ffmpeg
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8090/health || exit 1
ENTRYPOINT ["puchflix-go"]
