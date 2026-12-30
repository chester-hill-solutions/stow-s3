"""Build a local-only workaround for anomalyco/blood#12981 from committed HEAD."""

import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile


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


def prepare(root, cache):
    blood = root / "blood"
    workspace = blood / "workspace.blood"
    app = blood / "app/package.blood"
    lock = blood / "package.lock"
    patch = root / "scripts/http507.patch"
    require(sha(workspace), "c298c479146c059ad8e5c154d039a1f52decca2d86b2ceeb6ad573cb2d678a49", "workspace")
    require(sha(app), "e4f8e85285c4b012385df22c222b1882cfc9fa13c91acae7ab3cecd4021b1230", "app pin")
    require(sha(lock), "8b43814d2eac1aa468d63501e1d800d150beb9664348bf01566ad042a6b827fc", "lock")
    require(sha(patch), "21b54682e3f34558bf9462f87a0eb2a28f2af222c08be21b4b1dd537b0661b0c", "patch")

    # HTTP's transitive dependencies resolve by member name in a local workspace.
    packages = blood / "pkg"
    packages.mkdir()
    for name, key in dependencies(lock):
        shutil.copytree(cache / key, packages / name, symlinks=True)
    require(package_digest(packages), "2f37f5c5b4b7a69e0347317624c55b6c4a75f36521ee79e9110e5130436d7058", "preimage")
    subprocess.run(["git", "apply", "--check", patch], cwd=blood, check=True)
    subprocess.run(["git", "apply", patch], cwd=blood, check=True)
    require(package_digest(packages), "7f05fa27c9d953c6d76a7cf4db2c2dfaf3f252a83d40c0eb3a32f879771a38fd", "postimage")

    workspace.write_text(workspace.read_text().replace('"cabi", "wasm"', '"pkg/*"'))
    app.write_text(re.sub(r"^ +source: \.Git .*\n", "", app.read_text(), flags=re.M))
    lock.unlink()
    version = blood / "app/admin_cors.blood"
    version.write_text(version.read_text().replace('"0.5.0-rc.6"', '"0.5.0-rc.6+local.http507"'))


def build(tmp):
    root = tmp / "src"
    compiler = Path(sys.argv[1]).resolve(strict=True)
    env = dict(HOME=str(tmp), TMPDIR=str(tmp), XDG_CACHE_HOME=str(tmp / "cache"), PATH=os.environ["PATH"])
    subprocess.run(["git", "diff", "--exit-code", "HEAD", "--", "blood", "scripts/http507.py",
                    "scripts/http507.patch", "scripts/export-native.sh", "Makefile"], check=True)
    subprocess.run(["scripts/export-native.sh", "--checkout"], check=True)
    subprocess.run(["scripts/export-native.sh", root], check=True)
    version = subprocess.check_output([compiler, "--version"], cwd=tmp, env=env, text=True)
    require(version.split()[:2], ["blood", "0.0.26"], "compiler")
    print(version.strip(), "patch", sha(root / "scripts/http507.patch"), flush=True)
    prepare(root, package_cache())
    subprocess.run(["scripts/export-native.sh", "--check", root], check=True)
    binary = tmp / "stow-s3-local-http507"
    subprocess.run([compiler, "build", "stow_blood.main", "--offline", "--release", "--opt", "z",
                    "--lto", "full", "-o", binary], cwd=root / "blood", env=env, check=True)
    require(subprocess.check_output([binary, "version"], env=env, text=True).strip(),
            "stow-s3 0.5.0-rc.6+local.http507", "candidate")
    output = Path("output")
    output.mkdir(exist_ok=True)
    dest = Path(tempfile.mkdtemp(prefix="http507-", dir=output)) / binary.name
    try:
        shutil.copyfile(binary, dest)
        require(sha(dest), sha(binary), "output")
        dest.chmod(0o700)
    except BaseException:
        shutil.rmtree(dest.parent)
        raise
    print(sha(dest), dest.resolve())


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="stow-http507-") as folder:
        build(Path(folder).resolve())
