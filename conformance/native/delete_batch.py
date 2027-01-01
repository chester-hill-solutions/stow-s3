"""Signed DeleteObjects admission checks, using only disposable local listeners."""
import argparse
import tempfile
from pathlib import Path

from checkpoints import snapshot
from concurrency import loopback_proxy
from listeners import prepare_workspace
from multipart import refused
from native_process import running
from publication_controls import raw
from readback import local_pair, pair_server
from stores import get, ok, require, s3_client

KEYS = ("first.txt", "second.txt")
BUCKET = "bucket"
SERVE = ["serve", "--host=127.0.0.1", "--port=0"]


def reject(client, bucket):
    first, second = KEYS
    with refused("InvalidArgument", 400):
        client.delete_object(Bucket=bucket, Key=second, VersionId="old")
    with refused("InvalidArgument", 400):
        client.delete_objects(Bucket=bucket, Delete={"Objects": [{"Key": second, "VersionId": "null"}]})
    for quiet in (False, True):
        for value in ("old", ""):
            pair = [{"Key": first}, {"Key": second, "VersionId": value}]
            for objects in (pair, pair[::-1]):
                with refused("InvalidArgument", 400):
                    client.delete_objects(Bucket=bucket, Delete=dict(Objects=objects, Quiet=quiet))

    def expect(body, code, status=400, **kwargs):
        actual, data = raw(client, "delete=", bucket=bucket, key="", body=body.encode(), capture=True, **kwargs)
        require(actual == status and f"<Code>{code}</Code>".encode() in data,
                f"expected {status} {code}, received {actual}: {data!r}")

    plain = f"<Object><Key>{first}</Key></Object>"
    start = f"<Delete>{plain}<Object><Key>{second}</Key>"
    end = "</Object></Delete>"
    expect(start + "<VersionId/>" + end, "InvalidArgument")
    expect(f'<s:Delete xmlns:s="http://s3.amazonaws.com/doc/2006-03-01/"><s:Object>'
           f'<s:VersionId>old</s:VersionId><s:Key>{second}</s:Key></s:Object>{plain}</s:Delete>',
           "InvalidArgument")
    expect(start + "<VersionId/></Delete>", "MalformedXML")
    expect(start + end, "NotImplemented", 501, extra={"If-Match": "*"})
    expect(start + end, "BadDigest", extra={"Content-MD5": "1B2M2Y8AsgTpgAmY7PhCfg=="})
    expect(start + "<VersionId/>" + end, "AccessDenied", 403, no_auth=True)
    for guard in ("ETag", "LastModifiedTime", "Size"):
        expect(start + f"<{guard}/>" + end, "NotImplemented", 501)


def seed(client, bucket):
    for key in KEYS:
        ok(client.put_object(Bucket=bucket, Key=key, Body=key.encode()))


def verify(client, bucket):
    for key in KEYS:
        require(get(client, key, bucket=bucket)[0] == key.encode(), f"changed bytes for {key}")


def ordinary(binary, base, backend):
    workspace = backend == "workspace"
    bucket = "workspace" if workspace else BUCKET
    root = base / backend
    if workspace:
        wid, registry = prepare_workspace(binary, base)
        args = ["workspace", "serve", "--id", wid, "--registry-dir", registry]
    else:
        args = SERVE + (["--backend=memory"] if backend == "memory" else ["--data-dir", root])
    args += ["--max-request-bytes", "4096"]
    with running(binary, args, workspace=workspace) as ready, s3_client(ready) as client:
        if not workspace:
            ok(client.create_bucket(Bucket=bucket))
        seed(client, bucket)
        verify(client, bucket)
        before = snapshot(root) if backend != "memory" else None
        if workspace:
            require((root / ".stow/index.json").is_file(), "missing workspace index")
            for key in KEYS:
                require((root / key).read_bytes() == key.encode(), "wrong workspace file")
        reject(client, bucket)
        status, data = raw(client, "delete=", bucket=bucket, key="", capture=True,
                           body=b"<Delete>" + b" " * 4096 + b"</Delete>")
        require(status == 400 and b"<Code>EntityTooLarge</Code>" in data, "lost request limit")
        require(before is None or snapshot(root) == before, f"{backend}: rejected batch changed persisted state")
        verify(client, bucket)
        if backend == "memory":
            positive(client, bucket)
    if backend != "memory":
        with running(binary, args, workspace=workspace) as ready, s3_client(ready) as client:
            verify(client, bucket)
            require(snapshot(root) == before, f"{backend}: changed state after reopen")
            positive(client, bucket)


def positive(client, bucket):
    for key, quiet in zip(KEYS, (False, True)):
        reply = ok(client.delete_objects(Bucket=bucket, Delete=dict(Objects=[{"Key": key}], Quiet=quiet)))
        require(reply.get("Deleted", []) == ([] if quiet else [{"Key": key}]), "wrong delete response")
        with refused("NoSuchKey", 404):
            client.get_object(Bucket=bucket, Key=key)


def mirror(binary, root, warmer):
    calls = []
    warm = [("GET", f"/{BUCKET}/{key}") for key in KEYS]

    def permit(method, path, headers):
        calls.append((method, path))
        return calls == warm[:len(calls)]

    with running(binary, SERVE + ["--backend=memory"]) as origin, s3_client(origin) as upstream:
        ok(upstream.create_bucket(Bucket=BUCKET))
        seed(upstream, BUCKET)
        with loopback_proxy(origin["endpoint"], permit) as (endpoint, _, _):
            pair = dict(origin, endpoint=endpoint)
            # Only the ordinary executable has an outbound client.
            with local_pair(warmer, pair, root) as client:
                verify(client, BUCKET)
            require(calls == warm, f"unexpected warm requests: {calls}")
            # Cover both a local revision and a cache-only entry in the same batch.
            first, second = KEYS
            with pair_server(binary, pair, root, flags=("--offline",)) as (ready, _), s3_client(ready) as client:
                saved = ok(client.put_object(Bucket=BUCKET, Key=first, Body=b"local edit"))
                revision = saved["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"]
            journal = root / "cache/outbox.json"
            require(journal.stat().st_size > 0, "missing journal")
            before = snapshot(root)
            stamp = journal.stat()
            with local_pair(binary, pair, root, mirror=True) as client:
                reject(client, BUCKET)
            require(calls == warm, f"unexpected mirror traffic: {calls}")
            require(snapshot(root) == before, "batch changed local store, cache or journal")
            after = journal.stat()
            require((stamp.st_ino, stamp.st_mtime_ns) == (after.st_ino, after.st_mtime_ns), "rewritten journal")
            # Ordinary online GETs revalidate with HEAD. Read the persisted cache offline.
            with pair_server(binary, pair, root, flags=("--offline",)) as (ready, _), s3_client(ready) as client:
                body, meta = get(client, first, bucket=BUCKET)
                require(body == b"local edit" and meta["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"] == revision,
                        "lost local revision")
                require(get(client, second, bucket=BUCKET)[0] == second.encode(), "lost cached bytes")
            require(snapshot(root) == before and calls == warm, "cache or traffic changed after reopen")
            verify(upstream, BUCKET)


def check_delete_batch(binary, warmer):
    for backend in ("memory", "filesystem", "workspace", "mirror"):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            if backend == "mirror":
                mirror(binary, base, warmer)
            else:
                ordinary(binary, base, backend)
        print("PASS signed batch deletion", binary.name, backend, flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("candidate", type=Path)
    candidate = parser.parse_args().candidate
    check_delete_batch(candidate, candidate)
