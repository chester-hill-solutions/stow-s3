"""Run with python3 -B scripts/test_http507.py against the populated pinned cache."""

from pathlib import Path
import shutil
import tempfile
import unittest
from unittest.mock import patch

import http507

REPO = Path(__file__).resolve().parents[1]


class Http507Tests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name) / "export"
        for relative in ("scripts/http507.patch", "blood/workspace.blood", "blood/package.lock",
                         "blood/app/package.blood", "blood/app/admin_cors.blood"):
            target = self.root / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(REPO / relative, target)

    def test_pin_and_patch_drift(self):
        for relative in ("blood/workspace.blood", "blood/app/package.blood",
                         "blood/package.lock", "scripts/http507.patch"):
            with self.subTest(relative=relative):
                path = self.root / relative
                original = path.read_bytes()
                path.write_bytes(original + b"\n")
                with self.assertRaises(SystemExit):
                    http507.prepare(self.root, http507.package_cache())
                path.write_bytes(original)

    def test_already_fixed_input(self):
        cache = http507.package_cache()
        http507.prepare(self.root, cache)
        packages = self.root / "blood/pkg"
        response = packages / "http/h1/response.blood"
        self.assertIn('507 => "HTTP/1.1 507 Insufficient Storage', response.read_text())
        self.assertIn('assert http.reason(507) == "Insufficient Storage"',
                      (packages / "http/http_tests.blood").read_text())
        # Feed the patched packages back under the original lock addresses.
        private = self.root.parent / "cache"
        private.mkdir()
        for name, key in http507.dependencies(REPO / "blood/package.lock"):
            (packages / name).rename(private / key)
        packages.rmdir()
        for relative in ("blood/package.lock", "blood/workspace.blood", "blood/app/package.blood"):
            shutil.copyfile(REPO / relative, self.root / relative)
        with self.assertRaisesRegex(SystemExit, "preimage"):
            http507.prepare(self.root, private)

    def test_successful_noop_is_refused(self):
        with patch("subprocess.run"), self.assertRaisesRegex(SystemExit, "postimage"):
            http507.prepare(self.root, http507.package_cache())


if __name__ == "__main__":
    unittest.main()
