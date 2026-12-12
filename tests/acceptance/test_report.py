import json
import os
import subprocess
import tempfile
import unittest
import xml.etree.ElementTree as ET
from pathlib import Path

import report


class Gate(unittest.TestCase):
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
