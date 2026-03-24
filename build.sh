#!/usr/bin/env sh
set -eu

mkdir -p dist

build() {
  GOOS="$1" GOARCH="$2" go build -trimpath -ldflags="-s -w" -o "$3" ./cmd/mcp-remote-lite
}

build windows amd64 dist/mcp-remote-lite-windows-amd64.exe
build windows arm64 dist/mcp-remote-lite-windows-arm64.exe
build linux amd64 dist/mcp-remote-lite-linux-amd64
build linux arm64 dist/mcp-remote-lite-linux-arm64
build darwin amd64 dist/mcp-remote-lite-darwin-amd64
build darwin arm64 dist/mcp-remote-lite-darwin-arm64
