#!/usr/bin/env python3
"""Stage and run Blood commands with Stow's carried HTTP 507 patch."""

import hashlib
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parents[1]
PATCH = REPO / "scripts/http507.patch"

PINS = {
    "workspace": "c298c479146c059ad8e5c154d039a1f52decca2d86b2ceeb6ad573cb2d678a49",
    "app": "e4f8e85285c4b012385df22c222b1882cfc9fa13c91acae7ab3cecd4021b1230",
    "lock": "8b43814d2eac1aa468d63501e1d800d150beb9664348bf01566ad042a6b827fc",
    "patch": "21b54682e3f34558bf9462f87a0eb2a28f2af222c08be21b4b1dd537b0661b0c",
}
PREIMAGE = "2f37f5c5b4b7a69e0347317624c55b6c4a75f36521ee79e9110e5130436d7058"
POSTIMAGE = "7f05fa27c9d953c6d76a7cf4db2c2dfaf3f252a83d40c0eb3a32f879771a38fd"
FINAL_PACKAGE_DIGEST = "cb88c366952e1ef3d8c6e7160594b88f6c4bcd5a38ae37ce6ad198ba14c530c9"


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def require(actual, expected, label):
    if actual != expected:
        raise SystemExit(f"{label}: expected {expected}, got {actual}; stop and review #12981")


def package_digest(folder):
    digest = hashlib.sha256()
    for path in sorted(folder.rglob("*")):
        if path.is_symlink():
            raise SystemExit(f"unexpected package link: {path}")
        if path.is_file():
            digest.update(str(path.relative_to(folder)).encode() + b"\0" + bytes.fromhex(sha(path)))
    return digest.hexdigest()


def package_cache():
    cache = Path(os.environ.get("XDG_CACHE_HOME", Path.home() / ".cache"))
    return Path(os.environ.get("BLOOD_PKG_CACHE", cache / "blood/v1/pkgs"))


def dependencies(lock):
    return re.findall(r'name: "([^"]+)".*?hash: "blake3:(\w+)"', lock.read_text(), re.S)


def strip_test_dependencies(text):
    out, skip = [], False
    for line in text.splitlines(keepends=True):
        if skip:
            if "]" in line:
                skip = False
            continue
        if re.match(r"^\s*test_deps:\s*\[", line):
            if "]" not in line:
                skip = True
            continue
        out.append(line)
    if skip:
        raise SystemExit("unterminated test_deps block in staged package")
    return "".join(out)


def prepare(blood, cache=None, patch=PATCH):
    """Patch a disposable Blood workspace copied from this checkout."""
    blood = Path(blood)
    cache = Path(cache) if cache is not None else package_cache()
    patch = Path(patch)
    workspace = blood / "workspace.blood"
    app = blood / "app/package.blood"
    lock = blood / "package.lock"
    require(sha(workspace), PINS["workspace"], "workspace")
    require(sha(app), PINS["app"], "app pin")
    require(sha(lock), PINS["lock"], "lock")
    require(sha(patch), PINS["patch"], "patch")
    packages = blood / "pkg"
    if packages.exists():
        raise SystemExit(f"staged workspace already has {packages}")
    packages.mkdir()
    for name, key in dependencies(lock):
        source = cache / key
        if not source.is_dir():
            raise SystemExit(
                f"missing locked package {name}: {source}; "
                "run `make blood-pkg-fetch` to populate the cache "
                "(or set BLOOD_PKG_CACHE / XDG_CACHE_HOME; "
                f"current cache is {cache})"
            )
        shutil.copytree(source, packages / name)
    for path in packages.rglob("*"):
        if path.is_file():
            path.chmod(path.stat().st_mode | 0o600)
    require(package_digest(packages), PREIMAGE, "preimage")
    subprocess.run(["git", "apply", "--check", str(patch)], cwd=blood, check=True)
    subprocess.run(["git", "apply", str(patch)], cwd=blood, check=True)
    require(package_digest(packages), POSTIMAGE, "postimage")

    text = workspace.read_text()
    old = 'members: ["core", "app", "cabi", "wasm"]'
    if text.count(old) != 1:
        raise SystemExit("workspace members changed")
    workspace.write_text(text.replace(old, 'members: ["core", "app", "cabi", "wasm", "pkg/*"]'))

    text = app.read_text()
    new, count = re.subn(r"^ +source: \.Git .*\n", "", text, flags=re.M)
    if count != 3:
        raise SystemExit(f"expected three Git app dependencies, found {count}")
    app.write_text(new)

    # Locked packages never run their test suites here. Removing their private
    # test dependencies and tests keeps Stow's workspace self-contained; the
    # carried patch itself was already verified above.
    for manifest in sorted(packages.rglob("package.blood")):
        manifest.write_text(strip_test_dependencies(manifest.read_text()))
    for path in sorted(packages.rglob("*"), reverse=True):
        if path.is_file() and (path.name.endswith("_tests.blood") or
                               path.name.endswith("_spec.blood") or path.name == "tests.blood"):
            path.unlink()
        elif path.is_dir() and not any(path.iterdir()):
            path.rmdir()
    if FINAL_PACKAGE_DIGEST is not None:
        require(package_digest(packages), FINAL_PACKAGE_DIGEST, "staged packages")
    lock.unlink()


def copy_source(root, dest):
    source = Path(root) / "blood"
    if not source.is_dir():
        raise SystemExit(f"missing Blood sources: {source}")
    for path in source.rglob("*"):
        if path.is_symlink():
            raise SystemExit(f"unexpected source link: {path}")
    shutil.copytree(source, dest, ignore=shutil.ignore_patterns(".blood", "target", "pkg"))


def rewrite_outputs(args, real_cwd, stage_root):
    rewritten, outputs = list(args), []
    index = 0
    while index < len(rewritten):
        arg = rewritten[index]
        if arg in ("-o", "--emit-header") and index + 1 < len(rewritten):
            raw = rewritten[index + 1]
            staged, final = output_path(raw, real_cwd, stage_root, len(outputs))
            rewritten[index + 1] = str(staged)
            outputs.append((staged, final))
            index += 2
            continue
        for flag in ("-o=", "--emit-header="):
            if arg.startswith(flag):
                raw = arg[len(flag):]
                staged, final = output_path(raw, real_cwd, stage_root, len(outputs))
                rewritten[index] = flag + str(staged)
                outputs.append((staged, final))
                break
        index += 1
    return rewritten, outputs


def output_path(raw, real_cwd, stage_root, index):
    path = Path(raw)
    if path.is_absolute():
        final = path
        staged = Path(stage_root).resolve() / "outputs" / f"{index}-{path.name}"
        return staged, final
    final = (Path(real_cwd) / path).resolve()
    staged = (Path(stage_root).resolve() / "blood" / path).resolve()
    if Path(stage_root).resolve() not in staged.parents:
        staged = Path(stage_root).resolve() / "outputs" / f"{index}-{path.name}"
    return staged, final


def publish_outputs(outputs):
    for staged, final in outputs:
        if not staged.is_file() or staged.is_symlink():
            raise SystemExit(f"compiler did not produce {final}")
    for staged, final in outputs:
        final.parent.mkdir(parents=True, exist_ok=True)
        temporary = final.with_name(f".{final.name}.tmp-{os.getpid()}")
        try:
            shutil.copyfile(staged, temporary)
            temporary.chmod(staged.stat().st_mode & 0o777)
            os.replace(temporary, final)
        finally:
            if temporary.exists():
                temporary.unlink()


def execute(args, compiler=None, root=REPO, cache=None, environment=None):
    compiler = compiler or os.environ.get("BLOOD") or str(Path.home() / ".blood/bin/blood")
    with tempfile.TemporaryDirectory(prefix="stow-blood-") as folder:
        stage_root = Path(folder).resolve()
        stage_blood = stage_root / "blood"
        copy_source(root, stage_blood)
        prepare(stage_blood, cache)
        output_args, outputs = rewrite_outputs(args, Path.cwd(), stage_root)
        for staged, _ in outputs:
            staged.parent.mkdir(parents=True, exist_ok=True)
        env = dict(environment if environment is not None else os.environ)
        env.update(HOME=str(stage_root / "home"), TMPDIR=str(stage_root / "tmp"),
                   XDG_CACHE_HOME=str(stage_root / "cache"), BLOOD_PKG_CACHE=str(stage_root / "pkgs"),
                   BLOOD_OFFLINE="1")
        for folder_name in ("home", "tmp", "cache", "pkgs"):
            (stage_root / folder_name).mkdir()
        process = subprocess.run([compiler, *output_args], cwd=stage_blood, env=env)
        if process.returncode:
            raise SystemExit(process.returncode)
        publish_outputs(outputs)


def main(argv):
    if len(argv) >= 3 and argv[0] == "--compiler":
        compiler, args = argv[1], argv[2:]
    else:
        compiler, args = None, argv
    if args and args[0] == "--":
        args = args[1:]
    if not args:
        raise SystemExit("usage: http507.py [--compiler PATH] -- BLOOD_ARGS...")
    execute(args, compiler=compiler)


if __name__ == "__main__":
    main(sys.argv[1:])
