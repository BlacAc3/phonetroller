#!/bin/sh
# Builds every version into dist/. Needs only Go (https://go.dev/dl) and runs on any system.
set -eu
cd "$(dirname "$0")"
version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
build() {
	echo "dist/$3"
	CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/$3" .
}
build linux amd64 phonetroller-linux
build linux arm64 phonetroller-linux-arm64
build windows amd64 phonetroller.exe
