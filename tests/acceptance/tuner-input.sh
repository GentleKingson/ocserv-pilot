#!/bin/bash
# 归档留在隔离环境，由 Agent 按内置公钥验签，运行器不解包或执行。
set -euo pipefail
[[ $ARCH == amd64 || $ARCH == arm64 ]]
version=v0.2.2
mkdir "$1/tuner"
for file in SHA256SUMS SHA256SUMS.sig "ocserv-tuner-$version-linux-$ARCH.tar.gz"; do
    curl -fsSL --retry 2 --max-time 180 --max-filesize 16777216 \
        "https://github.com/GentleKingson/ocserv-tuner/releases/download/$version/$file" -o "$1/tuner/$file"
done
