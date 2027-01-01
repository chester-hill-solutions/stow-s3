"""A green process exit alone is insufficient for the native race check."""

import io
import os
import signal
import sys
import unittest
from contextlib import redirect_stdout, redirect_stderr
from pathlib import Path
from unittest.mock import patch

import tsan
from native_process import server


class SanitizerTests(unittest.TestCase):
    def test_blood_must_execute_every_selected_test(self):
        good = "ok listed=0 picked=268 executed=268 passed=268 failed=0 skipped=0 refused=0"
        tsan.verify_tests([good])
        for lines in ([], [good, good], [good.replace("268", "0")],
                      [good.replace("executed=268", "executed=0")], [good.replace("passed=268", "passed=267")],
                      *([good.replace(key + "=0", key + "=1")] for key in ("failed", "skipped", "refused"))):
            with self.assertRaises(ValueError):
                tsan.verify_tests(lines)

    def test_every_probe_is_required_once(self):
        lines = list(tsan.RACE_DETAILS)
        self.assertEqual(len(lines), 6)
        tsan.verify_probes(lines)
        for i in range(len(lines)):
            for replacement in ([], [lines[i], lines[i]], ["SKIP " + lines[i]]):
                with self.assertRaises(ValueError):
                    tsan.verify_probes(lines[:i] + replacement + lines[i+1:])

    def test_even_successful_stderr_is_checked(self):
        with self.assertRaisesRegex(ValueError, "sanitizer diagnostic"), redirect_stdout(io.StringIO()):
            tsan.checked_run([sys.executable, "-c", "import sys; print('WARNING: ThreadSanitizer: data race', file=sys.stderr)"],
                             None, os.environ, 10)

    def test_expected_exit_cannot_hide_a_server_report(self):
        for status in (0, -signal.SIGKILL):
            code = ("import sys, signal; print('WARNING: ThreadSanitizer: data race', file=sys.stderr);"
                    "print('STOW_READY endpoint=loopback', flush=True)")
            if status:
                code += "; signal.pause()"
            with self.assertRaisesRegex(RuntimeError, "ThreadSanitizer"):
                with server(Path(sys.executable), ["-c", code], expected_exit=status) as (_, process):
                    if status:
                        process.kill()
                    self.assertEqual(process.wait(timeout=3), status)

    def test_reports_from_grandchildren_fail_and_private_build_is_removed(self):
        def report(command, cwd, env, timeout):
            nonlocal private
            private = Path(env["TMPDIR"])
            self.assertNotEqual(cwd, tsan.ROOT / "blood")
            self.assertFalse((cwd / "target").exists())
            self.assertEqual(env["BLOOD_NO_VERDICT_CACHE"], "1")
            self.assertEqual(env["BLOOD_TEST_CC"], "clang")
            prefix = env["TSAN_OPTIONS"].removeprefix("log_path=")
            Path(prefix + ".123").write_text("WARNING: ThreadSanitizer: data race")
            return []

        private = None
        with (patch.dict(os.environ, BLOOD=sys.executable, TSAN_OPTIONS="exitcode=0"),
              patch("tsan.checked_run", report), patch("tsan.verify_tests"), patch("tsan.instrumented"),
              patch("tsan.verify_probes"), redirect_stderr(io.StringIO()) as log,
              self.assertRaisesRegex(ValueError, "diagnostics emitted")):
            tsan.main()
        self.assertIn("data race", log.getvalue())
        self.assertFalse(private.exists())
