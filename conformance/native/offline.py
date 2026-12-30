"""Prove selective restart and eviction with a signed disposable loopback origin."""
import hashlib
import json
import subprocess
import sys
import tempfile
from pathlib import Path
from urllib.parse import urlsplit

from botocore.exceptions import ClientError

from concurrency import loopback_proxy
from native_process import child_env, server
from stores import get, require, s3_client, store


def selected(binary, root, origin, calls, limit):
    data, cache = root / "data", root / "cache"
    env = dict(STOW_ENDPOINT=origin["endpoint"], STOW_ACCESS_KEY_ID=origin["access_key"],
               STOW_SECRET_ACCESS_KEY=origin["secret_key"], STOW_BUCKET="bucket",
               STOW_REGION="us-east-1", STOW_CACHE_MAX_OBJECTS=str(limit))
    paths = ["--data-dir", data, "--cache-dir", cache]
    args = ["serve", "--host=127.0.0.1", "--port=0", "--mode=run-through", *paths]
    before = len(calls)
    with server(binary, args, extra_env=env) as (ready, _), s3_client(ready) as client:
        get(client, "map.bin", bucket="bucket", status=404)
        for bucket in ("bucket", "other"):
            client.create_bucket(Bucket=bucket)
        get(client, "map.bin", bucket="other", status=404)
    require(len(calls) == before, "unknown or out-of-scope bucket reached origin")
    warm = subprocess.run([binary, "prewarm", "--bucket", "bucket", "--keys", ",".join(BODIES), *paths],
                          env={**child_env(), **env}, capture_output=True, timeout=30)
    report = json.loads(warm.stdout)
    require((warm.returncode == 0) == (limit == 2) and report["warmed"] == limit
            and report["failed"] == 2-limit and report["skipped"] == 0 and len(report["results"]) == 2,
            f"wrong prewarm accounting: {report}")
    offline = len(calls)
    require(offline > before and all(path != "/bucket/cold" for _, path in calls), "invalid origin selection")
    require((cache / "outbox.json").stat().st_size > 0, "no durable validator evidence")
    retained = []
    with server(binary, [*args, "--offline"], extra_env=env) as (ready, _), s3_client(ready) as client:
        for key, expected in BODIES.items():
            try:
                body, meta = get(client, key, bucket="bucket")
            except ClientError as error:
                require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 404, "unexpected refusal")
                continue
            require(hashlib.sha256(body).digest() == hashlib.sha256(expected).digest()
                    and meta["ContentLength"] == len(expected) and meta["Metadata"] == {"fixture": key}
                    and meta["ContentType"] == "application/octet-stream", "wrong cached version")
            retained.append(key)
        require(len(retained) == limit, "wrong retained set size")
        get(client, "cold", bucket="bucket", status=404)
        get(client, "map.bin", bucket="other", status=404)
        with s3_client(dict(ready, secret_key="invalid")) as denied:
            get(denied, retained[0], bucket="bucket", status=403)
    require(len(calls) == offline, "offline reopen contacted origin")

    if limit == 2:
        with store(binary, data) as local:
            local.put_object(Bucket="bucket", Key="map.bin", Body=b"private")
        with server(binary, [*args, "--offline", "--cache-max-objects=1"], extra_env=env) as (ready, _), \
                s3_client(ready) as client:
            require(get(client, "map.bin", bucket="bucket")[0] == b"private", "evicted local edit")
        require(len(calls) == offline, "eviction contacted origin")
    else:
        key = retained[0]
        with server(binary, [*args, "--allow-live-writes"], extra_env=env) as (ready, _), \
                s3_client(ready) as client:
            try:
                client.delete_object(Bucket="bucket", Key=key)
            except ClientError as error:
                require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 500, "wrong delete refusal")
            else:
                raise AssertionError("refused origin delete reported success")
        require(("DELETE", "/bucket/" + key) in calls[offline:], "no attempted delete")
        offline = len(calls)
        with server(binary, [*args, "--offline"], extra_env=env) as (ready, _), s3_client(ready) as client:
            masked(client, key)
        require(len(calls) == offline, "offline deletion contacted origin")
    print(f"PASS offline capacity={limit}, verified {len(retained)} versions")


def masked(client, key):
    get(client, key, bucket="bucket", status=404)
    get(client, key, bucket="bucket", Range="bytes=0-1", status=404)
    try:
        client.head_object(Bucket="bucket", Key=key)
    except ClientError as error:
        require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 404, "wrong HEAD refusal")
    else:
        raise AssertionError("pending deletion visible")


def watched_removal(binary, root, origin, upstream):
    """Hold the second scan open across a foreground fill and confirmed removal."""
    from http.client import HTTPConnection
    from threading import Event
    from time import monotonic

    removed, paging = Event(), Event()
    calls, pages = [], []

    def listing():
        pages.append(len(pages) + 1)
        if len(pages) == 1:
            key, more = "key", ""
        elif not removed.is_set():
            paging.set()
            key = f"a{len(pages):06d}"
            more = f"<NextContinuationToken>{len(pages)}</NextContinuationToken>"
        else:
            key, more = "z", ""
        return (f"<ListBucketResult><IsTruncated>{str(bool(more)).lower()}</IsTruncated>{more}"
                f'<Contents><Key>{key}</Key><Size>3</Size><ETag>"old"</ETag></Contents></ListBucketResult>').encode()

    def permit(method, path, headers):
        calls.append((method, path))
        return method == "GET" and ("list-type=2" in path or path == "/bucket/key")

    def inspect(ready):
        address = urlsplit(ready["endpoint"])
        conn = HTTPConnection(address.hostname, address.port, timeout=3)
        try:
            conn.request("GET", "/_stow/inspect")
            reply = conn.getresponse()
            require(reply.status == 200, "inspect failed")
            return json.loads(reply.read())
        finally:
            conn.close()

    upstream.put_object(Bucket="bucket", Key="key", Body=b"old")
    with loopback_proxy(origin["endpoint"], permit, listing=listing) as (url, _, _):
        env = dict(STOW_ENDPOINT=url, STOW_ACCESS_KEY_ID=origin["access_key"],
                   STOW_SECRET_ACCESS_KEY=origin["secret_key"], STOW_REGION="us-east-1", STOW_BUCKET="bucket")
        args = ["serve", "--host=127.0.0.1", "--port=0", "--mode=run-through", "--data-dir", root / "watch",
                "--cache-dir", root / "index", "--upstream-watch", "--upstream-watch-interval=50ms"]
        with server(binary, args, extra_env=env) as (ready, _), s3_client(ready) as client:
            client.create_bucket(Bucket="bucket")
            require(paging.wait(5), "no second scan")
            require(get(client, "key", bucket="bucket")[0] == b"old", "wrong fill")
            view = inspect(ready)
            require(view["watch_scanning"] and view["watch_scans"] == 1 and view["watch_entries"] == 1
                    and view["cached_key_count"] == 1, "fill did not occur during refresh")
            upstream.delete_object(Bucket="bucket", Key="key")
            require(upstream.list_objects_v2(Bucket="bucket", Prefix="key")["KeyCount"] == 0, "origin retained key")
            removed.set()
            deadline = monotonic() + 5
            while monotonic() < deadline:
                view = inspect(ready)
                if view["watch_scans"] >= 2 and view["watch_deleted"] and not view["cached_key_count"]:
                    break
            else:
                raise AssertionError("refresh retained stale bytes")
        before = len(calls)
        with server(binary, [*args, "--offline"], extra_env=env) as (ready, _), s3_client(ready) as client:
            masked(client, "key")
        require(len(calls) == before, "watch reached origin on offline reopen")
    print("PASS watched removal during paginated fill")


BODIES = {"map.bin": b"map\0" * 17000, "legend.bin": b"legend"}


def main(binary, root):
    calls = []

    def permit(method, path, headers):
        calls.append((method, urlsplit(path).path))
        return method != "DELETE"

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), \
            s3_client(origin) as client, loopback_proxy(origin["endpoint"], permit, refusal=503) as (url, _, _):
        client.create_bucket(Bucket="bucket")
        for key, body in {**BODIES, "cold": b"unselected"}.items():
            client.put_object(Bucket="bucket", Key=key, Body=body,
                              ContentType="application/octet-stream", Metadata={"fixture": key})
        for limit in (2, 1):
            folder = root / str(limit)
            folder.mkdir()
            selected(binary, folder, dict(origin, endpoint=url), calls, limit)
        watched_removal(binary, root, origin, client)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        main(Path(sys.argv[1]).resolve(strict=True), Path(directory))
