"""Bind a standalone run to the consumer job's actual extracted executables."""

import argparse
import json
import os
import signal
import subprocess
import sys
import tempfile
from pathlib import Path

from identity import PINS, ROOT, TARGETS, check, checked, digest, doctor, executable, read, reader
from native_process import child_env


def stage(command, env, timeout, *, capture=True, cwd=None, stderr=None):
    # Keep every descendant in this stage's group. A timeout must not strand
    # native listeners or readers holding leases after the runner goes away.
    with subprocess.Popen(command, env=env, cwd=cwd, stderr=stderr, start_new_session=True,
                          stdout=subprocess.PIPE if capture else None, text=True) as process:
        try:
            output, _ = process.communicate(timeout=timeout)
        except BaseException:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            output, _ = process.communicate()
            if output:
                print(output, end="", flush=True)
            raise
        if output:
            print(output, end="", flush=True)
        if process.returncode:
            raise subprocess.CalledProcessError(process.returncode, command)
        return output.splitlines() if output else []


def confirm_inputs(expected):
    for path, sha in expected.items():
        checked(read(path), sha, path)
        check(os.access(path, os.X_OK), f"not executable: {path}")


def signed_batch_check(candidate, env):
    lines = stage([sys.executable, "-B", ROOT / "conformance/native/delete_batch.py", candidate], env, 120)
    expected = [f"PASS signed batch deletion {candidate.name} {backend}"
                for backend in ("memory", "filesystem", "workspace", "mirror")]
    check(lines == expected, "incomplete or unexpected signed batch receipts")


def shipment_check(candidate, env):
    lines = stage([sys.executable, "-B", ROOT / "conformance/native/empty_put.py", candidate], env, 120)
    expected = [line for mode in ("plain", "workspace") for line in (
        f"RUN empty PUT {mode}",
        "verified automatic Expect, empty PUT and replacement readback",
        "verified post-refusal replacement and readback",
        "verified overflow key absent",
        f"PASS empty PUT {mode}: 507 InsufficientStorage",
    )]
    check(lines == expected, "incomplete or unexpected shipment receipts")


def run(target, version, archive, directory, work=ROOT, qualify=False, shipment=False):
    check(archive.name == f"stow-{target}.tar.gz", "archive target mismatch")
    candidate = directory / "stow-s3"
    expected = {candidate: digest(executable(read(archive), target))}
    for tag in PINS:
        folder = directory / tag
        expected[folder / "stow-s3"] = digest(reader(folder, tag, target))
    confirm_inputs(expected)
    for path, sha in expected.items():
        print(sha, path, flush=True)
    with tempfile.TemporaryDirectory() as home:
        env = {**child_env(), "HOME": home, "TMPDIR": home, "XDG_CONFIG_HOME": home, "APPDATA": home,
               "AWS_EC2_METADATA_DISABLED": "true", "AWS_CONFIG_FILE": os.devnull,
               "AWS_SHARED_CREDENTIALS_FILE": os.devnull}
        result = subprocess.check_output([candidate, "doctor", "--json"], env=env, timeout=20)
        doctor(json.loads(result), candidate.resolve(strict=True), target, version)
        stage([work / "scripts/check-native-archive.sh", *expected], env, 1200, capture=False)
        confirm_inputs(expected)
        if shipment:
            signed_batch_check(candidate, env)
            confirm_inputs(expected)
            shipment_check(candidate, env)
            confirm_inputs(expected)
        if qualify:
            safety_check(candidate, env, expected)


def safety_check(candidate, env, expected):
    from qualification import REQUIRED, verify_safety

    print("Running native safety checks including real five-minute reader expiry", flush=True)
    lines = stage([sys.executable, "-B", ROOT / "conformance/native/qualification.py", candidate],
                  env, 600)
    verify_safety(lines)
    confirm_inputs(expected)
    print(f"Accounted for {len(REQUIRED)} required native safety checks")


def terminate(signum, frame):
    # Unwind stage and temporary directory cleanup on runner cancellation.
    raise SystemExit(128 + signum)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, terminate)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=TARGETS)
    parser.add_argument("version")
    parser.add_argument("archive", type=Path)
    parser.add_argument("directory", type=Path)
    parser.add_argument("work", type=Path)
    parser.add_argument("--shipment", action="store_true")
    parser.add_argument("--qualify", action="store_true")
    run(**vars(parser.parse_args()))
