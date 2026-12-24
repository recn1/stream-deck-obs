#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export CGO_ENABLED=0
export GOOS=linux
export GOARCH=amd64
go build -trimpath -ldflags="-s -w" -o stream-deck-linux .
chmod +x stream-deck-linux
echo "Kész: stream-deck-linux"
