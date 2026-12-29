"""Probe mirror delivery and cold readback using disposable native loopback stores only."""

import argparse
import tempfile
from contextlib import contextmanager
from pathlib import Path

from botocore.exceptions import ClientError

from cleanup import CleanupError, cleanup
from concurrency import loopback_proxy
from native_process import server
from stores import get, require, s3_client, store


@contextmanager
def local_pair(binary, origin, root, *, mirror=False):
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
    with server(binary, args, extra_env=env) as (ready, _), s3_client(ready) as client:
        if not mirror:
            client.create_bucket(Bucket="bucket")
        yield client


def absent(client, key):
    try:
        get(client, key, bucket="bucket")
    except ClientError as error:
        if (error.response["ResponseMetadata"]["HTTPStatusCode"] == 404
                and error.response["Error"]["Code"] == "NoSuchKey"):
            return True
        raise
    return False


def prove_absence(root, key):
    """A fresh single-key STOWOUT4 journal must contain exactly one absence record."""
    path = root / "cache/outbox.json"
    require(path.is_file() and not path.is_symlink(), "missing private journal")
    identity = b"bucket\0" + key.encode()
    # outbox_proto.blood: v4, one provenance entry, no ETag, unknown bit or intents.
    # These synthetic keys fit single-byte varints. Reject other layouts outright.
    require(len(identity) < 124, "unexpected fixture key length")
    entry = b"\x0a" + bytes([len(identity)]) + identity + b"\x18\x01"
    payload = b"\x08\x04\x12" + bytes([len(entry)]) + entry
    expected = b"STOWOUT4" + len(payload).to_bytes(4, "little") + payload
    require(path.read_bytes() == expected, "no durable proof of absence for this key")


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
        prove_absence(root, key)
        if before_reopen:
            before_reopen()
        prove_absence(root, key)
        with local_pair(binary, local, root, mirror=True) as writer:
            prove_absence(root, key)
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
    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory"]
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


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    with tempfile.TemporaryDirectory() as folder:
        check_readback(parser.parse_args().binary.resolve(strict=True), Path(folder))
    print("PASS loopback mirror and cold readback")
