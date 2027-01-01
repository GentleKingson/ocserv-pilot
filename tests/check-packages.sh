#!/bin/bash
# 验收与发布使用相同的完整清单；不能只校验清单中碰巧存在的文件。
set -euo pipefail
version=${1:?版本号}
rpm_version=$version-1
if [[ $version == *-rc.* ]]; then rpm_version=${version/-rc./-0.rc.}; fi
packages=(ocservpilot-{agent,server}_"$version"_{amd64,arm64}.deb
          ocservpilot-{agent,server}-"$rpm_version".{aarch64,x86_64}.rpm)
(cd dist && sha256sum "${packages[@]}" | diff - SHA256SUMS)
