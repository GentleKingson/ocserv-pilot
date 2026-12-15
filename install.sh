#!/bin/bash
set +x
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin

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
}

install_deb() (
    local file dir url install_log
    case $arch in amd64|arm64) ;; *) die "不支持的架构：$arch" ;; esac
    install_log=$(mktemp "${1:-/var/log}/$pkg-install.XXXXXX") || die '无法创建安装日志，请检查目录权限和空间'
    file=${pkg}_${version}_${arch}.deb
    url=$repo/releases/download/v$version
    dir=$(mktemp -d)
    trap 'rm -rf -- "$dir"' EXIT
    cd "$dir"
    status 下载 "正在下载并校验 $file" >&2
    curl -fsSL --proto '=https' "$url/SHA256SUMS" -o SHA256SUMS
    curl -fsSL --proto '=https' "$url/$file" -o "$file"
    awk -v f="$file" 'NF == 2 && $2 == f {print $1 "  " f}' SHA256SUMS | sha256sum -c - >>"$install_log" 2>&1 ||
        die "SHA256 校验失败，请核对 $file 和 SHA256SUMS。日志：$install_log"
    [[ $(dpkg-deb -f "$file" Package) == "$pkg" && $(dpkg-deb -f "$file" Version) == "$deb_version" &&
       $(dpkg-deb -f "$file" Architecture) == "$arch" ]] || die 'DEB 元数据不匹配'
    # 允许 _apt 穿过临时目录并读取已校验的安装包。
    chmod 0711 "$dir"
    chmod 0644 "$file"
    status 安装 "正在通过 APT 安装 $pkg，日志：$install_log" >&2
    LC_ALL=C DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove "./$file" </dev/null >>"$install_log" 2>&1 ||
        apt_failure "$?"
)

# 不把 Token 传入子进程参数。沿用 DEB 模板或原配置，仅替换指定字段。
render_agent() {
    python3 -I - "$config" "$server" "$node" "$installed" "$mode" 3<<<"$secret" <<'PY'
import json, os, sys
path, server, node, installed, mode = sys.argv[1:]
try:
    with open(path) as f:
        cfg = json.load(f)
    if (set(cfg) != {"database", "server", "node_id", "token"} or
            type(cfg["node_id"]) is not int or not os.path.isabs(cfg["database"])):
        raise ValueError
    if installed:
        if cfg["server"].removesuffix("/") != server or cfg["node_id"] != int(node):
            sys.exit("中心地址或节点 ID 不同，拒绝覆盖")
        if mode == "--token":
            sys.exit(0)
    else:
        cfg.update(server=server, node_id=int(node))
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
    cp -p -- "$conf" "$backup"
    status 备份 "ocserv 配置备份：$backup" >&2
    tmp=$(mktemp "$conf.tmp.XXXXXX")
    trap 'rm -f -- "$tmp"' EXIT
    cp -p -- "$backup" "$tmp"
    printf '\n%s\n' "$hook" >>"$tmp"
    ocserv --test-config --config "$tmp" >&2 || die 'ocserv 配置检查失败，原配置未变'
    mv -fT "$tmp" "$conf"
    if ! "$occtl" reload >&2; then
        cp -p -- "$backup" "$tmp" && mv -fT "$tmp" "$conf" || die "恢复失败，请从 $backup 手动恢复"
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

main() {
    local role deb_version version='' server='' node='' mode='' secret='' pkg config state installed='' occtl
    local template pending initialize='' terminal_ready=''
    local arch PRETTY_NAME
    local repo=https://github.com/GentleKingson/ocserv-pilot
    export -n secret
    if (( $# == 0 )); then
        printf 'OcservPilot  |  一键安装\n  1) 安装 Server（默认）\n  2) 接入 Agent\n' >&2
        read -rp '[选择] 请选择 [1]：' role </dev/tty || die '请选择安装角色，需在交互终端运行'
        terminal_ready=yes
        case $role in
            1|'') set -- server ;;
            2) status 提示 '请在中心控制台「节点」创建节点或轮换 Token，复制命令到节点执行。'; return ;;
            *) die '无效选项' ;;
        esac
    fi
    role=$1
    shift
    [[ $role == server || $role == agent ]] || die '用法：install.sh server|agent [--version X.Y.Z[-rc.N]]'
    while (( $# )); do
        (( $# >= 2 )) && [[ -n $2 ]] || die '缺少参数值'
        case $1 in
            --version) version=${2#v}; [[ -n $version ]] || die '版本不能为空' ;;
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
    if [[ $role == agent ]]; then
        [[ $server =~ ^https://([a-zA-Z0-9._-]+|\[[a-fA-F0-9:]+\])(:([1-9][0-9]{0,4}))?$ &&
           ${BASH_REMATCH[3]:-0} -le 65535 ]] || die '需要 --server HTTPS 源地址'
        [[ $node =~ ^[1-9][0-9]{0,18}$ && ( ${#node} -lt 19 || $node < 9223372036854775808 ) ]] || die '无效的 --node-id'
        [[ $secret =~ ^[a-zA-Z0-9_-]{42}[AEIMQUYcgkosw048]$ ]] || die '需要有效的 --token 或 --update-token'
        command -v python3 >/dev/null || die '请先安装 python3'
    else
        [[ -z $server$node$mode ]] || die 'Server 仅支持 --version'
    fi
    (( EUID == 0 )) || die '请使用 sudo 或 root 运行'
    [[ -d /run/systemd/system ]] || die '需要 systemd'
    printf 'OcservPilot  |  %s\n' "${role^}" >&2
    status 检查 '正在确认版本和运行环境' >&2
    resolve_version
    arch=$(dpkg --print-architecture)
    if [[ -r /etc/os-release ]]; then
        . /etc/os-release
    fi
    printf '  v%s  ·  %s  ·  %s  ·  systemd\n' "$version" "${PRETTY_NAME:-Linux}" "$arch" >&2
    pkg=ocservpilot-$role
    config=/etc/ocservpilot/$role.json
    template=/usr/share/$pkg/$role.json
    pending=/etc/ocservpilot/.$role-installing
    state=$(dpkg-query -W -f='${db:Status-Status} ${Version}' "$pkg" 2>/dev/null) || {
        [[ $? == 1 ]] || die '读取 DEB 状态失败'
        state=''
    }
    if [[ -n $state ]]; then
        [[ $state == "installed $deb_version" ]] || die "已有 $pkg ($state)，请按部署手册手动升级或修复"
        installed=yes
    elif [[ -e $config || -L $config || -e /var/lib/ocservpilot/$role ]]; then
        die '检测到已有配置或数据，请按部署手册手动安装'
    fi
    if [[ $role == agent ]]; then
        if [[ -n $installed ]] && cmp -s "$config" "$template"; then
            initialize=yes
        elif [[ -n $installed ]]; then
            configure_agent
            if [[ $mode == --update-token ]]; then
                start_service "$pkg" restart
                if [[ ! -d $pending ]]; then status 成功 'Token 已更新，请在控制台查看心跳'; return; fi
            elif [[ ! -d $pending ]]; then
                status 完成 'Agent 已安装，保留现状'
                return
            fi
        fi
        occtl=/usr/bin/occtl
        [[ -x $occtl ]] || occtl=/usr/sbin/occtl
        "$occtl" --json show users >/dev/null || die '请检查 ocserv 和 use-occtl'
    elif [[ -n $installed ]] && server_initialized; then
        if [[ ! -d $pending ]]; then status 完成 'Server 已安装，保留现状'; return; fi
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
        install_deb
        status 完成 "APT 已完成 $pkg 安装" >&2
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
        fi
        status 配置 '正在检查 ocserv 断线 Hook' >&2
        configure_hook "${OCSERV_CONF:-/etc/ocserv/ocserv.conf}"
    fi
    status 服务 "正在设置 $pkg 开机自启" >&2
    systemctl enable --quiet "$pkg" </dev/null || die "无法启用 $pkg，请运行 systemctl status $pkg --no-pager"
    start_service "$pkg" start
    rmdir "$pending"
    if [[ $role == server ]]; then
        status 成功 "Server 已启动（$pkg · v$version）"
        printf '%s\n' '请按 docs/deploy.md 配置 HTTPS 反向代理到 127.0.0.1:8080'
    else
        status 成功 "Agent 已启动（$pkg · v$version · 节点 $node）"
        printf '%s\n' '请在控制台「节点」查看首次心跳确认上线'
    fi
}

if [[ -z ${BASH_SOURCE[0]:-} || ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
