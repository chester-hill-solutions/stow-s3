"""Unit tests for the native archive workspace-registry gate."""

from pathlib import Path
import subprocess
import unittest
from unittest.mock import call, patch

from registry import (
    REGISTRY_DIR_VERBS,
    RegistryCheckError,
    _compare_registry_flags,
    check_registry,
)


def completed(stdout: str, stderr: str = "", returncode: int = 0) -> subprocess.CompletedProcess[str]:
    return subprocess.CompletedProcess([], returncode, stdout, stderr)


class RegistryComparisonTests(unittest.TestCase):
    def test_agreement_is_silent(self) -> None:
        verbs = ["list", "prepare", "prune"]
        takes = {verb for verb in verbs if verb in REGISTRY_DIR_VERBS}
        self.assertEqual(_compare_registry_flags(takes, verbs), [])

    def test_reports_both_directions(self) -> None:
        problems = _compare_registry_flags({"anewverb"}, ["anewverb", "prune"])
        self.assertEqual(len(problems), 2)
        self.assertIn("anewverb", problems[0])
        self.assertIn("not in REGISTRY_DIR_VERBS", problems[0])
        self.assertIn("prune", problems[1])
        self.assertIn("does not take --registry-dir", problems[1])


class RegistryBinaryTests(unittest.TestCase):
    def test_reads_help_and_detects_registry_flag(self) -> None:
        with patch(
            "registry.subprocess.run",
            side_effect=[
                completed("usage: stow-s3 workspace <list|prepare>\n"),
                completed("usage: stow-s3 workspace list\n  --registry-dir DIR\n", returncode=1),
                completed("usage: stow-s3 workspace prepare\n  --manifest FILE\n", returncode=1),
            ],
        ) as run:
            self.assertEqual(check_registry(Path("/archive/stow-s3")), [])
        self.assertEqual(
            run.call_args_list,
            [
                call(
                    ["/archive/stow-s3", "workspace", "--help"],
                    capture_output=True,
                    text=True,
                    timeout=10,
                    check=False,
                ),
                call(
                    ["/archive/stow-s3", "workspace", "list", "-h"],
                    capture_output=True,
                    text=True,
                    timeout=10,
                    check=False,
                ),
                call(
                    ["/archive/stow-s3", "workspace", "prepare", "-h"],
                    capture_output=True,
                    text=True,
                    timeout=10,
                    check=False,
                ),
            ],
        )

    def test_rejects_empty_workspace_help(self) -> None:
        with patch("registry.subprocess.run", return_value=completed("", "")):
            with self.assertRaisesRegex(RegistryCheckError, "workspace verb help was empty"):
                check_registry(Path("stow-s3"))

    def test_rejects_invalid_workspace_help(self) -> None:
        with patch("registry.subprocess.run", return_value=completed("not workspace help")):
            with self.assertRaisesRegex(RegistryCheckError, "exactly one"):
                check_registry(Path("stow-s3"))

    def test_rejects_failed_workspace_help(self) -> None:
        with patch(
            "registry.subprocess.run",
            return_value=completed("usage: stow-s3 workspace <list>\n", returncode=2),
        ):
            with self.assertRaisesRegex(RegistryCheckError, "exited with status 2"):
                check_registry(Path("stow-s3"))

    def test_rejects_empty_per_verb_help(self) -> None:
        with patch(
            "registry.subprocess.run",
            side_effect=[completed("usage: stow-s3 workspace <list>\n"), completed("")],
        ):
            with self.assertRaisesRegex(RegistryCheckError, "help for workspace list was empty"):
                check_registry(Path("stow-s3"))

    def test_rejects_per_verb_help_for_wrong_command(self) -> None:
        with patch(
            "registry.subprocess.run",
            side_effect=[
                completed("usage: stow-s3 workspace <list>\n"),
                completed("usage: stow-s3 workspace prune\n  --registry-dir DIR\n"),
            ],
        ):
            with self.assertRaisesRegex(RegistryCheckError, "did not identify that command"):
                check_registry(Path("stow-s3"))

    def test_rejects_crash_even_after_printing_help(self) -> None:
        with patch("registry.subprocess.run", side_effect=[
            completed("workspace <prepare>"), completed("workspace prepare", returncode=-9)
        ]):
            with self.assertRaisesRegex(RegistryCheckError, "status -9"):
                check_registry(Path("stow-s3"))

    def test_bounds_help_processes(self) -> None:
        with patch("registry.subprocess.run", side_effect=subprocess.TimeoutExpired("stow-s3", 10)):
            with self.assertRaisesRegex(RegistryCheckError, "could not read workspace verb help"):
                check_registry(Path("stow-s3"))


if __name__ == "__main__":
    unittest.main()
