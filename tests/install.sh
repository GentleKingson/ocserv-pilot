#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
source ./install.sh
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

# 发布文件使用标签版本，dpkg 用波浪号将候选版排在正式版之前。
version=1.2.3-rc.2
resolve_version
[[ $version == 1.2.3-rc.2 && $deb_version == 1.2.3~rc.2 ]]
dpkg --compare-versions "$deb_version" lt '1.2.3~rc.10'
version=1.2.3
resolve_version
[[ $deb_version == 1.2.3 ]]
dpkg --compare-versions '1.2.3~rc.10' lt "$deb_version"
for version in 1.2.3-rc.0 1.2.3-rc.01 1.2.3~rc.1; do
    if (resolve_version) 2>/dev/null; then exit 1; fi
done

# 用真实 DEB 和摘要验证交给 APT 时的权限及退出清理。
(
    repo=https://example.org
    version=1.2.3
    resolve_version
    arch=$(dpkg --print-architecture)
    mkdir -p -m 0755 "$work/package/DEBIAN"
    curl() { cat "$work/${4##*/}" >"$6"; }
    apt-get() {
        [[ $* == "install -y --no-remove ./$deb" ]] || return 1
        [[ $(umask) == 0077 && $(stat -c %a .) == 711 ]] || return 1
        [[ $(stat -c %a "$deb") == 644 && $(stat -c %a SHA256SUMS) == 600 ]] || return 1
        echo 'dpkg output'
        echo 'needrestart output' >&2
        pwd >"$work/$pkg.dir"
    }
    for pkg in ocservpilot-server ocservpilot-agent; do
        deb=${pkg}_${version}_${arch}.deb
        cat >"$work/package/DEBIAN/control" <<EOF
Package: $pkg
Version: $deb_version
Architecture: $arch
Maintainer: Test <test@example.org>
Description: Installer regression test
EOF
        dpkg-deb --root-owner-group --build "$work/package" "$work/$deb"
        (cd "$work" && sha256sum "$deb" >SHA256SUMS)
        TERM=xterm install_deb "$work" >"$work/out" 2>"$work/progress"
        logs=("$work/$pkg-install."*)
        [[ ${#logs[@]} == 1 && $(stat -c %a "${logs[0]}") == 600 ]]
        grep -q 'dpkg output' "${logs[0]}"
        grep -q 'needrestart output' "${logs[0]}"
        [[ ! -s $work/out && $(<"$work/progress") == *"${logs[0]}"* ]]
        if grep -Eq $'dpkg output|needrestart output|\033' "$work/progress"; then exit 1; fi
        [[ -s $work/$pkg.dir && ! -e $(<"$work/$pkg.dir") ]]
    done

    # APT 失败时保留诊断信息，终端不回显软件源凭据。
    apt-get() { echo 'E: Failed to fetch https://user:private@example.org/pkg' >&2; return 100; }
    if install_deb "$work" >"$work/error" 2>&1; then exit 1; fi
    error=$(<"$work/error")
    [[ $error == *'退出码 100'*网络*日志*"$work/$pkg-install."* && $error != *private* ]]
    [[ ! -e $(<"$work/$pkg.dir") ]]
)

# 首装、普通重跑、显式轮换及错节点保护使用同一份真实配置。
config=$work/agent.json
cp deploy/config/agent.json "$config"
server=https://pilot.example.org:8443
node=7
installed=''
mode=--token
secret=$(printf 'A%.0s' {1..43})
render_agent >"$work/new"
mv "$work/new" "$config"
installed=yes
secret=$(printf 'B%.0s' {1..42})A
[[ -z $(render_agent) ]]
mode=--update-token
render_agent >"$work/new"
python3 -I - "$config" "$work/new" <<'PY'
import json, sys
with open(sys.argv[1]) as f, open(sys.argv[2]) as g:
    old, new = json.load(f), json.load(g)
assert old == dict(database="/var/lib/ocservpilot/agent/agent.db", server="https://pilot.example.org:8443", node_id=7, token="A"*43)
assert new == dict(old, token="B"*42+"A")
PY
if node=8 render_agent >"$work/new" 2>"$work/error"; then exit 1; fi
[[ ! -s $work/new && $(<"$work/error") == '中心地址或节点 ID 不同，拒绝覆盖' ]]

# 模拟外部 reload 失败，检查真实文件和备份。
conf=$work/ocserv.conf
echo 'use-occtl = true' >"$conf"
cp "$conf" "$work/original"
ocserv() { grep -qx 'disconnect-script = /etc/ocservpilot/disconnect-hook' "$3"; }
fail_reload() { grep -qx 'disconnect-script = /etc/ocservpilot/disconnect-hook' "$conf" && touch "$work/reloaded"; return 1; }
occtl=fail_reload
if configure_hook "$conf" >"$work/log" 2>&1; then exit 1; fi
[[ -f $work/reloaded ]]
cmp "$conf" "$work/original"
cmp "$conf".bak.* "$work/original"

echo 'disconnect-script = /opt/local/hook' >>"$conf"
cp "$conf" "$work/original"
configure_hook "$conf"
cmp "$conf" "$work/original"

# 校验副本期间管理员保存了新配置，安装器不得覆盖或重载。
(
    echo 'use-occtl = true' >"$conf"
    ocserv() { echo 'max-clients = 42' >>"$conf"; }
    occtl=unexpected_reload
    unexpected_reload() { touch "$work/unexpected"; }
    if configure_hook "$conf" >"$work/log" 2>&1; then exit 1; fi
    grep -Fxq 'max-clients = 42' "$conf"
    [[ ! -e $work/unexpected ]]
)
(
    echo 'use-occtl = true' >"$conf"
    occtl=edit_and_fail
    edit_and_fail() { echo 'max-clients = 43' >>"$conf"; return 1; }
    if configure_hook "$conf" >"$work/log" 2>&1; then exit 1; fi
    grep -Fxq 'max-clients = 43' "$conf"
)

# 复用自定义路径的服务，保留原站点，校验或重载失败后可重跑。
(
    config=deploy/config/server.json
    domain=pilot.example.org
    skip_caddy=''
    conf=$work/Caddyfile
    echo 'import sites/*' >"$conf"
    cp "$conf" "$work/before"
    cat >"$work/caddy" <<'EOF'
#!/bin/bash
case $1 in
    adapt) echo '{"match":[{"host":["other.example.org"]}]}' ;;
    validate)
        grep -Fxq '    reverse_proxy 127.0.0.1:8080' "$5" &&
        [[ ${fail:-} != validate ]] ;;
    *) exit 1 ;;
esac
EOF
    chmod +x "$work/caddy"
    systemctl() {
        case "$1 ${4:-${3:-}}" in
            'show LoadState') echo loaded ;;
            'show ExecStart'|'show ExecReload') echo "{ path=$work/caddy ; argv[]=$work/caddy run --config $conf ; }" ;;
            'is-active caddy') return 0 ;;
            'reload ')
                echo reload >>"$work/actions"
                if [[ $fail == edit ]]; then echo 'import extra/*' >>"$conf"; return 1; fi
                grep -Fxq "$domain {" "$conf" && [[ $fail != reload ]] ;;
            *) return 1 ;;
        esac
    }
    domain=other.example.org
    if configure_caddy 2>"$work/error"; then exit 1; fi
    grep -q '域名已由其他站点使用' "$work/error"
    cmp "$conf" "$work/before"
    domain=pilot.example.org
    for fail in validate reload; do
        export fail
        if configure_caddy 2>"$work/error"; then exit 1; fi
        cmp "$conf" "$work/before"
    done
    [[ $(<"$work/actions") == reload ]]
    for backup in "$work"/.ocservpilot-backup.*; do cmp "$backup" "$work/before"; done
    fail=edit
    if configure_caddy 2>"$work/error"; then exit 1; fi
    grep -Fxq 'import extra/*' "$conf"
    cp "$work/before" "$conf"
    fail=''
    server_access
    cp "$conf" "$work/after"
    server_access
    cmp "$conf" "$work/after"
    grep -Fxq 'import sites/*' "$conf"
    [[ $(grep -Fxc "$domain {" "$conf") == 1 ]]
    config=$work/server.json
    echo '{"listen":"[::1]:9090"}' >"$config"
    if configure_caddy 2>"$work/error"; then exit 1; fi
    grep -q '与目标不一致' "$work/error"
    cmp "$conf" "$work/after"
    skip_caddy=yes
    configure_caddy() { exit 1; }
    server_access
)
for args in 'server --domain https://bad.org' 'server --domain x.org --skip-caddy' 'agent --skip-caddy'; do
    if (main $args) 2>"$work/error"; then exit 1; fi
    grep -Eq '有效域名|互斥|仅限 Server' "$work/error"
done
