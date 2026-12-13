#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
if [ "$#" -eq 0 ]; then set -- amd64 arm64; fi
for arch do
    case $arch in amd64|arm64) ;; *) echo "不支持的架构" >&2; exit 1 ;; esac
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$out/ocservpilot" .
    tar czf "$out/ocservpilot-linux-$arch.tar.gz" README.md LICENSE server/static/Chart.LICENSE.md docs deploy -C "$out" ocservpilot
done
mv "$out"/*.tar.gz .
