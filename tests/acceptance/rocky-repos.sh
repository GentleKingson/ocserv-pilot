#!/bin/bash
# 仅用于一次性验收环境。Rocky 10 的 mirrorlist 可能只返回注释。
set -eu
source /etc/os-release
if [[ $ID == rocky && ${VERSION_ID%%.*} == 10 ]]; then
    sed -i -e 's/^mirrorlist=/#mirrorlist=/' \
        -e 's|^#baseurl=http://dl.rockylinux.org/|baseurl=https://dl.rockylinux.org/|' \
        /etc/yum.repos.d/rocky*.repo
fi
