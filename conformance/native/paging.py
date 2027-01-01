"""The durable profiles of conformance/internal/listingwalk, using real server restarts."""

import signal
import tempfile
from pathlib import Path
from urllib.parse import unquote

from botocore.exceptions import ClientError

from listeners import prepare_workspace
from native_process import running, server
from stores import ok, require, s3_client

BUCKET = "workspace"
KEY = "a/same"


def create(client, key):
    uid = ok(client.create_multipart_upload(Bucket=BUCKET, Key=key))["UploadId"]
    require(uid, "empty upload ID")
    return uid


def listing(client, **options):
    return ok(client.list_multipart_uploads(Bucket=BUCKET, **options))


def entries(page):
    return [(item["Key"], item["UploadId"]) for item in page.get("Uploads", [])]


def cursor(page):
    return page.get("NextKeyMarker", ""), page.get("NextUploadIdMarker", "")


def pages(client, ordered):
    for size in (1, 2, 3, 8):
        marker = ("", "")
        count = 0
        for start in range(0, len(ordered), size):
            options = dict(KeyMarker=marker[0], UploadIdMarker=marker[1]) if start else {}
            page = listing(client, MaxUploads=size, **options)
            require((page["KeyMarker"], page["UploadIdMarker"]) == marker and page["MaxUploads"] == size,
                    "wrong cursor echo")
            want = ordered[start:start+size]
            require(entries(page) == want and not page.get("CommonPrefixes"), f"page {start} size {size}")
            more = start + size < len(ordered)
            marker = cursor(page)
            require(page["IsTruncated"] is more and marker == (want[-1] if more else ("", "")),
                    "cursor did not identify last upload or terminate")
            count += 1
        yield size, count


def walk(client, ids):
    full = listing(client)
    ordered = entries(full)
    require(not full["IsTruncated"] and len(ordered) == len(set(ids)) == 16
            and set(ordered) == {(KEY, uid) for uid in ids}, "lost, duplicate or foreign uploads")
    for _ in range(4):
        yield from pages(client, ordered)
    require(not entries(listing(client, KeyMarker=KEY)), "key-only marker included itself")
    _, removed = ordered.pop(3)
    client.abort_multipart_upload(Bucket=BUCKET, Key=KEY, UploadId=removed)
    try:
        listing(client, KeyMarker=KEY, UploadIdMarker=removed)
    except ClientError as error:
        response = error.response
        require(response["ResponseMetadata"]["HTTPStatusCode"] == 400
                and response["Error"]["Code"] == "InvalidArgument" and "restart" in response["Error"]["Message"],
                str(error))
    else:
        raise AssertionError("missing marker did not require restart")
    yield "restart"
    yield from pages(client, ordered)

    def cleanup(items):
        for key, uid in items:
            client.abort_multipart_upload(Bucket=BUCKET, Key=key, UploadId=uid)
        empty = listing(client)
        require(not entries(empty) and not empty["IsTruncated"], "uploads left after cleanup")

    cleanup(ordered)
    items = [(key, create(client, key)) for key in ("a/z/item", "a/z/other", "a/zz")]
    options = dict(Prefix="a/", Delimiter="/", MaxUploads=1)
    group = listing(client, **options)
    require(not entries(group) and group["CommonPrefixes"] == [{"Prefix": "a/z/"}]
            and group["IsTruncated"] and cursor(group) == ("a/z/", "")
            and group["Prefix"] == "a/" and group["Delimiter"] == "/", "wrong common prefix")
    tail = listing(client, **options, KeyMarker=group["NextKeyMarker"])
    require(not tail.get("CommonPrefixes") and entries(tail) == items[-1:] and not tail["IsTruncated"],
            "invalid page after common prefix")
    cleanup(items)
    yield "group"

    for key in ("q&<>/b", "q\rb"):
        pending = {(key, create(client, key)) for _ in range(2)}
        page = listing(client, Prefix="q", MaxUploads=1)
        marker = cursor(page)
        require(page["IsTruncated"] and len(pending) == 2 and marker in pending
                and entries(page) == [marker], f"wrong XML cursor for {key!r}")
        tail = listing(client, Prefix="q", MaxUploads=1, KeyMarker=marker[0], UploadIdMarker=marker[1])
        require(not tail["IsTruncated"] and entries(tail) == list(pending - {marker}), "wrong XML tail")
        cleanup(pending)
        yield key

    keys = ["obj b", "obj!", "obj%20b", "obj&", "obj+z", "objz"]
    for key in keys:
        ok(client.put_object(Bucket=BUCKET, Key=key, Body=b""))
    token = None
    for key in keys:
        options = {"ContinuationToken": token} if token else {}
        page = ok(client.list_objects_v2(Bucket=BUCKET, Prefix="obj", MaxKeys=1, EncodingType="url", **options))
        require([unquote(obj["Key"]) for obj in page["Contents"]] == [key]
                and page.get("ContinuationToken") == token, f"wrong encoded page for {key}")
        token = page.get("NextContinuationToken")
        require(page["IsTruncated"] is (key != keys[-1]) and bool(token) == page["IsTruncated"], "bad token")
        yield key


def paging(binary, workspace):
    with tempfile.TemporaryDirectory() as folder:
        base = Path(folder)
        if workspace:
            wid, registry = prepare_workspace(binary, base)
            args = ["workspace", "serve", "--id", wid, "--registry-dir", registry]
        else:
            args = ["serve", "--port", "0", "--data-dir", base / "data"]
        with server(binary, args, workspace=workspace) as (ready, process), s3_client(ready) as client:
            if not workspace:
                ok(client.create_bucket(Bucket=BUCKET))
            ids = [create(client, KEY) for _ in range(8)]
            before = entries(listing(client))
            process.send_signal(signal.SIGTERM)
            require(process.wait(timeout=10) == 0, "multipart owner failed to drain")
        with running(binary, args, workspace=workspace) as ready, s3_client(ready) as client:
            require(len(before) == 8 and entries(listing(client)) == before, "reopen changed upload order")
            yield "reopened"
            ids.extend(create(client, KEY) for _ in range(8))
            yield from walk(client, ids)
