"""Authenticate the frozen rehearsal and published reader archives, without running them."""

import argparse
import hashlib
import io
import json
import re
import stat
import struct
import tarfile
import zipfile
from pathlib import Path

from receipts import archive_selectors, required

ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/release.yml"
COMMIT = "fe9af03627fe56d262c64b3631e30fc400f6355b"
RUN = 52574945254
VERSION = "0.5.0-rc.7"
TARGETS = {
    "darwin-amd64": "macosx_15_0_x86_64", "darwin-arm64": "macosx_15_0_arm64",
    "linux-amd64": "manylinux_2_34_x86_64", "linux-arm64": "manylinux_2_34_aarch64",
}
PINS = {
    "v0.4.4": "421d0b2a108205b80260b283b568d851c91275f273c1b135c4ab03b861d5b9f3",
    "0.5.0-rc.4": "6090e4a9d4cb213152eef5150228fcbaf7dc99c5ad553e08e4bfb3156179386a",
}
MANIFESTS = {
    "artifacts.json": "f3e8a2dfab4a7d2a8aeaaef3dd9b99b938c6e12f4c837a57891406656a4b2765",
    "consumer-checks.json": "b2ea9756d4b9e32086ab402f93e09213070e17bbe960b9ff59a0238b21ea8674",
}
EXCEPTION = "TestBloodMigrationRefusesInvalidFilenames"


def check(condition, message):
    if not condition:
        raise ValueError(message)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def checked(data, expected, name):
    check(digest(data) == expected, f"{name}: SHA-256 mismatch")
    return data


def read(path):
    check(path.is_file() and not path.is_symlink(), f"expected regular file: {path}")
    return path.read_bytes()


def paths(names):
    check(len(set(names)) == len(names), "duplicate member")
    for name in names:
        check("\\" not in name and all(p not in ("", ".", "..") for p in name.split("/")),
              f"unsafe member: {name}")


def zip_member(raw, name, *, wheel=False):
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        paths(archive.namelist())
        if not wheel:
            check(archive.namelist() == [name], f"expected only {name}")
        for item in archive.infolist():
            mode = item.external_attr >> 16
            check(stat.S_IFMT(mode) in (0, stat.S_IFREG), f"invalid ZIP type: {item.filename}")
            if wheel and item.filename == name:
                check(stat.S_ISREG(mode) and mode & 0o111, "wheel binary is not executable")
        check(archive.testzip() is None, "ZIP integrity failure")
        return archive.read(name)


def tar_members(raw, names, *, sdk=False):
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz") as archive:
        paths(archive.getnames())
        if sdk:
            check(all(n.startswith("package/") for n in archive.getnames()), "unexpected npm path")
        else:
            check(set(archive.getnames()) == {"stow-s3", "LICENSE", "README.md"}, "wrong archive paths")
            check(archive.getmember("stow-s3").mode & 0o111, "archive binary is not executable")
        check(all(m.isfile() for m in archive), "unexpected tar link or special member")
        return [archive.extractfile(n).read() for n in names]


def executable(raw, target):
    binary, = tar_members(raw, ["stow-s3"])
    os_name, cpu = target.split("-")
    if os_name == "darwin":
        check(binary[:4] == b"\xcf\xfa\xed\xfe" and struct.unpack_from("<I", binary, 4)[0]
              == {"amd64": 0x1000007, "arm64": 0x100000c}[cpu]
              and struct.unpack_from("<I", binary, 12)[0] == 2, f"wrong Mach-O: {target}")
    else:
        check(binary[:6] == b"\x7fELF\x02\x01" and struct.unpack_from("<H", binary, 18)[0]
              == {"amd64": 62, "arm64": 183}[cpu] and struct.unpack_from("<H", binary, 16)[0] in (2, 3),
              f"wrong ELF: {target}")
    return binary


def reader(directory, tag, target):
    sums = checked(read(directory / "SHA256SUMS.txt"), PINS[tag], tag)
    name = f"stow-{target}.tar.gz"
    matches = re.findall(r"^([a-f0-9]{64})  " + re.escape(name) + "$", sums.decode(), re.M)
    check(len(matches) == 1, f"missing or duplicate checksum: {name}")
    return executable(checked(read(directory / name), matches[0], name), target)


def compare(row, target, sha, selectors):
    darwin = target.startswith("darwin-")
    home = "/Users" if darwin else "/home"
    check(row["executable"] == home + "/runner/work/_temp/stow-s3" and row["sha256"] == sha,
          f"consumer path or digest: {target}")
    native = {n for n in selectors if n.startswith("TestBloodServe") or not n.startswith("TestBlood")}
    skipped = [EXCEPTION] if darwin else []
    check(len(native) == 9 and sorted(row["native"]) == sorted(native)
          and sorted(row["migration"]) == sorted(selectors - native - set(skipped))
          and row["skipped"] == skipped, f"consumer selectors or skips: {target}")
    check(row["subtests"] == 184 and all(row[k] is True for k in ("python", "npm", "mcp")),
          f"incomplete consumer receipt: {target}")


def doctor(report, binary, target, version):
    check(report["ok"] is True and report["binaryVersion"] == version, "doctor version or status")
    rows = report["checks"]
    names = {row["name"]: row for row in rows}
    check(len(rows) == len(names) and all(row["ok"] is True for row in rows if row["required"]),
          "doctor failed or repeated a check")
    for name, expected in {
        "binary.path": str(binary),
        "binary.version": version,
        "platform": target.replace("-", "/") + " (supported)",
    }.items():
        check(names[name]["ok"] is True and names[name]["detail"] == expected, f"wrong doctor {name}")


def compare_log(target, row, lines, status, local_path, candidate_sha):
    """Compare individual completed results to a separately authenticated hosted receipt."""
    from collections import Counter
    from receipts import verify as verify_results

    check(status == 0, f"runner failed: {status}")
    names = archive_selectors(ROOT)
    compare(row, target, candidate_sha, names)
    verify_results(names, lines, target.split("-")[0], require_runs=True, candidate_sha=candidate_sha)
    passed = Counter(line[5:] for line in lines if line.startswith("PASS "))
    check(passed == Counter(row["native"] + row["migration"]), "different passing selectors")
    waived = [line.split()[1] for line in lines if line.startswith("WAIVED ")]
    check(waived == row["skipped"], "different skipped selectors")
    reports = [json.loads(line) for line in lines if line.startswith('{"protocolVersion"')]
    check(len(reports) == 1, "expected one doctor report")
    doctor(reports[0], local_path, target, VERSION)
    check(lines.count("workspace CLI passed 31 steps") == 1, "workspace step count")
    return {"target": target, "consumer_job": row["job"], "executable": row["sha256"],
            "passed": sorted(passed), "waived": waived, "status": status}

def verify(evidence, published, output):
    artifacts, checks = [json.loads(checked(read(evidence / name), pin, name))
                         for name, pin in MANIFESTS.items()]
    check(artifacts["commit"] == checks["verifiedCommit"] == COMMIT and artifacts["version"] == VERSION
          and checks["run"] == RUN and artifacts["run"] ==
          f"https://github.com/chester-hill-solutions/stow-s3/actions/runs/{RUN}", "wrong rehearsal")
    check(set(artifacts["platforms"]) == set(checks["consumers"]) == set(TARGETS), "wrong targets")
    workflow = WORKFLOW.read_text()
    selectors = archive_selectors(ROOT)
    check(len(selectors) == 30 and all(f"fetch_release {k} {v}" in workflow for k, v in PINS.items()),
          "release selectors or reader pins changed")
    zips = artifacts["workflow_artifacts"]
    check(set(zips) == {f"{p}-{t}" for p in ("wheel", "stow") for t in TARGETS} | {"npm-package"},
          "unexpected artifact list")

    def artifact(label, name):
        raw = read(evidence / "artifacts" / (label + ".zip"))
        check("sha256:" + digest(raw) == zips[label]["digest"], f"{label}: ZIP digest")
        return zip_member(raw, name)

    sdk = artifacts["sdk"]
    name = f"chester-hill-solutions-stow-s3-{VERSION}.tgz"
    check(sdk["name"] == name, "unexpected SDK name")
    packed = checked(artifact("npm-package", name), sdk["digest"], name)
    package, wasm = tar_members(packed, ["package/package.json", "package/dist/stow-runtime.wasm"], sdk=True)
    manifest = json.loads(package)
    check(manifest["name"] == "@chester-hill-solutions/stow-s3" and manifest["version"] == VERSION
          and len(manifest["exports"]) == sdk["entry_points"], "SDK identity")
    checked(wasm, sdk["wasm"], "packaged WASM")
    checked(read(ROOT / "packages/stow-s3/dist/stow-runtime.wasm"), sdk["tracked_wasm"], "tracked WASM")
    output.mkdir(mode=0o700)
    for target, platform in TARGETS.items():
        pins = artifacts["platforms"][target]
        archive = f"stow-{target}.tar.gz"
        raw = checked(artifact("stow-" + target, archive), pins["archive"], archive)
        candidate = checked(executable(raw, target), pins["executable"], target)
        wheel = f"stow_s3-0.5.0rc6-py3-none-{platform}.whl"
        contents = checked(artifact("wheel-" + target, wheel), pins["wheel"], wheel)
        check(zip_member(contents, "stow_s3/_bin/stow-s3", wheel=True) == candidate, "wheel bytes differ")
        compare(checks["consumers"][target], target, digest(candidate), selectors)
        directory = output / target
        directory.mkdir()
        binaries = {"candidate": candidate, **{tag: reader(published / tag, tag, target) for tag in PINS}}
        for label, binary in binaries.items():
            path = directory / label
            path.write_bytes(binary)
            path.chmod(0o500)
            checked(read(path), digest(binary), label)
            print(digest(binary), f" {target}/{label}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for field in ("evidence", "published", "output"):
        parser.add_argument(field, type=Path)
    verify(**vars(parser.parse_args()))
