"""Probe mirror delivery and cold readback using disposable native loopback stores only."""

import argparse
import hashlib
import json
import tempfile
from contextlib import contextmanager
from http.client import HTTPConnection
from pathlib import Path
from urllib.parse import urlsplit

from botocore.exceptions import ClientError

from cleanup import CleanupError, cleanup
from concurrency import loopback_proxy
from native_process import server
from stores import get, require, s3_client, store


def pair_server(binary, origin, root, *, mirror=False, flags=(), settings=None, prefix=(), expected_exit=0):
    env = {
        "STOW_ENDPOINT": origin["endpoint"],
        "STOW_ACCESS_KEY_ID": origin["access_key"],
        "STOW_SECRET_ACCESS_KEY": origin["secret_key"],
        "STOW_REGION": "us-east-1",
        "STOW_BUCKET": "bucket",
    }
    if mirror:
        env.update(STOW_POLICY="mirrorWrites", STOW_ALLOW_LIVE_WRITES="true")
    args = ["serve", "--host=127.0.0.1", "--port=0", "--mode=run-through",
            "--data-dir", root / "data", "--cache-dir", root / "cache"]
    return server(binary, [*prefix, *args, *flags], extra_env={**env, **(settings or {})}, expected_exit=expected_exit)


@contextmanager
def local_pair(binary, origin, root, *, mirror=False, **options):
    with pair_server(binary, origin, root, mirror=mirror, **options) as (ready, _), s3_client(ready) as client:
        if not mirror:
            client.create_bucket(Bucket="bucket")
        yield client


def stored_meta(root, key):
    """Operator evidence for a stopped, single-object fixture."""
    snapshot = json.loads((root / "data/state.json").read_bytes())
    bucket, = snapshot["buckets"]
    obj, = bucket["objects"]
    meta = obj["meta"]
    require(bucket["name"] == "bucket" and meta["key"] == key and meta["version_id"],
            "wrong durable revision")
    return meta


def admin(client, path="inspect", *, token=None, status=200):
    endpoint = urlsplit(client.meta.endpoint_url)
    conn = HTTPConnection(endpoint.hostname, endpoint.port, timeout=5)
    try:
        headers = {"X-Stow-Admin": token} if token else {}
        conn.request("GET" if path == "inspect" else "POST", "/_stow/" + path, headers=headers)
        with conn.getresponse() as response:
            require(response.status == status, f"{path}: expected {status}, got {response.status}")
            if status == 200:
                return json.load(response)
    finally:
        conn.close()


def inspect(client):
    return {entry["key"]: entry for entry in admin(client)["outbox_entries"]}


def absent(client, key):
    try:
        get(client, key, bucket="bucket")
    except ClientError as error:
        if (error.response["ResponseMetadata"]["HTTPStatusCode"] == 404
                and error.response["Error"]["Code"] == "NoSuchKey"):
            return True
        raise
    return False


def prove_absence(root, key, local):
    prove_baseline(root, key, "", local)


def prove_baseline(root, key, etag, local):
    """A fresh single-key STOWOUT5 journal must contain exactly one expected provenance record."""
    path = root / "cache/outbox.json"
    require(path.is_file() and not path.is_symlink(), "missing private journal")
    identity = b"bucket\0" + key.encode()
    # outbox_proto.blood: v5, one provenance entry, no unknown bit or intents.
    # These synthetic keys fit single-byte varints. Reject other layouts outright.
    require(len(identity) < 124, "unexpected fixture key length")
    entry = b"\x0a" + bytes([len(identity)]) + identity
    entry += b"\x12" + bytes([len(etag)]) + etag.encode() if etag else b"\x18\x01"
    route = ["stow-s3-v1", local["endpoint"], "us-east-1", "bucket", "path", local["access_key"]]
    digest = hashlib.sha256(json.dumps(route, separators=(",", ":")).encode()).hexdigest().encode()
    payload = b"\x08\x05\x3a\x40" + digest + b"\x12" + bytes([len(entry)]) + entry
    expected = b"STOWOUT5" + len(payload).to_bytes(4, "little") + payload
    require(path.read_bytes() == expected, "unexpected ETag or intent" if etag else "no durable proof of absence for this key")


def guarded_create(binary, origin, root, key, body, *, before_reopen=None, unknown=False):
    """Private synthetic origin only; authorize a single conditional upstream PUT."""
    root.mkdir(mode=0o700)
    attempts = []
    authorized = False

    def permit(method, path, headers):
        if path != "/bucket/" + key:
            return False
        if method in ("GET", "HEAD"):
            return not unknown
        attempts.append((method, headers.get_all("If-None-Match")))
        return authorized and attempts == [("PUT", ["*"])] and "If-Match" not in headers

    with loopback_proxy(origin["endpoint"], permit) as (endpoint, _, _):
        local = {**origin, "endpoint": endpoint}
        # No write consent while obtaining a baseline. Stop before reading the journal.
        with local_pair(binary, local, root) as probe:
            require(absent(probe, key), "refuse occupied key")
        prove_absence(root, key, local)
        if before_reopen:
            before_reopen()
        prove_absence(root, key, local)
        with local_pair(binary, local, root, mirror=True) as writer:
            prove_absence(root, key, local)
            authorized = True
            try:
                result = writer.put_object(Bucket="bucket", Key=key, Body=body,
                                           ContentType="text/plain", IfNoneMatch="*")
            finally:
                authorized = False
                require(attempts == [("PUT", ["*"])], f"unexpected upstream mutations: {attempts}")
            tag = result["ETag"]
            require(tag, "missing cleanup validator")
            verify(writer, key, body, tag)
            return tag


def verify(client, key, body, etag):
    data, meta = get(client, key, bucket="bucket")
    require(data == body, "readback differs")
    for result in (meta, client.head_object(Bucket="bucket", Key=key)):
        require(result["ETag"] == etag and result["ContentLength"] == len(body)
                and result["ContentType"] == "text/plain", "readback metadata differs")


def check_readback(binary, base):
    key = "synthetic/custom/run/1"
    body = b"loopback payload"
    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory", "--data-dir", base / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as upstream:
        upstream.create_bucket(Bucket="bucket")
        tag = guarded_create(binary, origin, base / "writer", key, body)
        verify(upstream, key, body, tag)
        with local_pair(binary, origin, base / "cold") as cold:
            verify(cold, key, body, tag)

        try:
            guarded_create(binary, origin, base / "occupied", key, b"replacement")
        except AssertionError as error:
            require(str(error) == "refuse occupied key", str(error))
        else:
            raise AssertionError("occupied key was accepted")
        verify(upstream, key, body, tag)

        for fault in ("unknown", "missing", "damaged"):
            work = base / fault
            probe_key = key + "-" + fault

            def damage():
                journal = work / "cache/outbox.json"
                if fault == "missing":
                    journal.unlink()
                else:
                    journal.write_bytes(b"damaged")

            try:
                guarded_create(binary, origin, work, probe_key, b"no",
                               unknown=fault == "unknown", before_reopen=damage)
            except ClientError as error:
                require(fault == "unknown" and error.operation_name == "GetObject"
                        and error.response["ResponseMetadata"]["HTTPStatusCode"] != 404, str(error))
            except AssertionError as error:
                require(str(error) == {"missing": "missing private journal",
                                        "damaged": "no durable proof of absence for this key"}.get(fault), str(error))
            else:
                raise AssertionError(f"{fault} was accepted")
            require(absent(upstream, probe_key), f"{fault} wrote upstream")
            with store(binary, work / "data") as local:
                require(absent(local, probe_key), f"{fault} wrote locally")

        race = key + "-race"

        def compete():
            upstream.put_object(Bucket="bucket", Key=race, Body=b"other writer")

        try:
            guarded_create(binary, origin, base / "race", race, b"local", before_reopen=compete)
        except ClientError as error:
            require(error.operation_name == "PutObject" and error.response["ResponseMetadata"]["HTTPStatusCode"] == 500
                    and error.response["Error"]["Code"] == "InternalError", str(error))
        else:
            raise AssertionError("mirror did not report competing write")
        require(get(upstream, race, bucket="bucket")[0] == b"other writer", "racing writer lost")
        with store(binary, base / "race/data") as local:
            require(get(local, race, bucket="bucket")[0] == b"local", "missing local commit")

        try:
            cleanup(upstream, "bucket", key, tag)
        except CleanupError as error:
            cause = error.__cause__
            require(isinstance(cause, ClientError) and cause.response["Error"]["Code"] == "NotImplemented", str(error))
        else:
            raise AssertionError("expected conditional deletion refusal")
        verify(upstream, key, body, tag)


def check_mirror_create(binary, base):
    """Current source only: exercise signed PUTs without pre-seeding absence."""
    from threading import Event

    body = b"\x00local\xff"
    other = b"concurrent writer"
    writes = []
    heads = []
    reopened = Event()
    retried = {"/bucket/retry": Event(), "/bucket/delayed": Event()}

    def permit(method, path, headers):
        if method == "HEAD":
            heads.append(path)
            return path != "/bucket/unknown"
        if method == "GET":
            return path == "/bucket/warm"
        writes.append((method, path, headers.get_all("If-None-Match"), headers.get_all("If-Match")))
        if writes[-1] != ("PUT", path, ["*"], None):
            return False
        if path == "/bucket/race":
            # The mirror has already observed absence and prepared its request.
            upstream.put_object(Bucket="bucket", Key="race", Body=other)
        if path in retried:
            if not reopened.is_set():
                return False
            retried[path].set()
            return True
        return path in ("/bucket/new", "/bucket/race")

    def put(client, key, status, payload=body, condition="*"):
        try:
            result = client.put_object(Bucket="bucket", Key=key, Body=payload,
                                       ContentType="text/plain", IfNoneMatch=condition)
        except ClientError as error:
            response = error.response
            require(response["ResponseMetadata"]["HTTPStatusCode"] == status, str(error))
            if status == 412:
                require(response["Error"]["Code"] == "PreconditionFailed", str(error))
            else:
                require(status == 500 and response["Error"]["Code"] == "InternalError"
                        and "local mutation completed" in response["Error"]["Message"], str(error))
            return
        require(status == 200, f"{key}: unexpected successful create")
        return result["ETag"]

    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory", "--data-dir", base / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as upstream, \
            loopback_proxy(origin["endpoint"], permit, refusal=503) as (endpoint, _, _):
        upstream.create_bucket(Bucket="bucket")
        pair = {**origin, "endpoint": endpoint}
        for key, condition in (("cold", "*"), ("warm", "*"), ("list", '"other",  * , "last"')):
            root = base / key
            tag = upstream.put_object(Bucket="bucket", Key=key, Body=other, ContentType="text/plain")["ETag"]
            with local_pair(binary, pair, root) as client:
                if key == "warm":
                    verify(client, key, other, tag)
            for _ in range(2):
                with local_pair(binary, pair, root, mirror=True) as client:
                    put(client, key, 412, condition=condition)
                prove_baseline(root, key, tag, pair)
            with store(binary, root / "data") as local:
                require(absent(local, key), f"{key}: committed locally")
            verify(upstream, key, other, tag)
        require(heads.count("/bucket/cold") == heads.count("/bucket/list") == 1 and not writes, f"unexpected requests: {heads}, {writes}")

        root = base / "writes"
        with local_pair(binary, pair, root) as client:
            put(client, "local", 200, other)
        with local_pair(binary, pair, root, mirror=True) as client:
            put(client, "local", 412)
            put(client, "local", 412, condition='"other", *')
            put(client, "unknown", 500)
            require(not writes and "/bucket/unknown" in heads, "local conflict or unknown state dispatched")
            tag = put(client, "new", 200)
            verify(upstream, "new", body, tag)
            put(client, "race", 500)
            put(client, "retry", 500)
            put(client, "delayed", 500)
            pending = inspect(client)
            require({k: e["terminal"] for k, e in pending.items()} ==
                    {"unknown": True, "race": True, "retry": False, "delayed": False}, str(pending))
        require("/bucket/retry" in heads and "/bucket/race" in heads, "missing absence observations")
        upstream.put_object(Bucket="bucket", Key="retry", Body=other)
        reopened.set()
        with local_pair(binary, pair, root, mirror=True) as client:
            for path, attempted in retried.items():
                require(attempted.wait(10), f"no retry for {path} after reopen")
            # Inspection takes the delivery mutex, so both attempts have finished.
            final = inspect(client)
            require(set(final) == {"unknown", "race", "retry"} and all(e["terminal"] for e in final.values())
                    and final["retry"]["attempts"] > pending["retry"]["attempts"], str(final))
            require(get(upstream, "delayed", bucket="bucket")[0] == body, "retry bytes changed")
        with local_pair(binary, pair, root, mirror=True) as client:
            require(inspect(client) == final, "settled create-only entries changed on second reopen")
        paths = [path for _, path, _, _ in writes]
        require(paths[:2] == ["/bucket/new", "/bucket/race"] and set(paths[2:]) == set(retried)
                and all(paths.count(path) == 2 for path in retried)
                and all(w == ("PUT", w[1], ["*"], None) for w in writes), str(writes))
        print(f"PASS create-only writes={writes} terminal={sorted(final)} reopens=2")
        with store(binary, root / "data") as local:
            for key in ("local", "unknown", "new", "race", "retry", "delayed"):
                expected = other if key == "local" else body
                require(get(local, key, bucket="bucket")[0] == expected, f"{key}: local bytes changed")
        for key in ("local", "unknown"):
            require(absent(upstream, key), f"{key}: propagated")
        for key in ("race", "retry"):
            require(get(upstream, key, bucket="bucket")[0] == other, f"{key}: concurrent writer lost")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    with tempfile.TemporaryDirectory() as folder:
        check_readback(parser.parse_args().binary.resolve(strict=True), Path(folder))
    print("PASS loopback mirror and cold readback")
