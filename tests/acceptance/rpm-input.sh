#!/bin/bash
# Podman 与 QEMU 使用相同的上游包、升级基线和候选包。
set -euo pipefail
input=$1 target=$2 machine=$(uname -m)
[[ $target =~ ^el(9|10)$ && $machine =~ ^(x86_64|aarch64)$ ]]
[[ $OCSERV =~ ^[0-9]+\.[0-9]+\.[0-9]+-[1-9][0-9]*$ ]]
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fetch() { curl -fsSL --retry 2 --max-time 180 "$base/$1" -o "$2"; }
asset() {
    local hash
    hash=$(awk -v name="$1" '$2==name {print $1}' "$work/sums")
    [[ $hash =~ ^[0-9a-f]{64}$ ]]
    fetch "$1" "$input/$2"
    echo "$hash  $input/$2" | sha256sum -c -
}
base=https://github.com/GentleKingson/ocserv-pkg/releases/download/$OCSERV
cp agent/ocserv.sha256 "$work/sums"
asset "ocserv-$OCSERV.$target.$machine.rpm" package.rpm
printf '%s/ocserv-%s.%s.%s.rpm\n' "$OCSERV" "$OCSERV" "$target" "$machine" >"$input/ocserv-asset"
for version in "$CURRENT" "$BASELINE"; do
    [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$ ]]
    evr=${version/-rc./-0.rc.}
    if [[ $evr == "$version" ]]; then evr+=-1; fi
    if [[ $version != "$CURRENT" ]]; then
        base=https://github.com/${GITHUB_REPOSITORY:-GentleKingson/ocserv-pilot}/releases/download/v$version
        fetch SHA256SUMS "$work/sums"
    fi
    for pkg in ocservpilot-{agent,server}; do
        file=$pkg-$evr.$machine.rpm
        if [[ $version == "$CURRENT" ]]; then cp "dist/$file" "$input/"; else asset "$file" "$file"; fi
        meta=$(rpm --dbpath "$work/rpmdb" -qp --qf '%{NAME} %{EPOCHNUM} %{VERSION}-%{RELEASE} %{ARCH} %{VENDOR}' "$input/$file")
        [[ $meta == "$pkg 0 $evr $machine GentleKingson/ocserv-pilot" ]]
    done
    if [[ $BASELINE == "$CURRENT" ]]; then break; fi
done
printf '%s %s\n' "$BASELINE" "$CURRENT" >"$input/versions"
