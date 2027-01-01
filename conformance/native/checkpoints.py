"""Refused checkpoint writes must preserve every existing destination member."""

import hashlib
import json
import subprocess
import tempfile
from pathlib import Path

from listeners import prepare_workspace
from native_process import child_env


def command(binary, *args, refuse=False):
    response = subprocess.run([binary, "workspace", *args], capture_output=True, timeout=15,
                              env=child_env())
    if response.returncode < 0 or bool(response.returncode) != refuse:
        raise AssertionError(f"{args}: exit {response.returncode}, stderr={response.stderr!r}")
    return response.stdout


def snapshot(directory):
    """Record the full tree without loading potentially large files into memory."""
    result = {}
    for item in [directory, *directory.rglob("*")]:
        mode = item.lstat().st_mode
        if item.is_symlink():
            content = ("symlink", item.readlink())
        elif item.is_file():
            digest = hashlib.sha256()
            with item.open("rb") as stream:
                for chunk in iter(lambda: stream.read(1024 * 1024), b""):
                    digest.update(chunk)
            content = ("file", digest.digest())
        else:
            content = None
        result[item.relative_to(directory)] = (mode, content)
    return result


def unchanged(binary, directory, *args):
    before = snapshot(directory)
    command(binary, *args, refuse=True)
    if snapshot(directory) != before:
        raise AssertionError(f"refusal changed {directory}")


def capture_collision(binary):
    with tempfile.TemporaryDirectory() as directory:
        wid, registry = prepare_workspace(binary, Path(directory), "note.txt", "source")
        key = "reserved-collision"
        digest = hashlib.sha256(f"stow-checkpoint-request-v1\0{wid}\0{key}".encode()).hexdigest()
        checkpoint = registry / "checkpoints" / ("cp_" + digest[:24])
        (checkpoint / "files").mkdir(parents=True)
        (checkpoint / "files/preserve.txt").write_text("pre-existing checkpoint content")
        unchanged(binary, checkpoint, "checkpoint", "--id", wid, "--registry-dir", registry,
                  "--request-key", key, "--timeout", "5s")


def import_collision(binary):
    with tempfile.TemporaryDirectory() as directory:
        base = Path(directory)
        wid, registry = prepare_workspace(binary, base, "note.txt", "original")
        captured = command(binary, "checkpoint", "--id", wid, "--registry-dir", registry)
        checkpoint_id = json.loads(captured)["checkpoint_id"]
        archive = base / "checkpoint.tar.gz"
        command(binary, "export", "--checkpoint-id", checkpoint_id, "--registry-dir", registry,
                "--output", archive)
        for state in ("incomplete", "symlink"):
            remote = base / state
            checkpoint = remote / "checkpoints" / checkpoint_id
            args = ["import", "--archive", archive, "--registry-dir", remote]
            if state == "incomplete":
                checkpoint.mkdir(parents=True)
                (checkpoint / "marker").write_text("keep")
            else:
                command(binary, *args)
                note = checkpoint / "files/note.txt"
                outside = note.rename(base / "outside")
                note.symlink_to(outside)
            unchanged(binary, checkpoint, *args)


CHECKS = {
    "TestBloodWorkspaceCheckpointPreservesExistingDestination": capture_collision,
    "TestBloodWorkspaceImportPreservesExistingDestination": import_collision,
}
