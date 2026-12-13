#!/bin/bash
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 022
cd "$(dirname "$0")/.."
die() { echo "$*" >&2; exit 1; }
[[ $EUID == 0 && $# == 2 ]] || die '用法: sudo bash deploy/install.sh install|upgrade|uninstall|purge server|agent'
role=$2
case $role in
    server) account=ocservpilot-server; other=agent ;;
    agent) account=ocservpilot; other=server ;;
    *) die '角色必须是 server 或 agent' ;;
esac
bin=/usr/local/bin/ocservpilot
etc=/etc/ocservpilot
data=/var/lib/ocservpilot
spool=/var/spool/ocservpilot
policy=/etc/sudoers.d/ocservpilot
units=/etc/systemd/system
unit=ocservpilot-$role.service
conf=${OCSERV_CONF:-/etc/ocserv/ocserv.conf}

# 从根目录向下检查，不能通过可替换的父目录安装特权文件。
trusted() {
    local p=$1
    if [[ $p != / ]]; then trusted "$(dirname "$p")"; fi
    [[ ! -L $p && $(stat -c %u "$p") == 0 ]] && (( (8#$(stat -c %a "$p") & 022) == 0 )) || die "路径必须由 root 控制: $p"
}
for p in /usr/local/bin "$units" "$etc" "$data" "$spool" /etc/sudoers.d; do
    if [[ -e $p || -L $p ]]; then trusted "$p"; else trusted "$(dirname "$p")"; fi
done
hook=$(if [[ $role == agent && -f $conf ]]; then
    awk '/^[[:space:]]*disconnect-script[[:space:]]*=/ {print}' "$conf"
fi)
case $1 in
    uninstall|purge)
        if [[ $role == agent ]]; then
            [[ -f $conf && $hook != *"$etc/disconnect-hook"* ]] || die '请核对 ocserv 配置，先解除 Hook 引用并使配置生效'
            [[ ${HOOK_DETACHED:-} == yes ]] || die '确认所有配置与串联脚本已解除 Hook 引用后设置 HOOK_DETACHED=yes'
        fi
        if [[ -f $units/$unit ]]; then systemctl disable --now "$unit"; fi
        if [[ $role == agent ]]; then
            rm -f "$policy" "$etc/disconnect-hook"
            visudo -c
        fi
        rm -f "$units/$unit"
        systemctl daemon-reload
        if [[ ! -e $units/ocservpilot-$other.service ]]; then rm -f "$bin"; fi
        if [[ $1 == purge ]]; then
            rm -rf "$data/$role" "$etc/$role.json"
            if [[ $role == agent ]]; then rm -rf "$spool/disconnect"; fi
        fi
        exit 0 ;;
    upgrade) [[ -f $units/$unit && -f $etc/$role.json ]] || die '缺少已安装的 unit 或配置' ;;
    install) [[ ! -e $units/$unit ]] || die '已安装，请使用 upgrade' ;;
    *) die '未知操作' ;;
esac
[[ ! -e $data/$role.db ]] || die '检测到旧数据库，请先停服并按部署文档迁移目录'
for p in "$data/$role" "$etc/$role.json" "$spool/disconnect"; do [[ ! -L $p ]] || die "拒绝符号链接: $p"; done
./ocservpilot --help >/dev/null
if [[ $role == agent ]]; then
    occtl=/usr/bin/occtl
    if [[ ! -e $occtl && ! -L $occtl ]]; then occtl=/usr/sbin/occtl; fi
    trusted "$occtl"
    [[ -x $occtl && -f $conf ]] || die '检查 occtl 与 OCSERV_CONF'
    if [[ -e $etc/disconnect-hook ]] && ! cmp -s deploy/disconnect-hook "$etc/disconnect-hook"; then
        die '断线包装脚本与模板不同，请先备份并手动核对串联逻辑'
    fi
    if [[ -n $hook ]]; then echo '已配置 disconnect-script，保留原配置；如需串联请按部署文档手动处理。'; fi
    visudo -cf deploy/sudoers/ocservpilot
fi
if ! id "$account" >/dev/null 2>&1; then
    useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "$account"
fi
[[ $(id -Gn "$account") == "$account" && $(id -u "$account") != 0 && $(id -g "$account") != 0 ]] || die '需要独立的非 root 服务账户和同名专用组'
if [[ -e $etc/$role.json ]]; then
    [[ -f $etc/$role.json && $(stat -c %u:%G:%a "$etc/$role.json") == "0:$account:640" ]] || die '请先恢复配置属主 root、对应服务组及权限 0640'
fi
install -d -m 0755 "$etc" "$data"
install -d -m 0700 -o "$account" -g "$account" "$data/$role"
if [[ ! -e $etc/$role.json ]]; then
    install -m 0640 -g "$account" "deploy/config/$role.json" "$etc/$role.json"
fi
tmp=$(mktemp /usr/local/bin/.ocservpilot.XXXXXX)
trap 'rm -f "$tmp"' EXIT
install -m 0755 ocservpilot "$tmp"
mv -fT "$tmp" "$bin"
if [[ $role == agent ]]; then
    install -d -m 0755 "$spool"
    install -d -m 0770 -g "$account" "$spool/disconnect"
    install -m 0755 deploy/disconnect-hook "$etc/disconnect-hook"
    tmp=$(mktemp /etc/sudoers.d/.ocservpilot.XXXXXX)
    install -m 0440 deploy/sudoers/ocservpilot "$tmp"
    mv -fT "$tmp" "$policy"
    if ! visudo -c; then rm -f "$policy"; die '完整 sudoers 校验失败，已撤下授权'; fi
fi
install -m 0644 "deploy/systemd/$unit" "$units/$unit"
systemctl daemon-reload
echo "已安装 $unit，按 docs/deploy.md 完成配置、诊断和启动或重启。"
