# Linux build of cmd/pibot. Wails v3 links GTK4 + WebKitGTK 6.0 through cgo,
# so the binary is built inside Debian 13 (GTK >= 4.14) for the target arch.
#   docker build --platform linux/arm64 -f build/linux/Dockerfile --output bin/linux-arm64 .
FROM golang:1.27.3-trixie AS build
RUN apt-get update && apt-get install -y --no-install-recommends \
      pkg-config gcc libc6-dev libgtk-4-dev libwebkitgtk-6.0-dev libx11-dev \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd cmd
COPY internal internal
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o /out/pi-bot ./cmd/pibot

FROM scratch
COPY --from=build /out/pi-bot /pi-bot
COPY build/linux/pi-bot.desktop /pi-bot.desktop
COPY build/macos/appicon.png /pi-bot.png
