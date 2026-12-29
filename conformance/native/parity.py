"""Bind a standalone run to the consumer job's actual extracted executables."""

import argparse
import json
import os
import subprocess
import tempfile
from pathlib import Path

from identity import PINS, ROOT, TARGETS, check, checked, digest, doctor, executable, read, reader
from native_process import child_env


def run(target, version, archive, directory, work=ROOT):
    check(archive.name == f"stow-{target}.tar.gz", "archive target mismatch")
    candidate = directory / "stow-s3"
    expected = {candidate: digest(executable(read(archive), target))}
    for tag in PINS:
        folder = directory / tag
        expected[folder / "stow-s3"] = digest(reader(folder, tag, target))
    for path, sha in expected.items():
        checked(read(path), sha, path)
        check(os.access(path, os.X_OK), f"not executable: {path}")
        print(sha, path, flush=True)
    with tempfile.TemporaryDirectory() as home:
        env = {**child_env(), "HOME": home, "XDG_CONFIG_HOME": home, "APPDATA": home,
               "AWS_EC2_METADATA_DISABLED": "true", "AWS_CONFIG_FILE": os.devnull,
               "AWS_SHARED_CREDENTIALS_FILE": os.devnull}
        result = subprocess.check_output([candidate, "doctor", "--json"], env=env, timeout=20)
        doctor(json.loads(result), candidate.resolve(strict=True), target, version)
        subprocess.run([work / "scripts/check-native-archive.sh", *expected],
                       env=env, timeout=1200, check=True)
        for path, sha in expected.items():
            checked(read(path), sha, path)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=TARGETS)
    parser.add_argument("version")
    parser.add_argument("archive", type=Path)
    parser.add_argument("directory", type=Path)
    parser.add_argument("work", type=Path)
    run(**vars(parser.parse_args()))
