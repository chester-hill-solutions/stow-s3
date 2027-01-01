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

    def test_default_launcher_uses_installed_pin_before_home_isolated(self):
        home = self.root.parent / "home"
        launcher = home / ".blood/bin/blood"
        launcher.parent.mkdir(parents=True)
        launcher.write_text("#!/bin/sh\nexit 22\n")
        launcher.chmod(0o700)
        installed = home / ".blood/toolchains/v0.0.26/blood"
        installed.parent.mkdir(parents=True)
        installed.write_text("""#!/bin/sh
test "$HOME" != "$ORIGINAL" && test "$BLOOD_TOOLCHAIN" = local && test "$BLOOD_OFFLINE" = 1 || exit 2
test -z "$BLOOD_DB$BLOOD_STD_STORE$BLOOD_DAEMON$BLOOD_CACHE_DIR" || exit 3
test -z "$BLOOD_DEV_PROVISION$BLOOD_DEV_CAPTURE$BLOOD_DEV_STATS" || exit 4
case "$1" in
  --version) echo 'blood 0.0.26 (#fake)' ;;
  check) echo "$HOME" > "$ORIGINAL/called" ;;
  *) exit 4 ;;
esac
""")
        installed.chmod(0o700)
        env = dict(HOME=str(home), ORIGINAL=str(home), PATH=os.defpath,
                   BLOOD_DB="outside", BLOOD_STD_STORE="outside", BLOOD_CACHE_DIR="outside",
                   BLOOD_DAEMON="1", BLOOD_TOOLCHAIN="0.0.22",
                   BLOOD_DEV_PROVISION="outside", BLOOD_DEV_CAPTURE="outside", BLOOD_DEV_STATS="outside",
                   BLOOD_PKG_CACHE=str(http507.package_cache()))
        http507.execute(["check"], compiler=str(launcher), root=self.root, environment=env)
        self.assertFalse(Path((home / "called").read_text().strip()).exists())

    def test_wrong_or_failed_version_probe_never_runs_build(self):
        compiler = self.root / "compiler"
        marker = self.root / "called"
        for version, status in (("0.0.22", 0), ("0.0.260", 0), ("0.0.26-rc", 0), ("0.0.26", 1)):
            compiler.write_text(f"""#!/bin/sh
if [ "$1" != --version ]; then touch "$MARKER"; exit 0; fi
echo "blood {version}"
exit {status}
""")
            compiler.chmod(0o700)
            with self.subTest(version=version), self.assertRaisesRegex(SystemExit, "expected Blood 0.0.26"):
                http507.execute(["build"], compiler=compiler, root=self.root,
                                environment=dict(os.environ, MARKER=str(marker)))
            self.assertFalse(marker.exists())

    def test_copy_preserves_nested_sources_and_refuses_pre_staged_packages(self):
        dest = self.root.parent / "stage"
        for name in ("target", "pkg", ".blood"):
            directory = self.blood / "app" / name
            directory.mkdir()
            (directory / "input.blood").write_text(name)
        (self.blood / "target").mkdir()
        http507.copy_source(self.root, dest)
        self.assertFalse((dest / "target").exists())
        for name in ("target", "pkg", ".blood"):
            self.assertEqual((dest / "app" / name / "input.blood").read_text(), name)
        (self.blood / "pkg").mkdir()
        with self.assertRaisesRegex(SystemExit, "already has"):
            http507.execute(["check"], root=self.root)

    def test_outputs_cannot_overwrite_inputs(self):
        with self.assertRaisesRegex(SystemExit, "replace build inputs"):
            http507.execute(["build", "-o", str(self.blood / "app/package.blood")], root=self.root)
        if sys.platform == "darwin":
            with self.assertRaisesRegex(SystemExit, "replace build inputs"):
                http507.execute(["build", "-o", str(self.root / "BLOOD/app/package.blood")], root=self.root)
        self.assertEqual(http507.sha(self.blood / "app/package.blood"), http507.PINS["app"])

    def test_source_and_package_links_refused_even_if_bytes_match(self):
        cache = self.root.parent / "cache"
        cache.mkdir()
        _, key = http507.dependencies(self.blood / "package.lock")[0]
        original = http507.package_cache() / key
        (cache / key).symlink_to(original)
        with self.assertRaisesRegex(SystemExit, "input link"):
            self.prepare(cache)
        (cache / key).unlink()
        (cache / key).mkdir()
        (cache / key / "package.blood").symlink_to(original / "package.blood")
        with self.assertRaisesRegex(SystemExit, "input link"):
            http507.copy_inputs(cache / key, self.root / "copy")
        (self.blood / "app/link").symlink_to(original)
        with self.assertRaisesRegex(SystemExit, "input link"):
            http507.copy_source(self.root, self.root / "copy2")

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
if sys.argv[1:] == ["--version"]:
    print("blood 0.0.26")
    sys.exit(0)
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
                             "--emit-header", "target/api.h", "--target", "x86_64-apple-darwin"], compiler=str(compiler),
                            root=root, environment=env)
            record = json.loads(log.read_text())
            self.assertEqual(record["argv"][:3], ["build", "stow_blood.main", "-o"])
            self.assertEqual(record["argv"][-2:], ["--target", "x86_64-apple-darwin"])
            self.assertTrue(record["argv"][3].endswith("outputs/0/stow-s3"))
            self.assertTrue(record["argv"][5].endswith("outputs/1/api.h"))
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
        compiler.write_text("""#!/bin/sh
if [ "$1" = --version ]; then echo 'blood 0.0.26'; exit 0; fi
echo called > "$FAKE_LOG"
exit 23
""")
        compiler.chmod(0o700)
        cwd = os.getcwd()
        try:
            os.chdir(root / "blood")
            with self.assertRaises(SystemExit) as failure:
                http507.execute(["build", "-o", "../bin/stow-s3"], compiler=str(compiler), root=root,
                                environment=dict(os.environ, FAKE_LOG=str(log)))
            self.assertEqual(failure.exception.code, 23)
            self.assertTrue(log.is_file())
            log.unlink()
            with self.assertRaises(SystemExit):
                http507.execute(["build", "-o", "../bin/stow-s3"], compiler=str(compiler), root=root,
                                cache=Path(tmp.name) / "empty-cache")
            self.assertFalse(log.exists())
            self.assertFalse((Path(tmp.name) / "empty-cache").exists())
            self.assertEqual(final.read_bytes(), b"previous")
        finally:
            os.chdir(cwd)


class Http507OutputTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name).resolve()
        self.cwd = root / "checkout"
        self.cwd.mkdir()
        self.stage = root / "stage"
        (self.stage / "blood").mkdir(parents=True)

    def rewrite(self, *args):
        argv, outputs = http507.rewrite_outputs(["build", *args], self.cwd, self.stage)
        for staged, _, _ in outputs:
            staged.parent.mkdir(parents=True, exist_ok=True)
        return argv, outputs

    def test_noop_cannot_republish_copied_source(self):
        (self.stage / "blood/source").write_bytes(b"copied")
        (self.stage / "blood/source").chmod(0o755)
        final = self.cwd / "source"
        final.write_bytes(b"original")
        _, outputs = self.rewrite("-o", "source")
        with self.assertRaises(SystemExit):
            http507.publish_outputs(outputs)
        self.assertEqual(final.read_bytes(), b"original")

    def test_isolated_same_basename_and_non_executable_library_and_header(self):
        for emit in (["--emit", "cdylib"], ["--emit=cdylib"], ["--emit", "staticlib"], ["--emit=staticlib"]):
            with self.subTest(emit=emit):
                library = self.cwd.parent / "lib"
                argv, outputs = self.rewrite("-o=../lib", f"--emit-header={self.cwd}/lib", *emit)
                self.assertEqual([final for _, final, _ in outputs], [library, self.cwd / "lib"])
                self.assertNotEqual(outputs[0][0], outputs[1][0])
                for i, (staged, _, _) in enumerate(outputs):
                    self.assertIn(self.stage / "outputs", staged.parents)
                    self.assertEqual(argv[i + 1].split("=", 1)[1], str(staged))
                    staged.write_text(str(i))
                    staged.chmod(0o644)
                http507.publish_outputs(outputs)
                self.assertEqual([final.read_text() for _, final, _ in outputs], ["0", "1"])
                for staged, _, _ in outputs:
                    staged.unlink()

    def test_missing_and_conflicting_paths(self):
        with patch.object(sys, "platform", "darwin"), self.assertRaisesRegex(SystemExit, "conflicting"):
            self.rewrite("-o", "OUT/Café", "--emit-header", "out/cafe\u0301")
        for flag in ("-o", "--emit-header"):
            for args in ([flag], [flag, ""], [flag + "="], [flag, "--dev"],
                         [flag, "x", "-o", "dir/../x"]):
                with self.subTest(args=args), self.assertRaises(SystemExit):
                    self.rewrite(*args)

    def test_links_and_invalid_outputs_preserve_existing_files(self):
        final = self.cwd / "app"
        final.write_bytes(b"old")
        (self.cwd / "link").symlink_to(final)
        (self.cwd / "alias").symlink_to(self.cwd)
        for path in ("link", "alias/app"):
            with self.subTest(path=path), self.assertRaises(SystemExit):
                self.rewrite("-o", path)
        _, outputs = self.rewrite("-o", "app")
        staged = outputs[0][0]
        staged.symlink_to(final)
        with self.assertRaises(SystemExit):
            http507.publish_outputs(outputs)
        staged.unlink()
        for data, mode in ((b"", 0o755), (b"new", 0o644)):
            staged.write_bytes(data)
            staged.chmod(mode)
            with self.assertRaises(SystemExit):
                http507.publish_outputs(outputs)
        self.assertEqual(final.read_bytes(), b"old")

    def test_batch_failure_preserves_both_files_and_cleans_temporaries(self):
        _, outputs = self.rewrite("-o", "app", "--emit-header", "api.h")
        for staged, final, _ in outputs:
            staged.write_bytes(b"new")
            staged.chmod(0o755)
            final.write_bytes(b"old")
        for module, name in ((shutil, "copyfile"), (os, "replace")):
            original = getattr(module, name)

            def fail_second(source, destination):
                if Path(source).name == "api.h" or Path(destination).name == "api.h":
                    raise OSError("injected failure")
                return original(source, destination)

            with self.subTest(name=name), patch.object(module, name, fail_second):
                with self.assertRaisesRegex(OSError, "injected failure"):
                    http507.publish_outputs(outputs)
                self.assertEqual({p.name: p.read_bytes() for p in self.cwd.iterdir()},
                                 {"app": b"old", "api.h": b"old"})


if __name__ == "__main__":
    unittest.main()
