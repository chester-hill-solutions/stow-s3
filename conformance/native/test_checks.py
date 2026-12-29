import io
import unittest
import tempfile
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import Mock, patch

from receipts import discover, verify
from checks import ADMISSION, DESTINATIONS, run_required


class RequiredChecks(unittest.TestCase):
    def test_names_track_release(self):
        workflow = (Path(__file__).resolve().parents[2] / ".github/workflows/release.yml").read_text()
        line = next(line for line in workflow.splitlines()
                    if "require_tests ./conformance/bloodapp TestBloodServe" in line)
        self.assertEqual(tuple(line.split()[2:]), ADMISSION)
        for name in DESTINATIONS:
            self.assertIn(name, workflow)

    def test_missing_duplicate_and_empty_fail_before_running(self):
        check = Mock()
        for names in ((), ("one", "one"), ("one", "missing")):
            with self.assertRaises(ValueError):
                run_required(Path("unused"), names, {"one": check})
        check.assert_not_called()

    def test_skip_or_failure_never_produces_pass(self):
        for check in (Mock(side_effect=unittest.SkipTest()), Mock(side_effect=AssertionError()),
                      Mock(return_value=False)):
            with redirect_stdout(io.StringIO()) as output:
                with self.assertRaises((unittest.SkipTest, AssertionError)):
                    run_required(Path("unused"), ("one",), {"one": check})
            self.assertNotIn("PASS", output.getvalue())

    def test_receipts_reject_missing_skipped_duplicate_and_wrong_waiver(self):
        names = {"TestOne", "TestBloodMigrationRefusesInvalidFilenames"}
        waiver = "WAIVED TestBloodMigrationRefusesInvalidFilenames filesystem rejects non-UTF-8 names"
        good = ["PASS TestOne", waiver]
        verify(names, good, "darwin")
        for lines in ([waiver], [*good, "PASS TestOne"], ["SKIP TestOne", waiver],
                      ["PASS TestOne", waiver + " (other)"]):
            with self.assertRaises(ValueError):
                verify(names, lines, "darwin")
        with self.assertRaises(ValueError):
            verify(names, good, "linux")

    def test_filtered_export_keeps_the_migration_floor(self):
        with tempfile.TemporaryDirectory() as folder:
            directory = Path(folder) / "conformance/bloodapp"
            names = discover(directory)
            self.assertEqual(len(names), 14)
            self.assertIn("TestBloodReleasedStoreMigration", names)
            self.assertIn("TestBloodMigrationRefusesInvalidFilenames", names)
            with self.assertRaises(ValueError):
                verify(names, [], "linux")

    def test_partial_or_future_migrations_cannot_disappear(self):
        with tempfile.TemporaryDirectory() as folder:
            directory = Path(folder) / "conformance/bloodapp"
            minimum = discover(directory)
            with patch.object(Path, "exists", return_value=True):
                with self.assertRaisesRegex(ValueError, "missing migration declarations"):
                    discover(directory)
            source = Mock()
            with patch.object(Path, "glob", return_value=[source]):
                source.read_text.return_value = ""
                with self.assertRaisesRegex(ValueError, "missing migration declarations"):
                    discover(directory)
                names = minimum | {"TestBloodReleasedNext", "TestBloodMigrationNext"}
                source.read_text.return_value = "\n".join(f"func {name}(" for name in names)
                self.assertEqual(discover(directory), names)
