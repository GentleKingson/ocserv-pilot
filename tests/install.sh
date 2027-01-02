#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
source ./install.sh
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

# 发布文件使用标签版本，dpkg 用波浪号将候选版排在正式版之前。
version=1.2.3-rc.2
resolve_version
[[ $version == 1.2.3-rc.2 && $deb_version == 1.2.3~rc.2 && $rpm_version == 1.2.3-0.rc.2 ]]
dpkg --compare-versions "$deb_version" lt '1.2.3~rc.10'
version=1.2.3
resolve_version
[[ $deb_version == 1.2.3 && $rpm_version == 1.2.3-1 ]]
dpkg --compare-versions '1.2.3~rc.10' lt "$deb_version"
for version in 1.2.3-rc.0 1.2.3-rc.01 1.2.3~rc.1; do
    if (resolve_version) 2>/dev/null; then exit 1; fi
done

# 用真实 DEB 和摘要验证交给 APT 时的权限及退出清理。
(
    format=deb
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
        TERM=xterm install_package "$work" >"$work/out" 2>"$work/progress"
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
    if install_package "$work" >"$work/error" 2>&1; then exit 1; fi
    error=$(<"$work/error")
    [[ $error == *'退出码 100'*网络*日志*"$work/$pkg-install."* && $error != *private* ]]
    [[ ! -e $(<"$work/$pkg.dir") ]]
)

# RPM 按发行版选择平台，校验唯一摘要、包头与实际安装结果（含 %post 标记）。
(
    rpm() { [[ $* == '--eval %{_arch}' ]] && echo aarch64; }
    for id in rocky almalinux rhel; do
        for release in 9.6 10; do
            printf 'ID=%s\nVERSION_ID=%s\n' "$id" "$release" >"$work/os-release"
            platform "$work/os-release"
            [[ $format == rpm && $arch == aarch64 ]]
        done
    done
    printf 'ID=rocky\nVERSION_ID=8\n' >"$work/os-release"
    if (platform "$work/os-release") 2>/dev/null; then exit 1; fi
    repo=https://example.org
    pkg=ocservpilot-agent
    version=0.1.3-rc.2
    resolve_version
    rpm_identity="$pkg 0 $arch GentleKingson/ocserv-pilot"
    artifact=ocservpilot-agent-0.1.3-0.rc.2.aarch64.rpm
    share=$work/share
    mkdir "$share"
    touch "$share/rpm"
    echo "$rpm_version" >"$share/configured"
    echo payload >"$work/$artifact"
    (cd "$work" && sha256sum "$artifact" >SHA256SUMS)
    curl() { cat "$work/${4##*/}" >"$6"; }
    rpm() {
        case $1 in
            -qp) echo "$header" ;;
            -q) cat "$work/state" ;;
            *) return 1 ;;
        esac
    }
    dnf() {
        [[ $* == "-y --setopt=install_weak_deps=False install ./$artifact" ]] || return 1
        echo "$result" >"$work/state"
    }
    header="$rpm_identity $rpm_version"
    result=$header
    install_package "$work"
    result="$rpm_identity 0.1.3-1"
    if install_package "$work" 2>"$work/error"; then exit 1; fi
    grep -q '安装状态不匹配' "$work/error"
    result=$header
    echo stale >"$share/configured"
    if install_package "$work" 2>"$work/error"; then exit 1; fi
    grep -q '安装状态不匹配' "$work/error"
    rm "$work/state"
    header=${header/GentleKingson/unknown}
    if install_package "$work" 2>"$work/error"; then exit 1; fi
    grep -q '元数据不匹配' "$work/error"
    header=$result
    (cd "$work" && sha256sum "$artifact" >>SHA256SUMS)
    if install_package "$work" 2>"$work/error"; then exit 1; fi
    grep -q 'SHA256 校验失败' "$work/error"
    [[ ! -e $work/state ]]
)

# 从下载完成的真实 DEB 开始，隔离系统命令与目录，保留脚本的 set -e、退出处理和回执写入。
(
    root=$work/upgrade
    mkdir -p "$root/data" "$root/backups"
    touch "$root/data/server.db"
    cp "$work/ocservpilot-server_1.2.3_$(dpkg --print-architecture).deb" "$root/server.deb"
    sed 's|^share=.*|share=$PWD/share|' deploy/upgrade-common >"$root/common"
    sed -n '/^result() {/,/^}/p; /^finish() {/,/^}/p; /^result running$/,/^trap finish EXIT$/p; /^source .*upgrade-common$/s|.*|source ./common|p; /^check_package$/,$p' \
        deploy/upgrade-server | sed 's|/run/|$PWD/|g; s|/var/backups/|$PWD/backups/|g' >"$root/upgrade"
    cd "$root"
    cat >run <<'EOF'
set -euo pipefail
pkg=ocservpilot-server id=test version=1.2.3
work='' backup='' restart=no data=$PWD/data
timeout() {
    shift
    case "$*" in
        'dpkg-query '*) echo 'install ok installed 1.2.2' ;;
        'dpkg-deb '*) command "$@" ;;
        'rpm --eval '*) echo x86_64 ;;
        'rpm -q '*) cat rpm-state ;;
        'rpm -qp '*) echo 'ocservpilot-server 0 x86_64 GentleKingson/ocserv-pilot 1.2.3-1' ;;
        'rpm -U --test ./server.rpm') [[ -f active && $failure != preflight ]] || return 25 ;;
        'rpm -U ./server.rpm')
            [[ -f stopped ]] || exit 99
            rm share/configured
            echo 'ocservpilot-server 0 x86_64 GentleKingson/ocserv-pilot 1.2.3-1' >rpm-state ;;
        '/usr/bin/ocpilot-server doctor server') [[ $failure != config ]] || return 23 ;;
        'systemctl is-active '*) test -f active ;;
        'systemctl stop ocservpilot-server') touch stop-requested; mv active stopped ;;
        'systemctl start ocservpilot-server') mv stopped active ;;
        'tar '*)
            if [[ $failure == cleanup ]]; then mkdir "$backup/server.tar.partial"; return 24; fi
            touch "$backup/server.tar.partial" ;;
        *) exit 99 ;;
    esac
}
source ./upgrade
EOF
    touch active
    rc=0
    failure=config bash run >log 2>&1 || rc=$?
    [[ $rc == 23 && ! -e stop-requested && -f active && $(<ocservpilot-server-upgrade.result) == 'test 1.2.3 failed' ]]
    failure=cleanup bash run >log 2>&1 || rc=$?
    [[ $rc == 24 && -f stop-requested && -f active && $(<ocservpilot-server-upgrade.result) == 'test 1.2.3 failed' ]]
    grep -q 'server.tar.partial' log

    # RPM 预检拒绝时不能停服；%post 失败但 rpm 返回 0 时不能启动或写成功回执。
    rm stop-requested
    mkdir share
    touch share/rpm server.rpm
    echo '1.2.3-0.rc.2' >share/configured
    echo 'ocservpilot-server 0 x86_64 GentleKingson/ocserv-pilot 1.2.3-0.rc.2' >rpm-state
    failure=preflight bash run >log 2>&1 || rc=$?
    [[ $rc == 25 && ! -e stop-requested && -f active && $(<ocservpilot-server-upgrade.result) == 'test 1.2.3 failed' ]]
    if failure=post bash run >log 2>&1; then exit 1; fi
    [[ ! -f share/configured && -f stopped && ! -e active && $(<ocservpilot-server-upgrade.result) == 'test 1.2.3 failed' ]]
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

# 空机选项不能改造已有节点；续装不改凭据，轮换不改变原接入方式。
(
    bootstrap=yes
    mode=--token
    if render_agent >"$work/new" 2>"$work/error"; then exit 1; fi
    grep -q '已有节点不能改为空机' "$work/error"
    installed=''
    if render_agent >"$work/new" 2>"$work/error"; then exit 1; fi
    grep -q '不支持空机接入' "$work/error"
    config=deploy/config/agent.json
    render_agent >"$work/blank.json"
    config=$work/blank.json
    installed=yes
    secret=$(printf 'A%.0s' {1..43})
    [[ -z $(render_agent) ]]
    mode=--update-token
    bootstrap=''
    render_agent >"$work/new"
    python3 -I - "$config" "$work/new" <<'PY'
import json, sys
with open(sys.argv[1]) as f, open(sys.argv[2]) as g:
    old, new = json.load(f), json.load(g)
assert old['bootstrap'] is True and old['token'] != new['token']
assert new == dict(old, token='A'*43)
PY
)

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

for args in 'uninstall server' 'uninstall agent --force' 'uninstall agent --purge extra'; do
    if (main $args) 2>"$work/error"; then exit 1; fi
    grep -q '用法：install.sh uninstall agent' "$work/error"
done
for args in 'server' 'agent --update-token invalid' 'agent --allow-ocserv-install' 'agent --token invalid'; do
    if (main $args --allow-ocserv-install) 2>"$work/error"; then exit 1; fi
    grep -Eq '仅限 Agent|空机接入须使用' "$work/error"
done
for args in 'server' 'agent' 'agent --allow-ocserv-install --ocserv-version 1.6.1-3' 'agent --allow-ocserv-install --ocserv-version latest'; do
    if (main $args --ocserv-version 1.6.1-3) 2>"$work/error"; then exit 1; fi
    grep -q -- '--ocserv-version' "$work/error"
done
for args in 'server' 'agent' 'agent --allow-ocserv-install' 'agent --ocserv-version 1.6.1-3' 'agent --allow-ocserv-configure'; do
    if (main $args --allow-ocserv-configure) 2>"$work/error"; then exit 1; fi
    grep -q -- '--allow-ocserv-configure' "$work/error"
done
for action in authorize-configure revoke-configure revoke-tuner; do
    if (main "$action" extra) 2>"$work/error"; then exit 1; fi
    grep -q "用法：install.sh $action" "$work/error"
done
for args in 'server --allow-tuner' 'agent --allow-tuner-install --dedicated-host' 'agent --allow-tuner --update-token invalid' \
            'authorize-tuner' 'authorize-tuner --dedicated-host' 'authorize-tuner --allow-tuner --allow-tuner' \
            'authorize-tuner --allow-tuner --server https://pilot.example.org'; do
    if (main $args) 2>"$work/error"; then exit 1; fi
    grep -q 'tuner' "$work/error"
done

# 只替代外部服务和包管理器，使用真实配置文件、迁移和只读 SQLite 检查。
agent_tools >"$work/agent.py"
python3 -I - "$work" <<'PY'
import io, json, os, sqlite3, subprocess, sys
from pathlib import Path
from unittest.mock import patch

root = Path(sys.argv[1])
tools = {'__name__': 'agent'}
exec((root / 'agent.py').read_text(), tools)
conf = root / 'custom.conf'
original = b'use-occtl = true\n\ndisconnect-script = /etc/ocservpilot/disconnect-hook\nmax-clients = 23\n'
conf.write_bytes(original)
info = {'conf': str(conf), 'files': {}}
spool = root / 'spool'
spool.mkdir()
db = root / 'agent.db'
conn = sqlite3.connect(db)
conn.execute('PRAGMA journal_mode=WAL')
conn.execute('PRAGMA foreign_keys=ON')
for migration in sorted(Path('agent/migrations').glob('*.sql')):
    conn.executescript(migration.read_text())

# 各项授权独立，恢复不能改变意图。使用真实模板、许可、撤销脚本和服务账户的只读查询。
etc, sudoers, templates = (root / name for name in ('pilot', 'sudoers', 'templates'))
for directory in (etc, sudoers, templates):
    directory.mkdir()
for action in ('install', 'configure', 'tuner'):
    template = templates / ('sudoers-' + action)
    template.write_bytes(Path('deploy/sudoers/ocservpilot-' + action).read_bytes())
    template.chmod(0o644)
policy = sudoers / 'ocservpilot-configure'
permit = etc / 'ocserv-configure.json'
receipt = etc / 'ocserv-install.json'
revoke = Path('deploy/revoke-configure').read_text().replace('/etc/ocservpilot/', str(etc) + '/').replace('/etc/sudoers.d/', str(sudoers) + '/')
assert "Path('/etc/" not in revoke
real_run = tools['run']
reject_policy = False
def grant_run(*args, **kwargs):
    if args[0] == 'visudo':
        assert args == ('visudo', '-c') or args[1] == '-cf' and args[2].parent == templates
        if reject_policy and args[1] == '-c' and policy.exists():
            raise subprocess.CalledProcessError(1, args)
        return
    if args[0] == 'runuser':
        assert args[1:4] == ('-u', 'ocservpilot', '--')
        return real_run(*args[4:], **kwargs)
    if args == ('dpkg-query', '-W', '-f=${db:Status-Status}', 'ocservpilot-agent'):
        return subprocess.CompletedProcess(args, 0, 'installed')
    if args[0] == 'dpkg-query':
        return subprocess.CompletedProcess(args, 0, 'install ok installed ocserv 1.6.1-3~deb12 amd64')
    assert args[:3] == ('systemctl', 'show', 'ocserv.service')
    return subprocess.CompletedProcess(args, 0, f'LoadState=loaded\nActiveState={vpn}\nUnitFileState=disabled\n')

args = ('https://pilot.example.org', '7', '1.2.3', '1.6.1-3')
ready = dict(server=args[0], node_id=7, version=args[3], state='ready')
with patch.dict(tools, etc=etc, templates=templates, sudoers=sudoers, config=etc / 'agent.json',
                spool=spool, data=etc, run=grant_run), patch('grp.getgrnam') as group, patch.object(Path, 'glob', return_value=[]):
    group.return_value.gr_gid = os.getegid()
    tuner = etc / 'ocserv-tuner.json'
    entry = sudoers / 'ocservpilot-tuner'
    new = (*args[:3], '', '', '--allow-tuner-install')
    plan = dict(install=tools['install_intent'](*new))
    try:
        tools['permit_install'](plan, *new, '--allow-tuner')
        raise AssertionError('expanded Tuner permissions during recovery')
    except SystemExit as e:
        assert '安装记录' in str(e) and not tuner.exists() and not entry.exists()
    tools['permit_install'](plan, *new)
    expected = dict(server=args[0], node_id=7, install=True, service=False, dedicated=False)
    assert json.loads(tuner.read_bytes()) == expected and not receipt.exists() and not permit.exists()
    assert all(type(v) is type(expected[k]) for k, v in json.loads(tuner.read_bytes()).items())
    assert all((p.stat().st_uid, p.stat().st_gid) == (os.geteuid(), os.getegid()) for p in (tuner, entry))
    assert tuner.stat().st_mode & 0o777 == 0o644 and entry.stat().st_mode & 0o777 == 0o440
    assert entry.read_bytes() == b'ocservpilot ALL=(root) NOPASSWD: /usr/bin/ocpilot-agent privileged tuner-ocserv\n'
    tools['revoke_tuner']()
    for flag, changed in [('', 'yes'), ('yes', '')]:
        plan = dict(install=tools['install_intent'](*args, flag))
        try:
            tools['permit_install'](plan, *args, changed)
            raise AssertionError('accepted changed permission')
        except SystemExit as e:
            assert '安装记录' in str(e)
        if flag:
            reject_policy = True
            try:
                tools['permit_install'](plan, *args, flag)
                raise AssertionError('accepted invalid sudoers')
            except subprocess.CalledProcessError:
                assert not policy.exists() and not permit.exists() and json.loads(receipt.read_bytes()) == ready
            reject_policy = False
        tools['permit_install'](plan, *args, flag)
        assert json.loads(receipt.read_bytes()) == ready
        assert policy.exists() == permit.exists() == bool(flag)
    assert permit.stat().st_mode & 0o777 == 0o644 and policy.stat().st_mode & 0o777 == 0o440
    assert policy.read_bytes() == (templates / 'sudoers-configure').read_bytes()
    assert not tuner.exists() and not entry.exists()
    combined = (*args, 'yes', '--allow-tuner', '--dedicated-host')
    tools['permit_install'](dict(install=tools['install_intent'](*combined)), *combined)
    assert json.loads(tuner.read_bytes()) == dict(expected, install=False, service=True, dedicated=True)
    tools['revoke_tuner']()
    # 补授以本机配置为准，每次设置整套权限，不沿用上次未指定的能力。
    tools['config'].write_text(json.dumps(dict(server=args[0], node_id=7, token='A'*43)))
    tools['config'].chmod(0o640)
    template = templates / 'sudoers-tuner'
    template.unlink()
    try:
        tools['authorize_tuner']('--allow-tuner')
        raise AssertionError('authorized unsupported Agent')
    except FileNotFoundError:
        assert not tuner.exists() and not entry.exists()
    template.write_bytes(Path('deploy/sudoers/ocservpilot-tuner').read_bytes())
    template.chmod(0o644)
    tools['authorize_tuner']('--allow-tuner', '--dedicated-host', '--allow-tuner-install')
    assert json.loads(tuner.read_bytes()) == dict(expected, service=True, dedicated=True)
    tools['authorize_tuner']('--allow-tuner')
    assert json.loads(tuner.read_bytes()) == dict(expected, install=False, service=True)
    assert entry.read_bytes() == template.read_bytes()
    tools['revoke_tuner']()
    assert not tuner.exists() and not entry.exists() and policy.exists() and permit.exists()
    exec(revoke, {})
    assert not policy.exists() and json.loads(permit.read_bytes()) == dict(ready, state='revoked')
    assert json.loads(receipt.read_bytes()) == ready and (sudoers / 'ocservpilot-install').exists()
    # 模拟仅有本项目首装回执的旧节点。
    permit.unlink()
    tools['config'].write_text(json.dumps(dict(bootstrap=True, server=args[0], node_id=7, database=str(db))))
    tools['config'].chmod(0o640)
    try:
        tools['authorize_configure']('amd64', '1.6.1-3~deb12')
        raise AssertionError('accepted missing installation result')
    except SystemExit as e:
        assert '首装成功回执' in str(e)
    success = dict(ready, state='success', id='27e93496-7c3a-469d-9c47-0f168d0328be')
    for node, waiting, vpn in [(8, 1, 'inactive'), (7, 0, 'inactive'), (7, 1, 'active'), (7, 1, 'inactive')]:
        receipt.write_text(json.dumps(dict(success, node_id=node)))
        conn.execute('UPDATE meta SET waiting_for_ocserv=?', (waiting,))
        conn.commit()
        try:
            tools['authorize_configure']('amd64', '1.6.1-3~deb12')
        except SystemExit:
            assert not permit.exists() and not policy.exists()
            continue
        assert node == 7 and waiting and vpn == 'inactive'
    assert json.loads(permit.read_bytes()) == ready and policy.is_file()
    consumed = json.dumps(dict(ready, state='started', ID=success['id']))
    permit.write_text(consumed)
    exec(revoke, {})
    try:
        tools['authorize_configure']('amd64', '1.6.1-3~deb12')
        raise AssertionError('reissued consumed permission')
    except SystemExit as e:
        assert '拒绝覆盖' in str(e)
    assert not policy.exists() and permit.read_text() == consumed

conn.execute("INSERT INTO traffic_hourly VALUES ('test',0,41,9,3,2)")
conn.execute("INSERT INTO commands(id,node_id,epoch_id) VALUES ('c',1,'epoch')")
conn.execute("INSERT INTO sessions(session_id,pid,username,device) VALUES ('s',42,'test','vpns0')")
conn.execute("INSERT INTO session_audits(session_id,revision,ended_at,reason) VALUES ('s',1,2,'disconnect')")
conn.commit()
event = spool / 'late.tmp'
event.touch()
package_state = tools['package_state']
state = 'installed'
active = True

def run(*args, **kwargs):
    global active, state
    if args[0] == 'runuser':
        return real_run(*args[4:], **kwargs)
    if args[0] == 'cp':
        return real_run(*args, **kwargs)
    if args[0] == 'systemctl':
        if args[1] == 'show':
            return subprocess.CompletedProcess(args, 0, 'active' if args[3] == 'ActiveState' else 'disabled')
        active = args[1] == 'start'
        if not active and failure == 'late':
            event.touch()
    elif args[0] == 'ocserv':
        if failure == 'edit':
            conf.write_bytes(original + b'# concurrent edit\n')
    elif args[0] == 'occtl':
        if failure == 'reload' and conf.read_bytes() != original:
            raise subprocess.CalledProcessError(1, args)
    elif args[:2] == ('rpm', '-q'):
        if state == 'not-installed':
            raise subprocess.CalledProcessError(1, args, 'package ocservpilot-agent is not installed\n')
        return subprocess.CompletedProcess(args, 0, f'ocservpilot-agent 0 {os.uname().machine} GentleKingson/ocserv-pilot\n')
    elif args == ('rpm', '-e', 'ocservpilot-agent'):
        assert kwargs['env']['HOOK_DETACHED'] == 'yes' and kwargs['env']['OCSERV_CONF'] == str(conf)
        assert not active and state == 'installed'
        state = 'not-installed'
    elif args[0] == 'dpkg':
        if failure == 'dpkg':
            raise subprocess.CalledProcessError(2, args)
        assert failure == 'remove' and args[1:] == ('--remove', 'ocservpilot-agent')
        state = 'config-files'
    else:
        raise AssertionError(args)

tools.update(run=run, etc=etc, sudoers=sudoers, config=root / 'missing', data=root, spool=spool, package_state=lambda: state)
assert tools['pending'](db) == '断线队列、小时流量、断线审计、命令结果'
conn.executescript('UPDATE traffic_hourly SET acked_revision=revision; DELETE FROM session_audits; UPDATE commands SET confirmed=1;')
event.unlink()
assert not tools['pending'](db)
os.environ.pop('OCSERV_CONF', None)
os.environ.pop('HOOK_DETACHED', None)
for extra in (b'include = other.conf\n', b'disconnect-script = /other\n', original):
    try:
        tools['detach'](original + extra)
        raise AssertionError('unexpected automatic removal')
    except SystemExit as e:
        assert '手动解除' in str(e)
for failure, expected in [('edit', '已被修改'), ('reload', 'occtl'), ('dpkg', 'dpkg'), ('late', '拒绝永久清除')]:
    conf.write_bytes(original)
    with patch('builtins.open', return_value=io.StringIO('PURGE\n')):
        try:
            tools['uninstall'](info, True)
            raise AssertionError('unexpected purge')
        except (SystemExit, subprocess.CalledProcessError) as e:
            assert expected in str(e)
    assert conf.read_bytes() == original + (b'# concurrent edit\n' if failure == 'edit' else b'')
    assert active and state == 'installed' and db.exists()
failure = 'remove'
tools['uninstall'](info, False)
assert conf.read_bytes() == b'use-occtl = true\n\nmax-clients = 23\n'
assert state == 'config-files' and not active and event.exists() and db.exists()
conn.close()

# 无主配置时，必须同时有空机接入记录和明确的未安装证据。
conf.unlink()
state, active = 'installed', True
tools['config'] = root / 'blank.json'
missing = subprocess.CompletedProcess([], 1, '', 'dpkg-query: no packages found matching ocserv\n')
unit = subprocess.CompletedProcess([], 0, 'LoadState=not-found\nActiveState=inactive\n', '')
def blank_run(*args, **kwargs):
    if args[:3] == ('systemctl', 'show', 'ocserv.service'):
        return unit
    return run(*args, **kwargs)
tools['run'] = blank_run
with patch('os.path.lexists', return_value=False), patch.object(Path, 'glob', return_value=[]), patch('subprocess.run') as query:
    for reply in (subprocess.CompletedProcess([], 0, 'installed 1.6.1', ''),
                  subprocess.CompletedProcess([], 0, 'config-files 1.6.1', ''), subprocess.CompletedProcess([], 1, '', 'db error')):
        query.return_value = reply
        try:
            tools['uninstall'](info, False)
            raise AssertionError('accepted installed package or failed query')
        except SystemExit as e:
            assert '包状态' in str(e) and active
    query.return_value = missing
    tools['check_blank']()
    query.return_value = subprocess.CompletedProcess([], 0, 'not-installed ', '')
    tools['uninstall'](info, False)
    assert state == 'config-files' and not active and not conf.exists() and db.exists()
tools['run'] = run

# 只能删除已记录且内容未变的备份。未记录和事后被编辑的文件都要留下。
tools.update(etc=root, data=root / 'data' / 'agent', manifest=root / 'record', owner=root / 'owner', remove_account=lambda: None)
tools['data'].parent.mkdir()
saved, edited, other = [root / ('custom.conf.bak.' + name) for name in ('abc123', 'def456', 'xyz789')]
for path in (saved, edited, other):
    path.write_bytes(original)
for path in (saved, edited):
    tools['record'](info, str(conf), str(path))
edited.write_text('local edits')
tools['cleanup'](info, conf, False)
assert not tools['data'].parent.exists() and not tools['manifest'].exists()
assert not saved.exists() and edited.read_text() == 'local edits' and other.read_bytes() == original

# RPM 普通卸载保留数据；无安装记录时仍检查积压，清除默认目录但保留自定义库。
tools.update(rpm=True, package_state=package_state, config=root / 'custom.json')
state = 'installed'
conf.write_bytes(original)
tools['config'].write_text(tools['json'].dumps({'database': str(db), 'node_id': 7}))
tools['data'].mkdir(parents=True)
marker = root / '.agent-installing'
marker.mkdir()
result = tools['data'].parent / 'upgrade-result'
result.touch()
permit = root / 'ocserv-configure.json'
permit.write_text(consumed)
tools['uninstall'](info, False)
assert state == 'not-installed' and db.exists() and event.exists() and tools['config'].exists()
assert permit.read_text() == consumed
with patch('builtins.open', return_value=io.StringIO('PURGE\n')):
    try:
        tools['uninstall'](info, True)
        raise AssertionError('purged pending events')
    except SystemExit as e:
        assert '拒绝永久清除' in str(e)
assert event.exists() and tools['config'].exists()
event.unlink()
tuner = root / 'ocserv-tuner.json'
tuner.touch()
entry.touch()
with patch('builtins.open', return_value=io.StringIO('PURGE\n')):
    tools['uninstall'](info, True)
assert db.exists() and not any(p.exists() for p in (tools['config'], tools['data'], spool, marker, result, permit, tuner, entry))
PY
