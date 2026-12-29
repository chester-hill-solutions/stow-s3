"""Inject faults only into disposable private migrations, after observing staged bytes."""

import os
import shutil
import signal
import subprocess
import time
from pathlib import Path
from datetime import datetime, timezone

from checkpoints import snapshot
from native_process import child_env
from stores import checksum, get, migrate, require, seed, store


def part_timestamp(candidate, previous, base):
    source, target = base / "source", base / "destination"
    uid = seed(previous, source)
    stamp = datetime(2024, 1, 9, 12, 34, 56, tzinfo=timezone.utc)
    os.utime(source / ".multipart" / uid / "part-00003", (stamp.timestamp(),) * 2)
    migrate(candidate, source, target)
    with store(candidate, target) as client:
        upload = dict(Bucket="bucket", Key="pending", UploadId=uid)
        parts = client.list_parts(**upload)["Parts"]
        require(len(parts) == 1 and parts[0]["PartNumber"] == 3 and parts[0]["LastModified"] == stamp,
                "wrong part identity or time")
        client.complete_multipart_upload(**upload, MultipartUpload={
            "Parts": [{"PartNumber": 3, "ETag": parts[0]["ETag"]}]})
        data, reply = get(client, "pending", bucket="bucket", ChecksumMode="ENABLED")
        require(data == b"part" and reply["ChecksumSHA256"] == checksum(data), "lost checksum policy")


def refuse(candidate, source, reason):
    before = snapshot(source.parent)
    migrate(candidate, source, source.with_name(source.name + "-new"), reason)
    require(snapshot(source.parent) == before, f"refusal changed {source} or left a destination")


def links(candidate, previous, base):
    source = base / "source"
    uid = seed(previous, source)
    record = "buckets/bucket/objects/6b6579"
    for index, path in enumerate((record, "buckets/bucket/objects", "buckets/bucket/bucket.json",
                                  f".multipart/{uid}/part-00003", ".stow.lock", ".save-requests")):
        copied = shutil.copytree(source, base / f"link-{index}")
        file = copied / path
        if file.is_dir():
            shutil.rmtree(file)
        else:
            file.unlink()
        file.symlink_to(source / path)
        refuse(candidate, copied, "stow-s3 migrate:")
    hardlink = shutil.copytree(source, base / "hard-link")
    linked_record, external = hardlink / record, base / "external"
    os.link(linked_record, external)
    before_link = linked_record.stat()
    refuse(candidate, hardlink, "hard-linked")
    after_link, after_external = linked_record.stat(), external.stat()
    require((after_link.st_dev, after_link.st_ino, after_link.st_nlink)
            == (before_link.st_dev, before_link.st_ino, before_link.st_nlink)
            == (after_external.st_dev, after_external.st_ino, after_external.st_nlink),
            "hard-link refusal changed source inode or link topology")
    missing = shutil.copytree(source, base / "missing-lock")
    (missing / ".stow.lock").unlink()
    refuse(candidate, missing, "lock")
    with store(previous, source):
        refuse(candidate, source, "in use")
    link = base / "dangling"
    link.symlink_to("missing")
    before = snapshot(base)
    for destination in (source, link, source / "child", source / "buckets/child"):
        migrate(candidate, source, destination, "destination")
    require(snapshot(base) == before, "unsafe destination was touched")


def foreign(stage, fault):
    if fault == "state-collision":
        return stage / "state.json"
    if fault == "staging-dir":
        return stage / "unknown/foreign"
    return stage / "bodies/unlisted"


def inject(process, source, target, body, fault):
    if fault == "kill":
        process.kill()
        return ""
    if fault == "concurrent-destination":
        target.mkdir()
        return "publish destination"
    if fault.startswith("swapped-body"):
        body.rename(body.with_suffix(".first"))
        body.write_bytes(body.with_suffix(".first").read_bytes())
        body.chmod(0o600)
        if fault == "swapped-body":
            return "staging changed"
    if fault in ("changed-source", "swapped-body-and-source"):
        owner = source / ".stow-owner"
        owner.write_bytes(owner.read_bytes().replace(b"stow", b"else", 1))
        return "source changed" if fault == "changed-source" else "changed"
    entry = foreign(body.parent.parent, fault)
    entry.parent.mkdir(exist_ok=True)
    entry.write_bytes(b"foreign")
    if fault == "extra-and-incomplete":
        (source / ".multipart").rename(source / ".held")
        return "preserve private staging"
    return "staging changed"


def interrupt(candidate, source, target, fault):
    with subprocess.Popen([candidate, "migrate", "--from", source, "--to", target],
                          env=child_env(), stdout=subprocess.DEVNULL, stderr=subprocess.PIPE) as process:
        try:
            deadline = time.monotonic() + 30
            minimum = 4 if fault.startswith("swapped-body") else 1
            while True:
                bodies = sorted(source.parent.glob(".stow-migrate-*/bodies/" + "?" * 64))
                if len(bodies) >= minimum:
                    break
                require(process.poll() is None and time.monotonic() < deadline and not target.exists(),
                        f"{fault}: could not observe a staged body before publication")
                time.sleep(0.001)
            expected = inject(process, source, target, bodies[0], fault)
            _, error = process.communicate(timeout=30)
            if fault == "kill":
                require(process.returncode == -signal.SIGKILL, "migration escaped interruption")
            else:
                require(process.returncode > 0 and expected.encode() in error, f"{fault}: {error!r}")
            return bodies[0].parent.parent
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()


def publication(candidate, previous, base, faults):
    original = base / "original"
    seed(previous, original)
    for index in range(256):
        file = original / "buckets/bucket/objects" / f"json/{index}".encode().hex()
        file.write_bytes(br'{"version":1,"data":"YQ==","etag":"\"0cc175b9c0f1b6a831c399e269772661\"","last_modified":"2025-01-02T00:00:00Z","metadata":{"X-Amz-Meta-A":"b"}}')
    for fault in faults:
        source = shutil.copytree(original, base / fault / "source")
        target = source.parent / "destination"
        before = snapshot(source)
        stage = interrupt(candidate, source, target, fault)
        if fault == "extra-and-incomplete":
            (source / ".held").rename(source / ".multipart")
        if fault == "concurrent-destination":
            require(not list(target.iterdir()), "migration replaced concurrent directory")
        else:
            require(not os.path.lexists(target), f"{fault}: migration published destination")
        if fault == "kill":
            left = snapshot(stage)
            migrate(candidate, source, target)
            require(snapshot(stage) == left, "retry reused abandoned staging data")
            with store(candidate, target) as client:
                data, response = get(client, "json/17", bucket="bucket")
                require(data == b"a" and response["Metadata"]["a"] == "b", "bad record after retry")
        elif fault.startswith("swapped-body"):
            displaced, = (stage / "bodies").glob("*.first")
            require(displaced.with_suffix("").is_file(), "substituted body lost")
        elif fault in ("changed-source", "concurrent-destination"):
            require(not stage.exists(), "refusal left staging data")
        else:
            require(foreign(stage, fault).read_bytes() == b"foreign", "staging collision overwritten")
        after = snapshot(source)
        if fault in ("changed-source", "swapped-body-and-source"):
            before.pop(Path(".stow-owner"))
            after.pop(Path(".stow-owner"))
        require(before == after, f"{fault}: migration changed source")


def interrupted(candidate, previous, base):
    publication(candidate, previous, base, ("kill", "concurrent-destination", "changed-source",
                                            "swapped-body", "swapped-body-and-source"))


def extra_members(candidate, previous, base):
    publication(candidate, previous, base, ("staging-file", "staging-dir", "state-collision",
                                            "extra-and-incomplete"))
