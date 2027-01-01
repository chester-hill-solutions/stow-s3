"""Competing conditional creates and crash recovery against one exact executable."""

import argparse
import hashlib
import signal
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from threading import Barrier
from urllib.parse import urlsplit

from admission import EXPECT, wire

from botocore.exceptions import ClientError

from native_process import server
from stores import get, require, s3_client, store


SIZE = 1 << 20


def contend(client, distinct):
    client.create_bucket(Bucket="bucket")
    ready = Barrier(4, timeout=10)
    refusal = (507, "InsufficientStorage") if distinct else (412, "PreconditionFailed")

    def create(index):
        key = f"key-{index}" if distinct else "contended"
        body = bytes([65 + index]) * SIZE
        ready.wait()
        try:
            result = client.put_object(Bucket="bucket", Key=key, Body=body, IfNoneMatch="*")
        except ClientError as error:
            response = error.response
            require((response["ResponseMetadata"]["HTTPStatusCode"], response["Error"]["Code"])
                    == refusal, str(error))
            return None
        tag = '"' + hashlib.md5(body, usedforsecurity=False).hexdigest() + '"'
        require(result["ResponseMetadata"]["HTTPStatusCode"] == 200 and result["ETag"] == tag,
                "winning PUT returned the wrong status or ETag")
        return key, tag, body

    with ThreadPoolExecutor(4) as pool:
        results = list(pool.map(create, range(4), timeout=15))
    winners = [result for result in results if result is not None]
    require(len(winners) == 1, f"expected one conditional commit, got {len(winners)}")
    return winners[0]


def verify(client, winner):
    key, tag, body = winner
    page = client.list_objects_v2(Bucket="bucket")
    require(page["KeyCount"] == 1 and page["IsTruncated"] is False, "unexpected object count")
    item, = page["Contents"]
    require((item["Key"], item["ETag"], item["Size"]) == (key, tag, SIZE), "LIST differs from PUT")
    data, reply = get(client, key, bucket="bucket")
    require(data == body and reply["ETag"] == tag, "GET differs from PUT")


def competitors(binary, root, distinct, durable):
    args = ["serve", "--host", "127.0.0.1", "--port", "0", "--max-bytes", str(SIZE)]
    args += ["--data-dir", root] if durable else ["--memory"]
    with server(binary, args, expected_exit=-signal.SIGKILL if durable else 0) as (ready, process):
        with s3_client(ready) as client:
            winner = contend(client, distinct)
            verify(client, winner)
        if durable:
            process.kill()
            require(process.wait(timeout=10) == -signal.SIGKILL, "server did not die by SIGKILL")
    if durable:
        with store(binary, root, "--max-bytes", str(SIZE)) as client:
            verify(client, winner)
    print("verified", "durable SIGKILL/reopen" if durable else "memory",
          "quota" if distinct else "same key", "one winner, three refusals", flush=True)


def stop_upload(binary, root, shards):
    args = ["serve", "--host", "127.0.0.1", "--port", "0", "--data-dir", root, "--http-shards", shards]
    with server(binary, args) as (ready, process):
        with s3_client(ready) as client:
            client.create_bucket(Bucket="bucket")
            tag = client.put_object(Bucket="bucket", Key="key", Body=b"original")["ETag"]
            url = client.generate_presigned_url("put_object", Params={"Bucket": "bucket", "Key": "key"})
            target = urlsplit(url)
            require(target.query and target.netloc == urlsplit(ready["endpoint"]).netloc, "bad upload URL")
            with wire(ready["endpoint"], None, "PUT", target.path + "?" + target.query, EXPECT) as (conn, _, reply):
                require(reply.status == 100, f"expected Continue: {reply}")
                conn.sendall(b"partial")
                process.send_signal(signal.SIGTERM)
        require(process.wait(timeout=10) == 0, "partial upload prevented clean shutdown")
    with store(binary, root, "--http-shards", shards) as client:
        data, result = get(client, "key", bucket="bucket")
        require(data == b"original" and result["ETag"] == tag, "partial PUT published")
    print(f"verified SIGTERM during partial upload, {shards} shard(s), unchanged after reopen")


def competition(binary):
    for durable in (False, True):
        for distinct in (False, True):
            with tempfile.TemporaryDirectory() as tmp:
                competitors(binary, Path(tmp) / "data", distinct, durable)


def partial_uploads(binary):
    for shards in ("1", "2"):
        with tempfile.TemporaryDirectory() as tmp:
            stop_upload(binary, Path(tmp) / "data", shards)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    args = parser.parse_args()
    competition(args.binary)
    partial_uploads(args.binary)
