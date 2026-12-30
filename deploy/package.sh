#!/bin/sh
set -eu
umask 022
cd "$(dirname "$0")/.."
version=${1:?用法: sh deploy/package.sh X.Y.Z[-rc.N] [amd64 arm64]}
shift
case $version in *[!0-9.rc-]*) exit 1 ;; esac
printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$' || exit 1
deb_version=$(printf '%s' "$version" | sed 's/-rc\./~rc./')
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
mkdir -p dist
if [ "$#" -eq 0 ]; then set -- amd64 arm64; fi
for arch do
    case $arch in amd64|arm64) ;; *) echo "不支持的架构" >&2; exit 1 ;; esac
    server=github.com/GentleKingson/ocserv-pilot/server
    agent=github.com/GentleKingson/ocserv-pilot/agent
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-X $server.releaseVersion=$version -X $server.buildVersion=$version -X $agent.releaseVersion=$version" -o "$out/ocpilot" .
    for role in server agent; do
        pkg=ocservpilot-$role
        root=$out/$pkg-$arch
        install -d "$root/DEBIAN" "$root/usr/share/doc/$pkg"
        cat >"$root/DEBIAN/control" <<CONTROL
Package: $pkg
Version: $deb_version
Architecture: $arch
Maintainer: OcservPilot <GentleKingson@users.noreply.github.com>
Description: OcservPilot $role for monitoring ocserv nodes
CONTROL
        install -m755 deploy/preinst deploy/postinst deploy/prerm deploy/postrm "$root/DEBIAN/"
        install -Dm755 "$out/ocpilot" "$root/usr/bin/ocpilot-$role"
        install -Dm644 "deploy/systemd/$pkg.service" "$root/usr/lib/systemd/system/$pkg.service"
        install -Dm644 "deploy/config/$role.json" "$root/usr/share/$pkg/$role.json"
        install -m644 LICENSE server/static/Chart.LICENSE.md "$root/usr/share/doc/$pkg/"
        if [ "$role" = agent ]; then
            printf 'Depends: sudo, ca-certificates\nSuggests: ocserv\n' >>"$root/DEBIAN/control"
            install -m644 deploy/sudoers/ocservpilot "$root/usr/share/$pkg/sudoers"
            install -m755 deploy/upgrade-agent "$root/usr/share/$pkg/upgrade-agent"
            install -Dm755 deploy/disconnect-hook "$root/etc/ocservpilot/disconnect-hook"
        fi
        dpkg-deb --root-owner-group -Zgzip -z6 --build "$root" "dist/${pkg}_${version}_$arch.deb"
    done
done
(cd dist && sha256sum ocservpilot-*_"$version"_*.deb >SHA256SUMS)
