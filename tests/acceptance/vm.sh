#!/bin/bash
# Native Ubuntu runner; only the disposable guest needs a VPN network namespace.
set -Eeuo pipefail
umask 077
trap 'echo "vm.sh:$LINENO failed" >&2' ERR
[[ $(dpkg --print-architecture) == "$ARCH" ]]
[[ -z ${GITHUB_SHA:-} || $(git rev-parse HEAD) == "$GITHUB_SHA" ]]
case $ARCH in
    # Rocky 的 BIOS 启动需要 VGA；-display none 仍保持无界面运行。
    amd64) machine=x86_64; packages=(qemu-system-x86); options=(-device VGA) ;;
    arm64) machine=aarch64; packages=(qemu-system-arm qemu-efi-aarch64)
        options=(-machine virt -bios /usr/share/AAVMF/AAVMF_CODE.fd) ;;
    *) exit 1 ;;
esac
read -r _ _ target digest url < <(awk -v d="$DIST" -v a="$ARCH" '$1==d && $2==a' tests/acceptance/images)
[[ $target =~ ^el(9|10)$ && $digest =~ ^[a-f0-9]{64}$ && $url == https://*.$machine.qcow2 ]]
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
cp tests/acceptance/rocky-repos.sh "$work/"
cp tests/acceptance/{guest.py,setup.sh,tunnel.sh} install.sh deploy/disconnect-hook "$work/input/"
cp deploy/sudoers/ocservpilot "$work/input/sudoers"
cp dist/SHA256SUMS "$work/input/candidate.sha256"
bash tests/acceptance/rpm-input.sh "$work/input" "$target"
bash tests/acceptance/tuner-input.sh "$work/input"

cd "$work"
echo "[$DIST/$ARCH] image"
curl -fsSL --retry 2 --max-time 600 "$url" -o cloud.qcow2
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
vcpus=2
# Rocky 10 ARM64 在 GitHub 的双核 TCG 下两次启动 panic，单核隔离并发因素。
if [[ $DIST/$ARCH/$accel == rocky10/arm64/tcg ]]; then vcpus=1; fi
echo "[$DIST/$ARCH] boot ($accel, $vcpus vCPU)"
"${launcher[@]}" "$qemu" "${options[@]}" -accel "$accel" -cpu "$cpu" -smp "$vcpus" -m 3072 \
    -daemonize -pidfile qemu.pid -nodefaults -display none -serial file:console \
    -drive if=virtio,file=cloud.qcow2,format=qcow2 -drive if=virtio,file=seed.img,format=raw \
    -netdev user,id=ci,hostfwd=tcp:127.0.0.1:2222-:22 -device virtio-net-pci,netdev=ci,romfile=,mac=52:54:00:01:00:01
ssh=(ssh -T -p 2222 -i identity -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=accept-new
     -o UserKnownHostsFile=known_hosts pilotci@127.0.0.1 sudo -n)
wait_boot() {
    local previous=${boot_id:-} deadline=$((SECONDS+600))
    until boot_id=$(timeout 20 "${ssh[@]}" cat /proc/sys/kernel/random/boot_id 2>ssh-error) &&
          [[ $boot_id =~ ^[a-f0-9-]{36}$ && $boot_id != "$previous" ]]; do
        if (( SECONDS >= deadline )) || ! kill -0 "$(cat qemu.pid)" || grep -aq 'Kernel panic' console; then
            echo 'Guest boot not ready' >&2
            grep -Eo 'Permission denied|Connection refused|Connection timed out|Connection reset|Host key verification failed|Connection closed' ssh-error >&2 || :
            grep -aoE 'Kernel panic[^[:cntrl:]]{0,160}|Failed to start|Reached target Multi-User System|Cloud-init v[0-9.]+ finished at|login:|Booting from Hard Disk|GRUB|Linux version [0-9.]+' console | tail -8 >&2 || :
            grep -aoE '(pc : |lr : |Call trace:|\]  )[[:alnum:]_.]+\+0x[[:xdigit:]]+/0x[[:xdigit:]]+' console | tail -24 >&2 || :
            exit 1
        fi
        sleep 4
    done
    timeout 300 "${ssh[@]}" cloud-init status --wait
    [[ $("${ssh[@]}" getenforce) == Enforcing ]]
}
acceptance() {
    timeout 1800 "${ssh[@]}" bash -c "'cd /root && bash setup.sh $DIST $ARCH $OCSERV.$target vm $1'"
    [[ $("${ssh[@]}" getenforce) == Enforcing ]]
    timeout 3600 "${ssh[@]}" bash -c "'cd /root && python3 guest.py $1'" 2>&1 |
        sed -nuE '/^sync-[a-z]+: [0-9]+[.][0-9]{2}s$/p; /^\[[0-9]+s\] [a-z-]+$/p; /^[A-Za-z]+ guest[.]py:\[[0-9, ]+\]$/p'
    [[ $("${ssh[@]}" getenforce) == Enforcing ]]
}
wait_boot
echo "[$DIST/$ARCH] setup"
timeout 30 "${ssh[@]}" bash -s <rocky-repos.sh
timeout 600 "${ssh[@]}" bash -c "'command -v tar || dnf -qy install tar'"
tar -C input -cf - . | timeout 180 "${ssh[@]}" tar -C /root -xf -
acceptance before-reboot
echo "[$DIST/$ARCH] reboot"
timeout 30 "${ssh[@]}" systemd-run --on-active=3s /usr/bin/systemctl reboot
wait_boot
acceptance resume
