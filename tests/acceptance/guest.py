"""Run only inside the disposable guest, from /root. Never export raw command output."""

import fcntl
import hashlib
import http.cookiejar
import json
import os
import pwd
import re
import secrets
import select
import shutil
import socket
import subprocess as sp
import sys
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request
import uuid
from pathlib import Path

BIN = "/usr/bin/ocpilot"
AGENT_BIN = "/usr/bin/ocpilot-agent"
SERVER_BIN = "/usr/bin/ocpilot-server"
APT = ["env", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l", "apt-get", "-y"]
RPM = Path("package.rpm").is_file()
REMOVE = ["rpm", "-e"] if RPM else [*APT, "remove"]
PURGE_AGENT = ["script", "-qec", "bash install.sh uninstall agent --purge", "/dev/null"]
AGENT, SERVER = "ocservpilot-agent", "ocservpilot-server"
ACCOUNT = "ocservpilot"
CONF = Path("/etc/ocserv/ocserv.conf")
CONFIG = Path("/etc/ocservpilot/agent.json")
SPOOL = Path("/var/spool/ocservpilot/disconnect")
HOOK = "disconnect-script = /etc/ocserv/capture\n"
NS = ["ip", "netns", "exec", "client"]
BASE = "https://localhost:8443"
web = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
STARTED = time.monotonic()


def stage(name):
    print(f"[{int(time.monotonic() - STARTED)}s] {name}", flush=True)


def run(*args, data=None, timeout=90):
    return sp.check_output(args, input=data, text=True, stderr=sp.STDOUT, timeout=timeout).strip()


def wait(probe, seconds=100, *, interval=1):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        value = probe()
        if value:
            return value
        time.sleep(interval)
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
            ),
            interval=0.2,
        )


def dbpath(role):
    if role == "bootstrap":
        return Path("/run/bootstrap-center/server.db")
    return Path(f"/var/lib/ocservpilot/{role}/{role}.db")


def sql(role, query, *params):
    # Even read-only WAL connections must run as the database owner.
    reader = """import sqlite3,sys,json
db=sqlite3.connect('file:'+sys.argv[1]+'?mode=ro',uri=True)
if sqlite3.sqlite_version_info < (3,37):
    db.execute('PRAGMA query_only=ON')
    db.execute('PRAGMA writable_schema=ON')
    db.execute('SELECT 1 FROM sqlite_master LIMIT 1').fetchone()
    db.execute('PRAGMA writable_schema=OFF')
print(json.dumps(db.execute(sys.argv[2], json.load(sys.stdin)).fetchall()))"""
    return json.loads(
        run(
            "runuser",
            "-u",
            {"agent": ACCOUNT, "server": SERVER, "bootstrap": "nobody"}[role],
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


def csrf(page):
    return re.search(r'<input type="hidden" name="csrf" value="([A-Za-z0-9_-]+)"', page)[1]


def login():
    def ready():
        try:
            return request("/login")
        except urllib.error.HTTPError as exc:
            if exc.code != 502:
                raise
        except urllib.error.URLError as exc:
            if not isinstance(exc.reason, ConnectionRefusedError):
                raise

    page = wait(ready, interval=0.2)
    request("/login", {"csrf": csrf(page), "password": Path("password").read_text().strip()})
    page = request("/nodes")
    assert "添加节点" in page
    return csrf(page)


def rpm_version(version):
    return version.replace("-rc.", "-0.rc.") if "-rc." in version else version + "-1"


def installed(pkg, version):
    if RPM:
        query = "%{NAME} %{EPOCHNUM} %{VERSION}-%{RELEASE} %{ARCH} %{VENDOR}"
        evr = rpm_version(version)
        return (run("rpm", "-q", "--qf", query, pkg) == f"{pkg} 0 {evr} {os.uname().machine} GentleKingson/ocserv-pilot"
                and Path(f"/usr/share/{pkg}/configured").read_text().strip() == evr)
    return run("dpkg-query", "-W", "-f=${Version}", pkg) == version.replace("-rc.", "~rc.")


def install_cmd(pkg, version, reinstall=False):
    if RPM:
        flags = ["--replacepkgs"] if reinstall else []
        return ["rpm", "-U", *flags, f"./{pkg}-{rpm_version(version)}.{os.uname().machine}.rpm"]
    arch = run("dpkg", "--print-architecture")
    flags = ["--reinstall"] if reinstall else []
    return [*APT, "install", *flags, f"./{pkg}_{version}_{arch}.deb"]


def rejected(args, message):
    proc = sp.run(args, capture_output=True, text=True, timeout=90)
    assert proc.returncode != 0 and message in proc.stdout + proc.stderr


def state(pkg, prop):
    return run("systemctl", "show", "-p", prop, "--value", pkg + ".service")


def node_token(form):
    reply = request("/nodes", form)
    return re.fullmatch(r"node_id: 1\ntoken: ([\w-]{43})", reply)[1]


def password_session(command, *, installer=False, mismatch=False, timeout=180):
    password = Path("password").read_bytes()
    replies = [("管理员新密码：", password), ("再次输入：", b"wrong\n" if mismatch else password)]
    if installer:
        replies.insert(0, ("初始化管理员前请按回车继续：", b"\n"))
    deadline = time.monotonic() + timeout
    output = bytearray()
    command = f'before=$(stty -g) || exit 1; {command}; rc=$?; [ "$(stty -g)" = "$before" ] || exit 99; exit "$rc"'
    # Start with echo enabled so only the application can hide the password.
    with sp.Popen(["script", "-qe", "-E", "always", "-c", command, "/dev/null"],
                  stdin=sp.PIPE, stdout=sp.PIPE, stderr=sp.STDOUT) as proc:
        try:
            for prompt, reply in replies:
                while prompt.encode() not in output:
                    if not select.select([proc.stdout], [], [], max(0, deadline - time.monotonic()))[0]:
                        raise TimeoutError(prompt)
                    chunk = os.read(proc.stdout.fileno(), 4096)
                    if not chunk:
                        raise AssertionError(prompt)
                    output.extend(chunk)
                if prompt == "管理员新密码：":
                    stage("password-prompt")
                elif prompt == "再次输入：":
                    stage("password-confirm")
                proc.stdin.write(reply)
                proc.stdin.flush()
            output.extend(proc.communicate(timeout=deadline - time.monotonic())[0])
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(5)
                except sp.TimeoutExpired:
                    proc.kill()
    assert password.strip() not in output and b"unsandboxed" not in output
    if mismatch:
        assert proc.returncode not in (0, 99) and "两次密码不一致".encode() in output
    else:
        assert proc.returncode == 0
    return output.decode()


def check_container_sudo():
    if RPM and Path("/run/.containerenv").exists():
        # EL 9 上 root 执行 sudo -l -U 也可能先经过 PAM。
        command = [AGENT_BIN, "privileged", "collect"]
        sudo = ["env", "LC_ALL=C", "sudo", "-n", "-l"]
        for label, probe in (
            ("sudo-policy", [*sudo, "-U", ACCOUNT, *command]),
            ("sudo-account", ["runuser", "-u", ACCOUNT, "--", *sudo, *command]),
        ):
            stage(label)
            try:
                run(*probe)
            except sp.CalledProcessError as exc:
                # EL 的 shadow 默认 0000；受宿主限制的 unix_chkpwd 可能无法越过文件权限。
                shadow = Path("/etc/shadow")
                if "PAM account management error: Authentication service cannot retrieve authentication info" not in exc.output:
                    raise
                if run("stat", "-c", "%u:%a", shadow) != "0:0":
                    raise
                stage("sudo-shadow-owner-read")
                shadow.chmod(0o400)
                run(*probe)
                stage(label + "-recovered")


def bootstrap():
    if not __debug__ or Path.cwd() != Path("/root") or CONFIG.exists() or CONF.exists():
        sys.exit(2)
    stage("bootstrap")
    _, current = Path("versions").read_text().split()
    asset = Path("ocserv-asset").read_text().strip()
    target = Path("/var/www/pilot/GentleKingson/ocserv-pkg/releases/download") / asset
    token = secrets.token_urlsafe(32)
    version = asset.split("/")[0]
    args = (f"set -- agent --version {current} --server {BASE} --node-id 1 "
            f"--allow-ocserv-install --ocserv-version {version} --token {token}\n")
    script = args + Path("install.sh").read_text()
    # 包管理器完成后立即中断，尚未来得及记录安装日志或发布配置。
    manager = "dnf" if RPM else "apt-get"
    interrupt = f'{manager}() {{ command {manager} "$@" || return $?; exit 77; }}\n'
    proc = sp.run("bash", input=interrupt + script, text=True, capture_output=True, timeout=240)
    assert proc.returncode == 77 and installed(AGENT, current)
    policy = Path("/etc/sudoers.d/ocservpilot-install")
    record = CONFIG.with_name("ocserv-install.json")
    manifest = CONFIG.with_name(".agent-install.json")
    assert token not in manifest.read_text()

    def refuse_resume(changed):
        proc = sp.run("bash", input=changed, text=True, capture_output=True, timeout=30)
        assert proc.returncode != 0 and not policy.exists() and not record.exists()
        assert CONFIG.read_bytes() == Path("/usr/share/ocservpilot-agent/agent.json").read_bytes()

    refuse_resume(script.replace("--node-id 1 ", "--node-id 2 ", 1))
    refuse_resume(script.replace(f"--ocserv-version {version} ", "", 1))
    saved_manifest = manifest.rename(manifest.with_suffix(".saved"))
    refuse_resume(script)  # 手动装包也有初始模板，但没有接入记录。
    saved_manifest.replace(manifest)
    assert token not in run("bash", data=script, timeout=240)
    check_container_sudo()
    pid = state(AGENT, "MainPID")
    assert pid != "0" and not CONF.exists()
    assert policy.read_bytes() == Path("/usr/share/ocservpilot-agent/sudoers-install").read_bytes()
    ready = dict(server=BASE, node_id=1, version=version, state="ready")
    assert json.loads(record.read_text()) == ready
    # 直接卸包也必须撤销尚未使用的许可。清除隔离夹具后再走一次完整安装。
    run("env", "HOOK_DETACHED=yes", *REMOVE, AGENT)
    assert not policy.exists() and json.loads(record.read_text()) == dict(ready, state="revoked")
    run(*PURGE_AGENT, data="PURGE\n", timeout=180)
    assert not record.exists() and not manifest.exists() and not CONFIG.exists()
    assert token not in run("bash", data=script, timeout=240)
    assert json.loads(record.read_text()) == ready and json.loads(manifest.read_text())["files"]
    command = ["runuser", "-u", ACCOUNT, "--", "sudo", "-n", AGENT_BIN, "privileged", "install-ocserv"]

    def submit(task, *, deny=False, **extra):
        body = dict(ID=task, Version=version, Deadline=time.monotonic_ns() + 30_000_000_000, **extra)
        result = sp.run(command, input=json.dumps(body), text=True, capture_output=True, timeout=20)
        assert (result.returncode != 0) == deny

    def finish(task, expected):
        def finished():
            data = json.loads(record.read_text())
            if data.get("id") == task and data["state"] not in ("preparing", "installing"):
                return data["state"]
        assert wait(finished, seconds=900) == expected
        wait(lambda: state("ocservpilot-ocserv-install", "LoadState") == "not-found")

    task = str(uuid.uuid4())
    submit(task, deny=True, URL="https://example.org")
    # 模拟许可丢失、节点不符和写包中断。即使使用新 UUID 也不能重装。
    saved = record.with_suffix(".saved")
    record.rename(saved)
    submit(task, deny=True)
    for invalid in (dict(ready, node_id=2), dict(ready, state="installing", id=str(uuid.uuid4()))):
        record.write_text(json.dumps(invalid))
        submit(task, deny=True)
        assert json.loads(record.read_text()) == invalid
    saved.replace(record)
    directory = os.open(CONFIG.parent, os.O_DIRECTORY)
    try:
        fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
        rejected([AGENT_BIN, "ocserv-install-worker", task, version, str(time.monotonic_ns() + 30_000_000_000)], "已锁定")
    finally:
        os.close(directory)
    assert json.loads(record.read_text()) == ready
    # 首装前出现旧配置时必须原样保留。用一次性夹具单独走阻断分支。
    saved.write_bytes(record.read_bytes())
    CONF.parent.mkdir()
    CONF.write_text("max-clients = 17\n")
    submit(task)
    finish(task, "blocked")
    assert CONF.read_text() == "max-clients = 17\n"
    submit(str(uuid.uuid4()), deny=True)
    CONF.unlink()
    CONF.parent.rmdir()
    saved.chmod(0o644)
    saved.replace(record)
    task = str(uuid.uuid4())
    target.write_bytes(b"corrupt")
    submit(task)
    finish(task, "failed")
    assert "SHA-256" in run("journalctl", "-q", "-u", "ocservpilot-ocserv-install", "-o", "cat")
    assert not CONF.exists()
    submit(task, deny=True)
    stage("bootstrap-install")
    shutil.copyfile("package.rpm" if RPM else "package.deb", target)
    if not RPM:
        with open("/var/cache/apt/archives/lock", "a") as lock:
            fcntl.lockf(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            task = str(uuid.uuid4())
            submit(task)
            finish(task, "failed")
            assert not CONF.exists()
    # 同一候选二进制运行临时中心，不占用后续升级验收的正式中心数据库。
    stage("bootstrap-console")
    work = dbpath("bootstrap").parent
    work.mkdir(mode=0o700)
    shutil.chown(work, user="nobody")
    config = work / "server.json"
    config.write_text(json.dumps(dict(database=str(dbpath("bootstrap")))))
    config.chmod(0o644)
    Path("password").write_text(secrets.token_urlsafe(32) + "\n")
    password_session(f"runuser -u nobody -- {AGENT_BIN} admin reset-password -config {config}")
    center = ["systemd-run", "--collect", "--unit=bootstrap-center", "--uid=nobody", AGENT_BIN, "server", "-config", config]
    run(*center)
    session = login()
    token = node_token(dict(csrf=session, action="create", name="blank", bootstrap="install"))
    update = f"set -- agent --version {current} --server {BASE} --node-id 1 --update-token {token}\n"
    assert token not in run("bash", data=update + Path("install.sh").read_text())
    wait(lambda: 'id="install-1"' in request("/nodes"))
    epoch = sql("agent", "SELECT epoch_id FROM meta")[0][0]
    # 保留数据卸载后装回同一版本，失败后可重试的许可也必须撤销。
    stage("bootstrap-reinstall")
    failed = json.loads(record.read_text())
    run("bash", "install.sh", "uninstall", "agent", timeout=180)
    assert not policy.exists() and json.loads(record.read_text()) == dict(failed, state="revoked")
    run(*install_cmd(AGENT, current))
    service("start", AGENT)
    wait(lambda: 'id="install-1"' not in request("/nodes"))
    assert "ocserv 未安装" in request("/nodes") and not policy.exists()
    assert sql("agent", "SELECT epoch_id FROM meta") == [[epoch]]
    assert "[跳过] ocserv 未安装" in run(AGENT_BIN, "doctor", "agent", timeout=25)
    submit(str(uuid.uuid4()), deny=True)
    # 旧版卸载可能遗留可重试记录，但没有额外 sudoers，不能宣告可安装。
    record.write_text(json.dumps(failed))
    rejected([AGENT_BIN, "doctor", "agent"], "ocservpilot-install")
    wait(lambda: "ocserv 待核实" in request("/nodes"))
    assert 'id="install-1"' not in request("/nodes")
    # 恢复隔离夹具的授权，继续验证成功任务和断网补报。
    run("install", "-m0440", "/usr/share/ocservpilot-agent/sudoers-install", policy)
    service("restart", AGENT)
    pid = state(AGENT, "MainPID")
    wait(lambda: 'id="install-1"' in request("/nodes"))
    page = request("/operations", dict(csrf=session, action="install_ocserv", id=1, epoch=epoch, version=version))
    task = re.search(r'data-id="([0-9a-f-]{36})"', page)[1]
    wait(lambda: sql("agent", "SELECT result FROM commands WHERE id=?", task) == [["installing"]], interval=0.3)
    service("stop", "bootstrap-center")
    finish(task, "success")
    assert state("ocserv", "ActiveState") == "inactive" and state("ocserv", "UnitFileState") == "disabled"
    assert CONF.is_file() and state(AGENT, "MainPID") == pid
    receipt = record.read_bytes()
    stage("bootstrap-recovery")
    service("restart", AGENT)
    wait(lambda: sql("agent", "SELECT id,result,confirmed FROM commands") == [[task, "success", 0]])
    run(*center)
    session = login()
    wait(lambda: sql("agent", "SELECT id,result,confirmed FROM commands") == [[task, "success", 1]])
    assert "ocserv 已安装，待配置" in request("/nodes") and "软件包已核实" in request("/operations")
    bootstrap_vpn(session, epoch)
    service("stop", "bootstrap-center")
    shutil.rmtree(work)
    script = args.split("--token")[0] + f"--token {token}\n" + Path("install.sh").read_text()
    assert token not in run("bash", data=script)
    submit(task, deny=True)
    submit(str(uuid.uuid4()), deny=True)
    assert record.read_bytes() == receipt and token.encode() not in receipt
    assert token not in run("journalctl", "-q", "-o", "cat", "-u", AGENT, "-u", "ocservpilot-ocserv-install")
    run("runuser", "-u", ACCOUNT, "--", "sudo", "-K")
    run("bash", "install.sh", "uninstall", "agent", timeout=180)
    assert record.read_bytes() == receipt and not policy.exists()
    assert not Path("/etc/sudoers.d/ocservpilot-configure").exists()
    assert not Path("/etc/sudoers.d/ocservpilot-tuner").exists() and not CONFIG.with_name("ocserv-tuner.json").exists()
    assert state("ocserv-tuner-recovery", "UnitFileState") == "enabled"
    assert "--startup-check ocserv.service" in state("ocserv", "ExecStartPre")
    run(*PURGE_AGENT, data="PURGE\n", timeout=180)
    assert not record.exists() and not policy.exists() and not CONFIG.exists() and CONF.exists()
    assert not CONFIG.with_name("ocserv-configure.json").exists()


def bootstrap_vpn(session, epoch):
    def post(action, expected="success", **fields):
        previous = {key for key, in sql("bootstrap", "SELECT id FROM commands")}
        page = request("/operations", dict(csrf=session, id=1, epoch=epoch, action=action, **fields))
        task, = set(re.findall(r'data-id="([0-9a-f-]{36})"', page)) - previous
        if action == "preview_tuner":
            # 只有另一次心跳带回 RunningID，页面才显示执行中。
            wait(lambda: "· 执行中" in request("/nodes"))
        query = "SELECT result FROM commands WHERE id=? AND node_id=1 AND epoch_id=? AND result IS NOT NULL"
        result = wait(lambda: sql("bootstrap", query, task, epoch))
        assert result == [[expected]], (action, result)
        return task

    stage("bootstrap-preview")
    factory = CONF.read_bytes()
    run("install", "-m600", "tls.key", CONF.parent)
    run("install", "-m644", "tls.crt", CONF.parent)
    passwd = CONF.with_name("passwd")
    run("ocpasswd", "-c", passwd, Path("username").read_text().strip(), data=Path("vpn-password").read_text())
    passwd.chmod(0o600)
    forward = Path("/proc/sys/net/ipv4/ip_forward")
    original = forward.read_text()
    if original.strip() != "1":
        forward.write_text("1\n")
    assert 'id="configure-1"' not in request("/nodes")
    run("bash", "install.sh", "authorize-configure")
    wait(lambda: 'id="configure-1"' in request("/nodes"))
    fields = dict(domain="localhost", certificate="tls", port=443, pool="10.77.0.0/24",
                  max_clients=16, max_same=2, dns="1.1.1.1", routes="198.51.100.0/24", mode="split")
    post("preview_ocserv", "certificate_invalid", **dict(fields, domain="mismatch.invalid"))
    post("preview_ocserv", "port_unavailable", **fields)
    assert CONF.read_bytes() == factory and state("ocserv", "ActiveState") == "inactive"
    # 443 保留给隔离发布源，VPN 使用独立端口。
    fields["port"] = 4443
    preview = post("preview_ocserv", **fields)
    wait(lambda: re.search(rf'id="start-1"[^>]*data-ref="{preview}"', request("/nodes")))
    assert CONF.read_bytes() == factory
    edited = factory + b"\n# local change after preview\n"
    CONF.write_bytes(edited)
    post("start_ocserv", "template_mismatch", ref=preview, confirmed="yes")
    assert CONF.read_bytes() == edited and not list(CONF.parent.glob(".ocpilot-before-*"))
    assert state("ocserv", "ActiveState") == "inactive" and state("ocserv", "UnitFileState") == "disabled"

    stage("bootstrap-start")
    CONF.write_bytes(factory)
    preview = post("preview_ocserv", **fields)
    wait(lambda: re.search(rf'id="start-1"[^>]*data-ref="{preview}"', request("/nodes")))
    start = post("start_ocserv", ref=preview, confirmed="yes")
    backup, = CONF.parent.glob(".ocpilot-before-*")
    assert backup.read_bytes() == factory and backup.stat().st_mode & 0o777 == 0o600
    assert state("ocserv", "ActiveState") == "active" and state("ocserv", "UnitFileState") == "disabled"
    assert 'id="enable-1"' not in request("/nodes")
    row = connect(4443)
    sid = transfer_both(row)
    wait(lambda: re.search(rf'id="enable-1"[^>]*data-ref="{start}"', request("/nodes")))
    assert state("ocserv", "UnitFileState") == "disabled"
    stage("bootstrap-enable")
    post("enable_ocserv", ref=start, confirmed="yes")
    wait(lambda: "已设置开机自启" in request("/nodes"))
    assert state("ocserv", "UnitFileState") == "enabled"

    stage("bootstrap-disconnect")
    service("stop", "client")
    wait(lambda: sql("agent", "SELECT event_id FROM sessions WHERE session_id=? AND event_id IS NOT NULL", sid))
    pending = "SELECT 1 FROM session_audits UNION ALL SELECT 1 FROM traffic_hourly WHERE revision != acked_revision"
    wait(lambda: not list(SPOOL.iterdir()) and not sql("agent", pending), 150)
    query = "SELECT detail FROM session_audits WHERE node_id=1 AND epoch_id=? AND session_id=? AND username=?"
    ((detail,),) = sql("bootstrap", query, epoch, sid, row["Username"])
    audit = json.loads(detail)
    assert audit["Reason"] == "disconnect" and min(audit["FinalUp"], audit["FinalDown"]) >= 524288
    assert totals() == [max(audit["Counted" + key], audit["Final" + key]) for key in ("Up", "Down")]
    hours = "SELECT username,hour_start,upload_bytes,download_bytes,revision FROM traffic_hourly"
    assert sql("agent", hours + " ORDER BY 1,2") == sql(
        "bootstrap", hours + " WHERE node_id=1 AND epoch_id=? ORDER BY 1,2", epoch)

    stage("tuner-install")
    version = "v0.2.2"
    binary = Path("/usr/local/sbin/ocserv-tuner")
    signature = Path("/var/www/pilot/GentleKingson/ocserv-tuner/releases/download") / version / "SHA256SUMS.sig"
    original_sig = signature.read_bytes()
    assert not binary.exists() and 'value="install_tuner"' not in request("/nodes")
    run("bash", "install.sh", "authorize-tuner", "--allow-tuner-install", "--allow-tuner")
    wait(lambda: 'value="install_tuner"' in request("/nodes"))
    signature.write_bytes(bytes(64))
    post("install_tuner", "signature_invalid", version=version, confirmed="yes")
    assert not binary.exists()
    signature.write_bytes(original_sig)
    post("install_tuner", version=version, confirmed="yes")
    assert run(binary, "version").startswith(f"ocserv-tuner {version} linux/")
    run(AGENT_BIN, "doctor", "agent", timeout=25)
    stage("tuner-preview")
    guard = Path("/etc/systemd/system/ocserv.service.d/80-ocserv-tuner-guard.conf")
    saved = guard.rename(guard.with_suffix(".off"))
    wait(lambda: "恢复保护文件不全" in request("/nodes"))
    post("diagnose_tuner", version=version)
    assert 'id="tune-1"' not in request("/nodes")
    saved.replace(guard)
    post("diagnose_tuner", version=version)
    wait(lambda: 'id="tune-1"' in request("/nodes"))
    inputs = dict(version=version, mode="balanced", download=500, upload=100, rtt=160, clients=20)
    try:
        request("/operations", dict(csrf=session, id=1, epoch=epoch, action="preview_tuner", module="transport", **inputs))
    except urllib.error.HTTPError as exc:
        assert exc.code == 400
    else:
        raise AssertionError("shared host accepted transport tuning")
    paths = [CONF, *(Path("/proc/sys/net") / key for key in ("ipv4/tcp_rmem", "ipv4/tcp_wmem", "ipv4/tcp_congestion_control",
                                                           "ipv4/tcp_mtu_probing", "core/rmem_max", "core/wmem_max"))]
    before = {p: p.read_bytes() for p in paths if p.exists()}
    pid = state("ocserv", "MainPID")
    for module in ("ocserv", "transport"):
        if module == "transport":
            run("bash", "install.sh", "authorize-tuner", "--allow-tuner", "--dedicated-host")
            wait(lambda: 'value="transport"' in request("/nodes"))
        task = post("preview_tuner", module=module, **inputs)
        wait(lambda: 'id="plan-1"' in request("/nodes"))
        query = "SELECT tuner_report FROM commands WHERE id=?"
        report = sql("bootstrap", query, task)
        assert report == sql("agent", query, task)
        data = json.loads(report[0][0])
        assert data["Recovery"] and data["Items"] and 0 <= data["Peak"] <= data["Budget"]
        assert all(item["Key"].startswith("net.") == (module == "transport") for item in data["Items"])
        assert state("ocserv", "MainPID") == pid and all(p.read_bytes() == value for p, value in before.items())

    stage("bootstrap-cleanup")
    service("stop", "ocserv")
    service("disable", "ocserv")
    assert state("ocserv", "ActiveState") == "inactive" and state("ocserv", "UnitFileState") == "disabled"
    CONF.write_bytes(factory)
    if original.strip() != "1":
        forward.write_text(original)


def install(old, current):
    stage("install")
    for pkg in (AGENT, SERVER):
        run(*install_cmd(pkg, old))
        assert installed(pkg, old) and state(pkg, "ActiveState") == "inactive"
        assert state(pkg, "UnitFileState") == "disabled"
        assert os.path.realpath(BIN) == (AGENT_BIN if pkg == AGENT else SERVER_BIN)
    check_container_sudo()
    service("enable", SERVER)
    password_session(f"runuser -u {SERVER} -- {BIN} admin reset-password", timeout=90)
    service("start", SERVER)
    token = node_token({"csrf": login(), "action": "create", "name": "pilot"})
    CONFIG.write_text(json.dumps(dict(json.loads(CONFIG.read_text()), server=BASE, token=token)))
    CONF.write_text(CONF.read_text() + HOOK)
    run("ocserv", "--test-config", "--config", CONF)
    service("start", "ocserv")
    service("start", AGENT)
    wait(lambda: sql("server", "SELECT epoch_id FROM node_epochs WHERE state='current'"))
    for pkg in (SERVER, AGENT):
        pid = state(pkg, "MainPID")
        rejected(install_cmd(pkg, current, old == current), "systemctl stop " + pkg)
        assert pid != "0" and state(pkg, "MainPID") == pid and installed(pkg, old)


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
    pending = """SELECT 1 FROM sessions WHERE ended_at IS NULL
                 UNION ALL SELECT 1 FROM traffic_hourly WHERE revision != acked_revision
                 UNION ALL SELECT 1 FROM session_audits LIMIT 1"""
    if list(SPOOL.iterdir()) or sql("agent", pending):
        return False
    s = snapshot()
    if s["pending"] or any(h[-1] != h[-2] for h in s["hours"]):
        return False
    assert [h[:-1] for h in s["hours"]] == [h[2:] for h in s["center"]]
    assert sql("agent", "SELECT session_id FROM sessions WHERE event_id IS NOT NULL ORDER BY 1") == [
        [a[2]] for a in s["audits"]
    ]
    return True


def wait_sync(phase):
    started = time.monotonic()
    wait(synced, 150)
    print(f"sync-{phase}: {time.monotonic() - started:.2f}s", flush=True)


def lifecycle(action, current):
    stage(action)
    service("stop", AGENT, SERVER)
    before = snapshot()
    assert before["hours"] and before["center"] and before["audits"]
    if action != "reinstall":
        service("start", "nginx")
        assert any(h[-2] > h[-1] for h in before["hours"]) and before["pending"]
    else:
        assert synced() and not list(SPOOL.iterdir())
        service("stop", "ocserv")
        CONF.write_text(CONF.read_text().replace(HOOK, ""))
        rejected([*REMOVE, AGENT], "HOOK_DETACHED=yes")
        run("env", "HOOK_DETACHED=yes", *REMOVE, AGENT)
        assert os.path.realpath(BIN) == SERVER_BIN and not Path("/etc/ocservpilot/disconnect-hook").exists()
        assert not Path("/etc/sudoers.d/ocservpilot").exists()
        run(*REMOVE, SERVER)
        assert not Path("/run/ocservpilot-server-upgrade.sock").exists()
        assert not os.path.lexists(BIN) and SPOOL.exists() and snapshot() == before
    for pkg in (SERVER, AGENT):
        run(*install_cmd(pkg, current, action == "same-version"))
        assert installed(pkg, current) and state(pkg, "ActiveState") == "inactive"
        enabled = pkg == SERVER and action != "reinstall"
        assert state(pkg, "UnitFileState") == ("enabled" if enabled else "disabled")
        if pkg == SERVER:
            service("start", SERVER)
            assert "[通过] 服务账户可读取配置和数据库" in run(BIN, "doctor", "server", timeout=25)
            login()
        elif action == "reinstall":
            CONF.write_text(CONF.read_text() + HOOK)
            service("start", "ocserv")
    assert os.path.realpath(BIN) == SERVER_BIN
    assert before == snapshot()
    started = int(time.time())
    service("start", AGENT)
    wait(lambda: sql("server", "SELECT 1 FROM nodes WHERE last_heartbeat>=?", started))


def directives(path):
    # 保留指令边界和 #include，只忽略排版差异。
    return [line.split() for line in Path(path).read_text().splitlines() if line.strip()]


def check_journal(logs, pids, control):
    seen = False
    for line in logs.splitlines():
        row = json.loads(line)
        pid = row["_PID"]
        assert isinstance(pid, str) and pid
        if pid != control and pid not in pids:
            continue
        message = row["MESSAGE"]
        if isinstance(message, list):
            message = bytes(message).decode()
        assert isinstance(message, str) and message.strip()
        if pid in pids:
            assert "COMMAND=" not in message and "(sudo:session)" not in message
            continue
        prefix, *fields = message.split(";")
        reason = prefix.partition(":")[2].strip()
        fields = [field.strip() for field in fields]
        if reason and "USER=ocservpilot" in fields and "COMMAND=/usr/bin/true" in fields:
            seen = True
    assert seen


def test_journal():
    def entry(pid, message):
        return json.dumps({"_PID": pid, "MESSAGE": message}) + "\n"

    control = "ocservpilot : command not allowed ; PWD=/ ; USER=ocservpilot ; COMMAND=/usr/bin/true"
    localized = control.replace("command not allowed", "拒绝执行")
    check_journal(entry("42", list(localized.encode())), {"41"}, "42")
    valid = entry("42", control)
    check_journal(valid + entry("43", "COMMAND=other"), {"41"}, "42")
    for logs in (
        "", entry("43", control), valid.replace("USER=ocservpilot", "USER=root"),
        valid.replace("command not allowed", ""), valid.replace("true", "true extra"),
        valid + entry("41", "pam_unix(sudo:session)"), valid + entry("41", "COMMAND=collect"),
    ):
        try:
            check_journal(logs, {"41"}, "42")
        except AssertionError:
            continue
        raise AssertionError("漏报 sudo 日志或拒绝对照异常")


def sudo_journal():
    stage("sudo-journal")
    test_journal()
    account = pwd.getpwnam(ACCOUNT)

    def probe(args, data, expected):
        # 直接切换凭据，取得 sudo 自身的 PID。
        with sp.Popen(
            ["/usr/bin/sudo", "-n", *args], cwd="/", user=account.pw_uid, group=account.pw_gid,
            extra_groups=os.getgrouplist(ACCOUNT, account.pw_gid),
            env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"},
            stdin=sp.PIPE, stdout=sp.DEVNULL, stderr=sp.DEVNULL,
        ) as proc:
            try:
                proc.communicate(data, timeout=7)
            except sp.TimeoutExpired:
                proc.kill()
                raise
            assert proc.returncode == expected
            return str(proc.pid)

    start = int(time.time())
    collect = [AGENT_BIN, "privileged", "collect"]
    pids = {probe(collect, action, 0) for action in (b"users", b"status", b"bans")}
    assert len(pids) == 3
    probe(["/usr/bin/true"], b"", 1)
    control = probe(["-u", ACCOUNT, "/usr/bin/true"], b"", 1)
    run("journalctl", "--sync")
    logs = run("journalctl", "-q", "--no-pager", "-t", "sudo", "-o", "json",
               "--since", f"@{start}", "--until", f"@{int(time.time()) + 1}")
    check_journal(logs, pids, control)
    # 拒绝对照会留下带服务组 GID 的 sudo 时间戳，避免重装复用 GID 时误判为外部文件。
    run("runuser", "-u", ACCOUNT, "--", "/usr/bin/sudo", "-K")


def upgrade_lock():
    # 与 install.sh 普通卸载相同的目录锁。过期参数保证缺锁时也不会下载或停服。
    lock = os.open(CONFIG.parent, os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        rejected(["/usr/share/ocservpilot-agent/upgrade-agent", "bc42b574-9bc4-468a-b709-1908b0baca16",
                  "0.0.0", "1"], "Agent 安装目录已锁定")
    finally:
        os.close(lock)


def permissions():
    stage("permissions")
    upgrade_lock()
    # 同版本必须在下载、停服前拒绝。通过真实服务账户触发 socket 激活。
    endpoint = "/run/ocservpilot-server-upgrade.sock"
    assert run("stat", "-c", "%U:%G:%a", endpoint) == f"root:{SERVER}:660"
    assert state(SERVER, "NoNewPrivileges") == "yes"
    pid = state(SERVER, "MainPID")
    _, version = Path("versions").read_text().split()
    assert installed(SERVER, version)
    request = f"bc42b574-9bc4-468a-b709-1908b0baca16 {version}"
    client = """import socket, sys
with socket.socket(socket.AF_UNIX) as sock:
    sock.settimeout(8)
    sock.connect(sys.argv[1])
    sock.sendall(sys.stdin.buffer.read())
    print(sock.makefile().readline().strip())"""
    assert run("runuser", "-u", SERVER, "--", "python3", "-c", client, endpoint, data=request + "\n") == "accepted"
    result = Path("/run/ocservpilot-server-upgrade.result")
    wait(lambda: result.read_text() == request + " failed\n", 15)
    assert state(SERVER, "MainPID") == pid
    for role, account in [("agent", ACCOUNT), ("server", SERVER)]:
        path = dbpath(role)
        for f in [path.parent, path, Path(str(path) + "-wal"), Path(str(path) + "-shm")]:
            assert f.owner() == f.group() == account
            assert f.stat().st_mode & 0o777 == (0o700 if f == path.parent else 0o600)
        assert run("stat", "-c", "%U:%G:%a", f"/etc/ocservpilot/{role}.json") == f"root:{account}:640"
        assert run("systemctl", "show", "-p", "User", "--value", "ocservpilot-" + role) == account
    assert run("stat", "-c", "%U:%G:%a", SPOOL) == "root:ocservpilot:770"
    assert directives("/etc/sudoers.d/ocservpilot") == directives("sudoers")
    assert directives("/etc/ocservpilot/disconnect-hook") == directives("disconnect-hook")
    run("visudo", "-cf", "/etc/sudoers.d/ocservpilot")
    policy = run("env", "LC_ALL=C", "sudo", "-ll", "-U", ACCOUNT)
    commands = [
        line.strip()
        for block in policy.split("Sudoers entry:")[1:]
        for line in block.split("Commands:")[-1].splitlines()
        if line.strip()
    ]
    assert sorted(commands) == [AGENT_BIN + " privileged " + action for action in ("collect", "execute", "upgrade")]
    denied = sp.run(
        ["sudo", "-l", "-U", SERVER],
        check=False,
        env=dict(os.environ, LC_ALL="C"),
        capture_output=True,
        text=True,
        timeout=10,
    )
    assert f"User {SERVER} is not allowed to run sudo on " in denied.stdout + denied.stderr
    doctor = run(BIN, "doctor", "agent", timeout=25)
    assert "未验证" not in doctor and "TUN 计数可读" in doctor and "HTTPS 认证通过" in doctor
    assert "[跳过]" not in doctor and "[通过] sudoers 语法及必要授权正常" in doctor
    collect = [AGENT_BIN, "privileged", "collect"]
    upgrade = [AGENT_BIN, "privileged", "upgrade"]
    for args in [collect, [*collect, "extra"], upgrade, [*upgrade, "extra"], ["/usr/bin/occtl", "show", "users"]]:
        proc = sp.run(
            ["runuser", "-u", ACCOUNT, "--", "sudo", "-n", *args],
            input="bad\n" if args == collect else "users\n",
            capture_output=True, text=True, timeout=10, cwd="/",
        )
        assert proc.returncode == 1
        if args == collect:
            assert "采集动作无效" in proc.stderr
        if args == upgrade:
            assert "升级请求无效" in proc.stderr


def occtl(*query):
    return json.loads(run("occtl", "--json", "show", *query))


def connect(port=443):
    assert not occtl("users")
    started = int(time.time())
    if RPM:
        # EL 的 SELinux 拒绝 ip 重挂 /sys。由 systemd 加入命名空间，客户端只读密码管道。
        options = ["-p", "NetworkNamespacePath=/run/netns/client"]
        launch = 'cat vpn-password | openconnect --user="$(cat username)"'
        ca = "/etc/pki/ca-trust/source/anchors/pilot.crt"
    else:
        options = []
        launch = 'exec ip netns exec client openconnect --user="$(cat username)" <vpn-password'
        ca = "/root/ca.crt"
    run(
        "systemd-run",
        "--collect",
        "--unit=client",
        "--working-directory=/root",
        *options,
        "bash",
        "-c",
        f"{launch} --no-proxy --no-dtls --disable-ipv6 "
        f"--non-inter --passwd-on-stdin --cafile={ca} --no-system-trust "
        f"--interface=tun0 --script=/usr/local/bin/pilot-tunnel 192.0.2.1:{port}",
    )
    try:
        wait(lambda: "dev tun0" in run("ip", "-n", "client", "route", "show", "198.51.100.0/24"), interval=0.2)
    except TimeoutError:
        # 只报告固定阶段名，不能把包含用户名或 Cookie 的原始日志送到 CI。
        log = run("journalctl", "-q", "-u", "client", "--since", f"@{started}", "-o", "cat").lower()
        for marker, label in [("connected to", "connected"), ("ssl negotiation", "tls"),
                              ("certificate verify failed", "certificate"), ("login failed", "auth"),
                              ("got connect response", "response"), ("cstp connected", "cstp"),
                              ("permission denied", "denied"), ("failed to execute", "exec"),
                              ("unknown option", "option"), ("script returned", "script")]:
            if marker in log:
                stage("client-" + label)
        raise
    (row,) = occtl("users")
    user = Path("username").read_text().strip()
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


def traffic(conn, send):
    # Acknowledgements go the other way. Verify the payload on the receiving side.
    payload = b"pilot-01" * 65536
    conn.settimeout(60)
    if send:
        conn.sendall(payload)
    else:
        with conn.makefile("rb") as stream:
            assert stream.read() == payload


def transfer(direction):
    # Rocky 10 的 cockpit.socket 已监听 9090。先绑定空闲端口，再启动隧道客户端。
    with socket.create_server(("198.51.100.1", 0)) as listener:
        listener.settimeout(60)
        port = str(listener.getsockname()[1])
        with sp.Popen([*NS, "python3", "guest.py", "client", direction, port]) as proc:
            conn, (addr, _) = listener.accept()
            with conn:
                assert addr.startswith("10.77.0.")
                traffic(conn, direction == "down")
            assert proc.wait(65) == 0


def sample(direction):
    stage("traffic-" + direction)
    before = totals()
    row = connect()
    user = row["Username"]
    pid = row["ID"]
    idx, rx, tx = tun(row)
    transfer(direction)
    index, up, down = tun(row)
    assert index == idx > 0
    delta = [up - rx, down - tx]
    primary = 1 if direction == "down" else 0
    assert delta[primary] >= 524288 and delta[primary] > 4 * delta[1 - primary]
    query = ("SELECT counted_up,counted_down FROM sessions WHERE pid=? AND ifindex=? "
             "AND ended_at IS NULL AND last_up>=? AND last_down>=?")
    try:
        wait(lambda: sql("agent", query, pid, idx, up, down))
    except TimeoutError:
        # 只输出固定分类，禁止将用户列表、sudo 原文或服务日志发往 CI。
        rows = sql("agent", "SELECT ifindex,ended_at FROM sessions WHERE pid=?", pid)
        if not rows:
            stage("sample-no-session")
        elif any(index == idx and end is None for index, end in rows):
            stage("sample-counter-lag")
        else:
            stage("sample-session-changed")
        probe = sp.run(["runuser", "-u", ACCOUNT, "--", "sudo", "-n", AGENT_BIN, "privileged", "collect"],
                       input="users", capture_output=True, text=True, timeout=10, cwd="/")
        if probe.returncode:
            stage("sample-collect-failed")
        elif any(item["ID"] == pid for item in json.loads(probe.stdout)):
            stage("sample-collect-ok")
        else:
            stage("sample-collect-missing")
        logs = run("journalctl", "-b", "-q", "-u", AGENT, "-o", "cat", "-n", "50")
        errors = (logs + "\n" + probe.stderr).lower()
        for marker, label in [("接口计数读取失败", "sysfs"), ("exit status", "exit"),
                              ("sqlite_", "sqlite"), ("permission denied", "denied"),
                              ("operation not permitted", "not-permitted"), ("audit", "audit"),
                              ("pam_", "pam"), ("password is required", "sudo-password"),
                              ("用户列表无效", "invalid"), ("deadline exceeded", "deadline")]:
            if marker in errors:
                stage("sample-" + label)
        raise
    # Keep the audit local until its counters have been checked.
    service("stop", "nginx", AGENT)
    (counted,) = sql("agent", query, pid, idx, up, down)
    service("stop", "client")
    (path,) = wait(lambda: list(SPOOL.glob("*.json")), interval=0.1)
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
    assert final[primary] >= 524288
    service("start", AGENT)
    wait(lambda: not path.exists(), interval=0.1)
    (audit,) = sql(
        "agent",
        "SELECT reason,final_up,final_down,diff_up,diff_down,mismatch FROM session_audits JOIN sessions USING(session_id) WHERE event_id=?",
        event["event_id"],
    )
    diff = [f - c for f, c in zip(final, counted)]
    exceeded = [d < -max(4096, c // 100) for d, c in zip(diff, counted)]
    assert audit == ["disconnect", *final, *diff, 0] and not any(exceeded)
    credited = [a - b for a, b in zip(totals(), before)]
    assert credited == [max(c, f) for c, f in zip(counted, final)]
    assert not occtl("users")


def transfer_both(row):
    transfer("up")
    transfer("down")
    query = ("SELECT session_id FROM sessions WHERE pid=? AND username=? AND started_at=? "
             "AND ended_at IS NULL AND counted_up>=524288 AND counted_down>=524288")
    ((session,),) = wait(lambda: sql("agent", query, row["ID"], row["Username"], row["raw_connected_at"]))
    return session


def disconnect():
    stage("doctor")
    rejected(["runuser", "-u", ACCOUNT, "--", BIN, "doctor", "agent"], "[失败] 请由本机管理员以 root 运行 doctor")
    assert not occtl("users")
    doctor = run(BIN, "doctor", "agent", timeout=25)
    assert "[跳过] 无在线连接，跳过 TUN 检查" in doctor and "[通过] HTTPS 认证通过" in doctor
    row = connect()
    permissions()
    sudo_journal()
    stage("disconnect")
    before = totals()
    session = transfer_both(row)

    def form():
        for block in re.findall(r'<form action="/operations".*?</form>', request("/online"), re.DOTALL):
            values = dict(re.findall(r'name="(\w+)" value="([^"]+)"', block))
            if values.get("session") == session and 'name="action" value="disconnect"' in block:
                return dict(values, action="disconnect")

    data = wait(form, 150)
    start = int(time.time())
    request("/operations", data)
    wait(lambda: sql("server", "SELECT sent,result FROM commands WHERE result IS NOT NULL") == [[1, "success"]])
    command = "COMMAND=" + AGENT_BIN + " privileged execute"
    run("journalctl", "--sync")
    assert run("journalctl", "-q", "-t", "sudo", "-o", "cat", "--since", f"@{start}").count(command) == 1
    wait(lambda: not occtl("users"))
    wait(lambda: sql("agent", "SELECT event_id FROM sessions WHERE session_id=? AND event_id IS NOT NULL", session))
    wait_sync("disconnect")
    assert all(end - start >= 524288 for start, end in zip(before, totals()))


def credentials():
    stage("credentials")
    token = json.loads(CONFIG.read_text())["token"]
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
                token,
                Path("password").read_text().strip(),
                Path("vpn-password").read_text().strip(),
            )
        )
    assert sql("server", "SELECT lower(hex(token_hash)) FROM nodes") == [
        [hashlib.sha256(token.encode()).hexdigest()]
    ]


def purge():
    stage("purge")
    service("stop", "ocserv")
    if RPM:
        run(*REMOVE, SERVER)
        assert dbpath("server").exists() and os.path.realpath(BIN) == AGENT_BIN
        CONFIG.with_name("server.json").unlink()
        shutil.rmtree(dbpath("server").parent)
    else:
        run(*APT, "purge", SERVER)
    assert not dbpath("server").parent.exists() and not Path("/etc/ocservpilot/server.json").exists()
    assert os.path.realpath(BIN) == AGENT_BIN and dbpath("agent").exists()
    assert state(AGENT, "ActiveState") == "active"
    direct = "disconnect-script = /etc/ocservpilot/disconnect-hook\n"
    CONF.write_text(CONF.read_text().replace(HOOK, direct))
    rejected(["env", "HOOK_DETACHED=yes", *REMOVE, AGENT], "请先解除 Hook")
    CONF.write_text(CONF.read_text().replace(direct, ""))
    run("env", "HOOK_DETACHED=yes", *REMOVE, AGENT)
    assert CONFIG.exists() and SPOOL.exists() and not os.path.lexists(BIN)
    if RPM:
        assert "Agent 已清除，专属账户和组已移除" in run(*PURGE_AGENT, data="PURGE\n")
        # 与 DEB purge 后一致：模拟已有的手工账户，下一次安装不得接管。
        run("useradd", "-r", "-U", "-M", "-d", "/nonexistent", "-s", "/usr/sbin/nologin", ACCOUNT)
    else:
        run(*APT, "purge", AGENT)
    assert not CONFIG.exists() and not SPOOL.exists() and not dbpath("agent").parent.exists()


def installer(current):
    stage("install-server")
    # Exercise sudo with piped stdin and a controlling PTY, as in an SSH session.
    options = f" --version {current}" if "-rc." in current else ""
    command = f"curl -fsSL https://github.com/install.sh | sudo -n bash -s -- server --skip-caddy{options}"
    pending = Path("/etc/ocservpilot/.server-installing")
    failed = password_session(command, installer=True, mismatch=True)
    assert failed.index("已完成 ocservpilot-server 安装") < failed.index("正在打开中心数据库")
    assert failed.index("正在打开中心数据库") < failed.index("中心数据库已就绪") < failed.index("管理员新密码：")
    assert "管理员初始化失败" in failed and not sql("server", "SELECT id FROM admins")
    assert installed(SERVER, current) and state(SERVER, "ActiveState") == "inactive"
    assert pending.is_dir()
    rejected(["setsid", "bash", "install.sh", "server", "--skip-caddy", "--version", current], "初始化管理员需要交互终端")
    assert pending.is_dir()
    output = password_session(command, installer=True)
    assert not pending.exists()
    assert output.index("再次输入：") < output.index("管理员密码已保存") < output.index("正在启动 ocservpilot-server")
    pid = state(SERVER, "MainPID")
    run("bash", "-s", "--", "server", "--skip-caddy", "--version", current, data=Path("install.sh").read_text())
    assert state(SERVER, "MainPID") == pid
    token = node_token({"csrf": login(), "action": "create", "name": "pilot"})

    assert f'data-version="{current}"' in request("/nodes")

    def agent(flag, secret):
        args = f"set -- agent --version {current} --server {BASE} --node-id 1 {flag} {secret}\n"
        output = run("bash", data=args + Path("install.sh").read_text(), timeout=180)
        assert "unsandboxed" not in output
        assert run("stat", "-c", "%U:%G:%a", CONFIG) == "root:ocservpilot:640"

    stage("install-agent")
    service("start", "ocserv")
    original = CONF.read_text()
    agent("--token", token)
    assert CONF.read_text() == original + "\ndisconnect-script = /etc/ocservpilot/disconnect-hook\n"
    for pkg in (SERVER, AGENT):
        assert installed(pkg, current) and state(pkg, "UnitFileState") == "enabled"
        assert state(pkg, "ActiveState") == "active"
    heartbeat = "SELECT last_heartbeat FROM nodes WHERE id=1 AND last_heartbeat IS NOT NULL"
    wait(lambda: sql("server", heartbeat))
    before = snapshot()
    config = json.loads(CONFIG.read_text())
    assert config["token"] == token

    stage("rotate-token")
    new = node_token({"csrf": csrf(request("/nodes")), "action": "rotate", "id": "1"})
    assert new != token
    ((last,),) = sql("server", heartbeat)
    pid = state(AGENT, "MainPID")
    agent("--token", new)
    assert state(AGENT, "MainPID") == pid and snapshot() == before
    agent("--update-token", new)
    assert state(AGENT, "MainPID") not in ("0", pid)
    assert json.loads(CONFIG.read_text()) == dict(config, token=new)
    wait(lambda: sql("server", heartbeat + " AND last_heartbeat > ?", last))
    after = snapshot()
    assert after["epoch"] == before["epoch"] and after["files"] == before["files"]

    stage("uninstall-agent")
    uninstall = ["bash", "install.sh", "uninstall", "agent"]
    manifest = CONFIG.with_name(".agent-install.json")
    files = [Path(name) for name in json.loads(manifest.read_text())["files"]]
    assert len(files) == 2 and all(path.exists() for path in files)
    assert new not in manifest.read_text() and token not in manifest.read_text()
    rejected(["setsid", *uninstall, "--purge"], "永久清除需要交互终端")
    cancel = sp.run(PURGE_AGENT, input="NO\n", capture_output=True, text=True, timeout=20)
    assert cancel.returncode and "已取消" in cancel.stdout
    assert state(AGENT, "ActiveState") == "active" and snapshot() == after

    # 冻结采样，确认已在线的连接在重载后断开时不再调用旧入口。
    service("stop", AGENT)
    row = connect()
    CONF.write_text(CONF.read_text() + "# local edit\n")
    server_pid = state(SERVER, "MainPID")
    run(*uninstall)
    run(*uninstall)
    assert CONF.read_text() == original + "\n# local edit\n"
    assert snapshot() == after and occtl("users")[0]["ID"] == row["ID"]
    hook = CONFIG.with_name("disconnect-hook")
    assert not hook.exists() and not Path("/etc/sudoers.d/ocservpilot").exists()
    hook.write_text("#!/bin/sh\ntouch /run/stale-hook\n")
    hook.chmod(0o755)
    service("stop", "client")
    wait(lambda: not occtl("users"))
    time.sleep(1)
    assert not Path("/run/stale-hook").exists()
    hook.unlink()

    event = SPOOL / "pending.tmp"
    event.touch()
    blocked = sp.run(PURGE_AGENT, input="PURGE\n", capture_output=True, text=True, timeout=30)
    assert blocked.returncode and "拒绝永久清除" in blocked.stdout and event.exists()
    event.unlink()
    output = run(*PURGE_AGENT, data="PURGE\n")
    assert "Agent 已清除，服务账户或组未完全清理" in output
    assert not manifest.exists() and not any(path.exists() for path in files)
    assert not CONFIG.exists() and not dbpath("agent").parent.exists() and not SPOOL.exists()
    # 本次安装复用的账户不能删除。
    pwd.getpwnam(ACCOUNT)
    run("userdel", ACCOUNT)
    if sp.run(["getent", "group", ACCOUNT], capture_output=True, timeout=5).returncode == 0:
        run("groupdel", ACCOUNT)
    agent("--token", new)
    output = run(*PURGE_AGENT, data="PURGE\n", timeout=180)
    assert "Agent 已清除，专属账户和组已移除" in output
    assert sp.run(["getent", "passwd", ACCOUNT], capture_output=True, timeout=5).returncode == 2
    assert sp.run(["getent", "group", ACCOUNT], capture_output=True, timeout=5).returncode == 2
    assert state(SERVER, "MainPID") == server_pid and os.path.realpath(BIN) == SERVER_BIN
    assert sql("server", "SELECT epoch_id FROM node_epochs WHERE state='current'") == after["epoch"]


def caddy():
    stage("caddy")
    # 释放 80/443，使用 EPEL 的真实服务和本地 CA，避免请求公网证书。
    service("stop", "nginx", "ocserv")
    config = Path("/etc/caddy/Caddyfile")
    config.write_text("{\n    local_certs\n}\nhttp://127.0.0.1:8008 {\n    respond original\n}\n")
    service("start", "caddy")
    for _ in range(2):
        run("bash", "install.sh", "server", "--domain", "pilot.test")
        assert config.read_text().count("# OcservPilot") == 1
        assert run("curl", "-fsS", "http://127.0.0.1:8008/") == "original"
    home = Path(pwd.getpwnam("caddy").pw_dir)
    ca = wait(lambda: next(home.glob("**/authorities/local/root.crt"), None))
    page = run("curl", "-fsS", "--retry", "5", "--retry-all-errors", "--cacert", ca,
               "--resolve", "pilot.test:443:127.0.0.1", "https://pilot.test/login")
    assert csrf(page)


def exercise(old, current):
    install(old, current)
    time.sleep(2)
    sample("up")
    service("start", "nginx")
    wait_sync("upload")
    sample("down")
    lifecycle("same-version" if old == current else "upgrade", current)
    wait_sync("lifecycle")
    lifecycle("reinstall", current)
    disconnect()
    credentials()


def acceptance(action):
    old, current = Path("versions").read_text().split()
    checkpoint = Path("reboot.sha256")
    if action == "resume":
        stage("recovery")
        for pkg in (SERVER, AGENT):
            assert state(pkg, "ActiveState") == "active" and state(pkg, "UnitFileState") == "enabled"
        assert state("ocserv", "ActiveState") == "inactive" and state("ocserv", "UnitFileState") == "disabled"
        service("start", "ocserv")
        ((last,),) = sql("server", "SELECT last_heartbeat FROM nodes WHERE id=1")
        wait(lambda: sql("server", "SELECT 1 FROM nodes WHERE id=1 AND last_heartbeat > ?", last))
        assert hashlib.sha256(repr(snapshot()).encode()).hexdigest() == checkpoint.read_text()
        credentials()
    else:
        exercise(old, current)
        if action == "before-reboot":
            service("enable", SERVER, AGENT, "nginx")
            checkpoint.write_text(hashlib.sha256(repr(snapshot()).encode()).hexdigest())
            return
    purge()
    installer(current)
    if RPM:
        caddy()
    stage("complete")


if __name__ == "__main__":
    if not __debug__ or Path.cwd() != Path("/root"):
        sys.exit(2)
    os.umask(0o077)
    action = sys.argv[1]
    if action == "client":
        with socket.create_connection(("198.51.100.1", int(sys.argv[3])), timeout=60) as conn:
            traffic(conn, sys.argv[2] == "up")
    elif action in ("run", "before-reboot", "resume"):
        try:
            acceptance(action)
        except Exception as exc:
            lines = [f.lineno for f in traceback.extract_tb(exc.__traceback__) if f.filename.endswith("guest.py")]
            sys.exit(f"{type(exc).__name__} guest.py:{lines}")
    else:
        sys.exit(2)
