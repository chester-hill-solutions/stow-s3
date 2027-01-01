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
        index = consumer.index("run: scripts/check-native-parity.sh --shipment\n")
        self.assertIn("needs.consumer.result == 'success'", workflow.split("\n  release:\n")[1])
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
                    self.assertNotIn(b"PASS ", result.stdout, "the shell passed a no-op probe")
                    self.assertFalse(list(directory.glob("stow-archive.*")))

    def test_checkout_and_runner_siblings_survive_preflight_and_install_failure(self):
        import shutil
        import subprocess
        import tempfile

        root = WORKFLOW.parents[2]
        with tempfile.TemporaryDirectory(prefix="parity test ") as tmp:
            base = Path(tmp)
            scripts = base / "scripts"
            scripts.mkdir()
            for name in ("check-native-parity.sh", "check-native-archive.sh"):
                shutil.copy2(root / "scripts" / name, scripts)
            runner = base / "Runner Temp"
            runner.mkdir()
            marker = runner / "keep"
            marker.write_bytes(b"preexisting")
            marker.chmod(0o400)
            sdk = base / "packages/stow-s3"
            (sdk / "test").mkdir(parents=True)
            nested = sdk / "dist/sub"
            nested.mkdir(parents=True)
            (nested / "index.js").touch()
            nested.chmod(0o555)
            for name in ("native-archive.ts", "shared-corpus.ts"):
                (sdk / "test" / name).touch()
            for program, body in {
                "node": 'test -z "$NODE_OPTIONS$PYTHONPATH" || exit 41',
                "bun": """
work=$(dirname "$(dirname "$PWD")")
test "$(dirname "$work")" = "$RUNNER_TEMP" || exit 42
test "$BUN_INSTALL_CACHE_DIR" = "$work/bun-cache" || exit 43
mkdir "$BUN_INSTALL_CACHE_DIR"
touch "$BUN_INSTALL_CACHE_DIR/installed"
""",
                "uv": """
test "$BUN_INSTALL_CACHE_DIR" = "$RUNNER_TEMP" || exit 44
test -f "$RUNNER_TEMP"/parity.*/bun-cache/installed || exit 45
exit 23
""",
            }.items():
                fake = base / program
                fake.write_text("#!/bin/sh\nset -e\n" + body + "\n")
                fake.chmod(0o700)
            env = dict(PATH=f"{base}:/usr/bin:/bin", RUNNER_TEMP=str(runner), RELEASE_VERSION="v1",
                       TARGET="linux-amd64", BUN_INSTALL_CACHE_DIR=str(runner), NODE_OPTIONS="--bad-flag", PYTHONPATH="/bad")
            modules = sdk / "node_modules"
            for state in ("directory", "symlink", "clean"):
                if state == "directory":
                    modules.mkdir()
                elif state == "symlink":
                    modules.symlink_to(runner)
                result = subprocess.run([scripts / "check-native-parity.sh"], env=env,
                                        cwd=base, capture_output=True, timeout=10)
                self.assertEqual(result.returncode, 23 if state == "clean" else 1, result)
                self.assertEqual(list(runner.iterdir()), [marker])
                self.assertEqual(nested.stat().st_mode & 0o777, 0o555)
                self.assertEqual(marker.read_bytes(), b"preexisting")
                self.assertEqual(marker.stat().st_mode & 0o777, 0o400)
                if state == "directory":
                    modules.rmdir()
                elif state == "symlink":
                    self.assertEqual(modules.readlink(), runner)
                    modules.unlink()
                else:
                    self.assertFalse(modules.exists() or modules.is_symlink())

    def test_native_ci_rejects_partial_or_reordered_matrix(self):
        import json
        from ci import ROOT, verify_corpus

        cases = [case for name in ("cases.json", "native.json")
                 for case in json.loads((ROOT / "conformance/corpus" / name).read_text())["cases"]]
        lines = [f"PASS TestSharedCorpus/{variant}/{case['id']}"
                 for variant in ("ordinary/filesystem", "ordinary/memory", "plain/filesystem", "plain/memory")
                 for case in cases] + ["PASS TestSharedCorpus"]
        verify_corpus(lines)
        for altered in ([], lines[-1:], lines[:-1], lines[55:], lines[len(cases):], lines + lines[:1],
                        lines[1:2] + lines[:1] + lines[2:], lines + ["SKIP TestOther"]):
            with self.assertRaises(ValueError):
                verify_corpus(altered)
