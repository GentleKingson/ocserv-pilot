#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
source ./install.sh
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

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
