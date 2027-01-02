#!/bin/sh
set -eu
umask 022
cd "$(dirname "$0")/.."
version=${1:?用法: sh deploy/package.sh X.Y.Z[-rc.N] [amd64 arm64]}
shift
case $version in *[!0-9.rc-]*) exit 1 ;; esac
printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$' || exit 1
deb_version=$(printf '%s' "$version" | sed 's/-rc\./~rc./')
case $version in
    *-rc.*) release=0.rc.${version##*.} ;;
    *) release=1 ;;
esac
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
# RPM 在解包前复用 postinst 的只读检查，检查通过才撤下旧配置标记。
cat deploy/preinst deploy/postinst >"$out/rpm-pre"
mkdir -p dist
source_url=${SOURCE_URL:-https://github.com/GentleKingson/ocserv-pilot/releases/download/v$version/ocservpilot-$version-source.tar.gz}
case $source_url in
    *[[:space:]]*) echo 'SOURCE_URL 不能包含空白字符' >&2; exit 1 ;;
    https://?*|http://?*) ;;
    *) echo 'SOURCE_URL 必须是 HTTP 或 HTTPS 地址' >&2; exit 1 ;;
esac
sqlite=$(go list -f '{{.Dir}}' modernc.org/sqlite)
install -m644 "$(go env GOROOT)/LICENSE" "$out/Go.LICENSE"
install -m644 "$sqlite/LICENSE" "$out/SQLite.LICENSE"
install -m644 "$sqlite/LICENSE-3RD-PARTY.md" "$out/SQLite.THIRD-PARTY.md"
printf 'OcservPilot %s © 2026 GentleKingson\nAGPL-3.0-only (see LICENSE). No warranty.\nCorresponding source: %s\nSee THIRD_PARTY_NOTICES.md for third-party licenses.\n' "$version" "$source_url" >"$out/copyright"
if [ "$#" -eq 0 ]; then set -- amd64 arm64; fi
for arch do
    case $arch in
        amd64) rpm_arch=x86_64 ;;
        arm64) rpm_arch=aarch64 ;;
        *) echo "不支持的架构" >&2; exit 1 ;;
    esac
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
        install -m644 deploy/upgrade-common "$root/usr/share/$pkg/upgrade-common"
        install -m644 LICENSE THIRD_PARTY_NOTICES.md server/static/*.LICENSE.md \
            "$out/copyright" "$out/Go.LICENSE" "$out/SQLite.LICENSE" "$out/SQLite.THIRD-PARTY.md" "$root/usr/share/doc/$pkg/"
        if [ "$role" = agent ]; then
            printf 'Depends: sudo, ca-certificates\nSuggests: ocserv\n' >>"$root/DEBIAN/control"
            install -m644 deploy/sudoers/ocservpilot "$root/usr/share/$pkg/sudoers"
            install -m644 deploy/sudoers/ocservpilot-install "$root/usr/share/$pkg/sudoers-install"
            install -m644 deploy/sudoers/ocservpilot-configure "$root/usr/share/$pkg/sudoers-configure"
            install -m644 deploy/sudoers/ocservpilot-tuner "$root/usr/share/$pkg/sudoers-tuner"
            install -m644 deploy/revoke-configure "$root/usr/share/$pkg/revoke-configure"
            install -m755 deploy/upgrade-agent "$root/usr/share/$pkg/upgrade-agent"
            install -Dm755 deploy/disconnect-hook "$root/etc/ocservpilot/disconnect-hook"
        else
            printf 'Depends: ca-certificates\n' >>"$root/DEBIAN/control"
            install -m644 "deploy/systemd/$pkg-upgrade.socket" "deploy/systemd/$pkg-upgrade@.service" "$root/usr/lib/systemd/system/"
            install -m755 deploy/upgrade-server "$root/usr/share/$pkg/upgrade-server"
        fi
        dpkg-deb --root-owner-group -Zgzip -z6 --build "$root" "dist/${pkg}_${version}_$arch.deb"
        # 使用同一份文件树和维护脚本。RPM 在最终卸载时才运行 remove 分支。
        rm -r "$root/DEBIAN"
        touch "$root/usr/share/$pkg/rpm"
        rpmbuild -bb --quiet --target "$rpm_arch" --define "_topdir $out" \
            --define "_dbpath $out/rpmdb" --define "_sourcedir $PWD/deploy" \
            --define "payload $root" --define "role $role" --define "pilot_version ${version%%-*}" \
            --define "pilot_release $release" deploy/ocservpilot.spec
        file=$pkg-${version%%-*}-$release.$rpm_arch.rpm
        mv "$out/RPMS/$rpm_arch/$file" dist/
        printf '%s\n' "${pkg}_${version}_$arch.deb" >>"$out/debs"
        printf '%s\n' "$file" >>"$out/rpms"
    done
done
(cd dist && sha256sum $(LC_ALL=C sort "$out/debs") $(LC_ALL=C sort "$out/rpms") >SHA256SUMS)
