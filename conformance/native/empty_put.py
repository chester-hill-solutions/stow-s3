"""Shipment check for default boto3 empty PUTs. Independent of M4's adjusted request."""

import argparse
import tempfile
from pathlib import Path

from listeners import prepare_workspace
from multipart import refused
from native_process import running
from stores import get, ok, require, s3_client


def empty_put(client, bucket, key):
    attempts = 0

    def observe(request, **kwargs):
        nonlocal attempts
        attempts += 1
        require(attempts == 1, "repeated empty PUT")
        require(request.headers.get("Expect") in (b"100-continue", "100-continue"),
                "missing automatic Expect: 100-continue")
        require(request.headers.get("Content-Length") in (b"0", "0"), "expected Content-Length: 0")

    event = "before-send.s3.PutObject"
    client.meta.events.register_last(event, observe)
    try:
        return client.put_object(Bucket=bucket, Key=key, Body=b"")
    finally:
        client.meta.events.unregister(event, observe)
        require(attempts == 1, f"expected one empty PUT attempt, saw {attempts}")


def exercise(client, bucket):
    target = dict(Bucket=bucket, Key="empty")
    ok(empty_put(client, bucket, "empty"))
    require(get(client, "empty", bucket=bucket)[0] == b"", "empty readback differs")
    ok(client.put_object(**target, Body=b"next"))
    require(get(client, "empty", bucket=bucket)[0] == b"next", "replacement readback differs")
    print("verified automatic Expect, empty PUT and replacement readback", flush=True)
    try:
        with refused("InsufficientStorage", 507):
            empty_put(client, bucket, "overflow")
        # The very next request on this client must succeed after the 507.
        ok(client.put_object(**target, Body=b"after-507"))
        require(get(client, "empty", bucket=bucket)[0] == b"after-507", "post-refusal readback differs")
        print("verified post-refusal replacement and readback", flush=True)
    finally:
        # Also check for a mutation when the SDK cannot parse the refusal.
        with refused("NoSuchKey", 404):
            get(client, "overflow", bucket=bucket)
        print("verified overflow key absent", flush=True)


def check_listener(binary, root, workspace):
    if workspace:
        wid, registry = prepare_workspace(binary, root)
        args = ["workspace", "serve", "--id", wid, "--registry-dir", registry]
        bucket = "workspace"
    else:
        args = ["serve", "--host", "127.0.0.1", "--port", "0", "--data-dir", root / "data"]
        bucket = "qualification"
    with running(binary, args + ["--max-objects", "2"], workspace=workspace) as ready:
        with s3_client(ready) as client:
            if not workspace:
                ok(client.create_bucket(Bucket=bucket))
                ok(client.put_object(Bucket=bucket, Key="seed.txt", Body=b"seed"))
            require(get(client, "seed.txt", bucket=bucket)[0] == b"seed", "missing quota seed")
            exercise(client, bucket)


def check_empty_put(binary):
    failures = []
    for mode in ("plain", "workspace"):
        print(f"RUN empty PUT {mode}", flush=True)
        try:
            with tempfile.TemporaryDirectory() as folder:
                check_listener(binary, Path(folder), mode == "workspace")
        except Exception as error:
            failures.append(f"{mode}: {type(error).__name__}: {error}")
        else:
            print(f"PASS empty PUT {mode}: 507 InsufficientStorage", flush=True)
    if failures:
        raise AssertionError("\n".join(failures))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    check_empty_put(parser.parse_args().binary.resolve(strict=True))
