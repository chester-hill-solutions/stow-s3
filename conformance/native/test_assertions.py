"""A selector count cannot detect a substitution within the shared scenarios."""

import json
import re
import subprocess
import tempfile
import unittest
from collections import Counter
from pathlib import Path

from identity import ROOT, WORKFLOW, digest
from receipts import required
from workspace import contract, result


class AssertionTests(unittest.TestCase):
    def test_staged_corpus_roots_match_sdk(self):
        sdk = ROOT / "packages/stow-s3"
        package = json.loads((sdk / "package.json").read_text())
        lock = json.loads((sdk / "package-lock.json").read_text())["packages"]
        for field in ("name", "version", "dependencies"):
            self.assertEqual(package[field], lock[""][field])
        self.assertEqual(package["devDependencies"]["tsx"], lock[""]["devDependencies"]["tsx"])
        for name in (*package["dependencies"], "tsx"):
            self.assertTrue(lock["node_modules/" + name]["integrity"].startswith("sha512-"))

    def test_audited_scenarios(self):
        self.assertEqual(digest((ROOT / "conformance/corpus/native.json").read_bytes()),
                         "1a5d46b4e57607e7097df114f3300de3008a561b48f8eac1989ece53435047b5")
        # Reconcile the assertion map before accepting changes to either fixture.
        for name, sha in {
            "corpus": "b50ae007245933a1e6ea5413fe198f38c96de36d38b2261059eb353aece44fd6",
            "workspace": "06d195ee9592b756cd2f40d17997531e96e99ccde0837abbd1e74045f191ea5f",
        }.items():
            self.assertEqual(digest((ROOT / "conformance" / name / "cases.json").read_bytes()), sha, name)

    def test_each_release_selector_has_one_audit_row(self):
        docs = ROOT / "docs/development"
        mapped = Counter(name for path in docs.glob("m3-*.md")
                         for name in re.findall(r"^\| `(Test\w+)`", path.read_text(), re.M))
        self.assertEqual(mapped, Counter(required(WORKFLOW.read_text())))

    def test_registry_must_stay_in_the_fixture(self):
        with tempfile.TemporaryDirectory() as folder:
            run = contract.Run(Path(folder))
            step = contract.load_contract()["steps"][0]
            (run.work / "registry-a").symlink_to(run.work.parent)
            response = subprocess.CompletedProcess([], 0, '{"registry_dir":"' + folder + '/registry-a"}', "")
            with self.assertRaisesRegex(contract.ContractError, "registry"):
                result(run, step, response)
