"""Run with python3 -B scripts/test_http507.py against the populated pinned cache."""

import json
import os
import shutil
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import http507

REPO = Path(__file__).resolve().parents[1]


class Http507Tests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name) / "export"
        self.blood = self.root / "blood"
        for relative in ("scripts/http507.patch", "blood/workspace.blood", "blood/package.lock",
                         "blood/app/package.blood", "blood/app/admin_cors.blood"):
            target = self.root / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(REPO / relative, target)

    def prepare(self, cache=None):
        return http507.prepare(self.blood, cache, patch=self.root / "scripts/http507.patch")

    def test_pin_and_patch_drift(self):
        for relative in ("blood/workspace.blood", "blood/app/package.blood",
                         "blood/package.lock", "scripts/http507.patch"):
            with self.subTest(relative=relative):
                path = self.root / relative
                original = path.read_bytes()
                path.write_bytes(original + b"\n")
                with self.assertRaises(SystemExit):
                    self.prepare(http507.package_cache())
                path.write_bytes(original)

    def test_prepares_staged_workspace_and_rejects_already_fixed_input(self):
        cache = http507.package_cache()
        self.prepare(cache)
        packages = self.blood / "pkg"
        response = packages / "http/h1/response.blood"
        self.assertIn('507 => "HTTP/1.1 507 Insufficient Storage', response.read_text())
        self.assertIn('507 => "Insufficient Storage"', response.read_text())
        self.assertIn('"pkg/*"', (self.blood / "workspace.blood").read_text())
        self.assertNotIn('source: .Git', (self.blood / "app/package.blood").read_text())
        self.assertFalse((self.blood / "package.lock").exists())
        self.assertFalse((packages / "http/http_tests.blood").exists())
        self.assertNotIn("test_deps", (packages / "http/package.blood").read_text())
        # Feed the patched packages back under the original lock addresses.
        private = self.root.parent / "cache"
        private.mkdir()
        for name, key in http507.dependencies(REPO / "blood/package.lock"):
            (packages / name).rename(private / key)
        packages.rmdir()
        for relative in ("blood/package.lock", "blood/workspace.blood", "blood/app/package.blood"):
            shutil.copyfile(REPO / relative, self.root / relative)
        with self.assertRaisesRegex(SystemExit, "preimage"):
            self.prepare(private)

    def test_missing_package_refuses_before_mutation(self):
        with tempfile.TemporaryDirectory() as empty:
            lock = (self.blood / "package.lock").read_bytes()
            with self.assertRaisesRegex(SystemExit, "missing locked package"):
                self.prepare(Path(empty))
            self.assertEqual((self.blood / "package.lock").read_bytes(), lock)

    def test_missing_package_names_cache_path_and_fetch_guidance(self):
        with tempfile.TemporaryDirectory() as empty:
            cache = Path(empty)
            first_key = http507.dependencies(REPO / "blood/package.lock")[0][1]
            with self.assertRaises(SystemExit) as failure:
                self.prepare(cache)
            message = str(failure.exception)
            self.assertIn("missing locked package", message)
            self.assertIn(str(cache / first_key), message)
            self.assertIn("make blood-pkg-fetch", message)
            self.assertIn("BLOOD_PKG_CACHE", message)
            self.assertIn("XDG_CACHE_HOME", message)

    def test_successful_noop_is_refused(self):
        with patch("subprocess.run"), self.assertRaisesRegex(SystemExit, "postimage"):
            self.prepare(http507.package_cache())

    def test_strip_test_dependencies_handles_single_and_multiline(self):
        text = 'Package {\n    deps: []\n    test_deps: [Dep { name: "verify" }]\n    test_deps: [\n        Dep { name: "verify" }\n    ]\n    unloaded: []\n}\n'
        self.assertEqual(http507.strip_test_dependencies(text),
                         'Package {\n    deps: []\n    unloaded: []\n}\n')
        with self.assertRaisesRegex(SystemExit, "unterminated"):
            http507.strip_test_dependencies("    test_deps: [\n")

    def test_execute_forwards_environment_and_publishes_only_successful_outputs(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name) / "repo"
        shutil.copytree(REPO / "blood", root / "blood",
                        ignore=shutil.ignore_patterns(".blood", "target", "pkg"))
        log = Path(tmp.name) / "compiler.json"
        compiler = Path(tmp.name) / "fake-blood"
        compiler.write_text("""#!/usr/bin/env python3
import json, os, pathlib, sys
log = os.environ["FAKE_LOG"]
record = dict(argv=sys.argv[1:], cwd=os.getcwd(), env={k: os.environ.get(k) for k in
              ("BLOOD_CPU", "BLOOD_NO_RELR", "BLOOD_OFFLINE", "HOME", "TMPDIR", "XDG_CACHE_HOME", "BLOOD_PKG_CACHE")},
              response=pathlib.Path("pkg/http/h1/response.blood").read_text())
pathlib.Path(log).write_text(json.dumps(record))
if os.environ.get("FAKE_FAIL"):
    pathlib.Path(sys.argv[1]).write_text("partial")
    raise SystemExit(17)
for index, arg in enumerate(sys.argv[1:]):
    if arg in ("-o", "--emit-header"):
        pathlib.Path(sys.argv[index + 2]).write_text("produced")
        pathlib.Path(sys.argv[index + 2]).chmod(0o755 if arg == "-o" else 0o644)
""")
        compiler.chmod(0o700)
        cwd = os.getcwd()
        try:
            os.chdir(root / "blood")
            env = dict(os.environ, FAKE_LOG=str(log), BLOOD_CPU="generic", BLOOD_NO_RELR="1")
            http507.execute(["build", "stow_blood.main", "-o", "../bin/stow-s3",
                             "--emit-header", "target/api.h"], compiler=str(compiler),
                            root=root, environment=env)
            record = json.loads(log.read_text())
            self.assertEqual(record["argv"][:3], ["build", "stow_blood.main", "-o"])
            self.assertTrue(record["argv"][3].endswith("bin/stow-s3"))
            self.assertTrue(record["argv"][5].endswith("target/api.h"))
            self.assertEqual(Path(record["cwd"]).name, "blood")
            self.assertNotEqual(record["cwd"], str(root / "blood"))
            self.assertEqual(record["env"]["BLOOD_CPU"], "generic")
            self.assertEqual(record["env"]["BLOOD_NO_RELR"], "1")
            self.assertEqual(record["env"]["BLOOD_OFFLINE"], "1")
            self.assertNotEqual(record["env"]["HOME"], os.environ.get("HOME"))
            self.assertIn("507 => \"HTTP/1.1 507 Insufficient Storage", record["response"])
            self.assertEqual((root / "bin/stow-s3").read_bytes(), b"produced")
            self.assertEqual((root / "bin/stow-s3").stat().st_mode & 0o777, 0o755)
            self.assertEqual((root / "blood/target/api.h").read_bytes(), b"produced")

            with self.assertRaises(SystemExit) as failure:
                http507.execute(["build", "stow_blood.main", "-o", "../bin/failed"], compiler=str(compiler),
                                root=root, environment=dict(env, FAKE_FAIL="1"))
            self.assertEqual(failure.exception.code, 17)
            self.assertFalse((root / "bin/failed").exists())
        finally:
            os.chdir(cwd)

    def test_failure_preserves_previous_output_and_missing_cache_does_not_run(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name) / "repo"
        shutil.copytree(REPO / "blood", root / "blood",
                        ignore=shutil.ignore_patterns(".blood", "target", "pkg"))
        final = root / "bin/stow-s3"
        final.parent.mkdir()
        final.write_bytes(b"previous")
        log = Path(tmp.name) / "called"
        compiler = Path(tmp.name) / "fake-blood"
        compiler.write_text("#!/bin/sh\necho called > \"$1\"\nexit 23\n")
        compiler.chmod(0o700)
        cwd = os.getcwd()
        try:
            os.chdir(root / "blood")
            with self.assertRaises(SystemExit) as failure:
                http507.execute(["build", "-o", "../bin/stow-s3"], compiler=str(compiler), root=root,
                                environment=dict(os.environ, FAKE_LOG=str(log)))
            self.assertEqual(failure.exception.code, 23)
            with self.assertRaises(SystemExit):
                http507.execute(["build", "-o", "../bin/stow-s3"], compiler=str(compiler), root=root,
                                cache=Path(tmp.name) / "empty-cache")
            self.assertFalse((Path(tmp.name) / "empty-cache").exists())
            self.assertEqual(final.read_bytes(), b"previous")
        finally:
            os.chdir(cwd)


if __name__ == "__main__":
    unittest.main()
