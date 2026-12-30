"""Multipart slot and byte accounting across shutdown, refusal and repair."""

import os
import signal
import subprocess
import tempfile
from contextlib import contextmanager
from pathlib import Path

from botocore.exceptions import ClientError

from listeners import prepare_workspace
from native_process import child_env, server
from stores import get, ok, require, s3_client, store


def _refuse(binary, args, reason, *limits):
    result = subprocess.run([binary, *args, *limits], env=child_env(), capture_output=True,
                            text=True, timeout=3)
    require(result.returncode > 0 and reason in result.stderr,
            f"expected startup refusal {reason!r}, got {result.returncode}: {result.stderr!r}")


@contextmanager
def refused(code="InsufficientStorage", status=507):
    try:
        yield
    except ClientError as error:
        response = error.response
        require(response["Error"]["Code"] == code and
                response["ResponseMetadata"]["HTTPStatusCode"] == status, str(error))
    else:
        raise AssertionError(f"expected {status} {code}")


def _empty_put(request, **kwargs):
    # There is no body to wait for. Botocore's Continue path can consume
    # the final status line on an empty PUT. Preserve the signed zero length.
    require(str(request.headers["Content-Length"]) == "0", "expected an empty PUT")
    request.headers.pop("Expect", None)


def _reserve(client, bucket):
    target = dict(Bucket=bucket, Key="target")
    first = client.create_multipart_upload(**target)["UploadId"]
    second = client.create_multipart_upload(**target)["UploadId"]
    require(first and second and first != second, "expected independent uploads")
    with refused():
        client.create_multipart_upload(Bucket=bucket, Key="other")
    client.abort_multipart_upload(**target, UploadId=first)
    event = "before-send.s3.PutObject"
    client.meta.events.register_last(event, _empty_put)
    try:
        with refused():
            client.put_object(Bucket=bucket, Key="other", Body=b"")
    finally:
        client.meta.events.unregister(event, _empty_put)

    pending = dict(**target, UploadId=second)
    one = client.upload_part(**pending, PartNumber=1, Body=b"part")
    latest = client.upload_part(**pending, PartNumber=1, Body=b"next")
    require(one["ETag"] != latest["ETag"], "replacement did not change ETag")
    with refused():
        client.upload_part(**pending, PartNumber=1, Body=b"larger")
    with refused():
        client.put_object(**target, Body=b"X")
    return pending, latest["ETag"]


def _complete(client, pending, tag, expected):
    parts = [{"PartNumber": 1, "ETag": tag}]
    ok(client.complete_multipart_upload(**pending, MultipartUpload={"Parts": parts}))
    body, _ = get(client, pending["Key"], bucket=pending["Bucket"])
    require(body == expected, "wrong completed bytes")


def _finish(client, pending, tag):
    bucket = pending["Bucket"]
    with refused("NoSuchUpload", 404):
        client.abort_multipart_upload(Bucket=bucket, Key="wrong", UploadId=pending["UploadId"])
    _complete(client, pending, tag, b"next")
    target = dict(Bucket=bucket, Key=pending["Key"])
    head = client.head_object(**target)
    ok(head)
    require(head["ContentLength"] == 4, "incorrect completed size")
    client.create_multipart_upload(**target)
    client.delete_object(**target)
    with refused():
        client.put_object(Bucket=bucket, Key="other", Body=b"x")
    ok(client.put_object(**target, Body=b"y"))


def reservations(binary):
    limits = ["--max-objects", "2", "--max-bytes", "8"]
    for workspace in (True, False):
        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            if workspace:
                wid, registry = prepare_workspace(binary, base)
                args = ["workspace", "serve", "--id", wid, "--registry-dir", registry]
                bucket = "workspace"
            else:
                args = ["serve", "--port", "0", "--data-dir", base / "data"]
                bucket = "another-bucket"
            with server(binary, args + limits, workspace=workspace) as (ready, process):
                with s3_client(ready) as client:
                    if not workspace:
                        client.create_bucket(Bucket="seed-bucket")
                        client.create_bucket(Bucket=bucket)
                        ok(client.put_object(Bucket="seed-bucket", Key="seed.txt", Body=b"seed"))
                    pending, tag = _reserve(client, bucket)
                process.send_signal(signal.SIGTERM)
                require(process.wait(timeout=10) == 0, "multipart shutdown failed")
            _refuse(binary, args, "quota", "--max-objects", "1")
            if not workspace:
                _refuse(binary, args, "quota", "--max-bytes", "7")
            with server(binary, args + limits, workspace=workspace) as (ready, _):
                with s3_client(ready) as client:
                    _finish(client, pending, tag)
            print("verified multipart reservations", "workspace" if workspace else "native")


def recovery(binary):
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp) / "data"
        args = ["serve", "--port", "0", "--data-dir", root]
        with store(binary, root) as client:
            client.create_bucket(Bucket="bucket")
            target = dict(Bucket="bucket", Key="pending")
            ident = client.create_multipart_upload(**target)["UploadId"]
            require(ident and Path(ident).name == ident and ident != "..", "invalid upload ID")
            pending = dict(**target, UploadId=ident)
            part = client.upload_part(**pending, PartNumber=1, Body=b"saved")

        state_file = root / "state.json"
        state = state_file.read_bytes()
        state_file.unlink()
        _refuse(binary, args, "state")
        require(not os.path.lexists(state_file), "missing descriptors were replaced")
        damaged = state.replace(ident.encode(), b"bad-id")
        require(damaged != state, "upload ID missing from descriptors")
        state_file.write_bytes(damaged)
        state_file.chmod(0o600)
        _refuse(binary, args, "multipart")
        state_file.write_bytes(state)

        path = root / "parts" / ident / "1.bin"
        data = path.read_bytes()
        require(data == b"saved", "changed retained part")
        path.write_bytes(data[:2])
        _refuse(binary, args, "multipart")
        path.write_bytes(data)
        with store(binary, root) as client:
            _complete(client, pending, part["ETag"], data)
        require(not os.path.lexists(path), "completed upload left staged bytes")
    print("verified native multipart repair and cleanup")


def competing_completions(binary):
    """Signed MD5 and admission failures must leave a single completable part."""
    from concurrent.futures import ThreadPoolExecutor
    from threading import Barrier

    with tempfile.TemporaryDirectory() as directory, store(binary, Path(directory), "--max-bytes", "32") as client:
        target = dict(Bucket="bucket", Key="object")
        client.create_bucket(Bucket="bucket")

        def start():
            return dict(target, UploadId=client.create_multipart_upload(**target)["UploadId"])

        first, second = start(), start()
        empty = "1B2M2Y8AsgTpgAmY7PhCfg=="

        def put(upload, number, body=b"", md5=empty):
            reply = client.upload_part(**upload, PartNumber=number, Body=body, ContentMD5=md5)
            return {"PartNumber": number, "ETag": reply["ETag"]}

        event = "before-send.s3.UploadPart"
        client.meta.events.register_last(event, _empty_put)
        try:
            two = put(first, 2)
            put(second, 1)
        finally:
            client.meta.events.unregister(event, _empty_put)
        one = put(first, 1, b"hello", "XUFAKrxLKna5cZ2REBfFkg==")
        client.abort_multipart_upload(**second)
        with refused("NoSuchUpload", 404):
            put(second, 1, b"wrong")
        with refused():
            put(first, 1, b"x" * 33)
        with refused("InvalidArgument", 400):
            put(first, 0, b"wrong")
        with refused("BadDigest", 400):
            put(first, 1, b"wrong")
        with refused("InvalidPart", 400):
            client.complete_multipart_upload(**first, MultipartUpload={"Parts": [two, one]})

        gate = Barrier(2, timeout=10)

        def finish():
            gate.wait()
            try:
                response = client.complete_multipart_upload(**first, MultipartUpload={"Parts": [one]})
            except ClientError as error:
                require(error.response["Error"]["Code"] == "NoSuchUpload", "unexpected completion failure")
                response = error.response
            return response["ResponseMetadata"]["HTTPStatusCode"]

        with ThreadPoolExecutor(max_workers=2) as pool:
            results = [pool.submit(finish) for _ in range(2)]
        require(sorted(result.result() for result in results) == [200, 404], "expected one completion")
        require(get(client, "object", bucket="bucket")[0] == b"hello", "wrong completed bytes")
    print("PASS signed part digest, admission order and competing completions")
