#!/bin/bash
set +x
set -euo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
die() { echo "$*" >&2; exit 1; }

install_deb() (
    local arch file dir url
    arch=$(dpkg --print-architecture)
    case $arch in amd64|arm64) ;; *) die "不支持的架构：$arch" ;; esac
    file=${pkg}_${version}_${arch}.deb
    url=$repo/releases/download/v$version
    dir=$(mktemp -d)
    trap 'rm -rf -- "$dir"' EXIT
    cd "$dir"
    curl -fsSL --proto '=https' "$url/SHA256SUMS" -o SHA256SUMS
    curl -fsSL --proto '=https' "$url/$file" -o "$file"
    awk -v f="$file" 'NF == 2 && $2 == f {print $1 "  " f}' SHA256SUMS | sha256sum -c -
    [[ $(dpkg-deb -f "$file" Package) == "$pkg" && $(dpkg-deb -f "$file" Version) == "$version" &&
       $(dpkg-deb -f "$file" Architecture) == "$arch" ]] || die 'DEB 元数据不匹配'
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-remove "./$file" </dev/null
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

# 优先使用管理员指定的路径，否则核对运行中 ocserv 的启动参数。
ocserv_config() {
    if [[ -n ${OCSERV_CONF:-} ]]; then echo "$OCSERV_CONF"; return; fi
    local pid arg i conf=/etc/ocserv/ocserv.conf
    local -a args
    pid=$(systemctl show -p MainPID --value ocserv.service) || return 0
    [[ $pid =~ ^[1-9][0-9]*$ && -r /proc/$pid/cmdline ]] || return 0
    mapfile -d '' -t args <"/proc/$pid/cmdline"
    # ocserv 1.6.0/1.6.1 改写进程标题并清空其余参数。daemon-reload 后用主进程的可执行文件核对 ExecStart。
    if [[ ${args[0]:-} == ocserv-main ]]; then
        mapfile -d '' -t args < <(
            busctl --json=short get-property org.freedesktop.systemd1 \
                /org/freedesktop/systemd1/unit/ocserv_2eservice org.freedesktop.systemd1.Service ExecStart |
            python3 -I -c '
import json, os, sys
commands = json.load(sys.stdin)["data"]
if len(commands) == 1:
    path, argv = commands[0][:2]
    if (os.path.basename(path) == "ocserv" and os.path.samefile(path, "/proc/" + sys.argv[1] + "/exe")
            and not any("$" in arg for arg in argv)):
        sys.stdout.buffer.write(b"\0".join(map(os.fsencode, argv)) + b"\0")
' "$pid"
        )
        conf=''
    fi
    (( ${#args[@]} )) && [[ ${args[0]##*/} == ocserv ]] || return 0
    for ((i=1; i<${#args[@]}; i++)); do
        arg=${args[i]}
        case $arg in
            -c|--config) conf=${args[++i]:-} ;;
            --config=*) conf=${arg#*=} ;;
            -c*) conf=${arg#-c} ;;
        esac
    done
    echo "$conf"
}

configure_hook() (
    local conf=$1 hook='disconnect-script = /etc/ocservpilot/disconnect-hook' existing backup tmp
    if [[ $conf != /* || ! -f $conf || -L $conf || $(stat -c %u "$conf") != "$EUID" || $(realpath "$conf") != "$conf" ]]; then
        echo '无法确定 ocserv 配置，请手动接入断线 Hook' >&2
        return
    fi
    existing=$(awk '/^[[:space:]]*(disconnect-script[[:space:]=]|include[[:space:]=]|\[)/ {print}' "$conf")
    if [[ $existing == "$hook" ]]; then return; fi
    if [[ -n $existing ]]; then
        echo '检测到已有 Hook 或附加配置，保留原文件，请人工核对并串联断线 Hook' >&2
        return
    fi
    backup=$(mktemp "$conf.bak.XXXXXX")
    cp -p -- "$conf" "$backup"
    echo "ocserv 配置备份：$backup"
    tmp=$(mktemp "$conf.tmp.XXXXXX")
    trap 'rm -f -- "$tmp"' EXIT
    cp -p -- "$backup" "$tmp"
    printf '\n%s\n' "$hook" >>"$tmp"
    ocserv --test-config --config "$tmp" || die 'ocserv 配置检查失败，原配置未变'
    mv -fT "$tmp" "$conf"
    if ! "$occtl" reload; then
        cp -p -- "$backup" "$tmp" && mv -fT "$tmp" "$conf" || die "恢复失败，请从 $backup 手动恢复"
        die 'occtl reload 失败，已恢复原配置，请检查 ocserv'
    fi
)

main() {
    local role version='' server='' node='' mode='' secret='' pkg config state installed='' occtl
    local repo=https://github.com/GentleKingson/ocserv-pilot
    if (( $# == 0 )); then
        echo '1) 安装 Server  2) 接入 Agent'
        read -rp '请选择 [1]：' role </dev/tty
        case $role in
            1|'') set -- server ;;
            2) echo '请在中心控制台「节点」创建节点或轮换 Token，复制命令到节点执行。'; return ;;
            *) die '无效选项' ;;
        esac
    fi
    role=$1
    shift
    [[ $role == server || $role == agent ]] || die '用法：install.sh server|agent [--version X.Y.Z]'
    while (( $# )); do
        (( $# >= 2 )) && [[ -n $2 ]] || die '缺少参数值'
        case $1 in
            --version) version=${2#v} ;;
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
    if [[ -z $version ]]; then
        version=$(curl -fsSL --proto '=https' -o /dev/null -w '%{url_effective}' "$repo/releases/latest")
        version=${version##*/v}
    fi
    [[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || die '版本必须为 X.Y.Z'
    pkg=ocservpilot-$role
    config=/etc/ocservpilot/$role.json
    state=$(dpkg-query -W -f='${db:Status-Status} ${Version}' "$pkg" 2>/dev/null) || {
        [[ $? == 1 ]] || die '读取 DEB 状态失败'
        state=''
    }
    if [[ -n $state ]]; then
        [[ $state == "installed $version" ]] || die "已有 $pkg ($state)，请按部署手册手动升级或修复"
        installed=yes
        if [[ $role == server ]]; then echo 'Server 已安装，保留现状'; return; fi
    elif [[ -e $config || -L $config || -e /var/lib/ocservpilot/$role ]]; then
        die '检测到已有配置或数据，请按部署手册手动安装'
    fi
    if [[ $role == agent ]]; then
        if [[ -n $installed ]]; then
            configure_agent
            if [[ $mode == --token ]]; then echo 'Agent 已安装，保留现状'; return; fi
            systemctl restart "$pkg"
            systemctl is-active "$pkg"
            echo 'Token 已更新，请在控制台查看心跳'
            return
        fi
        occtl=/usr/bin/occtl
        [[ -x $occtl ]] || occtl=/usr/sbin/occtl
        "$occtl" --json show users >/dev/null || die '请检查 ocserv 和 use-occtl'
    else
        : </dev/tty || die '初始化管理员需要终端'
    fi
    install_deb
    if [[ $role == server ]]; then
        sudo -u ocservpilot-server /usr/bin/ocpilot-server admin reset-password </dev/tty
    else
        configure_agent
        configure_hook "$(ocserv_config)"
    fi
    systemctl enable --now "$pkg"
    systemctl is-active "$pkg"
    if [[ $role == server ]]; then
        echo 'Server 已启动，请按 docs/deploy.md 配置 HTTPS 反向代理到 127.0.0.1:8080'
    else
        echo 'Agent 已启动，请在控制台「节点」查看首次心跳确认上线'
    fi
}

if [[ -z ${BASH_SOURCE[0]:-} || ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
