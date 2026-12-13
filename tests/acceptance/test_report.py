import json
import os
import subprocess
import tempfile
import unittest
import xml.etree.ElementTree as ET
from pathlib import Path
from unittest.mock import patch

import guest
import report


class Diagnostics(unittest.TestCase):
    def test_csrf(self):
        template = (report.HERE.parent.parent / "server/templates/admin.html").read_text()
        field = template.split('{{define "csrf"}}')[1].split("{{end}}")[0]
        for value in ("Z-_" + "x" * 40, "ab09" * 16):
            self.assertEqual(guest.csrf(field.replace("{{.}}", value)), value)
        for page in ("<form>private</form>", field.replace("{{.}}", "")):
            with self.assertRaises(guest.MissingCSRF) as error:
                guest.csrf(page)
            self.assertEqual(str(error.exception), "")

    def test_login_timeout_diagnostics(self):
        errors = [guest.urllib.error.URLError(ConnectionRefusedError("private")),
                  guest.urllib.error.HTTPError("private", 502, "private", {}, None)]
        states = [subprocess.CompletedProcess([], 3, "failed\n"), subprocess.CompletedProcess([], 0, "private")]
        with patch.object(guest, "report", {}), patch.object(guest, "request", side_effect=errors), \
                patch.object(guest.time, "monotonic", side_effect=[0, 1, 2, 101]), patch.object(guest.time, "sleep"), \
                patch.object(subprocess, "run", side_effect=states):
            with self.assertRaises(TimeoutError):
                guest.login()
            self.assertEqual(guest.report, {"login": {"reason": "HTTP 502", guest.SERVER: "failed", "nginx": "unknown"}})

    def test_doctor_missing_evidence(self):
        with patch.object(guest, "report", {}):
            for reason in ("journal 缺少同窗口 sudo 拒绝对照", "sudo collect bans 失败", "无在线连接"):
                result = subprocess.CompletedProcess([], 1, "HTTPS 认证通过", f"未验证：{reason} private")
                with self.assertRaises(guest.Missing):
                    guest.check_agent_doctor(result)
                self.assertEqual(guest.report, {"doctor_missing": [reason]})
            with self.assertRaises(AssertionError):
                guest.check_agent_doctor(subprocess.CompletedProcess([], 0, "HTTPS 认证通过", ""))

    def test_boot_diagnostics(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(subprocess, "call", return_value=1):
            root = Path(tmp)
            (root / "stage").write_text("boot")
            (root / "boot-step").write_text("qemu\n")
            for message, source, reason in [
                ("qemu-system-x86_64: Permission denied: token=private", "qemu", "permission denied"),
                ("sudo: unknown group private", "sudo", "unknown group"),
                ("private", "unknown", "unknown"),
            ]:
                (root / "qemu.err").write_text(message)
                result = {}
                self.assertEqual(report.execute(root, root, result), "BLOCKED")
                self.assertEqual(result["boot"], {"step": "qemu", "source": source, "reason": reason})
                self.assertNotIn("private", json.dumps(result))

    def test_cstp_negotiation(self):
        row = {"ID": 42}
        selected = "selected CSTP compression method oc-lz4"
        with tempfile.TemporaryDirectory() as tmp, patch.object(guest, "report", {}), patch.object(guest, "CSTP", Path(tmp) / "cstp-method"):
            def check(enabled, options, message):
                env = dict(reason="connect", INTERNAL_IP4_ADDRESS="10.77.0.2", CISCO_SPLIT_INC_0_ADDR="198.51.100.0",
                           CISCO_SPLIT_INC_0_MASKLEN="24", TUNDEV="tun0", CISCO_CSTP_OPTIONS=options)
                subprocess.run(["bash", "-c", 'ip() { :; }; source "$1"', str(Path(tmp) / "tunnel.sh"),
                                report.HERE / "tunnel.sh"], env=env, check=True, timeout=5)
                logs = "\n".join(json.dumps({"_PID": pid, "MESSAGE": text})
                                 for pid, text in [("43", selected), ("42", message)])
                with patch.object(guest, "run", side_effect=["", logs]):
                    return guest.compression(row, enabled, 100)

            plain = "X-CSTP-Address=private"
            encoded = plain + "\nX-CSTP-Content-Encoding=oc-lz4"
            self.assertEqual(check(False, plain, "Link MTU is 1300 bytes")["server"], "off")
            self.assertEqual(check(True, encoded, selected), {"client": "oc-lz4", "server": "oc-lz4", "occtl": "missing"})
            self.assertEqual(guest.CSTP.read_text(), "oc-lz4\n")
            with self.assertRaises(guest.Missing):
                check(True, encoded, "Link MTU is 1300 bytes")
            with self.assertRaises(guest.Missing):
                check(False, "", "Link MTU is 1300 bytes")
            with self.assertRaises(AssertionError):
                check(True, encoded, selected.replace("oc-lz4", "lzs"))
            row["CSTP compression"] = "lzs"
            with self.assertRaises(AssertionError):
                check(True, encoded, selected)

    def test_fresh_connection_times(self):
        row = {"State": "connected", "Username": "test", "Device": "vpns0", "ID": 42,
               "Remote IP": "192.0.2.2", "IPv4": "10.77.0.2"}
        commands = ["", "dev tun0", '[{"addr_info":[{"local":"10.77.0.2"}]}]']
        for connected, session in [(100, 102), (102, 100), (99, 101), (101, 103)]:
            row.update(raw_connected_at=connected, raw_session_started_at=session)
            with (
                patch.object(guest, "user", "test", create=True),
                patch.object(guest, "occtl", side_effect=[[], [row]]),
                patch.object(guest, "run", side_effect=commands),
                patch.object(guest, "CSTP"),
                patch.object(guest, "compression"),
                patch.object(guest.time, "time", side_effect=[100.8, 102.1]),
            ):
                if connected == 99 or session == 103:
                    with self.assertRaises(AssertionError):
                        guest.connect(False)
                else:
                    guest.connect(False)


class Gate(unittest.TestCase):
    def test_release_baseline(self):
        self.assertEqual(report.baseline("0.1.0", []), "0.1.0")
        releases = [dict(tag_name="v0.10.0", draft=False, prerelease=True),
                    dict(tag_name="v0.9.0", draft=False, prerelease=False)]
        self.assertEqual(report.baseline("0.10.0", releases), "0.9.0")
        with self.assertRaises(SystemExit):
            report.baseline("0.9.0", releases)
        with self.assertRaises(SystemExit):
            report.baseline("0.2.0", [])

    def test_missing_or_incomplete_evidence(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            lock = {"head": "a" * 40, "baseline": "b" * 40, "ocserv": "1.6.1"}
            env = dict(os.environ, LOCK=json.dumps(lock), GITHUB_STEP_SUMMARY=str(root / "summary.md"))
            for d, a in report.MATRIX[:-1]:
                directory = root / "evidence" / f"vm-{d}-{a}-1"
                directory.mkdir(parents=True)
                r = {
                    "lock": lock,
                    "dist": d,
                    "arch": a,
                    "attempt": 1,
                    "status": "PASS",
                    "stage": "complete",
                    "seconds": 1,
                    "exit": 0,
                }
                (directory / "report.json").write_text(json.dumps(r))
            result = subprocess.run(
                ["python3", report.__file__, "gate"], check=False, cwd=root, env=env, timeout=5
            )
            self.assertEqual(result.returncode, 1)
            data = json.loads((root / "summary.json").read_text())
            self.assertFalse(data["passed"])
            self.assertEqual([r["status"] for r in data["environments"]], ["UNVERIFIED"] * 8)
            self.assertEqual(len(ET.parse(root / "junit.xml").findall(".//failure")), 8)

    def test_only_infrastructure_retries(self):
        self.assertTrue(report.retry({"status": "BLOCKED", "stage": "image", "exit": 75}))
        for status, stage, code in [
            ("BLOCKED", "package", 1),
            ("FAIL", "runner", 75),
            ("UNVERIFIED", "boot", 75),
            ("BLOCKED", "guest", 75),
        ]:
            self.assertFalse(report.retry({"status": status, "stage": stage, "exit": code}))
