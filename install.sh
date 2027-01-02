#!/bin/bash
# Copyright (C) 2026 GentleKingson
# SPDX-License-Identifier: AGPL-3.0-only
# You may modify and redistribute this script under GNU AGPL version 3 only.
# No warranty. License: https://www.gnu.org/licenses/agpl-3.0.txt
set +x
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
rpm_query='%{NAME} %{EPOCHNUM} %{ARCH} %{VENDOR} %{VERSION}-%{RELEASE}\n'

status() {
    local label=$1 color
    shift
    if [[ -t 1 && ${TERM:-dumb} != dumb && -z ${NO_COLOR:-} ]]; then
        case $label in
            完成|成功) color=32 ;;
            注意) color=33 ;;
            失败) color=31 ;;
            *) color=36 ;;
        esac
        printf '\033[%sm[%s]\033[0m %s\n' "$color" "$label" "$*"
    else
        printf '[%s] %s\n' "$label" "$*"
    fi
}

die() { status 失败 "$*" >&2; exit 1; }

platform() {
    local ID='' VERSION_ID=''
    . "${1:-/etc/os-release}"
    case $ID in
        rocky|almalinux|rhel)
            [[ ${VERSION_ID%%.*} == 9 || ${VERSION_ID%%.*} == 10 ]] || die '仅支持 Rocky Linux、AlmaLinux 或 RHEL 9/10'
            format=rpm
            arch=$(rpm --eval '%{_arch}')
            [[ $arch == x86_64 || $arch == aarch64 ]] || die "不支持的架构：$arch" ;;
        debian|ubuntu)
            format=deb
            arch=$(dpkg --print-architecture)
            [[ $arch == amd64 || $arch == arm64 ]] || die "不支持的架构：$arch" ;;
        *) die "不支持的系统：$ID" ;;
    esac
    if [[ -n ${ocserv_version:-} ]]; then
        case $ID:$VERSION_ID in
            debian:12|debian:13) ocserv_package=$ocserv_version~deb$VERSION_ID ;;
            ubuntu:22.04|ubuntu:24.04) ocserv_package=$ocserv_version~ubuntu$VERSION_ID ;;
            rocky:*|almalinux:*) ocserv_package=$ocserv_version.el${VERSION_ID%%.*} ;;
            *) die '此平台尚未开放 ocserv 首装，请仅接入 Agent' ;;
        esac
    fi
}

# rpm 查询失败和未安装都可能返回 1；只接受明确的未安装回执。
rpm_state() {
    local result
    if result=$(LC_ALL=C rpm -q --qf "$rpm_query" "$1" 2>&1); then
        [[ -n $result && $result != *$'\n'* ]] || die 'RPM 状态异常或存在多个版本'
        printf '%s' "$result"
    elif [[ $? != 1 || $result != "package $1 is not installed" ]]; then
        die '读取 RPM 状态失败'
    fi
}

rpm_configured() {
    [[ -f $share/rpm && ! -L $share/rpm && -f $share/configured && ! -L $share/configured &&
       $(<"$share/configured") == "$1" ]]
}

dnf_install() {
    LC_ALL=C dnf -y --setopt=install_weak_deps=False install "$1" </dev/null >>"$install_log" 2>&1 ||
        die "DNF 安装 $pkg 失败（退出码 $?），请检查已启用的软件源和依赖。日志：$install_log"
}

# 只提取已知故障类型，避免将源地址、凭据或控制字符从日志回显到终端。
apt_failure() {
    local code=$1 line hint='请检查软件源、依赖及 dpkg 状态'
    while IFS= read -r line; do
        case $line in
            *'Could not get lock'*|*'Unable to acquire'*lock*) hint='请等待其他软件包管理进程结束'; break ;;
            *'No space left on device'*) hint='请检查磁盘剩余空间'; break ;;
            *'Failed to fetch'*|*'Could not resolve'*|*'Temporary failure resolving'*) hint='请检查网络、DNS 和软件源'; break ;;
            *'unmet dependencies'*) hint='请检查软件包依赖及版本冲突'; break ;;
        esac
    done <"$install_log"
    die "APT 安装 $pkg 失败（退出码 $code），$hint。日志：$install_log"
}

resolve_version() {
    local pattern='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$'
    if [[ -z $version ]]; then
        version=$(curl -fsSL --proto '=https' -o /dev/null -w '%{url_effective}' "$repo/releases/latest")
        version=${version##*/v}
        [[ $version != *-* ]] || die 'latest 必须指向正式版'
    fi
    [[ $version =~ $pattern ]] || die '版本必须为 X.Y.Z 或 X.Y.Z-rc.N'
    deb_version=${version/-rc./~rc.}
    rpm_version=$version-1
    if [[ $version == *-rc.* ]]; then rpm_version=${version/-rc./-0.rc.}; fi
}

install_package() (
    local file dir url install_log
    install_log=$(mktemp "${1:-/var/log}/$pkg-install.XXXXXX") || die '无法创建安装日志，请检查目录权限和空间'
    if [[ $format == rpm ]]; then
        file=$pkg-$rpm_version.$arch.rpm
    else
        file=${pkg}_${version}_${arch}.deb
    fi
    url=$repo/releases/download/v$version
    dir=$(mktemp -d)
    trap 'rm -rf -- "$dir"' EXIT
    cd "$dir"
    status 下载 "正在下载并校验 $file" >&2
    curl -fsSL --proto '=https' "$url/SHA256SUMS" -o SHA256SUMS
    curl -fsSL --proto '=https' "$url/$file" -o "$file"
    awk -v f="$file" '$2 == f {if (++n != 1 || NF != 2 || length($1) != 64 || $1 ~ /[^0-9a-fA-F]/) exit 1; print $1 "  " f}
        END {if (n != 1) exit 1}' SHA256SUMS | sha256sum -c - >>"$install_log" 2>&1 ||
        die "SHA256 校验失败，请核对 $file 和 SHA256SUMS。日志：$install_log"
    if [[ $format == rpm ]]; then
        local metadata
        metadata=$(rpm -qp --qf "$rpm_query" "./$file" 2>>"$install_log") && [[ $metadata == "$rpm_identity $rpm_version" ]] ||
            die 'RPM 元数据不匹配'
        status 安装 "正在通过 DNF 安装 $pkg，日志：$install_log" >&2
        dnf_install "./$file"
        [[ $(rpm_state "$pkg") == "$metadata" ]] && rpm_configured "$rpm_version" ||
            die "RPM 安装状态不匹配。日志：$install_log"
    else
        [[ $(dpkg-deb -f "$file" Package) == "$pkg" && $(dpkg-deb -f "$file" Version) == "$deb_version" &&
           $(dpkg-deb -f "$file" Architecture) == "$arch" ]] || die 'DEB 元数据不匹配'
        # 允许 _apt 穿过临时目录并读取已校验的安装包。
        chmod 0711 "$dir"
        chmod 0644 "$file"
        status 安装 "正在通过 APT 安装 $pkg，日志：$install_log" >&2
        local -a options=()
        if [[ -n ${bootstrap:-} ]]; then options+=(--no-install-suggests); fi
        LC_ALL=C DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove "${options[@]}" "./$file" </dev/null >>"$install_log" 2>&1 ||
            apt_failure "$?"
    fi
    if [[ ${role:-} == agent ]]; then
        agent_tools | python3 -I - record "${OCSERV_CONF:-/etc/ocserv/ocserv.conf}" "$install_log"
    fi
)

# 不把 Token 传入子进程参数。沿用安装模板或原配置，仅替换指定字段。
render_agent() {
    python3 -I - "$config" "$server" "$node" "$installed" "$mode" "${bootstrap:-}" 3<<<"$secret" <<'PY'
import json, os, sys
path, server, node, installed, mode, bootstrap = sys.argv[1:]
try:
    with open(path) as f:
        cfg = json.load(f)
    if (set(cfg) - {"bootstrap"} != {"database", "server", "node_id", "token"} or
            type(cfg.get("bootstrap", False)) is not bool or
            type(cfg["node_id"]) is not int or not os.path.isabs(cfg["database"])):
        raise ValueError
    if installed:
        if cfg["server"].removesuffix("/") != server or cfg["node_id"] != int(node):
            sys.exit("中心地址或节点 ID 不同，拒绝覆盖")
        if bootstrap and not cfg.get("bootstrap"):
            sys.exit("已有节点不能改为空机接入")
        if mode == "--token":
            sys.exit(0)
    else:
        cfg.update(server=server, node_id=int(node))
        if bootstrap:
            if 'bootstrap' not in cfg:
                sys.exit('此版本 Agent 不支持空机接入，请核对安装版本')
            cfg['bootstrap'] = True
        else:
            cfg.pop('bootstrap', None)
    cfg["token"] = os.read(3, 64).decode().strip()
    print(json.dumps(cfg, ensure_ascii=False))
except (ValueError, TypeError, AttributeError, OSError):
    sys.exit("无法安全更新 agent.json，请检查配置")
PY
}

configure_agent() (
    local tmp
    status 配置 '正在检查并配置 Agent' >&2
    [[ -f $config && ! -L $config && $(stat -c %u:%G:%a "$config") == 0:ocservpilot:640 ]] ||
        die '请检查 agent.json 文件、属主和权限'
    tmp=$(mktemp "$config.XXXXXX")
    trap 'rm -f -- "$tmp"' EXIT
    render_agent >"$tmp"
    [[ -s $tmp ]] || exit 0
    chown root:ocservpilot "$tmp"
    chmod 0640 "$tmp"
    if [[ -e /sys/fs/selinux/enforce ]]; then chcon --reference="$config" "$tmp"; fi
    if [[ -z $installed ]]; then
        if [[ -z $allow_configure && ( -e /etc/ocservpilot/ocserv-configure.json || -e /etc/sudoers.d/ocservpilot-configure ) ]]; then
            die '已存在配置许可或授权，请核对原接入命令'
        fi
        if [[ ${#tuner[@]} == 0 && ( -e /etc/ocservpilot/ocserv-tuner.json || -e /etc/sudoers.d/ocservpilot-tuner ) ]]; then
            die '已存在 Tuner 许可或授权，请核对原接入命令'
        fi
        if [[ -z $ocserv_version && ( -e /etc/ocservpilot/ocserv-install.json || -e /etc/sudoers.d/ocservpilot-install ) ]]; then
            die '已存在首装许可或授权，请核对上次的 --ocserv-version，拒绝更改接入方式'
        fi
        if [[ -n $ocserv_version || ${#tuner[@]} != 0 ]]; then
            # 先写许可，最后发布配置。中断时只有同一身份的未用许可可继续。
            agent_tools | python3 -I - permit "$server" "$node" "$version" "$ocserv_version" "$allow_configure" "${tuner[@]}"
        fi
    fi
    mv -fT "$tmp" "$config"
)

configure_hook() (
    local conf=$1 hook='disconnect-script = /etc/ocservpilot/disconnect-hook' existing backup tmp
    if [[ $conf != /* || ! -f $conf || -L $conf || $(stat -c %u "$conf") != "$EUID" || $(realpath "$conf") != "$conf" ]]; then
        status 注意 'ocserv 配置路径或权限无效，请手动接入断线 Hook' >&2
        return
    fi
    existing=$(awk '/^[[:space:]]*(disconnect-script[[:space:]=]|include[[:space:]=]|\[)/ {print}' "$conf")
    if [[ $existing == "$hook" ]]; then return; fi
    if [[ -n $existing ]]; then
        status 注意 '检测到已有 Hook 或附加配置，保留原文件，请人工核对并串联断线 Hook' >&2
        return
    fi
    backup=$(mktemp "$conf.bak.XXXXXX")
    cp -a -- "$conf" "$backup"
    if [[ ${role:-} == agent ]]; then agent_tools | python3 -I - record "$conf" "$backup"; fi
    status 备份 "ocserv 配置备份：$backup" >&2
    tmp=$(mktemp "$conf.tmp.XXXXXX")
    trap 'rm -f -- "$tmp"' EXIT
    cp -a -- "$backup" "$tmp"
    printf '\n%s\n' "$hook" >>"$tmp"
    ocserv --test-config --config "$tmp" >&2 || die 'ocserv 配置检查失败，原配置未变'
    cmp -s "$conf" "$backup" || die 'ocserv 配置已变化，请重试'
    mv -fT "$tmp" "$conf"
    if ! "$occtl" reload >&2; then
        { cat "$backup" && printf '\n%s\n' "$hook"; } | cmp -s - "$conf" ||
            die "occtl reload 失败，配置已变化，请手动核对备份 $backup"
        cp -a -- "$backup" "$tmp" && mv -fT "$tmp" "$conf" || die "恢复失败，请从 $backup 手动恢复"
        die 'occtl reload 失败，已恢复原配置，请检查 ocserv'
    fi
)

# 已发布的 Server 通过 doctor 以服务账户只读检查管理员。
server_initialized() {
    local report db=/var/lib/ocservpilot/server/server.db
    if [[ ! -e $db && ! -L $db ]] && cmp -s "$config" "$template"; then
        return 1
    fi
    status 检查 '正在检查已有中心数据库和管理员状态' >&2
    if report=$(/usr/bin/ocpilot-server doctor server 2>&1); then
        return 0
    fi
    [[ ${report##*$'\n'} == '[失败] 请以中心服务账户执行 admin reset-password' ]] || die "$report"
    return 1
}

start_service() {
    local unit=$1 action=$2
    status 服务 "正在启动 $unit（systemctl $action）" >&2
    systemctl "$action" "$unit" </dev/null && systemctl is-active --quiet "$unit" </dev/null ||
        die "$unit 启动失败，请运行 systemctl status $unit --no-pager 和 journalctl -u $unit -b --no-pager"
}

configure_caddy() (
    local pkg=caddy install_log unit start reload binary file dir backup='' candidate site target existing=''
    target=$(python3 -I - "$config" <<'PY'
import ipaddress, json, sys
with open(sys.argv[1]) as f:
    listen = json.load(f).get("listen") or "127.0.0.1:8080"
host, port = listen.rsplit(":", 1)
ip = ipaddress.ip_address(host.strip("[]"))
if not ip.is_loopback or not port.isdecimal() or not 0 < int(port) <= 65535:
    sys.exit("Server 需要回环监听地址和有效端口")
print(f"[{ip}]:{int(port)}" if ip.version == 6 else f"{ip}:{int(port)}")
PY
    ) || die '无法读取 Server 监听地址'
    if systemctl is-active --quiet caddy-api; then
        die '检测到运行中的 caddy-api，请使用 --skip-caddy 并手动配置'
    fi
    unit=$(systemctl show caddy -p LoadState --value) || [[ $unit == not-found ]] || die '无法检查 caddy.service'
    if [[ $unit == not-found ]]; then
        if [[ $format == rpm ]]; then
            existing=$(rpm_state caddy) || die '无法检查 Caddy 安装状态'
        elif dpkg-query -W caddy &>/dev/null; then
            existing=yes
        fi
        if command -v caddy >/dev/null || [[ -e /usr/local/bin/caddy || -e /etc/caddy || -e /var/lib/caddy ]] ||
           [[ -n $existing ]] || pgrep -x caddy >/dev/null; then
            die '发现已有 Caddy，但缺少 caddy.service，请手动配置或使用 --skip-caddy'
        fi
        install_log=$(mktemp /var/log/caddy-install.XXXXXX)
        status 安装 "正在安装 Caddy，日志：$install_log" >&2
        if [[ $format == rpm ]]; then
            LC_ALL=C dnf -q list --available caddy </dev/null >>"$install_log" 2>&1 ||
                die "无法找到 Caddy，请检查已启用的软件源或使用 --skip-caddy。日志：$install_log"
            dnf_install caddy
        else
            LC_ALL=C DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove --no-upgrade caddy </dev/null >>"$install_log" 2>&1 ||
                apt_failure "$?"
        fi
    else
        [[ $unit == loaded ]] || die '无法复用 caddy.service，请检查服务状态'
        status 配置 '复用已有 Caddy' >&2
    fi

    start=$(systemctl show caddy -p ExecStart --value)
    reload=$(systemctl show caddy -p ExecReload --value)
    local path_re='path=([^ ;]+)' config_re='--config[= ](/[^ ;]+)'
    [[ $start =~ $path_re ]] || die '无法识别 Caddy 可执行文件'
    binary=${BASH_REMATCH[1]}
    [[ $start =~ $config_re ]] || die '无法识别 Caddyfile，请手动配置'
    file=${BASH_REMATCH[1]}
    [[ $reload =~ $config_re && ${BASH_REMATCH[1]} == "$file" && $start != *--resume* &&
       ( $file == */Caddyfile* || $file == *.caddyfile || $start == *'--adapter caddyfile'* ) &&
       -f $file && ! -L $file && -x $binary ]] ||
        die '需要使用同一普通 Caddyfile 启动和重载的服务，请手动配置或使用 --skip-caddy'

    site="# OcservPilot
$domain {
    request_body {
        max_size 4194304
    }
    reverse_proxy $target
}"
    if ! grep -Fxq '# OcservPilot' "$file"; then
        # 通过 Caddy 展开 import，避免接管已有站点。
        "$binary" adapt --adapter caddyfile --config "$file" | python3 -I -c '
import json, sys
def check(obj):
    if isinstance(obj, dict):
        hosts = obj.get("host")
        if isinstance(hosts, list) and any(isinstance(h, str) and h.lower() in names for h in hosts):
            sys.exit("域名已由其他站点使用")
        for value in obj.values():
            check(value)
    elif isinstance(obj, list):
        for value in obj:
            check(value)
names = {sys.argv[1], "*." + sys.argv[1].split(".", 1)[1]}
check(json.load(sys.stdin))
' "$domain" || die '无法安全添加站点，请检查现有 Caddy 配置'
        dir=${file%/*}
        backup=$(mktemp "$dir/.ocservpilot-backup.XXXXXX") || die '无法创建备份'
        cp -a -- "$file" "$backup" || die '备份 Caddyfile 失败'
        status 备份 "$backup" >&2
        candidate=$(mktemp "$dir/.ocservpilot-new.XXXXXX") || die '无法创建配置副本'
        trap 'rm -f -- "$candidate"' EXIT
        cp -a -- "$backup" "$candidate" || die '无法创建配置副本'
        printf '\n%s\n' "$site" >>"$candidate" || die '无法写入配置副本'
        "$binary" validate --adapter caddyfile --config "$candidate" >&2 || die 'Caddy 校验失败，原配置未修改'
        cmp -s "$file" "$backup" || die 'Caddyfile 已变化，请重试'
        mv -f -- "$candidate" "$file" || die '无法替换 Caddyfile'
    else
        [[ $(grep -Fx -A6 '# OcservPilot' "$file") == "$site" ]] || die '已有 OcservPilot 站点与目标不一致，请手动检查'
        "$binary" validate --adapter caddyfile --config "$file" >&2 || die '已有 Caddy 配置校验失败'
    fi
    if systemctl is-active --quiet caddy; then
        systemctl reload caddy && return 0
    else
        systemctl enable --now caddy && return 0
    fi
    if [[ -n $backup ]]; then
        { cat "$backup" && printf '\n%s\n' "$site"; } | cmp -s - "$file" ||
            die "Caddy 启动或重载失败，配置已变化，请手动核对备份 $backup"
        cp -a -- "$backup" "$candidate" && mv -f -- "$candidate" "$file" ||
            die "恢复失败，请从 $backup 手动恢复"
        status 恢复 '已还原 Caddyfile' >&2
    fi
    die 'Caddy 启动或重载失败，请检查 journalctl -u caddy，修复后重跑'
)

server_access() {
    if [[ -n $skip_caddy ]]; then
        status 提示 '已跳过 Caddy，请按 docs/deploy.md 配置 HTTPS 反向代理到 Server 回环地址'
    else
        configure_caddy
        status 成功 "Caddy 已配置，请等待证书签发后访问 https://$domain"
    fi
}

# 保持 curl | bash 单文件入口。安装记录只由 root 维护，数据库只由服务账户读取。
agent_tools() {
    cat <<'PY'
import errno, fcntl, grp, hashlib, json, os, pwd, re, shutil, signal, stat, subprocess, sys, tempfile, time, uuid
from pathlib import Path

pkg = 'ocservpilot-agent'
rpm = sys.argv[1:2] == ['uninstall-rpm']
account = 'ocservpilot'
etc = Path('/etc/ocservpilot')
templates = Path('/usr/share/ocservpilot-agent')
sudoers = Path('/etc/sudoers.d')
config = etc / 'agent.json'
manifest = etc / '.agent-install.json'
owner = etc / '.agent-account'
data = Path('/var/lib/ocservpilot/agent')
spool = Path('/var/spool/ocservpilot/disconnect')
hook = b'disconnect-script = /etc/ocservpilot/disconnect-hook'

def run(*args, **kwargs):
    return subprocess.run(args, check=True, text=True, timeout=kwargs.pop('timeout', 15), **kwargs)

def check_blank():
    for path in ('/etc/ocserv', '/usr/local/etc/ocserv', '/etc/pam.d/ocserv', '/etc/pki/ocserv',
                 '/var/lib/ocserv', '/run/ocserv.pid', '/run/occtl.socket'):
        if os.path.lexists(path):
            sys.exit(f'检测到 {path}，请核对已有 ocserv 环境')
    for directory in ('/usr/bin', '/usr/sbin', '/usr/local/bin', '/usr/local/sbin'):
        if any(os.path.lexists(Path(directory) / name) for name in ('ocserv', 'occtl')):
            sys.exit('已存在 ocserv 或 occtl，请使用已有节点接入方式')
    cmd = ('rpm', '-q', 'ocserv') if rpm else ('dpkg-query', '-W', '-f=${db:Status-Status} ${Version}', 'ocserv')
    result = subprocess.run(cmd, env=dict(os.environ, LC_ALL='C'), capture_output=True, text=True, timeout=10)
    missing = [(1, 'package ocserv is not installed\n', '')] if rpm else [
        (1, '', 'dpkg-query: no packages found matching ocserv\n'), (0, 'not-installed ', '')]
    if (result.returncode, result.stdout, result.stderr) not in missing:
        sys.exit('已安装 ocserv、存在残留或包状态查询失败，请核对软件包')
    unit = run('systemctl', 'show', 'ocserv.service', '-p', 'LoadState', '-p', 'ActiveState', capture_output=True)
    if set(unit.stdout.splitlines()) != {'LoadState=not-found', 'ActiveState=inactive'}:
        sys.exit('检测到 ocserv.service，请核对已有服务')
    check_processes()

def check_processes():
    for comm in Path('/proc').glob('[0-9]*/comm'):
        try:
            if comm.read_bytes().strip() == b'ocserv':
                sys.exit('检测到运行中的 ocserv，请使用已有节点接入方式')
        except (FileNotFoundError, ProcessLookupError):
            continue  # 遍历期间进程已退出。

def trusted_file(path, mode, gid=None):
    attr = path.lstat()
    if (not stat.S_ISREG(attr.st_mode) or stat.S_IMODE(attr.st_mode) != mode or attr.st_uid != os.geteuid() or
            attr.st_gid != (os.getegid() if gid is None else gid) or attr.st_size > 65536):
        sys.exit(f'文件类型、属主或权限错误：{path}')
    return path.read_bytes()

def publish_policy(action, request, *, replace=False):
    template = templates / ('sudoers-' + action)
    policy = sudoers / ('ocservpilot-' + action)
    permit = etc / ('ocserv-' + action + '.json')
    for directory in (templates, sudoers):
        attr = directory.lstat()
        if directory.resolve() != directory or attr.st_uid != os.geteuid() or attr.st_mode & 0o022:
            sys.exit(f'目录不受 root 控制：{directory}')
    rule = trusted_file(template, 0o644)
    if rule != f'ocservpilot ALL=(root) NOPASSWD: /usr/bin/ocpilot-agent privileged {action}-ocserv\n'.encode():
        sys.exit(f'授权模板不匹配：{template}')
    run('visudo', '-cf', template)
    existing = os.path.lexists(policy)
    if existing and trusted_file(policy, 0o440) != rule:
        sys.exit(f'已有不同的 sudoers 文件，请人工核对：{policy}')
    if existing:
        run('visudo', '-c')
    recorded = os.path.lexists(permit)
    if recorded:
        current = trusted_file(permit, 0o644)
        if not replace and json.loads(current) != request:
            sys.exit(f'已有其他或已使用的 ocserv 许可，拒绝覆盖：{permit}')
    if not recorded or replace:
        with tempfile.NamedTemporaryFile(dir=etc, mode='w', delete=False) as f:
            try:
                json.dump(request, f)
                f.flush()
                os.fchown(f.fileno(), -1, os.getegid())
                os.fchmod(f.fileno(), 0o644)
                os.fsync(f.fileno())
                if recorded:
                    os.replace(f.name, permit)
                else:
                    os.link(f.name, permit)
            finally:
                Path(f.name).unlink(missing_ok=True)
    if existing:
        return
    published = False
    try:
        with tempfile.NamedTemporaryFile(dir=policy.parent, prefix='.ocservpilot-') as f:
            f.write(rule)
            f.flush()
            os.fchown(f.fileno(), -1, os.getegid())
            os.fchmod(f.fileno(), 0o440)
            os.link(f.name, policy)
            published = True
        run('visudo', '-c')
    except (OSError, subprocess.SubprocessError):
        if published:
            policy.unlink()
        if not recorded:
            permit.unlink()
        raise

def tuner_permissions(flags):
    return dict(install='--allow-tuner-install' in flags, service='--allow-tuner' in flags, dedicated='--dedicated-host' in flags)

def install_intent(server, node, agent_version, version, configure='', *tuner):
    intent = dict(server=server, node_id=int(node), agent_version=agent_version, version=version, configure=configure == 'yes')
    if tuner:
        intent['tuner'] = tuner_permissions(tuner)
    return intent

def permit_install(info, server, node, agent_version, version, configure='', *tuner):
    intent = install_intent(server, node, agent_version, version, configure, *tuner)
    if info.get('install') != intent or os.path.lexists(data / 'agent.db'):
        sys.exit('仅限支持本机首装的新 Agent，请核对软件包和安装记录')
    if tuner:
        publish_policy('tuner', dict(server=server, node_id=int(node), **intent['tuner']))
    if version:
        request = dict(server=server, node_id=int(node), version=version, state='ready')
        publish_policy('install', request)
        if intent['configure']:
            publish_policy('configure', request)

def authorize_tuner(*flags):
    if package_state() != 'installed':
        sys.exit('请先安装支持 Tuner 授权的 Agent 包')
    cfg = json.loads(trusted_file(config, 0o640, grp.getgrnam(account).gr_gid))
    server, node = cfg['server'], cfg['node_id']
    # 许可全局可读，只复制中心源地址与节点 ID，拒绝未接入的初始模板。
    origin = re.fullmatch(r'https://(?:[a-zA-Z0-9._-]+|\[[a-fA-F0-9:]+\])(?::([1-9][0-9]{0,4}))?/?', server)
    if (not origin or int(origin.group(1) or 443) > 65535 or type(node) is not int or not 0 < node < 2**63 or
            not re.fullmatch(r'[a-zA-Z0-9_-]{42}[AEIMQUYcgkosw048]', cfg['token'])):
        sys.exit('请检查 agent.json 中的中心地址、节点 ID 和 Token')
    publish_policy('tuner', dict(server=server, node_id=node, **tuner_permissions(flags)), replace=True)

def revoke_tuner():
    (sudoers / 'ocservpilot-tuner').unlink(missing_ok=True)
    (etc / 'ocserv-tuner.json').unlink(missing_ok=True)

def authorize_configure(arch, package_version):
    cfg = json.loads(trusted_file(config, 0o640, grp.getgrnam(account).gr_gid))
    receipt = json.loads(trusted_file(etc / 'ocserv-install.json', 0o644))
    if not isinstance(receipt, dict) or receipt.get('state') != 'success' or not isinstance(receipt.get('id'), str):
        sys.exit('没有本项目的 ocserv 首装成功回执')
    task = uuid.UUID(receipt['id'])
    request = dict(server=cfg['server'], node_id=cfg['node_id'], version='1.6.1-3', state='ready')
    if (cfg.get('bootstrap') is not True or type(cfg['node_id']) is not int or cfg['node_id'] <= 0 or
            not isinstance(cfg['server'], str) or not cfg['server'].startswith('https://') or not task.int or
            type(receipt.get('node_id')) is not int or receipt != dict(request, state='success', id=str(task))):
        sys.exit('仅支持本机首装成功且回执与 agent.json 一致的节点')
    if rpm:
        cmd = ('rpm', '-q', '--qf', r'%{NAME} %{EPOCHNUM} %{ARCH} %{VENDOR} %{VERSION}-%{RELEASE}\n', 'ocserv')
        expected = f'ocserv 0 {arch} GentleKingson/ocserv-pkg {package_version}'
    else:
        cmd = ('dpkg-query', '-W', '-f=${Status} ${Package} ${Version} ${Architecture}', 'ocserv')
        expected = f'install ok installed ocserv {package_version} {arch}'
    if run(*cmd, capture_output=True).stdout.strip() != expected:
        sys.exit('已安装的 ocserv 包身份、架构或版本不匹配')
    if pending(Path(cfg['database']), unused=True) != 'unused':
        sys.exit('无法确认 Agent 仍在等待 ocserv 首次启动')
    unit = run('systemctl', 'show', 'ocserv.service', '-p', 'LoadState', '-p', 'ActiveState', '-p', 'UnitFileState', capture_output=True)
    if set(unit.stdout.splitlines()) != {'LoadState=loaded', 'ActiveState=inactive', 'UnitFileState=disabled'}:
        sys.exit('仅允许尚未启动且未设置开机自启的 ocserv')
    check_processes()
    publish_policy('configure', request)

def digest(path):
    checksum = hashlib.sha256()
    with path.open('rb') as f:
        for block in iter(lambda: f.read(65536), b''):
            checksum.update(block)
    return checksum.hexdigest()

def record(info, conf, filename=None):
    info['conf'] = conf
    if filename is not None:
        info['files'][filename] = digest(Path(filename))
    with tempfile.NamedTemporaryFile(dir=etc, delete=False, mode='w') as f:
        try:
            json.dump(info, f)
            f.flush()
            os.fsync(f.fileno())
            f.close()
            os.replace(f.name, manifest)
        finally:
            Path(f.name).unlink(missing_ok=True)

def package_state():
    if rpm:
        try:
            result = run('rpm', '-q', '--qf', r'%{NAME} %{EPOCHNUM} %{ARCH} %{VENDOR}\n', pkg,
                         capture_output=True, env=dict(os.environ, LC_ALL='C'))
        except subprocess.CalledProcessError as e:
            if e.returncode == 1 and not e.stderr and e.stdout.strip() == f'package {pkg} is not installed':
                return 'not-installed'
            raise
        if result.stdout != f'{pkg} 0 {os.uname().machine} GentleKingson/ocserv-pilot\n':
            sys.exit('请核对 Agent RPM 身份与架构')
        return 'installed'
    try:
        return run('dpkg-query', '-W', '-f=${db:Status-Status}', pkg, capture_output=True).stdout
    except subprocess.CalledProcessError as e:
        if e.returncode == 1:
            return 'not-installed'
        raise

def detach(content):
    lines = content.splitlines(keepends=True)
    entries = [line for line in lines if re.match(rb'\s*(?:disconnect-script(?:[\s=]|$)|include(?:[\s=]|$)|\[)', line, re.I)]
    if len(entries) == 1 and entries[0].rstrip(b'\r\n') == hook:
        return b''.join(line for line in lines if line != entries[0])
    if entries and (os.getenv('HOOK_DETACHED') != 'yes' or any(b'/etc/ocservpilot/disconnect-hook' in line for line in entries)):
        sys.exit('请先手动解除附加配置或串联脚本中的 Hook，使配置生效后设置 HOOK_DETACHED=yes')
    return content

def replace_conf(conf, before, after):
    with tempfile.NamedTemporaryFile(dir=conf.parent, prefix='.ocpilot-', delete=False) as f:
        tmp = Path(f.name)
        try:
            f.close()
            run('cp', '-a', '--', conf, tmp)
            tmp.write_bytes(after)
            run('ocserv', '--test-config', '--config', tmp)
            if conf.is_symlink() or conf.read_bytes() != before:
                sys.exit('ocserv 配置已被修改，保留现场，请人工核对')
            os.replace(tmp, conf)
        finally:
            tmp.unlink(missing_ok=True)

def reload_conf():
    run('occtl', 'reload')
    # reload 只安排 SIGHUP，随后再向主进程发一次请求。
    run('occtl', '--json', 'show', 'status', stdout=subprocess.DEVNULL)

def pending(db, unused=False):
    reader = '''
import sqlite3, sys
from pathlib import Path
db, spool = map(Path, sys.argv[1:3])
items = []
if spool.exists() and any(spool.iterdir()):
    items.append('断线队列')
if db.exists():
    conn = sqlite3.connect(db.as_uri() + '?mode=ro', uri=True)
    if sqlite3.sqlite_version_info < (3, 37):
        # EL 9 的 SQLite 3.34 不认识 STRICT。仅在只读连接加载表结构时兼容旧解析器。
        conn.execute('PRAGMA query_only=ON')
        conn.execute('PRAGMA writable_schema=ON')
        conn.execute('SELECT 1 FROM sqlite_master LIMIT 1').fetchone()
        conn.execute('PRAGMA writable_schema=OFF')
    for pragma in ('busy_timeout=5000', 'journal_mode=WAL', 'synchronous=NORMAL', 'foreign_keys=ON'):
        conn.execute('PRAGMA ' + pragma)
    if sys.argv[3] == 'unused':
        if not items and conn.execute("""SELECT 1 FROM meta WHERE id=1 AND waiting_for_ocserv=1
                AND first_snapshot_at IS NULL AND NOT EXISTS(SELECT 1 FROM sessions)
                AND NOT EXISTS(SELECT 1 FROM traffic_hourly)""").fetchone():
            print('unused')
        conn.close()
        sys.exit(0)
    for name, query in [('小时流量', 'traffic_hourly WHERE revision>acked_revision'),
                        ('断线审计', 'session_audits'), ('命令结果', 'commands WHERE confirmed=0')]:
        if conn.execute('SELECT 1 FROM ' + query + ' LIMIT 1').fetchone():
            items.append(name)
    conn.close()
elif any(Path(str(db) + ext).exists() for ext in ('-wal', '-shm', '-journal')):
    sys.exit('数据库主文件缺失，请人工检查')
print('、'.join(items))
'''
    return run('runuser', '-u', account, '--', 'python3', '-I', '-', db, spool,
               'unused' if unused else 'pending', input=reader, stdout=subprocess.PIPE).stdout.strip()

def check_pending(db, purge, wait):
    deadline = time.monotonic() + (75 if purge and wait else 0)
    previous = None
    while True:
        try:
            items = pending(db)
        except subprocess.SubprocessError:
            if purge:
                raise
            print('[注意] 无法检查待传项，保留数据，请在重装后核对')
            return
        if not items:
            return
        if items != previous:
            print('[注意] 尚未同步：' + items, flush=True)
            previous = items
        if not purge:
            return
        if time.monotonic() >= deadline:
            sys.exit('拒绝永久清除，请先启动或装回 Agent 完成同步')
        time.sleep(2)

def remove_account():
    try:
        user = pwd.getpwnam(account)
        group = grp.getgrnam(account)
    except KeyError:
        print('[保留] 账户或组不完整，请人工核对')
        return False
    current = ''.join(run('getent', table, account, capture_output=True).stdout for table in ('passwd', 'group'))
    if (not owner.exists() or owner.read_text() != current or group.gr_mem or
            os.getgrouplist(account, user.pw_gid) != [group.gr_gid] or
            any(p.pw_gid == group.gr_gid and p.pw_name != account for p in pwd.getpwall())):
        print('[保留] 账户或组归属不明或用途已变化：ocservpilot')
        return False
    try:
        extra = run('find', '/', '(', '-path', '/proc', '-o', '-path', '/sys', '-o', '-path', '/dev',
                    ')', '-prune', '-o', '(', '-uid', str(user.pw_uid), '-o', '-gid', str(group.gr_gid),
                    ')', '-print', '-quit', capture_output=True, timeout=30).stdout
        if extra:
            print('[保留] 账户或组仍拥有文件：' + extra.strip())
            return False
        run('userdel', account)
        if any(g.gr_name == account for g in grp.getgrall()):
            run('groupdel', account)
        return True
    except subprocess.SubprocessError as e:
        print('[注意] 账户或组未完成清理，请人工核对：', e)
        return False

def cleanup(info, conf, custom):
    for name, expected in info['files'].items():
        path = Path(name)
        if not path.exists():
            continue
        if (path.resolve() == path and path.is_file() and path.stat().st_uid == os.geteuid() and
                re.fullmatch('(?:' + re.escape(str(conf)) + r'\.bak\.|/var/log/ocservpilot-agent-install\.)[A-Za-z0-9]{6}', name) and
                digest(path) == expected):
            path.unlink()
            print('[清除]', name)
        else:
            print('[保留] 请人工核对：', name)
    for pattern in (str(conf) + '.bak.*', '/var/log/ocservpilot-agent-install.*'):
        for path in Path(pattern).parent.glob(Path(pattern).name):
            if str(path) not in info['files']:
                print('[保留] 无安装记录，请人工核对：', path)
    if custom:
        print('[保留] 自定义数据库和服务账户，请人工核对')
        removed = False
    else:
        removed = remove_account()
    manifest.unlink(missing_ok=True)
    owner.unlink(missing_ok=True)
    for directory in (etc, data.parent, spool.parent):
        try:
            directory.rmdir()
        except OSError as e:
            if e.errno not in (errno.ENOENT, errno.ENOTEMPTY):
                raise
    return removed

def uninstall(info, purge):
    state = package_state()
    if state not in ('installed', 'config-files', 'not-installed'):
        sys.exit('请先修复 Agent 软件包状态：' + state)
    installed = state == 'installed'
    pending_dir = etc / '.agent-installing'
    upgrade_result = data.parent / 'upgrade-result'
    leftovers = (manifest, owner, config, data, spool, pending_dir, upgrade_result) if rpm else (manifest, owner)
    leftovers += (etc / 'ocserv-configure.json', etc / 'ocserv-tuner.json', sudoers / 'ocservpilot-tuner')
    if not installed and (not purge or state == 'not-installed' and not any(p.exists() for p in leftovers)):
        print('[完成] Agent 已卸载')
        return
    conf = Path(os.getenv('OCSERV_CONF') or info.get('conf', '/etc/ocserv/ocserv.conf'))
    if not conf.is_absolute() or conf.resolve() != conf:
        sys.exit('请指定真实的 ocserv 主配置绝对路径')
    if installed and info.get('conf', str(conf)) != str(conf) and os.getenv('HOOK_DETACHED') != 'yes':
        sys.exit('配置路径与安装记录不同，请先核对旧配置的 Hook')
    db, node = data / 'agent.db', '未知'
    bootstrap = False
    if config.exists():
        cfg = json.loads(config.read_bytes())
        if not isinstance(cfg, dict) or type(cfg.get('node_id')) is not int or not isinstance(cfg.get('database'), str):
            sys.exit('请检查 agent.json 的节点 ID 和数据库路径')
        db, node = Path(cfg['database']), cfg['node_id']
        bootstrap = cfg.get('bootstrap') is True
    custom = db != data / 'agent.db'
    if purge and (not db.is_absolute() or db.resolve() != db or
                  (custom and (data in db.parents or spool in db.parents or db == upgrade_result or (data / 'agent.db').exists()))):
        sys.exit('请先核对 Agent 默认数据目录及自定义数据库路径')
    print('[检查] 节点', node, '· 主配置', conf, '· 数据库', db)
    before = after = None
    if installed:
        if conf.exists():
            if not conf.is_file() or conf.stat().st_uid != os.geteuid():
                sys.exit('请检查 ocserv 配置类型和属主')
            before = conf.read_bytes()
            after = detach(before)
        elif os.getenv('HOOK_DETACHED') != 'yes':
            if not bootstrap or info.get('conf') != str(conf):
                sys.exit('未找到主配置，请指定 OCSERV_CONF 或手动解除 Hook 并确认')
            check_blank()
        if before != after:
            print('[移除]', hook.decode())
        elif 'conf' not in info and os.getenv('HOOK_DETACHED') != 'yes':
            sys.exit('没有安装记录，无法确认实际配置，请指定正确的 OCSERV_CONF 或确认已解除 Hook 后设置 HOOK_DETACHED=yes')
        print('[移除] Agent 服务、程序和 sudo 授权；不重启 VPN，不删除中心历史')
    if purge:
        print('[永久清除]', config, data, spool, '及可确认归属的账户、备份和安装日志')
        if custom:
            print('[保留] 自定义数据库', db)
        print('请输入 PURGE 确认：', flush=True)
        try:
            with open('/dev/tty') as tty:
                if tty.readline().strip() != 'PURGE':
                    sys.exit('已取消')
        except OSError:
            sys.exit('永久清除需要交互终端')
    else:
        print('[保留] 配置、Token、数据库、断线队列和账户')
    active = enabled = False
    if installed:
        active = run('systemctl', 'show', '-p', 'ActiveState', '--value', pkg, capture_output=True).stdout.strip() == 'active'
        enabled = run('systemctl', 'show', '-p', 'UnitFileState', '--value', pkg, capture_output=True).stdout.strip() == 'enabled'
    changed = stopped = removing = False
    if purge and (rpm or state != 'not-installed'):
        check_pending(db, True, active)
    try:
        if before != after:
            replace_conf(conf, before, after)
            changed = True
            reload_conf()
        if installed:
            if changed and purge:
                check_pending(db, True, active)
            stopped = active
            run('systemctl', 'stop', pkg, timeout=120)
            print('[停止采集]', time.strftime('%Y-%m-%d %H:%M:%S %Z'))
            check_pending(db, purge, False)
            if after is not None and conf.read_bytes() != after:
                sys.exit('主配置已变化，请先核对 Hook')
        if state != 'not-installed':
            removing = True
            command = ('rpm', '-e', pkg) if rpm else ('dpkg', '--purge' if purge else '--remove', pkg)
            run(*command, timeout=180,
                env=dict(os.environ, OCSERV_CONF=str(conf) if before is not None else '',
                         HOOK_DETACHED='yes', OCP_AGENT_CLEANUP='yes'))
        if package_state() not in (('not-installed',) if purge else ('config-files', 'not-installed')):
            sys.exit('请核对 Agent 卸载状态')
    except BaseException:
        current = package_state()
        print('[中断] Agent 包状态：', current, file=sys.stderr)
        if installed and current == 'installed':
            try:
                if changed:
                    replace_conf(conf, after, before)
                    reload_conf()
            finally:
                if enabled and removing:
                    run('systemctl', 'enable', pkg)
                if stopped:
                    run('systemctl', 'start', pkg, timeout=120)
            print('[恢复] 已保留原 Hook 和服务状态', file=sys.stderr)
        else:
            print('请核对服务和 Hook 状态，未恢复已解除的引用', file=sys.stderr)
        raise
    if purge:
        # rpm -e 只卸载程序；与 DEB postrm purge 清理同一组 Agent 专属路径。
        if rpm:
            if pending_dir.exists():
                pending_dir.rmdir()
            for directory in (data, spool):
                if directory.exists():
                    shutil.rmtree(directory)
            upgrade_result.unlink(missing_ok=True)
            (etc / 'ocserv-install.json').unlink(missing_ok=True)
            config.unlink(missing_ok=True)
        (etc / 'ocserv-configure.json').unlink(missing_ok=True)
        revoke_tuner()
        if cleanup(info, conf, custom):
            print('[完成] Agent 已清除，专属账户和组已移除。')
        else:
            print('[注意] Agent 已清除，服务账户或组未完全清理，请人工核对。')
        print('永久下线请在中心吊销 Token；重装将产生新世代。')
    else:
        print('[完成] Agent 已卸载。恢复时请手动装回软件包、配置 Hook 并启动服务。')

if __name__ == '__main__':
    try:
        signal.signal(signal.SIGTERM, signal.default_int_handler)
        signal.signal(signal.SIGHUP, signal.default_int_handler)
        if sys.argv[1] == 'check-blank':
            rpm = sys.argv[2] == 'rpm'
            check_blank()
            sys.exit(0)
        if sys.argv[1] == 'prepare':
            etc.mkdir(mode=0o755, exist_ok=True)
        if etc.exists():
            lock = os.open(etc, os.O_DIRECTORY | os.O_NOFOLLOW)
            directory = os.fstat(lock)
            if directory.st_uid != 0 or directory.st_mode & 0o022:
                sys.exit('安装目录必须由 root 控制')
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if sys.argv[1] == 'revoke-configure':
            run('python3', '-I', templates / 'revoke-configure')
            sys.exit(0)
        if sys.argv[1] == 'authorize-configure':
            rpm = sys.argv[2] == 'rpm'
            authorize_configure(*sys.argv[3:])
            sys.exit(0)
        if sys.argv[1] == 'authorize-tuner':
            rpm = sys.argv[2] == 'rpm'
            authorize_tuner(*sys.argv[3:])
            sys.exit(0)
        if sys.argv[1] == 'revoke-tuner':
            revoke_tuner()
            sys.exit(0)
        info = json.loads(manifest.read_bytes()) if manifest.exists() else {'files': {}}
        if (not isinstance(info, dict) or not isinstance(info.get('files'), dict) or
                not isinstance(info.get('conf', ''), str) or
                any(not isinstance(value, str) for value in info['files'].values())):
            sys.exit('Agent 安装记录损坏，请人工核对')
        if isinstance(info.get('install'), dict):
            info['install'].setdefault('configure', False)  # 旧版中断的首装没有配置授权。
        if sys.argv[1] == 'prepare':
            server, node, agent_version, version, installed, *configure = sys.argv[2:]
            intent = install_intent(server, node, agent_version, version, *configure)
            if (version or 'tuner' in intent) and not installed and not manifest.exists():
                info['install'] = intent
                record(info, '/etc/ocserv/ocserv.conf')
                os.fsync(lock)
            elif (version or 'tuner' in intent or 'install' in info) and info.get('install') != intent:
                sys.exit('首装记录缺失或与接入命令不符，请使用原命令恢复')
        elif sys.argv[1] == 'permit':
            permit_install(info, *sys.argv[2:])
        elif sys.argv[1] == 'record':
            record(info, *sys.argv[2:])
        elif sys.argv[1] in ('uninstall-deb', 'uninstall-rpm'):
            uninstall(info, sys.argv[2:] == ['--purge'])
        else:
            sys.exit('未知的 Agent 安装操作')
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as e:
        sys.exit('[失败] ' + str(e))
PY
}

main() {
    local domain='' skip_caddy='' bootstrap='' ocserv_version='' allow_configure='' ocserv_package answer
    local -a tuner=()
    local role deb_version version='' server='' node='' mode='' secret='' pkg config state installed='' occtl
    local template pending initialize='' terminal_ready=''
    local arch PRETTY_NAME format rpm_identity rpm_version share expected
    local repo=https://github.com/GentleKingson/ocserv-pilot
    export -n secret
    if (( $# == 0 )); then
        printf 'OcservPilot  |  安装与卸载\n  1) 安装 Server（默认）\n  2) 接入 Agent\n  3) 卸载 Agent\n' >&2
        read -rp '[选择] 请选择 [1]：' role </dev/tty || die '请选择安装角色，需在交互终端运行'
        terminal_ready=yes
        case $role in
            1|'') set -- server ;;
            2) status 提示 '请在中心控制台「节点」创建节点或轮换 Token，复制命令到节点执行。'; return ;;
            3)
                read -rp '1) 保留数据（默认）  2) 永久清除  0) 取消  请选择 [1]：' answer </dev/tty || die '需要交互终端'
                case $answer in
                    1|'') set -- uninstall agent ;;
                    2) set -- uninstall agent --purge ;;
                    0) return ;;
                    *) die '无效选项' ;;
                esac ;;
            *) die '无效选项' ;;
        esac
    fi
    if [[ $1 == authorize-configure || $1 == revoke-configure || $1 == revoke-tuner ]]; then
        (( $# == 1 )) || die "用法：install.sh $1"
        (( EUID == 0 )) || die '请使用 sudo 或 root 运行'
        if [[ $1 == authorize-configure ]]; then
            ocserv_version=1.6.1-3
            platform
            agent_tools | python3 -I -u - "$1" "$format" "$arch" "$ocserv_package"
            status 成功 '已授予 ocserv 首次配置权限，未修改或启动 VPN'
        elif [[ $1 == revoke-tuner ]]; then
            agent_tools | python3 -I -u - "$1"
            status 成功 '已撤销 Tuner 权限，保留 Tuner 和恢复设施'
        else
            agent_tools | python3 -I -u - "$1"
            status 成功 '已撤销 ocserv 首次配置权限'
        fi
        return
    fi
    if [[ $1 == uninstall ]]; then
        [[ ${2:-} == agent && ( $# == 2 || ( $# == 3 && $3 == --purge ) ) ]] || die '用法：install.sh uninstall agent [--purge]'
        (( EUID == 0 )) || die '请使用 sudo 或 root 运行'
        [[ -d /run/systemd/system ]] || die '需要 systemd'
        platform
        agent_tools | python3 -I -u - "uninstall-$format" "${@:3}"
        return
    fi
    role=$1
    shift
    [[ $role == server || $role == agent || $role == authorize-tuner ]] || die '用法：install.sh server [--domain 域名 | --skip-caddy] 或 agent [参数]，可指定 --version X.Y.Z[-rc.N]'
    while (( $# )); do
        if [[ $1 == --allow-tuner-install || $1 == --allow-tuner || $1 == --dedicated-host ]]; then
            [[ $role != server && " ${tuner[*]} " != *" $1 "* ]] || die "$1 仅限 Agent 且只能指定一次"
            tuner+=("$1")
            shift
            continue
        fi
        [[ $role != authorize-tuner ]] || die 'authorize-tuner 仅支持 --allow-tuner-install、--allow-tuner 和 --dedicated-host'
        if [[ $1 == --allow-ocserv-install ]]; then
            [[ $role == agent && -z $bootstrap ]] || die '--allow-ocserv-install 仅限 Agent 且只能指定一次'
            bootstrap=yes
            shift
            continue
        fi
        if [[ $1 == --allow-ocserv-configure ]]; then
            [[ $role == agent && -z $allow_configure ]] || die '--allow-ocserv-configure 仅限 Agent 且只能指定一次'
            allow_configure=yes
            shift
            continue
        fi
        if [[ $1 == --skip-caddy ]]; then
            [[ $role == server && -z $skip_caddy ]] || die '--skip-caddy 仅限 Server 且只能指定一次'
            skip_caddy=yes
            shift
            continue
        fi
        (( $# >= 2 )) && [[ -n $2 ]] || die '缺少参数值'
        case $1 in
            --domain)
                [[ $role == server && -z $domain ]] || die '--domain 仅限 Server 且只能指定一次'
                domain=$2 ;;
            --version) version=${2#v}; [[ -n $version ]] || die '版本不能为空' ;;
            --ocserv-version)
                [[ $role == agent && -z $ocserv_version && $2 == 1.6.1-3 ]] || die '--ocserv-version 仅限 Agent 首装 1.6.1-3，且只能指定一次'
                ocserv_version=$2 ;;
            --server) server=${2%/} ;;
            --node-id) node=$2 ;;
            --token|--update-token)
                [[ -z $mode ]] || die '只能指定一次 --token 或 --update-token'
                mode=$1
                secret=$2 ;;
            *) die '未知参数' ;;
        esac
        shift 2
    done
    [[ " ${tuner[*]} " != *' --dedicated-host '* || " ${tuner[*]} " == *' --allow-tuner '* ]] || die '--dedicated-host 必须与 --allow-tuner 一起使用'
    if [[ $role == authorize-tuner ]]; then
        (( ${#tuner[@]} )) || die 'authorize-tuner 须明确指定 --allow-tuner-install 或 --allow-tuner'
        (( EUID == 0 )) || die '请使用 sudo 或 root 运行'
        platform
        agent_tools | python3 -I -u - "$role" "$format" "${tuner[@]}"
        status 成功 '已按指定选项设置全部 Tuner 权限，未执行调优'
        return
    fi
    if [[ $role == agent ]]; then
        [[ ${#tuner[@]} == 0 || $mode == --token ]] || die 'Tuner 授权仅限新节点使用 --token 接入，已有节点请用 authorize-tuner'
        [[ -z $allow_configure || ( -n $bootstrap && $ocserv_version == 1.6.1-3 ) ]] || die '--allow-ocserv-configure 必须与 --allow-ocserv-install --ocserv-version 1.6.1-3 一起使用'
        [[ -z $ocserv_version || -n $bootstrap ]] || die '--ocserv-version 必须与 --allow-ocserv-install 一起使用'
        [[ -z $bootstrap || ( -n $version && $mode == --token && -z ${OCSERV_CONF:-} ) ]] || die '空机接入须使用 --version 和 --token，不能指定 OCSERV_CONF'
        [[ $server =~ ^https://([a-zA-Z0-9._-]+|\[[a-fA-F0-9:]+\])(:([1-9][0-9]{0,4}))?$ &&
           ${BASH_REMATCH[3]:-0} -le 65535 ]] || die '需要 --server HTTPS 源地址'
        [[ $node =~ ^[1-9][0-9]{0,18}$ && ( ${#node} -lt 19 || $node < 9223372036854775808 ) ]] || die '无效的 --node-id'
        [[ $secret =~ ^[a-zA-Z0-9_-]{42}[AEIMQUYcgkosw048]$ ]] || die '需要有效的 --token 或 --update-token'
        command -v python3 >/dev/null || die '请先安装 python3'
    else
        [[ -z $server$node$mode ]] || die 'Server 支持 --version、--domain 或 --skip-caddy'
        [[ -z $domain || -z $skip_caddy ]] || die '--domain 与 --skip-caddy 互斥'
        if [[ -n $terminal_ready ]]; then
            read -rp '[选择] 启用 Caddy 自动 HTTPS？[Y/n] ' answer </dev/tty || die '需要交互终端'
            case ${answer,,} in
                y|yes|'') ;;
                n|no) skip_caddy=yes ;;
                *) die '无效选项' ;;
            esac
        fi
        if [[ -z $skip_caddy ]]; then
            if [[ -z $domain ]]; then
                read -rp '[配置] 中心域名（如 pilot.example.com）：' domain </dev/tty || die '请指定 --domain 或 --skip-caddy'
                terminal_ready=yes
            fi
            local label='[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?'
            [[ ${#domain} -le 253 && $domain =~ ^($label[.])+[a-zA-Z]{2,63}$ ]] || die '请输入有效域名，不含协议、端口或路径'
            domain=${domain,,}
            command -v python3 >/dev/null || die '自动配置 Caddy 需要 python3'
        fi
    fi
    (( EUID == 0 )) || die '请使用 sudo 或 root 运行'
    [[ -d /run/systemd/system ]] || die '需要 systemd'
    printf 'OcservPilot  |  %s\n' "${role^}" >&2
    status 检查 '正在确认版本和运行环境' >&2
    pkg=ocservpilot-$role
    config=/etc/ocservpilot/$role.json
    share=/usr/share/$pkg
    template=$share/$role.json
    pending=/etc/ocservpilot/.$role-installing
    platform
    if [[ $format == rpm ]]; then
        rpm_identity="$pkg 0 $arch GentleKingson/ocserv-pilot"
        state=$(rpm_state "$pkg")
        if [[ -n $state ]]; then
            [[ $state == "$rpm_identity "* ]] && rpm_configured "${state##* }" || die 'RPM 身份或配置状态不匹配，请手动修复'
            if [[ $role == server && -z $version ]]; then
                version=${state##* }
                version=${version%-1}
                version=${version/-0.rc./-rc.}
            fi
        fi
    else
        state=$(dpkg-query -W -f='${db:Status-Status} ${Version}' "$pkg" 2>/dev/null) || {
            [[ $? == 1 ]] || die '读取 DEB 状态失败'
            state=''
        }
        if [[ $role == server && -z $version && $state == installed\ * ]]; then
            version=${state#installed }
            version=${version/\~rc./-rc.}
        fi
    fi
    resolve_version
    printf '  v%s  ·  %s  ·  %s  ·  systemd\n' "$version" "${PRETTY_NAME:-Linux}" "$arch" >&2
    if [[ -n $state ]]; then
        expected="installed $deb_version"
        if [[ $format == rpm ]]; then expected="$rpm_identity $rpm_version"; fi
        [[ $state == "$expected" ]] || die "已有 $pkg ($state)，请按部署手册手动升级或修复"
        installed=yes
    elif [[ -e $config || -L $config || -e /var/lib/ocservpilot/$role ]]; then
        die '检测到已有配置或数据，请按部署手册手动安装'
    fi
    if [[ $role == agent ]]; then
        if [[ -n $installed ]] && cmp -s "$config" "$template"; then
            initialize=yes
        elif [[ -n $installed ]]; then
            [[ ${#tuner[@]} == 0 || ( -f /etc/ocservpilot/ocserv-tuner.json && -f /etc/sudoers.d/ocservpilot-tuner ) ]] || die '已有节点请用 authorize-tuner 设置 Tuner 权限'
            [[ -z $ocserv_version || ( -f /etc/ocservpilot/ocserv-install.json && -f /etc/sudoers.d/ocservpilot-install ) ]] || die '已有节点不能追加首装许可'
            [[ -z $allow_configure || ( -f /etc/ocservpilot/ocserv-configure.json && -f /etc/sudoers.d/ocservpilot-configure ) ]] || die '已有节点不能通过接入命令追加配置许可'
            configure_agent
            if [[ $mode == --update-token ]]; then
                start_service "$pkg" restart
                if [[ ! -d $pending ]]; then status 成功 'Token 已更新，请在控制台查看心跳'; return; fi
            elif [[ ! -d $pending ]]; then
                status 完成 'Agent 已安装，保留现状'
                return
            fi
            # 已写入配置后中断，轮换 Token 再继续时仍按原接入方式处理。
            bootstrap=$(python3 -I -c 'import json,sys; print("yes" if json.load(open(sys.argv[1])).get("bootstrap") else "")' "$config")
        fi
        if [[ -n $bootstrap ]]; then
            agent_tools | python3 -I - check-blank "$format"
        else
            occtl=/usr/bin/occtl
            [[ -x $occtl ]] || occtl=/usr/sbin/occtl
            "$occtl" --json show users >/dev/null || die '请检查 ocserv 和 use-occtl'
        fi
        # 包管理器返回前就可能中断。手动装包留下的初始模板不能充当首装凭据。
        if [[ ( -z $installed || -n $initialize || $mode == --token ) && ( -n $ocserv_version || ${#tuner[@]} != 0 || -f /etc/ocservpilot/.agent-install.json ) ]]; then
            agent_tools | python3 -I - prepare "$server" "$node" "$version" "$ocserv_version" "$installed" "$allow_configure" "${tuner[@]}"
        fi
    elif [[ -n $installed ]] && server_initialized; then
        if [[ ! -d $pending ]]; then
            status 完成 'Server 已安装，保留现状'
            server_access
            return
        fi
    else
        command -v runuser >/dev/null || die '初始化管理员需要 runuser'
        # 管道下 sudo 可能让 Bash 在 PTY 后台启动。先读终端，让 sudo 处理
        # SIGTTIN 并切到前台，避免 runuser 子进程首次 TCSETS 触发 SIGTTOU。
        if [[ -z $terminal_ready ]]; then
            read -rp '[确认] 初始化管理员前请按回车继续：' </dev/tty || die '初始化管理员需要交互终端'
        fi
        initialize=yes
    fi
    if [[ -z $installed ]]; then
        install_package
        status 完成 "已完成 $pkg 安装" >&2
    else
        status 恢复 "继续完成 $pkg 安装" >&2
    fi
    # 密码或配置写入后仍可能中断，直到服务启动成功才结束首装。
    mkdir -p "$pending" || die "无法创建安装恢复标记 $pending"
    if [[ $role == server && -n $initialize ]]; then
        status 配置 '正在初始化中心管理员，请等待密码提示后输入两次，输入时不回显' >&2
        runuser -u ocservpilot-server -- /usr/bin/ocpilot-server admin reset-password <>/dev/tty >&0 2>&0 ||
            die '管理员初始化失败，请检查终端和上方错误，修复后用相同版本重跑安装命令'
        status 完成 '管理员密码已保存' >&2
    elif [[ $role == agent ]]; then
        if [[ -z $installed || -n $initialize ]]; then
            cmp -s "$config" "$template" || die 'Agent 配置与安装模板不符，拒绝覆盖'
            installed=''
            configure_agent
            if (( ${#tuner[@]} )); then
                status 提示 '已按指定选项设置 Tuner 权限，未执行调优' >&2
            fi
        fi
        if [[ -n $bootstrap ]]; then
            if [[ -n $ocserv_version ]]; then
                status 提示 "本机已配置 ocserv $ocserv_version 一次性首装许可，未执行安装" >&2
            fi
            if [[ -n $allow_configure ]]; then
                status 提示 '已独立授予 ocserv 首次配置权限，未修改或启动 VPN' >&2
            else
                status 提示 '空机接入：仅安装 Agent，请在启动 ocserv 前手动配置断线 Hook' >&2
            fi
        else
            status 配置 '正在检查 ocserv 断线 Hook' >&2
            configure_hook "${OCSERV_CONF:-/etc/ocserv/ocserv.conf}"
        fi
    fi
    status 服务 "正在设置 $pkg 开机自启" >&2
    systemctl enable --quiet "$pkg" </dev/null || die "无法启用 $pkg，请运行 systemctl status $pkg --no-pager"
    start_service "$pkg" start
    rmdir "$pending"
    if [[ $role == server ]]; then
        status 成功 "Server 已启动（$pkg · v$version）"
        server_access
    else
        status 成功 "Agent 已启动（$pkg · v$version · 节点 $node）"
        printf '%s\n' '请在控制台「节点」查看首次心跳确认上线'
    fi
}

if [[ -z ${BASH_SOURCE[0]:-} || ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
