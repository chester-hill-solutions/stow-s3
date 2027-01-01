"""Migration refusals use a stopped store written by the historical reader."""

import errno
import hashlib
import os
import shutil
import stat
import subprocess
import sys

from checkpoints import snapshot
from native_process import child_env
from publication import refuse
from stores import checksum, get, migrate, refuse_serve, require, seed, store


class FilenameRejected(Exception):
    """Only a Darwin fixture creation failure can waive this check."""


def command(binary, previous, base):
    seed(previous, base / "source")

    def invoke(*args):
        result = subprocess.run([binary, "migrate", *args], cwd=base, timeout=30,
                                env={**child_env(), "HOME": str(base)}, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, text=True)
        return result.returncode, result.stdout

    before = snapshot(base)
    for flag in ("--help", "-h"):
        code, text = invoke(flag)
        require(code == 0 and "--from COPY --to NEW" in text, f"{flag}: {text}")
    for args in ([], ["--from", "source"], ["--to", "new"], ["--from", "source", "--to", ""],
                 ["--from", "source", "--to", "new", "--to", "again"], ["--from", "--to", "--to", "new"],
                 ["--from=source", "--to=new", "--force"], ["--from=source", "--to=new", "extra"]):
        code, text = invoke(*args)
        require(code == 2 and "usage:" in text, f"{args}: {code} {text}")
    require(snapshot(base) == before, "bad arguments changed the store")
    code, text = invoke("--to=new", "--from", "source")
    require(code == 0 and "Migrated 1 bucket, 1 object and 1 open upload" in text, text)
    target = base / "new"
    require(target.is_dir() and stat.S_IMODE(target.stat().st_mode) == 0o700, "wrong destination mode")


def invalid_name(binary, previous, base):
    source = base / "source"
    seed(previous, source)
    invalid = os.fsencode(source / "buckets/bucket/objects") + b"/bad\xff"
    try:
        with open(invalid, "xb") as handle:
            handle.write(b"unknown")
    except OSError as error:
        if sys.platform == "darwin" and error.errno in (errno.EILSEQ, errno.EINVAL):
            raise FilenameRejected("filesystem rejects non-UTF-8 names") from error
        raise
    refuse(binary, source, "filenames")
    with open(invalid, "rb") as handle:
        require(handle.read() == b"unknown", "invalid filename changed")


def duplicate(binary, previous, base):
    source = base / "source"
    seed(previous, source)
    digest = hashlib.sha256(b"key").hexdigest()
    shard = source / "buckets/bucket/objects/_long" / digest[:2]
    shard.mkdir(parents=True)
    (shard / digest).write_bytes(br'{"version":1,"key":"key","data":"YQ==","etag":"\"0cc175b9c0f1b6a831c399e269772661\"","last_modified":"2025-01-02T00:00:00Z"}')
    refuse(binary, source, "duplicate")


def ownership(binary, previous, base):
    source, destination = base / "source", base / "destination"
    seed(previous, source)
    before = snapshot(source)
    migrate(binary, source, destination)
    body = destination / "bodies" / hashlib.sha256(b"bucket|key").hexdigest()
    for replace in (True, False):
        with store(binary, destination, "--max-bytes=8192") as client:
            require(get(client, "key", bucket="bucket")[0] == b"data", "migration changed data")
            if replace:
                client.put_object(Bucket="bucket", Key="key", Body=b"data")
            else:
                client.delete_object(Bucket="bucket", Key="key")
    require(not os.path.lexists(body), "migration retained deleted bytes")
    require(snapshot(source) == before, "destination writes changed the source")


def mixed(binary, previous, base):
    source, clean = base / "source", base / "clean"
    seed(previous, source)
    migrate(binary, source, clean)
    for marker in ("buckets", ".multipart", ".save-requests", ".save-identity.json",
                   ".capacity-binding.json", ".recovery-holds.json", ".recovery-holds.identity"):
        changed = shutil.copytree(clean, base / ("mixed-" + marker))
        (changed / marker).write_bytes(b"unexpected")
        before = snapshot(changed)
        refuse_serve(binary, changed, "mixed")
        require(snapshot(changed) == before, "startup changed conflicting layout")


def ambiguous(binary, previous, base):
    source = base / "source"
    uid = seed(previous, source)
    cases = {
        "mixed": ("state.json", "{}", "mixed"),
        "unmanaged": (".stow-owner", '{"owner":"other","version":1}', "ownership"),
        "identity": (".save-identity.json", "bad", "identity"),
        "pending": (".save-pending.json", "{}", "pending save"),
        "receipt": (".save-requests/receipt.json", "{}", "receipts"),
        "capacity": (".capacity-binding.json", "{}", "unexpected"),
        "recovery": (".recovery-holds.json", "{}", "unexpected"),
        "temp": (".tmp-do-not-delete", "mine", "unexpected"),
        "bucket": ("buckets/bucket/bucket.json", '{"created_at":"bad"}', "bucket"),
        "sidecar": ("buckets/bucket/objects/6b6579.stowmeta", "sidecar", "object"),
        "header": ("buckets/bucket/objects/6b6579", b"STOWOBJ2\xff\xff\xff\xff", "object"),
        "ownerless-upload": (
            f".multipart/{uid}/manifest.json",
            '{"key":"pending","bucket":"lost","initiated":"2026-01-01T00:00:00Z"}',
            "no bucket",
        ),
        "part-number": (f".multipart/{uid}/part-00000", "x", "upload"),
        "ambiguous-part": (f".multipart/{uid}/part-00003.tmp", "x", "upload"),
        "unsupported-checksum": (
            f".multipart/{uid}/manifest.json",
            '{"key":"pending","bucket":"bucket","initiated":"2026-01-01T00:00:00Z","checksum_algorithm":"other"}',
            "upload",
        ),
    }
    for name, (relative, body, reason) in cases.items():
        changed = shutil.copytree(source, base / name)
        (changed / relative).write_bytes(body if isinstance(body, bytes) else body.encode())
        refuse(binary, changed, reason)
    for name, reason in (("changed-data", "object"), ("checksum", "checksum")):
        changed = shutil.copytree(source, base / name)
        record = changed / "buckets/bucket/objects/6b6579"
        raw = bytearray(record.read_bytes())
        if name == "changed-data":
            raw[-1] ^= 1
        else:
            raw[raw.index(checksum(b"data").encode())] = ord("A")
        record.write_bytes(raw)
        refuse(binary, changed, reason)
