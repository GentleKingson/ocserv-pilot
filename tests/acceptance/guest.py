"""Run only inside the disposable guest, from /root. Never export raw command output."""

import hashlib
import http.cookiejar
import json
import os
import pty
import re
import socket
import subprocess as sp
import sys
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

BIN = "/usr/bin/ocpilot"
AGENT_BIN = "/usr/bin/ocpilot-agent"
SERVER_BIN = "/usr/bin/ocpilot-server"
APT = ["env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l", "apt-get", "-y"]
AGENT, SERVER = "ocservpilot-agent", "ocservpilot-server"
ACCOUNT = "ocservpilot"
CONF = Path("/etc/ocserv/ocserv.conf")
CONFIG = Path("/etc/ocservpilot/agent.json")
SPOOL = Path("/var/spool/ocservpilot/disconnect")
HOOK = "disconnect-script = /etc/ocserv/capture\n"
NS = ["ip", "netns", "exec", "client"]
BASE = "https://localhost:8443"
REPORT = Path("report.json")
CSTP = Path("/root/cstp-method")
web = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
report = {"checks": {}, "samples": [], "operations": []}


def run(*args, data=None, timeout=90):
    return sp.check_output(args, input=data, text=True, stderr=sp.STDOUT, timeout=timeout).strip()


def stage(name):
    report["stage"] = name
    REPORT.write_text(json.dumps(report))


def wait(probe, seconds=100):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        value = probe()
        if value:
            return value
        time.sleep(1)
    raise TimeoutError


def service(action, *names):
    run("systemctl", action, *names, timeout=180)
    if "ocserv" in names and action in ("start", "restart"):
        wait(
            lambda: (
                sp.run(
                    ["occtl", "--json", "show", "status"], check=False, capture_output=True, timeout=10
                ).returncode
                == 0
            )
        )


def dbpath(role):
    return Path(f"/var/lib/ocservpilot/{role}/{role}.db")


def sql(role, query, *params):
    # Even read-only WAL connections must run as the database owner.
    reader = """import sqlite3,sys,json
db=sqlite3.connect('file:'+sys.argv[1]+'?mode=ro',uri=True)
print(json.dumps(db.execute(sys.argv[2], json.load(sys.stdin)).fetchall()))"""
    return json.loads(
        run(
            "runuser",
            "-u",
            ACCOUNT if role == "agent" else SERVER,
            "--",
            "python3",
            "-c",
            reader,
            dbpath(role),
            query,
            data=json.dumps(params),
        )
    )


def request(path, form=None):
    body = urllib.parse.urlencode(form).encode() if form else None
    with web.open(BASE + path, body, timeout=30) as resp:
        return resp.read().decode()


class MissingCSRF(ValueError):
    pass


def csrf(page):
    match = re.search(r'<input type="hidden" name="csrf" value="([A-Za-z0-9_-]+)"', page)
    if not match:
        raise MissingCSRF
    return match[1]


def login():
    last = "empty-response"

    def ready():
        nonlocal last
        last = "TimeoutError"
        try:
            page = request("/login")
            last = "empty-response"
            return page
        except urllib.error.HTTPError as exc:
            last = f"HTTP {exc.code}"
        except urllib.error.URLError as exc:
            last = type(exc.reason).__name__
            code = getattr(exc.reason, "verify_code", None)
            if isinstance(code, int):
                last += f" ({code})"
        return False

    try:
        page = wait(ready)
    except TimeoutError:
        report["login"] = {"reason": last}
        states = ("active", "inactive", "failed", "activating", "deactivating", "reloading")
        for unit in (SERVER, "nginx"):
            try:
                result = sp.run(["systemctl", "is-active", unit], capture_output=True, text=True, timeout=5)
                state = result.stdout.strip()
            except (OSError, sp.TimeoutExpired):
                state = "unknown"
            report["login"][unit] = state if state in states else "unknown"
        raise
    request("/login", {"csrf": csrf(page), "password": Path("password").read_text().strip()})
    page = request("/nodes")
    assert "添加节点" in page
    return csrf(page)


def history(token, hours):
    body = {"node_id": 1, "epoch_id": sql("agent", "SELECT epoch_id FROM meta")[0][0], "Hours": hours}
    req = urllib.request.Request(
        BASE + "/agent/history",
        json.dumps(body).encode(),
        {"Authorization": "Bearer " + token, "Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as response:
            assert len(json.load(response)["Hours"] or []) == len(hours)
            return response.status
    except urllib.error.HTTPError as err:
        return err.code


def installed(pkg):
    return run("dpkg-query", "-W", "-f=${Version}", pkg)


def install_cmd(pkg, version, reinstall=False):
    arch = report["versions"]["arch"]
    flags = ["--reinstall"] if reinstall else []
    return [*APT, "install", *flags, f"./{pkg}_{version}_{arch}.deb"]


def rejected(args, message):
    proc = sp.run(args, capture_output=True, text=True, timeout=90)
    assert proc.returncode != 0 and message in proc.stdout + proc.stderr


def state(pkg, prop):
    return run("systemctl", "show", "-p", prop, "--value", pkg + ".service")


def install():
    stage("install")
    versions = {cmd: run(cmd, "--version").splitlines()[0] for cmd in ("ocserv", "occtl", "openconnect", "sudo")}
    report["versions"] = dict(
        versions,
        os=os.environ.get("VERSION_CODENAME") or run("bash", "-c", '. /etc/os-release; echo "$VERSION_CODENAME"'),
        arch=run("dpkg", "--print-architecture"),
        kernel=run("uname", "-m"),
    )
    old, current = Path("versions").read_text().split()
    report["packages"] = [old, current]
    for pkg in (AGENT, SERVER):
        run(*install_cmd(pkg, old))
        assert installed(pkg) == old and state(pkg, "ActiveState") == "inactive"
        assert state(pkg, "UnitFileState") == "disabled"
        assert os.path.realpath(BIN) == (AGENT_BIN if pkg == AGENT else SERVER_BIN)
    service("enable", SERVER)
    master, slave = pty.openpty()
    try:
        with sp.Popen(["runuser", "-u", SERVER, "--", BIN, "admin", "reset-password"], stdin=slave) as proc:
            os.write(master, Path("password").read_bytes() * 2)
            assert proc.wait(90) == 0
    finally:
        os.close(master)
        os.close(slave)
    service("start", SERVER)
    reply = request("/nodes", {"csrf": login(), "action": "create", "name": "pilot"})
    token = re.fullmatch(r"node_id: 1\ntoken: ([\w-]{43})", reply)[1]
    CONFIG.write_text(json.dumps(dict(json.loads(CONFIG.read_text()), server=BASE, token=token)))
    CONF.write_text(CONF.read_text() + HOOK)
    run("ocserv", "--test-config", "--config", CONF)
    service("start", "ocserv")
    service("start", AGENT)
    wait(lambda: sql("server", "SELECT epoch_id FROM node_epochs WHERE state='current'"))
    for pkg in (SERVER, AGENT):
        pid = state(pkg, "MainPID")
        rejected(install_cmd(pkg, current, old == current), "systemctl stop " + pkg)
        assert pid != "0" and state(pkg, "MainPID") == pid and installed(pkg) == old
    report["checks"]["install"] = "PASS"


def snapshot():
    epoch = sql("agent", "SELECT epoch_id FROM meta")
    assert epoch and epoch == sql("server", "SELECT epoch_id FROM node_epochs WHERE state='current'")
    return {
        "epoch": epoch,
        "configs": [Path(f"/etc/ocservpilot/{r}.json").read_bytes() for r in ("server", "agent")],
        "files": [dbpath(r).stat().st_ino for r in ("server", "agent")],
        "hours": sql("agent", "SELECT * FROM traffic_hourly ORDER BY 1,2"),
        "pending": sql("agent", "SELECT * FROM session_audits ORDER BY 1"),
        "center": sql("server", "SELECT * FROM traffic_hourly ORDER BY 1,2,3,4"),
        "audits": sql("server", "SELECT * FROM session_audits ORDER BY 1,2,3"),
    }


def totals():
    return sql(
        "agent", "SELECT coalesce(sum(upload_bytes),0),coalesce(sum(download_bytes),0) FROM traffic_hourly"
    )[0]


def synced():
    if list(SPOOL.iterdir()) or sql("agent", "SELECT 1 FROM sessions WHERE ended_at IS NULL"):
        return False
    s = snapshot()
    if s["pending"] or any(h[-1] != h[-2] for h in s["hours"]):
        return False
    assert [h[:-1] for h in s["hours"]] == [h[2:] for h in s["center"]]
    assert sql("agent", "SELECT session_id FROM sessions WHERE event_id IS NOT NULL ORDER BY 1") == [
        [a[2]] for a in s["audits"]
    ]
    return True


def lifecycle(action):
    stage(action)
    service("stop", AGENT, SERVER)
    before = snapshot()
    assert before["hours"] and before["center"] and before["audits"]
    current = report["packages"][1]
    if action != "reinstall":
        service("start", "nginx")
        assert any(h[-2] > h[-1] for h in before["hours"]) and before["pending"]
    else:
        assert synced() and not list(SPOOL.iterdir())
        service("stop", "ocserv")
        CONF.write_text(CONF.read_text().replace(HOOK, ""))
        rejected([*APT, "remove", AGENT], "HOOK_DETACHED=yes")
        run("env", "HOOK_DETACHED=yes", *APT, "remove", AGENT)
        assert os.path.realpath(BIN) == SERVER_BIN and not Path("/etc/ocservpilot/disconnect-hook").exists()
        assert not Path("/etc/sudoers.d/ocservpilot").exists()
        run(*APT, "remove", SERVER)
        assert not os.path.lexists(BIN) and SPOOL.exists() and snapshot() == before
    for pkg in (SERVER, AGENT):
        run(*install_cmd(pkg, current, action == "same-version"))
        assert installed(pkg) == current and state(pkg, "ActiveState") == "inactive"
        enabled = pkg == SERVER and action != "reinstall"
        assert state(pkg, "UnitFileState") == ("enabled" if enabled else "disabled")
        if pkg == SERVER:
            service("start", SERVER)
            run(BIN, "doctor", "server")
            login()
        elif action == "reinstall":
            CONF.write_text(CONF.read_text() + HOOK)
            service("start", "ocserv")
    assert os.path.realpath(BIN) == SERVER_BIN
    after = snapshot()
    assert before == after
    started = int(time.time())
    service("start", AGENT)
    wait(lambda: sql("server", "SELECT 1 FROM nodes WHERE last_heartbeat>=?", started))
    report[action] = [
        {
            "epoch": "epoch-1",
            "configsEqual": before["configs"] == s["configs"],
            "databaseEqual": before["files"] == s["files"],
            "hours": [row[1:] for row in s["hours"]],
            "center": [row[3:] for row in s["center"]],
            "pending": len(s["pending"]),
            "audits": len(s["audits"]),
        }
        for s in (before, after)
    ]
    report["checks"][action] = "PASS"


def check_agent_doctor(doctor):
    output = doctor.stdout + doctor.stderr
    if "未验证" in output:
        reasons = (
            "无在线连接", "无法同步 sudo journal", "无法读取 sudo journal", "sudo journal 格式异常",
            "journal 缺少同窗口 sudo 拒绝对照", "sudo collect users 失败", "sudo collect status 失败",
            "sudo collect bans 失败", "请由本机管理员以 root 运行 doctor",
        )
        report["doctor_missing"] = [reason for reason in reasons if reason in output] or ["unknown"]
        raise Missing
    assert doctor.returncode == 0 and "TUN 计数可读" in doctor.stdout and "HTTPS 认证通过" in doctor.stdout


def permissions():
    stage("permissions")
    modes = {}
    for role, account in [("agent", ACCOUNT), ("server", SERVER)]:
        path = dbpath(role)
        for f in [path.parent, path, Path(str(path) + "-wal"), Path(str(path) + "-shm")]:
            assert f.owner() == f.group() == account and not f.stat().st_mode & 0o077
            modes[f.name] = run("stat", "-c", "%U:%G:%a", f)
        assert run("systemctl", "show", "-p", "User", "--value", "ocservpilot-" + role) == account
    assert run("stat", "-c", "%U:%G:%a", SPOOL) == "root:ocservpilot:770"
    run("visudo", "-cf", "/etc/sudoers.d/ocservpilot")
    policy = run("env", "LC_ALL=C", "sudo", "-ll", "-U", ACCOUNT)
    commands = [
        line.strip()
        for block in policy.split("Sudoers entry:")[1:]
        for line in block.split("Commands:")[-1].splitlines()
        if line.strip()
    ]
    assert sorted(commands) == [AGENT_BIN + " privileged collect", AGENT_BIN + " privileged execute"]
    denied = sp.run(
        ["sudo", "-l", "-U", SERVER],
        check=False,
        env=dict(os.environ, LC_ALL="C"),
        capture_output=True,
        text=True,
        timeout=10,
    )
    assert f"User {SERVER} is not allowed to run sudo on " in denied.stdout + denied.stderr
    doctor = sp.run([BIN, "doctor", "agent"], check=False, capture_output=True, text=True, timeout=65)
    check_agent_doctor(doctor)
    start = int(time.time())
    pids = []
    uid, gid = int(run("id", "-u", ACCOUNT)), int(run("id", "-g", ACCOUNT))
    collect = [AGENT_BIN, "privileged", "collect"]
    for args, data, ok in [(collect, "users", True)] * 3 + [
        (collect, "bad", False),
        (collect + ["extra"], "users", False),
        (["/usr/bin/occtl", "show", "users"], "", False),
        (["/usr/bin/true"], "", False),
        (["-u", ACCOUNT, "/usr/bin/true"], "", False),
    ]:
        with sp.Popen(
            ["sudo", "-n", *args],
            user=uid,
            group=gid,
            extra_groups=[],
            cwd="/",
            stdin=sp.PIPE,
            stdout=sp.PIPE,
            stderr=sp.PIPE,
            text=True,
        ) as p:
            out, err = p.communicate(data + "\n", timeout=10)
            assert p.returncode == (0 if ok else 1)
            if ok:
                assert json.loads(out)[0]["Username"] == user
            elif data == "bad":
                assert "采集动作无效" in err
            pids.append(str(p.pid))
    logs = journal(start)
    for pid in pids[:3]:
        assert not any("COMMAND=" in m or "pam_unix(sudo:session)" in m for m in logs.get(pid, []))
    control = pids[-1]
    for message in logs.get(control, []):
        if "command not allowed" in message and f"USER={ACCOUNT} ;" in message and message.endswith("COMMAND=/usr/bin/true"):
            excerpt = message[message.index("COMMAND=/usr/bin/true"):]
            break
    else:
        raise Missing
    report["permissions"] = {
        "modes": modes,
        "start": start,
        "end": int(time.time()),
        "silent": pids[:3],
        "denied": dict(zip(("stdin", "extra", "occtl", "true"), pids[3:-1], strict=True)),
        "control": control,
        "excerpt": excerpt,
        "doctor": re.findall(
            r"\d+ 条在线连接身份字段与 TUN 计数可读|HTTPS 认证通过，节点相对中心偏差 [+-]\d+\.\d+s，RTT \d+\.\d+s",
            doctor.stdout,
        ),
    }
    report["checks"]["permissions"] = "PASS"


def journal(start):
    run("journalctl", "--sync")
    logs = {}
    for line in run("journalctl", "-q", "-t", "sudo", "-o", "json", "--since", f"@{start}").splitlines():
        row = json.loads(line)
        logs.setdefault(row.get("_PID"), []).append(row["MESSAGE"])
    if not logs:
        raise Missing
    return logs


def hook_failure():
    stage("hook-failure")
    service("stop", AGENT)
    run("mount", "--bind", SPOOL, SPOOL)
    try:
        run("mount", "-o", "remount,bind,ro", SPOOL, SPOOL)
        start = time.monotonic()
        err = run(
            "env",
            "REASON=disconnect",
            "ID=123",
            "USERNAME=" + user,
            "DEVICE=tun0",
            "STATS_BYTES_IN=12",
            "STATS_BYTES_OUT=34",
            "/etc/ocservpilot/disconnect-hook",
            timeout=2,
        )
        assert (
            "断线事件写入失败" in err and "read-only file system" in err and user not in err and "tun0" not in err
        )
        report["hook"] = {"exit": 0, "seconds": time.monotonic() - start, "error": "read-only file system"}
    finally:
        run("umount", SPOOL)
    report["checks"]["hook-failure"] = "PASS"
    service("start", AGENT)


class Missing(Exception):
    pass


def occtl(*query):
    return json.loads(run("occtl", "--json", "show", *query))


def compression(row, compressed, started):
    # With DTLS disabled ocserv 1.6.1 can report session info before CSTP negotiation.
    client = CSTP.read_text().strip() if CSTP.exists() else "missing"
    run("journalctl", "--sync")
    lines = run("journalctl", "-q", "-u", "ocserv", "-o", "json", "--since", f"@{started}")
    messages = [r["MESSAGE"] for r in map(json.loads, lines.splitlines()) if r.get("_PID") == str(row["ID"])]
    methods = {m[1] for line in messages if (m := re.search(r"selected CSTP compression method (\S+)", line))}
    assert len(methods) <= 1 and methods <= {"oc-lz4", "lzs"}
    server = next(iter(methods), "off" if messages and not compressed else "missing")
    observed = row.get("CSTP compression", "missing")
    if "CSTP compression" in row:
        assert observed in ("oc-lz4", "lzs")
    assert client in ("missing", "off", "oc-lz4", "lzs")
    evidence = {"client": client, "server": server, "occtl": observed}
    report["negotiation"] = evidence
    assert len(set(evidence.values()) - {"missing"}) <= 1
    if not compressed:
        assert not methods and observed == "missing" and client in ("off", "missing")
    if "missing" in (client, server):
        raise Missing
    return report.pop("negotiation")


def connect(compressed):
    assert not occtl("users")
    CSTP.unlink(missing_ok=True)
    started = int(time.time())
    run(
        "systemd-run",
        "--collect",
        "--unit=client",
        "--working-directory=/root",
        "bash",
        "-c",
        "exec ip netns exec client openconnect --no-proxy --no-dtls --disable-ipv6 "
        "--compression=all --non-inter --passwd-on-stdin --cafile=/root/ca.crt --no-system-trust "
        '--interface=tun0 --script=/root/tunnel.sh --user="$(cat username)" 192.0.2.1 <vpn-password',
    )
    wait(lambda: "dev tun0" in run("ip", "-n", "client", "route", "show", "198.51.100.0/24"))
    (row,) = occtl("users")
    assert row["State"] == "connected" and row["Username"] == user and row["Device"]
    assert (
        row["Remote IP"] == "192.0.2.2"
        and row["IPv4"]
        == json.loads(run("ip", "-n", "client", "-j", "-4", "addr", "show", "tun0"))[0]["addr_info"][0]["local"]
    )
    assert all(type(row[k]) is int and row[k] > 0 for k in ("ID", "raw_connected_at", "raw_session_started_at"))
    assert row["Device"].startswith("vpns") and "IPv6" not in row
    # Each client starts fresh. Worker creation and authentication have independent timestamps.
    observed = int(time.time())
    assert started <= row["raw_connected_at"] <= observed
    assert started <= row["raw_session_started_at"] <= observed
    row["negotiation"] = compression(row, compressed, started)
    return row


def tun(row):
    root = Path("/sys/class/net") / row["Device"]
    return list(
        map(
            int,
            run(
                "runuser",
                "-u",
                ACCOUNT,
                "--",
                "cat",
                root / "ifindex",
                root / "statistics/rx_bytes",
                root / "statistics/tx_bytes",
            ).split(),
        )
    )


def traffic(server, direction):
    # Acknowledgements go the other way. Verify the payload on the receiving side.
    payload = b"pilot-01" * 65536
    with socket.socket() as sock:
        sock.settimeout(60)
        if server:
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            sock.bind(("198.51.100.1", 9090))
            sock.listen()
            Path("listening").touch()
            conn, (addr, _) = sock.accept()
            assert addr.startswith("10.77.0.")
        else:
            sock.connect(("198.51.100.1", 9090))
            conn = sock
        with conn:
            conn.settimeout(60)
            if server == (direction == "down"):
                conn.sendall(payload)
            else:
                assert conn.makefile("rb").read() == payload


def transfer(direction):
    Path("listening").unlink(missing_ok=True)
    with sp.Popen(["python3", "guest.py", "listen", direction]) as proc:
        wait(lambda: Path("listening").exists(), 20)
        run(*NS, "python3", "guest.py", "send", direction)
        assert proc.wait(65) == 0


def sample(mode, kind):
    stage(mode + "-" + kind)
    before = totals()
    if kind == "short":
        service("stop", AGENT)
    row = connect(mode == "on")
    pid = row["ID"]
    idx, rx, tx = tun(row)
    direction = "down" if kind in ("down", "reconnect") else "up"
    transfer(direction)
    index, up, down = tun(row)
    assert index == idx > 0
    delta = [up - rx, down - tx]
    primary = 1 if direction == "down" else 0
    assert delta[primary] >= 524288 and delta[primary] > 4 * delta[1 - primary]
    counted = [0, 0]
    if kind != "short":
        query = "SELECT counted_up,counted_down FROM sessions WHERE pid=? AND ifindex=? AND ended_at IS NULL AND last_up>=? AND last_down>=?"
        wait(lambda: sql("agent", query, pid, idx, up, down))
        service("stop", AGENT)
        (counted,) = sql("agent", query, pid, idx, up, down)
    service("stop", "client")
    (path,) = wait(lambda: list(SPOOL.glob("*.json")))
    assert run("stat", "-c", "%U:%G:%a", path) == "root:ocservpilot:640"
    event = json.loads(path.read_text())
    native = Path(f"/run/native/{pid}").read_text().splitlines()
    assert native[:7] == [
        "disconnect",
        str(pid),
        user,
        row["Device"],
        row["Remote IP"],
        row["IPv4"],
        row.get("IPv6", ""),
    ]
    assert native[7:] == [str(event[k]) for k in ("upload_bytes", "download_bytes", "duration_seconds")]
    assert [event["pid"], event["username"], event["device"]] == [pid, user, row["Device"]]
    skew = event["occurred_at"] - event["duration_seconds"] - row["raw_connected_at"]
    assert abs(skew) <= 2
    final = [event["upload_bytes"], event["download_bytes"]]
    assert final[primary] > 0
    if mode != "on" or direction == "up":
        assert final[primary] >= 524288
    service("start", AGENT)
    wait(lambda: not path.exists())
    (audit,) = sql(
        "agent",
        "SELECT reason,final_up,final_down,diff_up,diff_down,mismatch FROM session_audits JOIN sessions USING(session_id) WHERE event_id=?",
        event["event_id"],
    )
    diff = [f - c for f, c in zip(final, counted)]
    exceeded = [d < -max(4096, c // 100) for d, c in zip(diff, counted)]
    fields = (
        "ID",
        "Username",
        "Device",
        "Remote IP",
        "IPv4",
        "IPv6",
        "raw_connected_at",
        "raw_session_started_at",
        "CSTP compression",
    )
    credited = [a - b for a, b in zip(totals(), before)]
    report["samples"].append(
        {
            "mode": mode,
            "kind": kind,
            "compression": row["negotiation"]["client"],
            "negotiation": row["negotiation"],
            "fields": {k: type(row[k]).__name__ if k in row else "missing" for k in fields},
            "duration": event["duration_seconds"],
            "nativeCounters": "decimal strings",
            "credited": credited,
            "delta": delta,
            "user": "user-1",
            "peer": "peer-1",
            "vpn": "vpn-1",
            "skew": skew,
            "ifindex": idx,
            "tun": [up, down],
            "counted": counted,
            "final": final,
            "diff": diff,
            "absolute": list(map(abs, diff)),
            "ratio": [d / c if c else None for d, c in zip(diff, counted)],
            "mismatch": any(exceeded),
            "hook": "root:ocservpilot:640",
            "reason": audit[0],
        }
    )
    assert audit == ["short" if kind == "short" else "disconnect", *final, *diff, int(any(exceeded))]
    assert not exceeded[0] and (mode == "on" and direction == "down" or not exceeded[1])
    assert credited == [max(c, f) for c, f in zip(counted, final)]
    assert not occtl("users")


def operation(action, target=None):
    stage(action)

    def form():
        page = request("/online" if action in ("disconnect", "user") else "/operations")
        for block in re.findall(r'<form action="/operations".*?</form>', page, re.DOTALL):
            values = dict(re.findall(r'name="(\w+)" value="([^"]+)"', block))
            if f'name="action" value="{action}"' in block and (not target or target in block):
                return dict(values, action=action)

    data = wait(form, 150)
    start = int(time.time())
    count = sql("server", "SELECT count(*) FROM commands")[0][0]
    request("/operations", data)
    wait(lambda: sql("server", "SELECT count(*) FROM commands WHERE result IS NOT NULL") == [[count + 1]])
    assert sql("server", "SELECT count(*) FROM commands WHERE sent AND result='success'") == [[count + 1]]
    command = "COMMAND=" + AGENT_BIN + " privileged execute"
    entries = [(pid, m) for pid, lines in journal(start).items() for m in lines if command in m]
    if len(entries) != 1:
        raise Missing
    pid, entry = entries[0]
    report["operations"].append(
        {"action": action, "start": start, "pid": pid, "log": entry[entry.index(command) :], "result": "success"}
    )


def operations():
    for action in ("disconnect", "user"):
        row = connect(True)
        operation(action, "#" + str(row["ID"]))
        wait(lambda: not occtl("users"))
        wait(lambda: not run("ip", "-n", "client", "route", "show", "198.51.100.0/24"))
        wait(
            lambda pid=row["ID"]: sql(
                "agent", "SELECT event_id FROM sessions WHERE pid=? AND event_id IS NOT NULL", pid
            )
        )
    # One local TCP connection reaches the configured score, without any login attempt.
    stage("ban")
    CONF.write_text(CONF.read_text().replace("ban-points-connection = 1", "ban-points-connection = 80"))
    service("restart", "ocserv")
    assert not occtl("ip", "bans")
    run(*NS, "python3", "-c", "import socket; socket.create_connection(('192.0.2.1',443),10).close()")
    wait(lambda: any(b["IP"] == "192.0.2.2" and b["Score"] >= 80 for b in occtl("ip", "bans")))
    operation("unban", "192.0.2.2")
    assert not occtl("ip", "bans")
    CONF.write_text(CONF.read_text().replace("ban-points-connection = 80", "ban-points-connection = 1"))
    service("restart", "ocserv")
    report["checks"]["operations"] = "PASS"


def browser_data():
    stage("fixture")
    midnight = int(time.time()) // 86400 * 86400 - 86400
    hours, fixture = [], []
    for hour, u, d in [(midnight - 3600, 1, 2), (midnight, 3, 5)]:
        up, down = u << 20, d << 20
        hours.append({"Username": "fixture", "HourStart": hour, "Revision": 1, "Upload": up, "Download": down})
        fixture.append(
            {
                "date": time.strftime("%Y-%m-%d", time.gmtime(hour)),
                "username": "fixture",
                "upload": up,
                "download": down,
            }
        )
    assert history(json.loads(CONFIG.read_text())["token"], hours) == 200
    Path("fixture.json").write_text(json.dumps(fixture))
    connect(True)
    run("systemd-run", "--unit=stream", "--working-directory=/root", "python3", "guest.py", "stream")
    wait(lambda: 'class="up"' in request("/online"))
    report["checks"]["fixture"] = "PASS"
    stage("browser")


def rotate():
    stage("rotation")
    cfg = json.loads(CONFIG.read_text())
    old, new = cfg["token"], sys.stdin.read().strip()
    assert re.fullmatch(r"[\w-]{43}", new) and old != new
    assert history(old, []) == 401 and history(new, []) == 200
    CONFIG.write_text(json.dumps(dict(cfg, token=new)))
    started = int(time.time())
    service("restart", AGENT)
    wait(lambda: sql("server", "SELECT 1 FROM nodes WHERE last_heartbeat>=?", started))
    run("journalctl", "--sync")
    logs = run("journalctl", "-b", "-q", "--no-pager", "-o", "cat").encode()
    assert logs
    for content in [
        logs,
        *(p.read_bytes() for p in dbpath("server").parent.glob("server.db*")),
        *(p.read_bytes() for p in Path("/var/log/nginx").glob("*.log")),
    ]:
        assert all(
            secret.encode() not in content
            for secret in (
                old,
                new,
                Path("password").read_text().strip(),
                Path("vpn-password").read_text().strip(),
            )
        )
    assert sql("server", "SELECT lower(hex(token_hash)) FROM nodes") == [
        [hashlib.sha256(new.encode()).hexdigest()]
    ]
    report["checks"]["rotation"] = "PASS"
    stage("purge")
    service("stop", "stream", "client", "ocserv")
    run(*APT, "purge", SERVER)
    assert not dbpath("server").parent.exists() and not Path("/etc/ocservpilot/server.json").exists()
    assert os.path.realpath(BIN) == AGENT_BIN and dbpath("agent").exists()
    assert state(AGENT, "ActiveState") == "active"
    direct = "disconnect-script = /etc/ocservpilot/disconnect-hook\n"
    CONF.write_text(CONF.read_text().replace(HOOK, direct))
    rejected(["env", "HOOK_DETACHED=yes", *APT, "remove", AGENT], "请先解除 Hook")
    CONF.write_text(CONF.read_text().replace(direct, ""))
    run("env", "HOOK_DETACHED=yes", *APT, "remove", AGENT)
    assert CONFIG.exists() and SPOOL.exists() and not os.path.lexists(BIN)
    run(*APT, "purge", AGENT)
    assert not CONFIG.exists() and not SPOOL.exists() and not dbpath("agent").parent.exists()
    report["checks"]["purge"] = "PASS"
    stage("complete")


def exercise():
    install()
    time.sleep(2)
    sample("baseline", "up")
    wait(synced, 150)
    service("stop", "nginx")
    sample("baseline", "short")
    lifecycle("same-version" if report["packages"][0] == report["packages"][1] else "upgrade")
    wait(synced, 150)
    lifecycle("reinstall")
    hook_failure()
    stage("permissions-connect")
    diagnostic = connect(False)
    permissions()
    service("stop", "client")
    wait(lambda: not occtl("users"))
    wait(lambda: sql("agent", "SELECT 1 FROM sessions WHERE pid=? AND event_id IS NOT NULL", diagnostic["ID"]))
    wait(synced, 150)
    service("stop", "nginx")
    offline = int(time.time())
    center = snapshot()["center"]
    for mode in ("off", "on"):
        for kind in ("up", "down", "short", "reconnect"):
            sample(mode, kind)
        if mode == "off":
            stage("recovery")
            wait(
                lambda: (
                    "历史同步失败" in run("journalctl", "-q", "-u", AGENT, "--since", f"@{offline}", "-o", "cat")
                ),
                130,
            )
            assert snapshot()["center"] == center and not synced()
            pending = snapshot()
            service("start", "nginx")
            wait(synced, 150)
            restored = snapshot()
            report["recovery"] = {
                "pending": len(pending["pending"]),
                "before": [r[1:] for r in pending["hours"]],
                "after": [r[1:] for r in restored["hours"]],
                "center": [r[3:] for r in restored["center"]],
            }
            report["checks"]["recovery"] = "PASS"
            pid = run("systemctl", "show", "-p", "MainPID", "--value", "ocserv")
            CONF.write_text(CONF.read_text().replace("compression = false", "compression = true"))
            operation("reload")
            assert run("systemctl", "show", "-p", "MainPID", "--value", "ocserv") == pid
            service("stop", "nginx")
    downloads = [s for s in report["samples"] if s["kind"] in ("down", "reconnect")]
    if any(s["mismatch"] for s in downloads):
        for plain, compressed in zip(downloads[:2], downloads[2:]):
            assert compressed["mismatch"] and compressed["final"][1] < plain["final"][1]
        report["compressionEvidence"] = (
            "同一载荷下载和重连均复现：TUN 计明文，Hook OUT 计压缩后字节，保留已计值。"
        )
    report["checks"]["traffic"] = "PASS"
    service("start", "nginx")
    wait(synced, 150)
    operations()
    wait(synced, 150)
    browser_data()


if __name__ == "__main__":
    if not __debug__ or Path.cwd() != Path("/root"):
        sys.exit(2)
    os.umask(0o077)
    user = Path("username").read_text().strip()
    action = sys.argv[1]
    if action in ("listen", "send"):
        traffic(action == "listen", sys.argv[2])
    elif action == "stream":
        while True:
            transfer("up")
            transfer("down")
            time.sleep(1)
    else:
        try:
            if action == "rotate":
                report = json.loads(REPORT.read_text())
                rotate()
            else:
                exercise()
        except (
            Missing,
            AssertionError,
            OSError,
            sp.SubprocessError,
            LookupError,
            TypeError,
            ValueError,
            AttributeError,
        ) as exc:
            report["error"] = type(exc).__name__
            report["lines"] = [
                f.lineno for f in traceback.extract_tb(exc.__traceback__) if f.filename.endswith("guest.py")
            ]
            REPORT.write_text(json.dumps(report))
            sys.exit(3 if isinstance(exc, Missing) else 1)
