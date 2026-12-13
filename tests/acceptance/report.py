"""Only derived evidence goes into results. Never publish subprocess output."""

import hashlib
import json
import os
import re
import subprocess as sp
import sys
import tempfile
import time
import xml.etree.ElementTree as ET
from pathlib import Path

HERE = Path(__file__).resolve().parent
IMAGES = {
    (d, a): (target, sha, url)
    for d, a, target, sha, url in (line.split() for line in (HERE / "images").read_text().splitlines())
}
MATRIX = [(d, a) for d in ("bookworm", "trixie", "jammy", "noble") for a in ("amd64", "arm64")]
TESTS = {
    "agent/TestAcceptanceTraffic",
    "agent/TestAcceptanceCommands",
    "server/TestAcceptanceViews",
    "server/TestAcceptanceTargets",
    "ocserv/TestAcceptanceTarget",
}
CHECKS = [
    "install",
    "upgrade",
    "reinstall",
    "hook-failure",
    "permissions",
    "recovery",
    "traffic",
    "operations",
    "fixture",
    "rotation",
]
UI = ["login", "overview", "refresh", "online", "traffic", "audits", "operations", "nodes", "rotate"]
SHOTS = {name + ".png" for name in UI if name not in ("login", "refresh", "rotate")}
VERSION = r"(\d+\.\d+\.\d+)(?:-([1-9]\d*))?"


def lock():
    def api(path):
        return json.loads(sp.check_output(["gh", "api", "repos/GentleKingson/" + path]))

    tag = os.getenv("VERSION", "")
    if tag and not re.fullmatch(VERSION, tag):
        sys.exit("ocserv_version 格式错误")
    release = api("ocserv-pkg/releases/" + ("tags/" + tag if tag else "latest"))
    assert not release["draft"] and not release["prerelease"] and re.fullmatch(VERSION, release["tag_name"])
    head = os.environ["GITHUB_SHA"]
    candidates = [
        r["tag_name"] for r in api("ocserv-pilot/releases?per_page=100") if not r["draft"] and not r["prerelease"]
    ]
    if not candidates:
        candidates.append("65f14ddba35603ea152fe5da77c2c8a2e37472e4")
    baseline = head
    for ref in candidates:
        rev = sp.run(
            ["git", "rev-parse", "--verify", "--quiet", "--end-of-options", ref + "^{commit}"],
            check=False,
            capture_output=True,
            text=True,
        )
        sha = rev.stdout.strip()
        if rev.returncode or sha == head or sp.call(["git", "merge-base", "--is-ancestor", sha, head]):
            continue
        if all(
            not sp.call(["git", "cat-file", "-e", sha + ":deploy/" + script])
            for script in ("install.sh", "package.sh")
        ):
            baseline = sha
            break
    print(
        "lock="
        + json.dumps({"head": head, "baseline": baseline, "ocserv": release["tag_name"]}, separators=(",", ":"))
    )


def controlled(lines):
    tests = {}
    for line in lines:
        row = json.loads(line)
        name = row.get("Package", "").split("/")[-1] + "/" + row.get("Test", "")
        if name in TESTS and row["Action"] in ("fail", "pass", "skip"):
            tests[name] = {"action": row["Action"], "seconds": row["Elapsed"]}
    return tests


def validate(directory, report):
    d, a = report["dist"], report["arch"]
    meta = report["lock"]
    assert meta["head"] != meta["baseline"] and report["stage"] == "complete"
    target, digest, url = IMAGES[d, a]
    base, rev = re.fullmatch(VERSION, meta["ocserv"]).groups()
    vm = report["vm"]
    assert vm["package"] == f"{base}-{rev or 1}~{target}" and re.fullmatch("[a-f0-9]{64}", vm["sha256"])
    assert vm["image"] == digest and vm["url"] == url and vm["accel"] == ("kvm" if a == "amd64" else "tcg")
    assert set(report["controlled"]) == TESTS and all(
        t["action"] == "pass" for t in report["controlled"].values()
    )
    g = report["guest"]
    assert g["stage"] == "complete" and g["checks"] == dict.fromkeys(CHECKS, "PASS") and "error" not in g
    v = g["versions"]
    assert (v["os"], v["arch"], v["kernel"]) == (d, a, "x86_64" if a == "amd64" else "aarch64")
    assert all(v[key] for key in ("ocserv", "occtl", "openconnect", "sudo"))
    for key in ("upgrade", "reinstall"):
        before, after = g[key]
        assert before == after and before["hours"] and before["center"] and before["audits"] > 0
        assert before["configsEqual"] and before["databaseEqual"] and before["epoch"] == "epoch-1"
        assert (before["pending"] > 0) == (key == "upgrade")
        assert any(row[-2] > row[-1] for row in before["hours"]) == (key == "upgrade")
    recovery = g["recovery"]
    assert recovery["pending"] == 4 and any(row[-2] > row[-1] for row in recovery["before"])
    assert (
        [row[:-1] for row in recovery["before"]] == recovery["center"] == [row[:-1] for row in recovery["after"]]
    )
    assert all(row[-2] == row[-1] for row in recovery["after"])
    assert (
        g["hook"]["exit"] == 0 and 0 < g["hook"]["seconds"] < 2 and g["hook"]["error"] == "read-only file system"
    )
    p = g["permissions"]
    assert len(p["silent"]) == 3 and set(p["denied"]) == {"stdin", "extra", "occtl", "true"} and len(p["doctor"]) == 2
    assert len({*p["silent"], *p["denied"].values(), p["control"]}) == 8
    assert p["excerpt"] == "COMMAND=/usr/bin/true"
    for role, owner in [("agent", "ocservpilot"), ("server", "ocservpilot-server")]:
        for suffix in ("", ".db", ".db-wal", ".db-shm"):
            assert p["modes"][role + suffix] == f"{owner}:{owner}:{'600' if suffix else '700'}"
    assert [o["action"] for o in g["operations"]] == ["reload", "disconnect", "user", "unban"]
    assert all(
        o["result"] == "success" and o["log"].endswith(" privileged execute") and o["pid"]
        for o in g["operations"]
    )
    assert [(s["mode"], s["kind"]) for s in g["samples"]] == [("baseline", "up"), ("baseline", "short")] + [
        (m, k) for m in ("off", "on") for k in ("up", "down", "short", "reconnect")
    ]
    for s in g["samples"]:
        assert s["compression"] in (("lzs", "oc-lz4") if s["mode"] == "on" else ("off",))
        evidence = s["negotiation"]
        assert evidence["client"] == evidence["server"] == s["compression"]
        if evidence["occtl"] == "missing":
            assert s["fields"]["CSTP compression"] == "missing"
        else:
            assert s["mode"] == "on" and evidence["occtl"] == s["compression"] and s["fields"]["CSTP compression"] == "str"
        assert abs(s["skew"]) <= 2 and s["fields"]["ID"] == "int" and s["hook"] == "root:ocservpilot:640"
        assert s["ifindex"] > 0 and s["duration"] >= 0 and s["nativeCounters"] == "decimal strings"
        assert s["reason"] == ("short" if s["kind"] == "short" else "disconnect")
        primary = 1 if s["kind"] in ("down", "reconnect") else 0
        assert s["delta"][primary] >= 524288 and s["delta"][primary] > 4 * s["delta"][1 - primary]
        assert s["final"][primary] >= (1 if primary and s["mode"] == "on" else 524288)
        assert len(s["tun"]) == 2 and (
            s["counted"] == [0, 0] if s["kind"] == "short" else s["counted"][primary] >= s["tun"][primary]
        )
        assert len(s["counted"]) == len(s["final"]) == 2
        assert s["credited"] == [max(f, c) for f, c in zip(s["final"], s["counted"])]
        diff = [f - c for f, c in zip(s["final"], s["counted"])]
        assert diff == s["diff"] and list(map(abs, diff)) == s["absolute"]
        assert s["ratio"] == [n / c if c else None for n, c in zip(diff, s["counted"])]
        bad = [n < -max(4096, c // 100) for n, c in zip(diff, s["counted"])]
        assert s["mismatch"] == any(bad) and not bad[0] and (s["mode"] == "on" and primary or not bad[1])
    if any(s["mismatch"] for s in g["samples"]):
        assert g["compressionEvidence"]
        for kind in ("down", "reconnect"):
            plain, compressed = [s for s in g["samples"] if s["kind"] == kind]
            assert compressed["mismatch"] and compressed["final"][1] < plain["final"][1]
    ui = report["browser"]
    assert ui["status"] == "PASS" and ui["browser"] and [c["name"] for c in ui["checks"]] == UI
    assert all(c["status"] == "PASS" and c["evidence"] for c in ui["checks"])
    evidence = {c["name"]: c["evidence"] for c in ui["checks"]}
    assert 9500 <= evidence["refresh"]["firstFetchMs"] <= 12500 and evidence["refresh"]["changed"]
    assert evidence["traffic"]["daily"] == [[3145728, 5242880, 8388608], [1048576, 2097152, 3145728]]
    assert evidence["operations"] == {"disconnect": 2, "unban": 1, "reload": 1}
    assert evidence["rotate"]["confirmed"] and evidence["rotate"]["cleared"]
    assert all(
        any(
            row["counted"] == s["counted"] and row["final"] == s["final"] and row["diff"] == s["diff"]
            for row in evidence["audits"]["samples"]
        )
        for s in g["samples"]
        if s["mode"] != "baseline"
    )
    assert set(ui["screenshots"]) == SHOTS == set(report["screenshots"])
    for name in SHOTS:
        data = (directory / name).read_bytes()
        assert data.startswith(b"\x89PNG\r\n\x1a\n") and data.endswith(b"IEND\xaeB`\x82") and len(data) > 1024
        assert hashlib.sha256(data).hexdigest() == report["screenshots"][name]


def execute(work, out, r):
    rc = sp.call(
        ["timeout", "-k", "30", "7200", "bash", HERE / "vm.sh", work], stdout=sp.DEVNULL, stderr=sp.DEVNULL
    )
    stage = r["stage"] = (work / "stage").read_text().strip()
    r["exit"] = rc
    if stage == "boot" and (work / "boot-step").exists():
        step = (work / "boot-step").read_text().strip()
        steps = ("qemu", "qmp-connect", "qmp_capabilities", "query-kvm", "kvm-mismatch", "metadata", "ssh", "cloud-init")
        r["boot"] = {"step": step if step in steps else "unknown"}
        if step == "qemu" and (work / "qemu.err").exists():
            error = (work / "qemu.err").read_bytes().lower()
            reasons = (
                "permission denied", "no such file", "address already in use", "failed to initialize kvm",
                "could not set up host forwarding rule", "could not load", "command not found",
                "unknown group", "a password is required", "a terminal is required", "not allowed to execute",
                "operation not permitted", "kvm: entry failed", "invalid accelerator", "cannot allocate memory",
            )
            r["boot"]["reason"] = next((s for s in reasons if s.encode() in error), "unknown" if error else "empty")
            sources = {b"sudo:": "sudo", b"qemu-system-": "qemu", b"kvm:": "kvm"}
            r["boot"]["source"] = next((name for prefix, name in sources.items() if error.startswith(prefix)), "unknown")
    if (work / "tests.jsonl").exists():
        r["controlled"] = controlled((work / "tests.jsonl").read_text().splitlines())
    for name, path in [("vm", "vm.json"), ("guest", "guest.json"), ("browser", "browser/report.json")]:
        f = work / path
        if f.exists() and f.stat().st_size:
            r[name] = json.loads(f.read_text())
    r["screenshots"] = {}
    for name in SHOTS:
        f = work / "browser" / name
        if f.is_file() and not f.is_symlink():
            data = f.read_bytes()
            (out / name).write_bytes(data)
            r["screenshots"][name] = hashlib.sha256(data).hexdigest()
    if stage in ("package", "image", "runner", "boot", "setup"):
        return "BLOCKED"
    if rc:
        if stage == "browser":
            status = r.get("browser", {}).get("status")
            return status if status in ("FAIL", "BLOCKED") else "UNVERIFIED"
        if rc in (3, 124) or stage == "guest" and "guest" not in r:
            return "UNVERIFIED"
        return "FAIL"
    if r["lock"]["head"] == r["lock"]["baseline"]:
        r["stage"] = "same-version"
        return "UNVERIFIED"
    validate(out, r)
    return "PASS"


def run(meta):
    start = time.monotonic()
    out = Path("results")
    out.mkdir()
    r = {
        "lock": meta,
        "dist": os.environ["DIST"],
        "arch": os.environ["ARCH"],
        "attempt": int(os.environ["ATTEMPT"]),
        "status": "UNVERIFIED",
    }
    try:
        with tempfile.TemporaryDirectory() as tmp:
            r["status"] = execute(Path(tmp), out, r)
    except (
        AssertionError,
        KeyError,
        ValueError,
        TypeError,
        OSError,
        IndexError,
        AttributeError,
        sp.TimeoutExpired,
    ) as exc:
        r["error"] = type(exc).__name__
        if r.get("stage") == "complete":
            r["stage"] = "evidence"
    r["seconds"] = round(time.monotonic() - start, 2)
    (out / "report.json").write_text(json.dumps(r, ensure_ascii=False, indent=2))
    print(r["status"], r.get("stage", "missing"))


def read(meta, d, a, n):
    directory = Path("evidence") / f"vm-{d}-{a}-{n}"
    try:
        r = json.loads((directory / "report.json").read_text())
        assert (
            meta and r["lock"] == meta and (r["dist"], r["arch"], r["attempt"]) == (d, a, n) and r["seconds"] > 0
        )
        assert r["status"] in ("PASS", "BLOCKED", "FAIL", "UNVERIFIED") and r["stage"]
        if r["status"] == "PASS":
            assert r["exit"] == 0 and "error" not in r
            validate(directory, r)
        return r
    except (AssertionError, KeyError, ValueError, TypeError, OSError, AttributeError, IndexError):
        return {"status": "UNVERIFIED", "stage": "缺失或证据不一致", "seconds": 0}


def retry(r):
    return (
        r["status"] == "BLOCKED" and r.get("exit") == 75 and r["stage"] in ("runner", "package", "image", "boot")
    )


def gate(meta):
    rows = []
    lines = [
        "## OcservPilot 隔离验收",
        f"提交 `{meta.get('head')}`，升级基线 `{meta.get('baseline')}`，ocserv `{meta.get('ocserv')}`。",
        "",
        "| 环境 | 结果 | 秒 | 首次 | 重试 | 停止项 |",
        "|---|---|---:|---|---|---|",
    ]
    suite = ET.Element("testsuite", name="OcservPilot", tests="8")
    for d, a in MATRIX:
        first = last = read(meta, d, a, 1)
        again = retry(first)
        if again:
            last = read(meta, d, a, 2)
        elif (Path("evidence") / f"vm-{d}-{a}-2").exists():
            last = {"status": "UNVERIFIED", "stage": "非法重试", "seconds": 0}
        status = last["status"]
        stage = last["stage"]
        if stage in ("guest", "rotation"):
            stage = last.get("guest", {}).get("stage", stage)
        if stage == "browser":
            stage = next(
                (c["name"] for c in last.get("browser", {}).get("checks", []) if c["status"] != "PASS"), stage
            )
        if status == "PASS":
            stage = "—"
        seconds = round(last["seconds"] + (first["seconds"] if again else 0), 2)
        name = d + "-" + a
        rows.append(
            {
                "environment": name,
                "status": status,
                "seconds": seconds,
                "first": first["status"],
                "retry": again,
                "stage": stage,
            }
        )
        lines.append(
            f"| {name} | {status} | {seconds} | {first['status']} | {'是' if again else '否'} | {stage} |"
        )
        test = ET.SubElement(suite, "testcase", name=name, time=str(seconds))
        if status != "PASS":
            ET.SubElement(test, "failure", type=status, message=stage)
    failed = len(suite.findall(".//failure"))
    suite.set("failures", str(failed))
    ET.ElementTree(suite).write("junit.xml", encoding="utf-8", xml_declaration=True)
    Path("summary.json").write_text(
        json.dumps({"lock": meta, "environments": rows, "passed": failed == 0}, ensure_ascii=False, indent=2)
    )
    lines.extend(
        [
            "",
            "guest 为虚拟机实测，controlled 与跨日 fixture 为可控输入。",
            "校准建议：按压缩模式分组复核 samples 的下载差额；保留 max(4096 字节, 已计值的 1%)，不回扣。",
        ]
    )
    Path(os.environ["GITHUB_STEP_SUMMARY"]).write_text("\n".join(lines) + "\n")
    return int(bool(failed))


if __name__ == "__main__":
    if not __debug__:
        sys.exit(2)
    mode = sys.argv[1]
    meta = json.loads(os.getenv("LOCK") or "{}")
    if mode == "lock":
        lock()
    elif mode == "run":
        run(meta)
    elif mode == "select":
        print("retry=" + json.dumps([{"dist": d, "arch": a} for d, a in MATRIX if retry(read(meta, d, a, 1))]))
    elif mode == "gate":
        sys.exit(gate(meta))
    else:
        sys.exit(2)
