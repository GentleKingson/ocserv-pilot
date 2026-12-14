#!/bin/bash
set -Eeuo pipefail
umask 077
here=$PWD/tests/acceptance
work=$(mktemp -d)
name=pilot-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT-$DIST-$ARCH
podman() { sudo -n podman "$@"; }
stage() {
    if [[ -n ${phase:-} ]]; then echo "$phase: $((SECONDS-started))s"; fi
    echo "[${SECONDS}s] $1"
    phase=$1
    started=$SECONDS
}
cleanup() {
    local status=$?
    echo "$phase: $((SECONDS-started))s (exit $status), total ${SECONDS}s"
    if [[ -n ${image:-} ]]; then
        podman rm --ignore -f "$name" >/dev/null || status=1
        podman rmi --ignore "$image" >/dev/null || status=1
    fi
    rm -rf "$work"
    exit "$status"
}
stage packages
trap cleanup EXIT
trap 'echo "container.sh:$LINENO failed" >&2' ERR
trap 'exit 143' TERM
trap 'exit 130' INT
[[ $(dpkg --print-architecture) == "$ARCH" ]]
[[ $(git rev-parse HEAD) == "$GITHUB_SHA" ]]
(cd dist && sha256sum ocservpilot-{agent,server}_"$CURRENT"_{amd64,arm64}.deb | diff - SHA256SUMS)
check_deb() {
    [[ $(dpkg-deb -f "$1" Package) == "$2" && $(dpkg-deb -f "$1" Version) == "$3" &&
       $(dpkg-deb -f "$1" Architecture) == "$4" ]]
}
for pkg in ocservpilot-{agent,server}; do
    for arch in amd64 arm64; do
        check_deb "dist/${pkg}_${CURRENT}_$arch.deb" "$pkg" "$CURRENT" "$arch"
    done
    cp "dist/${pkg}_${CURRENT}_$ARCH.deb" "$work/"
done
cp install.sh "$work/"
cp dist/SHA256SUMS "$work/candidate.sha256"
cd "$work"
read -r _ target base_image < <(grep "^$DIST " "$here/images")
[[ $base_image =~ ^docker[.]io/library/(ubuntu|debian)@sha256:[0-9a-f]{64}$ ]]
[[ $OCSERV =~ ^([0-9]+\.[0-9]+\.[0-9]+)(-([1-9][0-9]*))?$ ]]
release=${BASH_REMATCH[1]}-${BASH_REMATCH[3]:-1}
version=$release~$target
file=ocserv_$release.${target}_$ARCH.deb
fetch() { curl -fsSL --max-time 180 "$base/$1" -o "$2"; }
fetch_deb() {
    local hash
    hash=$(awk -v f="$1" '$2==f {print $1}' SHA256SUMS)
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
fetch SHA256SUMS SHA256SUMS
fetch_deb "$file" package.deb ocserv "$version"

stage runtime
[[ $(stat -fc %T /sys/fs/cgroup) == cgroup2fs ]]
if [[ ! -c /dev/net/tun ]]; then sudo -n modprobe tun; fi
[[ -c /dev/net/tun ]]
if ! command -v podman >/dev/null; then
    sudo -n apt-get update -o APT::Update::Error-Mode=any
    sudo -n apt-get install -y podman
fi
stage image
image=localhost/$name
podman build --pull=always --build-arg "BASE=$base_image" -t "$image" "$here"
[[ $(podman image inspect --format '{{.Architecture}}' "$image") == "$ARCH" ]]
stage boot
podman run -d --name "$name" --systemd=always --cgroupns=private \
    --add-host=github.com:127.0.0.1 --env NO_PROXY=github.com,localhost,127.0.0.1 --env no_proxy=github.com,localhost,127.0.0.1 \
    --network=bridge --device=/dev/net/tun --cap-add=NET_ADMIN,NET_RAW,SYS_ADMIN \
    --security-opt=apparmor=unconfined "$image" >/dev/null
inside() { podman exec "$name" "$@"; }
inside timeout 90 bash -ec '
    [[ $(cat /proc/1/comm) == systemd && -w /sys/fs/cgroup/cgroup.procs && -c /dev/net/tun ]]
    until systemctl is-active --quiet multi-user.target; do sleep 1; done
    systemctl is-active --quiet systemd-journald.service
    systemctl start dbus.service
    systemd-run --wait --quiet /bin/true
'
podman cp "$work/." "$name:/root/"
stage setup
inside bash setup.sh "$DIST" "$ARCH" "$version"
stage acceptance
inside bash -ec '
systemctl start ocserv
systemctl show -p MainPID -p ExecStart ocserv
pid=$(systemctl show -p MainPID --value ocserv)
head -c 160 "/proc/$pid/cmdline" | tr "\000" " "
echo
readlink /proc/$pid/exe
busctl --json=short get-property org.freedesktop.systemd1 /org/freedesktop/systemd1/unit/ocserv_2eservice org.freedesktop.systemd1.Service ExecStart || echo bus-failed
source ./install.sh
set -x
ocserv_config
stat -c "%U:%G:%a %N" /etc/ocserv/ocserv.conf
grep -En "^[[:space:]]*(disconnect-script[[:space:]=]|include[[:space:]=]|\[)" /etc/ocserv/ocserv.conf || true
systemctl stop ocserv
'
inside python3 guest.py run 2>&1 | sed -nuE '/^sync-[a-z]+: [0-9]+[.][0-9]{2}s$/p; /^\[[0-9]+s\] [a-z-]+$/p; /^[A-Za-z]+ guest[.]py:\[[0-9, ]+\]$/p'
