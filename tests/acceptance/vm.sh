#!/bin/bash
# Native Ubuntu runner; only the disposable guest needs a VPN network namespace.
set -Eeuo pipefail
umask 077
trap 'echo "vm.sh:$LINENO failed" >&2' ERR
[[ $(dpkg --print-architecture) == "$ARCH" ]]
[[ -z ${GITHUB_SHA:-} || $(git rev-parse HEAD) == "$GITHUB_SHA" ]]
case $ARCH in
    amd64) machine=x86_64; packages=(qemu-system-x86); options=() ;;
    arm64) machine=aarch64; packages=(qemu-system-arm qemu-efi-aarch64)
        options=(-machine virt -bios /usr/share/AAVMF/AAVMF_CODE.fd) ;;
    *) exit 1 ;;
esac
read -r _ _ target digest url < <(awk -v d="$DIST" -v a="$ARCH" '$1==d && $2==a' tests/acceptance/images)
[[ $target =~ ^el(9|10)$ && $digest =~ ^[a-f0-9]{64}$ && $url == https://*.$machine.qcow2 ]]
[[ $OCSERV =~ ^[0-9]+\.[0-9]+\.[0-9]+-[1-9][0-9]*$ ]]
sudo -n apt-get update -o APT::Update::Error-Mode=any
sudo -n apt-get install -y --no-install-recommends cloud-image-utils genisoimage qemu-utils openssh-client rpm "${packages[@]}"
bash tests/check-packages.sh "$CURRENT"
work=$(mktemp -d)
cleanup() {
    if [[ -s $work/qemu.pid ]]; then kill "$(cat "$work/qemu.pid")" || true; fi
    rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
mkdir "$work/input"
cp tests/acceptance/{guest.py,setup.sh,tunnel.sh} install.sh deploy/disconnect-hook "$work/input/"
cp deploy/sudoers/ocservpilot "$work/input/sudoers"
cp dist/SHA256SUMS "$work/input/candidate.sha256"
printf '%s %s\n' "$BASELINE" "$CURRENT" >"$work/input/versions"

fetch() { curl -fsSL --retry 2 --max-time 600 "$1" -o "$2"; }
asset() {
    local hash
    hash=$(awk -v name="$1" '$2==name {print $1}' "$work/sums")
    [[ $hash =~ ^[0-9a-f]{64}$ ]]
    fetch "$base/$1" "$work/input/$2"
    echo "$hash  $work/input/$2" | sha256sum -c -
}
base=https://github.com/GentleKingson/ocserv-pkg/releases/download/$OCSERV
fetch "$base/SHA256SUMS" "$work/sums"
asset "ocserv-$OCSERV.$target.$machine.rpm" package.rpm
for version in "$CURRENT" "$BASELINE"; do
    [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$ ]]
    evr=${version/-rc./-0.rc.}
    if [[ $evr == "$version" ]]; then evr+=-1; fi
    if [[ $version != "$CURRENT" ]]; then
        base=https://github.com/${GITHUB_REPOSITORY:-GentleKingson/ocserv-pilot}/releases/download/v$version
        fetch "$base/SHA256SUMS" "$work/sums"
    fi
    for pkg in ocservpilot-{agent,server}; do
        file=$pkg-$evr.$machine.rpm
        if [[ $version == "$CURRENT" ]]; then cp "dist/$file" "$work/input/"; else asset "$file" "$file"; fi
        meta=$(rpm --dbpath "$work/rpmdb" -qp --qf '%{NAME} %{EPOCHNUM} %{VERSION}-%{RELEASE} %{ARCH} %{VENDOR}' "$work/input/$file")
        [[ $meta == "$pkg 0 $evr $machine GentleKingson/ocserv-pilot" ]]
    done
    if [[ $BASELINE == "$CURRENT" ]]; then break; fi
done

cd "$work"
echo "[$DIST/$ARCH] image"
fetch "$url" cloud.qcow2
echo "$digest  cloud.qcow2" | sha256sum -c -
qemu-img resize -f qcow2 cloud.qcow2 +12G
ssh-keygen -q -t ed25519 -N '' -f identity
cat >cloud.yaml <<EOF
#cloud-config
ssh_pwauth: false
users:
  - name: pilotci
    shell: /bin/bash
    sudo: 'ALL=(ALL) NOPASSWD:ALL'
    ssh_authorized_keys: ['$(cat identity.pub)']
EOF
cat >network <<'EOF'
version: 2
ethernets:
  mgmt:
    match:
      macaddress: "52:54:00:01:00:01"
    dhcp4: true
    dhcp6: false
EOF
cloud-localds -N network seed.img cloud.yaml
qemu=qemu-system-$machine
cpu=max
if [[ $ARCH == arm64 ]]; then cpu+=,sve=off,pauth=off; fi
accel=tcg
launcher=(sudo -n -u "$(id -un)" -g kvm)
if [[ -c /dev/kvm ]] && "${launcher[@]}" "$qemu" "${options[@]}" -accel kvm -cpu host \
    -display none -nodefaults -S -daemonize -pidfile probe.pid; then
    kill "$(cat probe.pid)"
    accel=kvm
    cpu=host
else
    launcher=()
fi
echo "[$DIST/$ARCH] boot ($accel)"
"${launcher[@]}" "$qemu" "${options[@]}" -accel "$accel" -cpu "$cpu" -smp 2 -m 3072 \
    -daemonize -pidfile qemu.pid -nodefaults -display none -serial file:console \
    -drive if=virtio,file=cloud.qcow2,format=qcow2 -drive if=virtio,file=seed.img,format=raw \
    -netdev user,id=ci,hostfwd=tcp:127.0.0.1:2222-:22 -device virtio-net-pci,netdev=ci,romfile=,mac=52:54:00:01:00:01
ssh=(ssh -T -p 2222 -i identity -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=accept-new
     -o UserKnownHostsFile=known_hosts pilotci@127.0.0.1 sudo -n)
deadline=$((SECONDS+600))
until timeout 20 "${ssh[@]}" true 2>ssh-error; do
    if (( SECONDS >= deadline )) || ! kill -0 "$(cat qemu.pid)"; then
        echo 'Guest SSH not ready' >&2
        grep -Eo 'Permission denied|Connection refused|Connection timed out|Connection reset|Host key verification failed|Connection closed' ssh-error >&2 || :
        grep -aoE 'Kernel panic|Failed to start|Reached target Multi-User System|Cloud-init .* finished at|login:' console | tail -8 >&2 || :
        exit 1
    fi
    sleep 4
done
timeout 300 "${ssh[@]}" cloud-init status --wait
[[ $("${ssh[@]}" getenforce) == Enforcing ]]
echo "[$DIST/$ARCH] setup"
timeout 600 "${ssh[@]}" bash -c "'command -v tar || dnf -qy install tar'"
tar -C input -cf - . | timeout 180 "${ssh[@]}" tar -C /root -xf -
timeout 1800 "${ssh[@]}" bash -c "'cd /root && bash setup.sh $DIST $ARCH $OCSERV.$target'"
[[ $("${ssh[@]}" getenforce) == Enforcing ]]
echo "[$DIST/$ARCH] acceptance"
timeout 3600 "${ssh[@]}" bash -c "'cd /root && python3 guest.py run'" 2>&1 |
    sed -nuE '/^sync-[a-z]+: [0-9]+[.][0-9]{2}s$/p; /^\[[0-9]+s\] [a-z-]+$/p; /^[A-Za-z]+ guest[.]py:\[[0-9, ]+\]$/p'
[[ $("${ssh[@]}" getenforce) == Enforcing ]]
