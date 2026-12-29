"""Portable checkpoint compatibility through native workspace serve and historical restore."""

import hashlib
import json
import stat
from contextlib import contextmanager
from pathlib import Path

from checkpoints import snapshot
from listeners import prepare_workspace
from native_process import run, running
from stores import get, require, s3_client


@contextmanager
def workspace(binary, wid, registry):
    with running(binary, ["workspace", "serve", "--id", wid, "--registry-dir", registry],
                 workspace=True) as ready:
        with s3_client(ready) as client:
            yield client


def check_modes(previous, registry, checkpoint_id, base):
    root = registry / "checkpoints"
    checkpoint = root / checkpoint_id
    for path in (root, checkpoint, *checkpoint.rglob("*")):
        mode = path.lstat().st_mode
        require(stat.S_ISDIR(mode) or stat.S_ISREG(mode), f"unexpected checkpoint entry {path}")
        expected = 0o700 if stat.S_ISDIR(mode) else (0o400 if checkpoint / "files" in path.parents else 0o600)
        require(stat.S_IMODE(mode) == expected, f"{path}: wrong mode {mode:o}")
    restored = base / "legacy-restored"
    run(previous, "workspace", "restore", "--checkpoint-id", checkpoint_id, "--registry-dir", registry,
        "--root", restored, home=base)
    return restored


def permissions(candidate, previous, base):
    wid, registry = prepare_workspace(candidate, base, "nested/note.txt", "mode-sensitive")
    root = base / "workspace"
    (root / "nested/note.txt").chmod(0o640)
    (root / ".env").write_text("excluded secret")
    with workspace(candidate, wid, registry) as client:
        client.put_object(Bucket="workspace", Key="NUL.txt", Body=b"portable body")
    capture = run(candidate, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry,
                  "--request-key", "permission-compat", "--timeout", "5s", "--portable", home=base)
    ident = json.loads(capture)["result"]["checkpoint"]["id"]
    require(ident, "missing permission checkpoint ID")
    checkpoint = registry / "checkpoints" / ident
    restored = check_modes(previous, registry, ident, base)
    require((checkpoint / "receipt.json").is_file(), "missing checkpoint receipt")
    manifest = json.loads((checkpoint / "manifest.json").read_bytes())
    modes = {item["path"]: item["mode"] for item in manifest["files"]}
    require(modes.get("nested/note.txt") == 0o640 and ".env" not in modes, "capture modes/exclusions")
    require(len(manifest["payloads"]) == 1 and manifest["objects"], "missing portable object")
    payload = manifest["payloads"][0]
    require(payload["mode"] == 0o600 and
            stat.S_IMODE((checkpoint / "objects" / payload["path"]).stat().st_mode) == 0o600,
            "incorrect portable payload mode")
    note = restored / "nested/note.txt"
    require(note.read_bytes() == b"mode-sensitive" and stat.S_IMODE(note.stat().st_mode) == 0o640
            and not (restored / ".env").exists(), "legacy restoration changed files")


OBJECTS = {
    ("primary", "normal.txt"): b"hello world",
    ("primary", "NORMAL.txt"): b"collision",
    ("primary", "odd?/key"): b"escaped",
    ("secondary", "normal.txt"): b"secondary",
    ("secondary", "NORMAL.txt"): b"other collision",
    ("secondary", "odd?/key"): b"other escaped",
}


def round_trip(candidate, previous, base):
    wid, registry = prepare_workspace(candidate, base, "normal.txt", bucket="primary", working="repo")
    with workspace(candidate, wid, registry) as client:
        for bucket in ("secondary", "empty-bucket"):
            client.create_bucket(Bucket=bucket)
        for (bucket, key), body in {**OBJECTS, ("secondary", "../.env"): b"secret"}.items():
            client.put_object(Bucket=bucket, Key=key, Body=body, ContentType="application/custom",
                              Metadata={"project": "stow"})
    (base / "workspace/normal.txt").chmod(0o660)

    def cli(*args):
        return json.loads(run(candidate, "workspace", *args, home=base))

    captured = cli("checkpoint", "--id", wid, "--registry-dir", registry, "--portable")
    ident = captured["checkpoint_id"]
    require(ident and captured["version"] == 2 and captured["objects"] == 6 and captured["bytes"],
            "bad portable capture")
    manifest = json.loads((registry / "checkpoints" / ident / "manifest.json").read_bytes())
    require(manifest["version"] == 2 and len(manifest["objects"]) == 6 and len(manifest["payloads"]) == 5
            and len(manifest["buckets"]) == 3 and manifest["excluded"] == ["s3://secondary/../.env"],
            "bad portable manifest")
    for obj in manifest["objects"]:
        require(obj["content_type"] == "application/custom" and obj["metadata"]["project"] == "stow",
                "portable metadata changed")
    archive = base / "checkpoint.tar.gz"
    evidence = cli("export", "--checkpoint-id", ident, "--registry-dir", registry, "--output", archive)
    data = archive.read_bytes()
    require(evidence["checkpoint_id"] == ident and Path(evidence["archive"]) == archive
            and evidence["bytes"] == len(data) and evidence["sha256"] == hashlib.sha256(data).hexdigest(),
            "incorrect archive evidence")
    preview = cli("preview", "--archive", archive)
    require(preview["primary_bucket"] == "primary" and len(preview["objects"]) == 6
            and preview["bytes"] == captured["bytes"], "wrong preview")
    remote = base / "remote"
    for attempt in range(2):
        cli("import", "--archive", archive, "--registry-dir", remote)
        if not attempt:
            check_modes(previous, remote, ident, base)
    destination = base / "restored"
    restored = cli("restore", "--checkpoint-id", ident, "--registry-dir", remote, "--root", destination)
    require(restored["workspace_id"], "missing restored workspace ID")
    reopened = cli("resume", "--registry-dir", remote, "--id", restored["workspace_id"])
    require(reopened["workspace_id"] == restored["workspace_id"]
            and Path(reopened["working_directory"]) == Path(restored["working_directory"]) == destination / "repo",
            "restore and resume disagree about the working directory")
    with workspace(candidate, restored["workspace_id"], remote) as client:
        for (bucket, key), expected in OBJECTS.items():
            body, obj = get(client, key, bucket=bucket)
            require(body == expected and obj["ContentType"] == "application/custom"
                    and obj["Metadata"]["project"] == "stow", f"restored object changed: {bucket}/{key}")
        buckets = sorted(item["Name"] for item in client.list_buckets()["Buckets"])
        require(buckets == ["empty-bucket", "primary", "secondary"], "wrong restored buckets")
    require(stat.S_IMODE((destination / "normal.txt").stat().st_mode) == 0o660, "wrong restored mode")

def delta_integrity(candidate, previous, base):
    wid, registry = prepare_workspace(candidate, base)
    root = base / "workspace"
    checkpoints = registry / "checkpoints"

    def cli(*args, refuse=False):
        output = run(candidate, "workspace", *args, "--registry-dir", registry,
                     refusal="" if refuse else None, home=base)
        return None if refuse else json.loads(output)

    def capture():
        return cli("checkpoint", "--id", wid)["checkpoint_id"]

    def files(ident):
        manifest = json.loads((checkpoints / ident / "manifest.json").read_bytes())
        return {item["path"]: item for item in manifest["files"]}

    (root / "gone").write_text("old")
    (root / "same").write_text("keep")
    original = capture()
    (root / "same").write_text("local")
    third = capture()
    (root / "same").write_text("keep")
    (root / "gone").unlink()
    (root / "added").write_text("new")
    (root / "seed.txt").write_text("edit")
    target = capture()
    common = ["--from", original, "--to", target]
    delta = base / "delta.json"
    create = ["delta", *common, "--output", delta]
    cli(*create)
    raw = delta.read_bytes()
    doc = json.loads(raw)
    require(doc["files"] == 3 and doc["bytes"] == 7, "wrong delta totals")
    left, right = files(original), files(target)
    expected = [
        {"path": "added", "kind": "added", "to": right["added"]},
        {"path": "gone", "kind": "deleted", "from": left["gone"]},
        {"path": "seed.txt", "kind": "changed", "from": left["seed.txt"], "to": right["seed.txt"]},
    ]
    diff = cli("diff", *common)["changes"]
    require(diff == expected == doc["changes"], f"unexpected diff {diff}")

    def apply(ident, refuse=False):
        return cli("apply", "--base", ident, "--delta", delta, refuse=refuse)

    applied = apply(original)["checkpoint_id"]
    restored = check_modes(previous, registry, applied, base)
    require(files(applied) == right and (restored / "added").read_bytes() == b"new"
            and (restored / "seed.txt").read_bytes() == b"edit" and not (restored / "gone").exists(),
            "delta missed changes")
    other = apply(third)["checkpoint_id"]
    require((checkpoints / other / "files/same").read_bytes() == b"local", "unrelated edit lost")

    def replace_with_link(path):
        outside = path.rename(base / path.name)
        path.symlink_to(outside)

    replace_with_link(checkpoints / target / "files/seed.txt")
    delta.unlink()
    cli(*create, refuse=True)
    require(not delta.is_symlink() and not delta.exists(), "failed delta published output")
    delta.write_bytes(raw)
    replace_with_link(checkpoints / original / "files/same")
    before = snapshot(checkpoints)
    apply(original, refuse=True)
    require(before == snapshot(checkpoints), "failed apply changed checkpoints")
