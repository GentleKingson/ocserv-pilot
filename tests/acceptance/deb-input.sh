#!/bin/bash
set -euo pipefail
work=$1 target=$2
check_deb() {
    [[ $(dpkg-deb -f "$1" Package) == "$2" && $(dpkg-deb -f "$1" Version) == "$3" &&
       $(dpkg-deb -f "$1" Architecture) == "$4" ]]
}
for pkg in ocservpilot-{agent,server}; do
    for arch in amd64 arm64; do
        check_deb "dist/${pkg}_${CURRENT}_$arch.deb" "$pkg" "${CURRENT/-rc./~rc.}" "$arch"
    done
    cp "dist/${pkg}_${CURRENT}_$ARCH.deb" "$work/"
done
cp agent/ocserv.sha256 "$work/"
cd "$work"
[[ $OCSERV =~ ^([0-9]+\.[0-9]+\.[0-9]+)(-([1-9][0-9]*))?$ ]]
release=${BASH_REMATCH[1]}-${BASH_REMATCH[3]:-1}
version=$release~$target
file=ocserv_$release.${target}_$ARCH.deb
fetch() { curl -fsSL --max-time 180 "$base/$1" -o "$2"; }
fetch_deb() {
    local hash
    hash=$(awk -v f="$1" '$2==f {print $1}' "${5:-SHA256SUMS}")
    [[ $hash =~ ^[0-9a-f]{64}$ ]]
    fetch "$1" "$2"
    echo "$hash  $2" | sha256sum -c -
    check_deb "$2" "$3" "$4" "$ARCH"
}
if [[ $BASELINE != "$CURRENT" ]]; then
    base=https://github.com/$GITHUB_REPOSITORY/releases/download/v$BASELINE
    fetch SHA256SUMS SHA256SUMS
    for pkg in ocservpilot-{agent,server}; do
        deb=${pkg}_${BASELINE}_$ARCH.deb
        fetch_deb "$deb" "$deb" "$pkg" "$BASELINE"
    done
fi
printf '%s %s\n' "$BASELINE" "$CURRENT" >versions
base=https://github.com/GentleKingson/ocserv-pkg/releases/download/$OCSERV
fetch_deb "$file" package.deb ocserv "$version" ocserv.sha256
printf '%s/%s\n' "$OCSERV" "$file" >ocserv-asset
