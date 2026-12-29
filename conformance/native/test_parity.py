import unittest
from pathlib import Path
from unittest.mock import patch

from identity import TARGETS, WORKFLOW
from parity import doctor, run


class ParityTests(unittest.TestCase):
    def test_every_consumer_runs_parity_after_existing_checks(self):
        workflow = WORKFLOW.read_text()
        consumer = workflow.split("\n  consumer:\n")[1].split("\n  live_gate:")[0]
        for target in TARGETS:
            self.assertEqual(consumer.count("- target: " + target + "\n"), 1)
        self.assertIn("runner: ubuntu-24.04-arm", consumer)
        self.assertIn("TARGET: ${{ matrix.target }}", consumer)
        self.assertEqual(consumer.count("run: scripts/check-native-parity.sh"), 1)
        index = consumer.index("run: scripts/check-native-parity.sh")
        for gate in ("Test the downloaded native archive", "Rehearse migration and rollback",
                     "Run clean wheel consumer", "node smoke-mcp-consumer.mjs"):
            self.assertLess(consumer.index(gate), index)
        self.assertNotIn("continue-on-error", consumer)
        self.assertNotIn("if:", consumer[consumer.index("      # Additive:"):])

    def test_wrong_path_target_version_or_check(self):
        binary = Path(__file__)
        rows = [{"name": key, "required": True, "ok": True, "detail": value} for key, value in (
            ("binary.path", str(binary.resolve())), ("binary.version", "1"),
            ("platform", "linux/arm64 (supported)"))]
        report = dict(ok=True, checks=rows, binaryVersion="1")
        doctor(report, binary, "linux-arm64", "1")
        for row in rows:
            with patch.dict(row, detail="wrong"), self.assertRaises(ValueError):
                doctor(report, binary, "linux-arm64", "1")
            with patch.dict(row, ok=False), self.assertRaises(ValueError):
                doctor(report, binary, "linux-arm64", "1")
        with self.assertRaises(ValueError):
            doctor({**report, "checks": rows + rows}, binary, "linux-arm64", "1")

    def test_rejects_swapped_archive_before_launch(self):
        with patch("parity.subprocess.run") as launch, self.assertRaises(ValueError):
            run("linux-arm64", "1", Path("stow-linux-amd64.tar.gz"), Path("."))
        launch.assert_not_called()

    def test_runner_propagates_failure_from_every_stage(self):
        import os
        import subprocess
        import tempfile

        root = WORKFLOW.parents[2]
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            for program in ("python3", "node"):
                fake = directory / program
                fake.write_text('#!/bin/sh\ncase "$*" in *"$FAIL_STAGE"*) exit 23;; esac\nexit 0\n')
                fake.chmod(0o700)
            runner = root / "scripts/check-native-archive.sh"
            for stage in ("registry.py", "workspace.py", "native-archive.ts", "checks.py",
                          "historical.py", "receipts.py"):
                with self.subTest(stage=stage):
                    result = subprocess.run([runner, directory / "python3", directory / "node", runner],
                                            env={"PATH": f"{tmp}:/usr/bin:/bin", "TMPDIR": tmp,
                                                 "FAIL_STAGE": stage}, timeout=10, capture_output=True)
                    self.assertEqual(result.returncode, 23, result)
                    self.assertFalse(list(directory.glob("stow-archive.*")))
