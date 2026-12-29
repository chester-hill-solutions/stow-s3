import unittest
from pathlib import Path

from receipts import required, verify


class RequiredSelectorTests(unittest.TestCase):
    def test_no_substitution_duplicate_or_removal(self):
        workflow = (Path(__file__).resolve().parents[2] / ".github/workflows/release.yml").read_text()
        names = required(workflow)
        self.assertEqual(len(names), 30)
        for name in names:
            for replacement in ("", "TestAnotherExistingName", name + " " + name, "'" + name):
                with self.subTest(name=name, replacement=replacement), self.assertRaises(ValueError):
                    required(workflow.replace(name, replacement))
        with self.assertRaises(ValueError):
            required(workflow.replace("--migration", ""))

class ReceiptTests(unittest.TestCase):
    def test_run_records_must_finish_and_each_result_is_unique(self):
        verify({"TestOne", "TestTwo"}, ["RUN TestOne", "PASS TestOne", "PASS TestTwo"], "linux")
        for lines in (
            ["RUN TestOne", "PASS TestOne", "RUN TestTwo"],
            ["RUN TestOne", "RUN TestOne", "PASS TestOne", "PASS TestTwo"],
            ["RUN TestOne", "PASS TestOne", "PASS TestOne", "PASS TestTwo"],
            ["RUN TestOne trailing", "PASS TestOne", "PASS TestTwo"],
        ):
            with self.subTest(lines=lines), self.assertRaises(ValueError):
                verify({"TestOne", "TestTwo"}, lines, "linux")

    def test_noop_archive_probes_cannot_issue_a_pass(self):
        from contextlib import redirect_stdout
        from io import StringIO
        from unittest.mock import patch
        from registry import main
        from workspace import check_workspace, contract

        with redirect_stdout(StringIO()) as log, patch("registry.check_registry", return_value=[]):
            with self.assertRaises(ValueError):
                main([__file__])
        self.assertNotIn("PASS ", log.getvalue())
        with patch("workspace.contract.run_contract", return_value=[]), self.assertRaises(contract.ContractError):
            check_workspace(Path(__file__))

    def test_skip_failures_and_partial_results_are_rejected(self):
        for lines in (
            ["PASS TestOne", "PASS TestTwo", "SKIP TestThree"],
            ["PASS TestOne", "PASS TestTwo", "ok 3 - extra # SKIP reason"],
            ["PASS TestOne", "PASS TestTwo", "skipped: extra"],
            ["PASS TestOne", "PASS TestTwo", "# skip 1"],
            ["PASS TestOne", "PASS TestTwo", "OK (skipped=1)"],
            ["PASS TestOne", "PASS TestTwo", "--- FAIL: TestThree (0.00s)"],
            ["PASS TestOne", "PASS TestTwo", "ℹ fail 1"],
            ["PASS TestOne"],
            ["PASS TestOne", "PASS TestTwo", "not ok 3 - hidden"],
            ["PASS TestOne", "PASS TestTwo", "  --- FAIL: TestOne"],
            ["PASS TestOne", "PASS TestTwo", "  SKIP TestOne"],
        ):
            with self.subTest(lines=lines), self.assertRaises(ValueError):
                verify({"TestOne", "TestTwo"}, lines, "linux")

    def test_only_exact_darwin_waiver_is_accepted(self):
        waiver = "WAIVED TestBloodMigrationRefusesInvalidFilenames filesystem rejects non-UTF-8 names"
        verify({"TestOne", "TestBloodMigrationRefusesInvalidFilenames"}, ["PASS TestOne", waiver], "darwin")
        for platform in ("linux", "win32"):
            with self.assertRaisesRegex(ValueError, "only applies to macOS"):
                verify({"TestOne", "TestBloodMigrationRefusesInvalidFilenames"}, ["PASS TestOne", waiver], platform)
