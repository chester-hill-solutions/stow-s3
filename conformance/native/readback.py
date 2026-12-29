"""Probe mirror delivery and cold readback using disposable native loopback stores only."""

import argparse
import tempfile
from contextlib import contextmanager
from pathlib import Path

from botocore.exceptions import ClientError

from native_process import server
from stores import get, require, s3_client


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


def check_readback(binary, base):
    key = "synthetic/custom/run/1"
    body = b"loopback payload"
    target = dict(Bucket="bucket", Key=key)

    def verify(client, etag):
        data, meta = get(client, key, bucket="bucket")
        require(data == body, "readback differs")
        for result in (meta, client.head_object(**target)):
            require(result["ETag"] == etag and result["ContentLength"] == len(body)
                    and result["ContentType"] == "text/plain", "readback metadata differs")

    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory"]
    with server(binary, args) as (origin, _), s3_client(origin) as upstream:
        upstream.create_bucket(Bucket="bucket")
        with local_pair(binary, origin, base / "writer", mirror=True) as writer:
            # The native outbox conditions delivery on the last observed upstream
            # state. The PUT's own If-None-Match only guards the local mutation.
            require(absent(writer, key), "refuse occupied key")
            result = writer.put_object(**target, Body=body, ContentType="text/plain", IfNoneMatch="*")
            tag = result["ETag"]
            require(tag, "missing cleanup validator")
            verify(writer, tag)
            verify(upstream, tag)
        with local_pair(binary, origin, base / "cold") as cold:
            verify(cold, tag)
            require(not absent(cold, key), "occupied key reported absent")

        race = dict(Bucket="bucket", Key=key + "-race")
        with local_pair(binary, origin, base / "collision", mirror=True) as collision:
            require(absent(collision, race["Key"]), "refuse occupied race key")
            upstream.put_object(**race, Body=b"other writer")
            try:
                collision.put_object(**race, Body=b"local", IfNoneMatch="*")
            except ClientError as error:
                require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 500
                        and error.response["Error"]["Code"] == "InternalError", str(error))
            else:
                raise AssertionError("mirror did not report competing write")
            for client, expected in ((upstream, b"other writer"), (collision, b"local")):
                require(get(client, race["Key"], bucket="bucket")[0] == expected, "wrong conflict state")

        # The native origin refuses conditional deletion. Never fall back to an
        # unconditional delete; disposing of the private memory store is sufficient.
        try:
            upstream.delete_object(**target, IfMatch=tag)
        except ClientError as error:
            require(error.response["Error"]["Code"] == "NotImplemented", str(error))
        else:
            raise AssertionError("expected conditional deletion refusal")
        verify(upstream, tag)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    with tempfile.TemporaryDirectory() as folder:
        check_readback(parser.parse_args().binary.resolve(strict=True), Path(folder))
    print("PASS loopback mirror and cold readback")
