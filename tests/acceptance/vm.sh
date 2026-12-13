#!/bin/bash
set -euo pipefail
umask 077
here=$PWD/tests/acceptance
work=$1
stage() { echo "$1" > "$work/stage"; }
cleanup() {
    local rc=$?
    if [[ -s $work/pid ]]; then kill "$(cat "$work/pid")" || rc=1; fi
    for db in "${stores[@]}"; do certutil -D -d "sql:$db" -n "$nickname" || rc=1; done
    exit "$rc"
}
stores=()
nickname="pilot-$GITHUB_RUN_ID-$ATTEMPT"
trap cleanup EXIT
trap 'exit 143' TERM
probes=(agent server ocserv)
stage build
[[ $(git rev-parse HEAD) == "$GITHUB_SHA" ]]
(cd dist && sha256sum --check --strict SHA256SUMS)
current=$(jq -r .version <<<"$LOCK")
baseline=$(jq -r .baseline <<<"$LOCK")
cp dist/ocservpilot-{agent,server}_"$current"_"$ARCH".deb "$work/"
for pkg in "${probes[@]}"; do
    CGO_ENABLED=0 go test -c -o "$work/$pkg.test" "./$pkg"
done
cd "$work"
read -r _ _ target digest url < <(grep "^$DIST $ARCH " "$here/images")
stage package
tag=$(jq -r .ocserv <<<"$LOCK")
[[ $tag =~ ^([0-9]+\.[0-9]+\.[0-9]+)(-([1-9][0-9]*))?$ ]]
release=${BASH_REMATCH[1]}-${BASH_REMATCH[3]:-1}
version=$release~$target
file=ocserv_$release.${target}_$ARCH.deb
fetch() {
    local rc=0
    curl -fsSL --max-time 600 "$1" -o "$2" || rc=$?
    case $rc in 0) ;; 6|7|28) exit 75 ;; *) exit 2 ;; esac
}
if [[ $baseline != "$current" ]]; then
    base=https://github.com/$GITHUB_REPOSITORY/releases/download/v$baseline
    fetch "$base/SHA256SUMS" previous.sums
    for deb in ocservpilot-{agent,server}_"$baseline"_"$ARCH".deb; do
        fetch "$base/$deb" "$deb"
        awk -v f="$deb" '$2==f' previous.sums | sha256sum --check --strict -
    done
fi
printf '%s %s\n' "$baseline" "$current" >versions
base=https://github.com/GentleKingson/ocserv-pkg/releases/download/$tag
fetch "$base/SHA256SUMS" sums
fetch "$base/$file" package.deb
hash=$(awk -v f="$file" '$2==f {print $1}' sums)
[[ $hash =~ ^[0-9a-f]{64}$ ]]
echo "$hash  package.deb" | sha256sum -c -
[[ $(dpkg-deb -f package.deb Package) == ocserv && $(dpkg-deb -f package.deb Version) == "$version" && $(dpkg-deb -f package.deb Architecture) == "$ARCH" ]]
stage image
fetch "$url" base.img
echo "$digest  base.img" | sha256sum -c -
stage runner
[[ $(dpkg --print-architecture) == "$ARCH" ]]
if [[ $ARCH == amd64 ]]; then
    packages=(qemu-system-x86 acl)
    accel=kvm
    qemu=(qemu-system-x86_64 -cpu host)
    [[ -c /dev/kvm ]] || exit 75
else
    packages=(qemu-system-arm qemu-efi-aarch64)
    accel=tcg
    qemu=(qemu-system-aarch64 -machine virt -bios /usr/share/AAVMF/AAVMF_CODE.fd -cpu 'max,pauth=off,sve=off')
fi
if ! command -v google-chrome; then
    fetch https://dl.google.com/linux/linux_signing_key.pub google.asc
    gpg --dearmor <google.asc >google.gpg
    sudo install -m644 google.gpg /usr/share/keyrings/pilot-chrome.gpg
    echo "deb [arch=$ARCH signed-by=/usr/share/keyrings/pilot-chrome.gpg] https://dl.google.com/linux/chrome/deb/ stable main" | sudo tee /etc/apt/sources.list.d/pilot-chrome.list
    packages+=(google-chrome-stable)
fi
sudo apt-get update -o APT::Update::Error-Mode=any
sudo apt-get install -y --no-install-recommends "${packages[@]}" qemu-utils cloud-image-utils fonts-noto-cjk libnss3-tools
command -v google-chrome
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
stage boot
echo qemu >boot-step
"${qemu[@]}" -accel "$accel" -m 2560 -smp 2 -display none -daemonize -pidfile pid -serial file:serial \
    -drive file=disk,if=virtio,format=qcow2 -drive file=seed,if=virtio,format=raw \
    -netdev user,id=m,hostfwd=tcp:127.0.0.1:2222-:22,hostfwd=tcp:127.0.0.1:8443-:8443 \
    -device virtio-net-pci,romfile=,netdev=m -qmp unix:qmp,server=on,wait=off 2>qemu.err
echo qmp-connect >boot-step
python3 - "$ARCH" <<'PY'
import socket,json,sys
from pathlib import Path
with socket.socket(socket.AF_UNIX) as s:
    s.settimeout(10)
    s.connect('qmp')
    f=s.makefile()
    json.loads(f.readline())['QMP']
    for cmd in ['qmp_capabilities','query-kvm']:
        Path('boot-step').write_text(cmd)
        s.sendall(json.dumps({'execute':cmd}).encode()+b'\n')
        while 'return' not in (reply:=json.loads(f.readline())):
            if 'error' in reply: sys.exit(1)
    if reply['return']['enabled'] != (sys.argv[1]=='amd64'):
        Path('boot-step').write_text('kvm-mismatch')
        sys.exit(1)
PY
echo metadata >boot-step
jq -n --arg package "$version" --arg sha256 "$hash" --arg image "$digest" --arg url "$url" --arg accel "$accel" \
    '{package:$package,sha256:$sha256,image:$image,url:$url,accel:$accel}' >vm.json
remote() { ssh -i key -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=hosts -p 2222 root@127.0.0.1 "$@"; }
echo ssh >boot-step
deadline=$((SECONDS+900))
until remote true; do (( SECONDS < deadline )) || exit 2; sleep 5; done
echo cloud-init >boot-step
remote cloud-init status --wait
stage setup
tar cf - versions ./*.deb ./*.test -C "$here" guest.py setup.sh tunnel.sh | remote tar xf -
remote "bash setup.sh $DIST $ARCH $version" || { remote cat report.json >guest.json; exit 1; }
stage controlled
for pkg in "${probes[@]}"; do
    remote "./$pkg.test -test.v=test2json -test.count=1 -test.timeout=180s -test.run='^TestAcceptance'" |
        go tool test2json -t -p "$pkg" >>tests.jsonl
done
stage guest
remote python3 guest.py run || {
    rc=$?; remote cat report.json > guest.json || true; exit "$rc";
}
remote cat report.json >guest.json
stage browser
for f in ca.crt password fixture.json; do remote cat "/root/$f" >"$f"; done
for db in "$HOME/.pki/nssdb" "$HOME/.local/share/pki/nssdb"; do
    mkdir -p "$db"
    if [[ ! -f $db/cert9.db ]]; then certutil -N --empty-password -d "sql:$db"; fi
    certutil -A -n "$nickname" -d "sql:$db" -t 'C,,' -i ca.crt
    stores+=("$db")
done
timeout 90 node "$here/browser/run.mjs" password new-token browser fixture.json
stage rotation
remote python3 guest.py rotate <new-token || { remote cat report.json >guest.json; exit 1; }
remote cat report.json >guest.json
stage complete
