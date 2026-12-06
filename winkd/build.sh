#!/bin/sh
# Cross-compile winkd for the Wink Hub (ARM926EJ-S = ARMv5, soft float).
# Output: out/winkd and out/overlay/usr/bin/winkd (a Buildroot rootfs overlay).
set -eu
cd "$(dirname "$0")"
go test ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=5 go build -trimpath -ldflags="-s -w" -o out/winkd ./cmd/winkd
mkdir -p out/overlay/usr/bin
cp out/winkd out/overlay/usr/bin/winkd
ls -l out/winkd
