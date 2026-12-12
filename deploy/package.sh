#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$out/ocservpilot" .
    tar czf "$out/ocservpilot-linux-$arch.tar.gz" LICENSE server/static/Chart.LICENSE.md docs deploy -C "$out" ocservpilot
done
mv "$out"/*.tar.gz .
