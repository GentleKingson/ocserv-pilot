#!/bin/bash
set -euo pipefail
version=${1:?版本号}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar -xzf "dist/ocservpilot-$version-source.tar.gz" -C "$work"
src=$work/ocservpilot-$version
cmp LICENSE "$src/LICENSE"
cmp deploy/package.sh "$src/deploy/package.sh"
for arch in amd64 arm64; do
    (cd "$src" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch GOPROXY=off go list -mod=vendor -deps . >/dev/null)
    for role in server agent; do
        pkg=ocservpilot-$role
        dest=$work/$pkg-$arch
        dpkg-deb -x "dist/${pkg}_${version}_$arch.deb" "$dest"
        doc=$dest/usr/share/doc/$pkg
        grep -Fx "Corresponding source: ${SOURCE_URL:?}" "$doc/copyright"
        grep -Fq 'AGPL-3.0-only' "$doc/copyright"
        for file in LICENSE THIRD_PARTY_NOTICES.md server/static/{Chart,Color,Lucide}.LICENSE.md; do
            cmp "$src/$file" "$doc/${file##*/}"
        done
        cmp "$(go env GOROOT)/LICENSE" "$doc/Go.LICENSE"
        cmp "$src/vendor/modernc.org/sqlite/LICENSE" "$doc/SQLite.LICENSE"
        cmp "$src/vendor/modernc.org/sqlite/LICENSE-3RD-PARTY.md" "$doc/SQLite.THIRD-PARTY.md"
    done
done
