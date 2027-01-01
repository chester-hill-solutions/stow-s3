#!/usr/bin/env python3
"""Stage and run Blood commands with Stow's carried HTTP 507 patch."""

import hashlib
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unicodedata
from contextlib import ExitStack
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


def package_cache(env=None):
    env = os.environ if env is None else env
    cache = Path(env.get("XDG_CACHE_HOME") or Path(env.get("HOME") or Path.home()) / ".cache")
    return Path(env.get("BLOOD_PKG_CACHE") or cache / "blood/v1/pkgs")


def copy_inputs(source, dest, generated=()):
    """Skip only top-level build products. Never dereference input links."""
    def ignore(directory, names):
        skipped = set(generated).intersection(names) if Path(directory) == source else set()
        for name in names:
            path = Path(directory) / name
            if path.is_symlink() or not (path.is_file() or path.is_dir()):
                raise SystemExit(f"unexpected input link or special file: {path}")
        return skipped

    if source.is_symlink():
        raise SystemExit(f"unexpected input link: {source}")
    shutil.copytree(source, dest, symlinks=True, ignore=ignore)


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
    if patch.is_symlink() or not patch.is_file():
        raise SystemExit(f"expected regular patch: {patch}")
    patch_bytes = patch.read_bytes()
    require(hashlib.sha256(patch_bytes).hexdigest(), PINS["patch"], "patch")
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
        copy_inputs(source, packages / name)
    require(package_digest(packages), PREIMAGE, "preimage")
    for path in packages.rglob("*"):
        path.chmod(0o700 if path.is_dir() else 0o600)
    subprocess.run(["git", "apply", "--no-index", "-"], cwd=blood, check=True,
                   input=patch_bytes, env={"PATH": os.environ.get("PATH", os.defpath),
                                           "GIT_CEILING_DIRECTORIES": str(blood.resolve().parent),
                                           "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull})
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
    require(package_digest(packages), FINAL_PACKAGE_DIGEST, "staged packages")
    lock.unlink()


def copy_source(root, dest):
    source = Path(root) / "blood"
    if not source.is_dir():
        raise SystemExit(f"missing Blood sources: {source}")
    copy_inputs(source, dest, generated=(".blood", "target"))


def path_key(path):
    # Default macOS volumes alias case and canonical Unicode spellings even
    # when neither output exists yet. Preserve the original path for I/O.
    if sys.platform == "darwin":
        return Path(unicodedata.normalize("NFD", str(path)).casefold())
    return path


def rewrite_outputs(args, real_cwd, stage_root):
    rewritten, outputs = list(args), []
    destinations = []
    libraries = ("staticlib", "cdylib")
    library = any(arg in ("--emit=staticlib", "--emit=cdylib") or
                  (i and rewritten[i - 1] == "--emit" and arg in libraries)
                  for i, arg in enumerate(rewritten))
    index = 0
    while index < len(rewritten):
        flag, equals, raw = str(rewritten[index]).partition("=")
        if flag not in ("-o", "--emit-header"):
            index += 1
            continue
        if not equals:
            index += 1
            raw = str(rewritten[index]) if index < len(rewritten) else ""
        if not raw or raw.startswith("-"):
            raise SystemExit(f"missing output path for {flag}")
        staged, final = output_path(raw, real_cwd, stage_root, len(outputs))
        key = path_key(final)
        if any(key.is_relative_to(other) or other.is_relative_to(key) for other in destinations):
            raise SystemExit(f"conflicting output paths: {final}")
        destinations.append(key)
        rewritten[index] = (flag + equals if equals else "") + str(staged)
        outputs.append((staged, final, flag == "-o" and not library))
        index += 1
    return rewritten, outputs


def output_path(raw, real_cwd, stage_root, index):
    path = Path(raw)
    if path.name in ("", "..") or str(raw).endswith(("/", "/.")):
        raise SystemExit(f"invalid output path: {raw}")
    final = Path(real_cwd) / path
    # macOS temporary directories commonly start with /var or /tmp.
    if sys.platform == "darwin" and final.parts[:2] in (("/", "var"), ("/", "tmp")):
        final = Path("/private").joinpath(*final.parts[1:])
    if any(parent.is_symlink() for parent in final.parents) or final.is_symlink():
        raise SystemExit(f"unexpected output link: {final}")
    final = final.resolve()
    # Even a relative -o matching a copied source must start out absent.
    staged = Path(stage_root).resolve() / "outputs" / str(index) / path.name
    if staged.exists() or staged.is_symlink() or staged.resolve() != staged:
        raise SystemExit(f"unexpected staged output: {staged}")
    return staged, final


def publish_outputs(outputs):
    for staged, final, requires_executable in outputs:
        if (staged.is_symlink() or staged.resolve() != staged or not staged.is_file()
                or not staged.stat().st_size or staged.stat().st_nlink != 1):
            raise SystemExit(f"compiler did not produce a valid output for {final}")
        if requires_executable and not staged.stat().st_mode & 0o100:
            raise SystemExit(f"compiler output is not executable: {final}")
        if (final.is_symlink() or final.resolve() != final
                or (final.exists() and not final.is_file())):
            raise SystemExit(f"invalid output destination: {final}")

    # Prepare the entire batch before replacing anything. Keep the previous
    # inodes available for rollback if a later rename fails.
    with ExitStack() as stack:
        pending = []
        for staged, final, _ in outputs:
            final.parent.mkdir(parents=True, exist_ok=True)
            folder = Path(stack.enter_context(tempfile.TemporaryDirectory(dir=final.parent)))
            temporary = folder / "new"
            shutil.copyfile(staged, temporary)
            temporary.chmod(staged.stat().st_mode & 0o777)
            previous = folder / "previous" if final.exists() else None
            if previous:
                os.link(final, previous, follow_symlinks=False)
            pending.append((temporary, final, previous))
        with ExitStack() as rollback:
            for temporary, final, previous in pending:
                os.replace(temporary, final)
                if previous:
                    rollback.callback(os.replace, previous, final)
                else:
                    rollback.callback(final.unlink)
            rollback.pop_all()


def compiler_path(compiler, env, version):
    # The default launcher may itself be older and use HOME to find the
    # workspace toolchain. Select it before isolating HOME for both commands.
    home = Path(env.get("HOME") or Path.home()) / ".blood"
    default = home / "bin/blood"
    selected = compiler or env.get("BLOOD") or default
    path = shutil.which(str(selected), path=env.get("PATH"))
    pinned = home / "toolchains" / f"v{version}" / "blood"
    if path and Path(path).absolute() == default and pinned.exists():
        path = pinned
    if not path or not os.access(path, os.X_OK):
        raise SystemExit(f"missing Blood {version} compiler: {path or selected}; set BLOOD to its executable")
    return Path(path).resolve(strict=True)


def execute(args, compiler=None, root=REPO, cache=None, environment=None):
    env = dict(environment if environment is not None else os.environ)
    cache = package_cache(env) if cache is None else cache
    with tempfile.TemporaryDirectory(prefix="stow-blood-") as folder:
        stage_root = Path(folder).resolve()
        stage_blood = stage_root / "blood"
        copy_source(root, stage_blood)
        prepare(stage_blood, cache)
        output_args, outputs = rewrite_outputs(args, Path.cwd(), stage_root)
        source = path_key((Path(root) / "blood").resolve())
        cache_key = path_key(Path(cache).resolve())
        for staged, final, _ in outputs:
            key = path_key(final)
            if (key.is_relative_to(cache_key) or
                    (key.is_relative_to(source) and not key.is_relative_to(source / "target"))):
                raise SystemExit(f"refusing to replace build inputs: {final}")
            staged.parent.mkdir(parents=True, exist_ok=True)
        version = re.search(r'toolchain: "([^"]+)"', (stage_blood / "workspace.blood").read_text())[1]
        compiler = compiler_path(compiler, env, version)
        for key in ("BLOOD_DB", "BLOOD_CACHE_DIR", "BLOOD_OBJ_CACHE", "BLOOD_STD_STORE",
                    "BLOOD_STD_SNAPSHOT", "BLOOD_TOOLCHAIN_ACTIVE", "BLOOD_DAEMON",
                    "BLOOD_DEV_PROVISION", "BLOOD_DEV_CAPTURE", "BLOOD_DEV_STATS"):
            env.pop(key, None)
        env.update(HOME=str(stage_root / "home"), TMPDIR=str(stage_root / "tmp"),
                   XDG_CACHE_HOME=str(stage_root / "cache"), BLOOD_PKG_CACHE=str(stage_root / "pkgs"),
                   BLOOD_OFFLINE="1", BLOOD_TOOLCHAIN="local", BLOOD_TOOLCHAIN_AUTO="0")
        for folder_name in ("home", "tmp", "cache", "pkgs"):
            (stage_root / folder_name).mkdir()
        probe = subprocess.run([compiler, "--version"], cwd=stage_root, env=env,
                               stdout=subprocess.PIPE, text=True, timeout=15)
        if probe.returncode or not re.fullmatch(r"blood " + re.escape(version) + r"(?: \([^\n]*\))?",
                                                probe.stdout.strip()):
            raise SystemExit(f"expected Blood {version} at {compiler}, got {probe.stdout.strip()!r}")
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
