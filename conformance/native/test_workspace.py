import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from workspace import argv, child_env, contract, invoke, result


class ArchiveTests(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.run_state = contract.Run(Path(work.name))

    def test_registry_override_and_boolean(self):
        step = {"verb": "prune", "registry": "a", "args": {"registry-dir": "/team"},
                "includeAdopted": True}
        self.assertEqual(argv(self.run_state, step),
                         ["workspace", "prune", "--registry-dir", "/team", "--include-adopted"])

    def test_no_credentials_or_ambient_overrides(self):
        with patch.dict(os.environ, {"AWS_PROFILE": "unused", "STOW_BIN": "other"}, clear=True):
            self.assertEqual(child_env(), {})

    def test_channels(self):
        (self.run_state.work / "document").write_text('{"written":true}')
        step = {"alsoWritten": "document", "returns": "file"}
        printed = subprocess.CompletedProcess([], 0, "{}", "")
        silent = subprocess.CompletedProcess([], 0, "", "")
        self.assertEqual(result(self.run_state, step, silent), {"written": True})
        with self.assertRaisesRegex(contract.ContractError, "leaked"):
            result(self.run_state, step, printed)
        step["returns"] = "stdout"
        with self.assertRaisesRegex(contract.ContractError, "missing stdout"):
            result(self.run_state, step, silent)
        self.assertEqual(result(self.run_state, step, printed), {})

    def test_only_expected_stderr_counts_as_refusal(self):
        step = {"id": "refusal", "verb": "apply", "fail": {"contains": "diverged"}}
        scenario = {"version": 1, "steps": [step]}

        def call(run, item):
            return invoke(Path("/archive/stow-s3"), run, item)

        with patch("workspace.subprocess.run") as command:
            command.return_value = subprocess.CompletedProcess([], 1, "diverged", "unrelated")
            self.assertTrue(contract.run_contract(scenario, invoke=call))
            command.return_value = subprocess.CompletedProcess([], 1, "", "diverged")
            self.assertEqual(contract.run_contract(scenario, invoke=call), [])
            for code in (0, -9):
                command.return_value = subprocess.CompletedProcess([], code, "", "diverged")
                with self.assertRaises(contract.ContractError):
                    contract.run_contract(scenario, invoke=call)
            command.side_effect = OSError("diverged")
            with self.assertRaises(contract.ContractError):
                contract.run_contract(scenario, invoke=call)
