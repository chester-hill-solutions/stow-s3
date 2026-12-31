"""Signed boundary checks across native, working-file and read-through paths."""
import socket
from http.client import parse_headers

from checkpoints import snapshot
from concurrency import loopback_proxy
from downloads import Downloads
from listeners import listener
from multipart import refused
from publication_controls import raw
from readback import pair_server
from stores import get, require, s3_client

BODY = b"1234567"


def heads(srv, etag):
    for spec, status, length, span, conditions in (
        ("1-2", 206, 2, "1-2", {"If-Match": etag}),
        ("5-99", 206, 2, "5-6", {}),
        ("-3", 206, 3, "4-6", {}),
        ("0-", 206, 7, "0-6", {}),
        ("50-60", 416, None, "*", {}),
        ("7-", 416, None, "*", {}),
        ("50-60", 412, None, None, {"If-Match": '"stale"'}),
        ("50-60", 304, None, None, {"If-None-Match": etag}),
    ):
        wire = srv.wire("HEAD", "item", b"", {"Range": "bytes=" + spec, **conditions}, True)
        # HTTPResponse masks stray HEAD bytes. Read the connection through EOF.
        with socket.create_connection((srv.host.hostname, srv.host.port), timeout=5) as sock:
            sock.sendall(wire)
            with sock.makefile("rb") as stream:
                line = stream.readline()
                headers = parse_headers(stream)
                require(int(line.split()[1]) == status and not stream.read(1), f"HEAD {spec}: {line} {headers}")
        if span:
            require(headers.get_all("Content-Range") == [f"bytes {span}/7"], str(headers))
        if length:
            require(headers.get_all("Content-Length") == [str(length)] and headers["Accept-Ranges"] == "bytes",
                    str(headers))
        if status in (206, 304):
            require(headers["ETag"] == etag and headers["Last-Modified"], str(headers))


def listings(client, bucket, calls=None):
    for listing in (client.list_objects, client.list_objects_v2):
        prior = len(calls or [])
        with refused("NoSuchBucket", 404):
            listing(Bucket="not-here", MaxKeys=0)
        page = listing(Bucket=bucket, MaxKeys=0, Delimiter="/")
        require(page["MaxKeys"] == 0 and page["IsTruncated"] is False and not page.get("Contents")
                and not page.get("CommonPrefixes") and "NextMarker" not in page
                and "NextContinuationToken" not in page and page.get("KeyCount", 0) == 0, str(page))
        require(len(calls or []) == prior, "zero page reached origin")
        full = listing(Bucket=bucket, Delimiter="/")
        require(full["MaxKeys"] == 1000 and "item" in [v["Key"] for v in full["Contents"]]
                and {"Prefix": "dir/"} in full["CommonPrefixes"], str(full))


def refusals(client, bucket):
    target = dict(Bucket=bucket, Key="item")
    with refused("NotImplemented", 501):
        client.put_object(**target, Body=b"changed", Tagging="a=b")
    with refused("NotImplemented", 501):
        client.copy_object(**target, CopySource=f"{bucket}/dir/child", Tagging="a=b", TaggingDirective="REPLACE")
    with refused("NotImplemented", 501):
        client.create_multipart_upload(**target, Tagging="a=b")
    for query in ("x-amz-tagging=a%3Db", "x-amz-tagging-directive=REPLACE"):
        require(raw(client, query, "PUT", bucket=bucket, key="item", presign=True, unsigned=True) == 501, query)
    require(raw(client, "response-content-type=x", "GET", bucket=bucket, key="item", no_auth=True) == 403,
            "override bypassed authentication")
    for field in ("cache-control", "content-disposition", "content-encoding", "content-language",
                  "content-type", "expires"):
        query = f"response-{field}=x"
        status, body = raw(client, query, "GET", bucket=bucket, key="item", capture=True)
        require(status == 501 and b"<Code>NotImplemented</Code>" in body, str((status, body)))
        require(raw(client, query, "HEAD", bucket=bucket, key="item") == 501, query)
    with refused("NotImplemented", 501):
        client.get_object(**target, ResponseContentType="text/plain")


def presigned(client, bucket):
    for query, status in (("", 200), ("response-content-type=text%2Fplain", 501)):
        actual, data = raw(client, query, "GET", bucket=bucket, key="item",
                           presign=True, unsigned=True, capture=True)
        require(actual == status and (data == BODY if status == 200 else b"<Code>NotImplemented</Code>" in data),
                f"presign {actual} {data!r}")


def check_edges(binary, root):
    for mode in ("plain", "workspace"):
        with listener(binary, mode, 8) as (ready, tls), s3_client(ready) as client:
            srv = Downloads(ready, tls)
            bucket = srv.bucket
            tag = client.put_object(Bucket=bucket, Key="item", Body=BODY)["ETag"]
            client.put_object(Bucket=bucket, Key="dir/child", Body=b"x")
            heads(srv, tag)
            listings(client, bucket)
            before = snapshot(srv.root) if srv.root else None
            refusals(client, bucket)
            presigned(client, bucket)
            require(not client.list_multipart_uploads(Bucket=bucket).get("Uploads"), "leaked upload")
            require(get(client, "item", bucket=bucket)[0] == BODY, "overwritten")
            require(not srv.root or snapshot(srv.root) == before, "workspace changed")
            print("PASS protocol edges", mode, flush=True)

    calls = []

    def permit(method, path, headers):
        calls.append((method, path))
        return method in ("GET", "HEAD")

    with listener(binary, "plain", 8) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit) as (endpoint, _, _):
        remote.create_bucket(Bucket="bucket")
        tag = remote.put_object(Bucket="bucket", Key="item", Body=BODY)["ETag"]
        pair = dict(origin, endpoint=endpoint)
        with pair_server(binary, pair, root) as (ready, _), s3_client(ready) as client:
            srv = Downloads(ready, None)
            client.put_object(Bucket="bucket", Key="dir/child", Body=b"x")
            heads(srv, tag)
            require(calls and set(calls) == {("HEAD", "/bucket/item")}, str(calls))
            require(get(client, "item", bucket="bucket")[0] == BODY, "wrong cache fill")
            calls.clear()
            heads(srv, tag)
            require(all(method == "HEAD" for method, _ in calls), str(calls))
            listings(client, "bucket", calls)
        calls.clear()
        with pair_server(binary, pair, root, mirror=True) as (ready, _), s3_client(ready) as client:
            before = snapshot(root)
            refusals(client, "bucket")
            require(not calls and snapshot(root) == before, f"mirror effects: {calls}")
        require(not calls, str(calls))
        print("PASS protocol edges run-through cold/warm, merged listing and mirror", flush=True)
