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
bash tests/check-packages.sh "$CURRENT"
read -r _ target base_image < <(awk -v d="$DIST" 'NF==3 && $1==d' "$here/images")
[[ $base_image =~ ^docker[.]io/(library/(ubuntu|debian|almalinux)|rockylinux/rockylinux)@sha256:[0-9a-f]{64}$ ]]
cp install.sh deploy/disconnect-hook "$work/"
cp deploy/sudoers/ocservpilot "$work/sudoers"
cp dist/SHA256SUMS "$work/candidate.sha256"
bash "$here/tuner-input.sh" "$work"
if [[ $target == el* ]]; then
    if ! command -v rpm >/dev/null; then
        sudo -n apt-get update -o APT::Update::Error-Mode=any
        sudo -n apt-get install -y --no-install-recommends rpm
    fi
    BASELINE=$RPM_BASELINE bash "$here/rpm-input.sh" "$work" "$target"
    version=$OCSERV.$target
else
    bash "$here/deb-input.sh" "$work" "$target"
    version=$(dpkg-deb -f "$work/package.deb" Version)
fi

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
    --network=bridge --sysctl net.ipv4.ip_forward=1 --device=/dev/net/tun --cap-add=NET_ADMIN,NET_RAW,SYS_ADMIN \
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
inside bash setup.sh "$DIST" "$ARCH" "$version" container
stage acceptance
inside python3 guest.py run 2>&1 | sed -nuE '/^sync-[a-z]+: [0-9]+[.][0-9]{2}s$/p; /^\[[0-9]+s\] [a-z-]+$/p; /^[A-Za-z]+ guest[.]py:\[[0-9, ]+\]$/p'
