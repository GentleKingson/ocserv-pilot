#!/bin/bash
set -euo pipefail
umask 077
here=$PWD/tests/acceptance
work=$(mktemp -d)
cleanup() {
    if [[ -s $work/pid ]]; then kill "$(cat "$work/pid")"; fi
    rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 143' TERM
echo '校验安装包'
[[ $(git rev-parse HEAD) == "$GITHUB_SHA" ]]
(cd dist && sha256sum ocservpilot-{agent,server}_"$CURRENT"_{amd64,arm64}.deb | diff - SHA256SUMS)
cp dist/ocservpilot-{agent,server}_"$CURRENT"_"$ARCH".deb "$work/"
cd "$work"
read -r _ _ target digest url < <(grep "^$DIST $ARCH " "$here/images")
[[ $OCSERV =~ ^([0-9]+\.[0-9]+\.[0-9]+)(-([1-9][0-9]*))?$ ]]
release=${BASH_REMATCH[1]}-${BASH_REMATCH[3]:-1}
version=$release~$target
file=ocserv_$release.${target}_$ARCH.deb
fetch() { curl -fsSL --max-time 600 "$1" -o "$2"; }
if [[ $BASELINE != "$CURRENT" ]]; then
    base=https://github.com/$GITHUB_REPOSITORY/releases/download/v$BASELINE
    fetch "$base/SHA256SUMS" previous.sums
    for deb in ocservpilot-{agent,server}_"$BASELINE"_"$ARCH".deb; do
        fetch "$base/$deb" "$deb"
        awk -v f="$deb" '$2==f' previous.sums | sha256sum --check --strict -
    done
fi
printf '%s %s\n' "$BASELINE" "$CURRENT" >versions
base=https://github.com/GentleKingson/ocserv-pkg/releases/download/$OCSERV
fetch "$base/SHA256SUMS" sums
fetch "$base/$file" package.deb
hash=$(awk -v f="$file" '$2==f {print $1}' sums)
[[ $hash =~ ^[0-9a-f]{64}$ ]]
echo "$hash  package.deb" | sha256sum -c -
[[ $(dpkg-deb -f package.deb Package) == ocserv && $(dpkg-deb -f package.deb Version) == "$version" && $(dpkg-deb -f package.deb Architecture) == "$ARCH" ]]
echo '校验虚拟机镜像'
fetch "$url" base.img
echo "$digest  base.img" | sha256sum -c -
[[ $(dpkg --print-architecture) == "$ARCH" ]]
if [[ $ARCH == amd64 ]]; then
    packages=(qemu-system-x86 acl)
    accel=kvm
    qemu=(qemu-system-x86_64 -cpu host)
    [[ -c /dev/kvm ]]
else
    packages=(qemu-system-arm qemu-efi-aarch64)
    accel=tcg
    qemu=(qemu-system-aarch64 -machine virt -bios /usr/share/AAVMF/AAVMF_CODE.fd -cpu 'max,pauth=off,sve=off')
fi
echo '启动隔离虚拟机'
sudo apt-get update -o APT::Update::Error-Mode=any
sudo apt-get install -y --no-install-recommends "${packages[@]}" qemu-utils cloud-image-utils
if [[ $accel == kvm && ( ! -r /dev/kvm || ! -w /dev/kvm ) ]]; then
    sudo -n setfacl -m "u:$(id -u):rw" /dev/kvm
    [[ -r /dev/kvm && -w /dev/kvm ]]
fi
qemu-img create -q -f qcow2 -F qcow2 -b base.img disk 16G
ssh-keygen -q -t ed25519 -N '' -f key
cat >user-data <<EOF
#cloud-config
disable_root: false
ssh_pwauth: false
users:
  - name: root
    ssh_authorized_keys:
      - $(cat key.pub)
EOF
cloud-localds seed user-data
"${qemu[@]}" -accel "$accel" -m 2560 -smp 2 -display none -daemonize -pidfile pid -serial file:serial \
    -drive file=disk,if=virtio,format=qcow2 -drive file=seed,if=virtio,format=raw \
    -netdev user,id=m,hostfwd=tcp:127.0.0.1:2222-:22 \
    -device virtio-net-pci,romfile=,netdev=m
remote() { ssh -i key -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=hosts -p 2222 root@127.0.0.1 "$@"; }
deadline=$((SECONDS+900))
until remote true; do (( SECONDS < deadline )) || exit 2; sleep 5; done
remote cloud-init status --wait
tar cf - versions ./*.deb -C "$here" guest.py setup.sh tunnel.sh | remote tar xf -
remote "bash setup.sh $DIST $ARCH $version"
remote python3 guest.py run
