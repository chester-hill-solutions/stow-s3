"""Exercise explicitly selected offline revisions through signed loopback HTTP."""

import hashlib
import json
import re
import time
from http.client import HTTPConnection
from urllib.parse import urlencode, urlsplit

from botocore.auth import SigV4Auth
from botocore.awsrequest import AWSRequest

from concurrency import loopback_proxy
from native_process import server
from readback import local_pair
from reconnect import B, C, KEY, TARGET, fields, version
from stores import checksum, get, require, s3_client

BUCKET = "bucket"
HEX32 = re.compile(r"^[0-9a-f]{32}$")
HEX64 = re.compile(r"^[0-9a-f]{64}$")


def destination(pair):
    """Return the exact route digest used by readback.prove_baseline."""
    route = ["stow-s3-v1", pair["endpoint"], "us-east-1", BUCKET, "path", pair["access_key"]]
    return hashlib.sha256(json.dumps(route, separators=(",", ":")).encode()).hexdigest()


def publish(client, action, id, revision=None, destination=None, status=200):
    """Send one ordered, SigV4-authenticated publication request.

    On success, normal actions return JSON dictionaries and ``read`` returns raw
    bytes. With an expected error status, return the response bytes.
    """
    require(action in ("select", "send", "status", "cancel", "read"), f"bad action {action}")
    require(bool(HEX32.fullmatch(id)), "publication id must be 32 lowercase hex characters")
    if action == "select":
        require(revision is not None and bool(HEX32.fullmatch(revision)), "bad revision")
        require(destination is not None and bool(HEX64.fullmatch(destination)), "bad destination")
        query = [("stow-publish", action), ("id", id), ("revision", revision), ("destination", destination)]
    else:
        query = [("stow-publish", action), ("id", id)]
    path = f"/{BUCKET}/{KEY}?" + urlencode(query)
    endpoint = urlsplit(client.meta.endpoint_url)
    url = f"{client.meta.endpoint_url.rstrip('/')}{path}"
    request = AWSRequest(method="POST", url=url, data=b"", headers={
        "x-amz-content-sha256": hashlib.sha256(b"").hexdigest(),
    })
    creds = client._request_signer._credentials
    SigV4Auth(creds, "s3", "us-east-1").add_auth(request)
    conn = HTTPConnection(endpoint.hostname, endpoint.port, timeout=8)
    try:
        conn.request("POST", path, body=b"", headers=dict(request.headers.items()))
        with conn.getresponse() as response:
            body = response.read()
            require(response.status == status, f"{action}: expected {status}, got {response.status}")
            if action == "read" and response.status == 200:
                require(response.getheader("x-amz-meta-revision") == "B" and
                        response.getheader("Content-Type") == "application/octet-stream" and
                        response.getheader("x-amz-checksum-sha256") == checksum(B) and
                        (response.getheader("x-stow-revision") == revision if revision else
                         HEX32.fullmatch(response.getheader("x-stow-revision", ""))), "retained metadata")
                return body
            if response.status >= 400:
                return body
            try:
                return json.loads(body)
            except (UnicodeDecodeError, json.JSONDecodeError) as error:
                raise AssertionError(f"{action}: invalid JSON response") from error
    finally:
        conn.close()


def result(reply, id, state, revision, sha256):
    expected = {"id": id, "state": state, "revision": revision, "sha256": sha256}
    require(all(reply.get(key) == value for key, value in expected.items()),
            "unexpected publication response")


def check_selected(binary, root):
    """Select B while online, then verify restart, conflict and reply-loss recovery."""
    calls, writes, dropped, race = [], [], False, False

    def permit(method, path, headers):
        calls.append((method, path, headers.get("x-amz-content-sha256")))
        if method == "PUT" and race:
            upstream.put_object(**TARGET, **fields(B, "other"))
        if method == "PUT":
            writes.append((path, headers.get_all("If-None-Match")))
        return method in ("GET", "PUT") and path.split("?", 1)[0] == f"/{BUCKET}/{KEY}"

    def lose(method, path, headers, status):
        nonlocal dropped
        if method == "PUT" and status == 200 and not dropped:
            dropped = True
            return True
        return False

    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as upstream, \
            loopback_proxy(origin["endpoint"], permit, refusal=503, drop_reply=lose) as (endpoint, _, _):
        pair = {**origin, "endpoint": endpoint}
        upstream.create_bucket(Bucket=BUCKET)
        work = root / "local"
        # Provision the bucket through the ordinary local fixture first; capture
        # revision only from the native public response header, never its files.
        with local_pair(binary, pair, work, flags=("--offline",)) as offline:
            saved = offline.put_object(**TARGET, **fields(B, "B"))
            revision = saved["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"]
            local_bytes, local_meta = get(offline, KEY, bucket=BUCKET)
            require(local_bytes == B and local_meta["ResponseMetadata"]["HTTPHeaders"].get("x-stow-revision") == revision,
                    "GET did not expose the same public revision")
        digest = hashlib.sha256(B).hexdigest()
        route = destination(pair)
        selection_id = "11111111111111111111111111111111"
        # Selection is online so the native handler must obtain a trusted
        # NoSuchKey observation before it records that destination as absent.
        with local_pair(binary, pair, work, mirror=True) as local:
            selected = publish(local, "select", selection_id, revision, route)
            result(selected, selection_id, "selected", revision, digest)
            representation = [digest, "application/octet-stream", "SHA256", checksum(B), "x-amz-meta-revision", "B"]
            encoded = json.dumps(representation, separators=(",", ":")).encode()
            require(selected["representation"] == hashlib.sha256(encoded).hexdigest(), "representation digest")
        require(any(method == "GET" and path.split("?", 1)[0] == f"/{BUCKET}/{KEY}"
                    for method, path, _ in calls), f"selection skipped trusted GET: {calls}")
        with local_pair(binary, pair, work, mirror=True, flags=("--offline",)) as offline:
            c_saved = offline.put_object(**TARGET, **fields(C, "C"))
        stale = c_saved["ResponseMetadata"]["HTTPHeaders"].get("x-stow-revision")
        require(stale and stale != revision, "C did not create a distinct public revision")
        with local_pair(binary, pair, work, mirror=True, flags=("--offline",)) as reopened:
            require(publish(reopened, "select", selection_id, revision, route) == selected,
                    "repeated select was not idempotent")
            require(publish(reopened, "status", selection_id) == selected, "selection lost on restart")
            require(publish(reopened, "read", selection_id, revision) == B, "read did not return retained B")
            require(publish(reopened, "send", selection_id, status=403), "offline send was not refused")
        with local_pair(binary, pair, work, mirror=True) as online:
            reply = publish(online, "send", selection_id)
            require(reply["state"] == "uncertain", "lost upstream reply was not uncertain")
            uncertain = publish(online, "status", selection_id)
            result(uncertain, selection_id, "uncertain", revision, digest)
        time.sleep(max(0, (int(uncertain["retry_after_ns"]) - time.time_ns()) / 1e9))
        with local_pair(binary, pair, work, mirror=True) as online:
            ack = publish(online, "send", selection_id)
            require(ack["state"] == "matched", "lost reply must reconcile by observation")
            version(upstream, B, "B")
            version(online, C, "C")
            publish(online, "select", selection_id, stale, route, status=409)
            publish(online, "select", "2" * 32, stale, route, status=409)
        require(dropped and [item[0] for item in calls] == ["GET", "GET", "PUT", "GET", "GET"], "unexpected recovery traffic")
        upstream.delete_object(Bucket=BUCKET, Key=KEY)
        competitor_id = "4" * 32
        with local_pair(binary, pair, work, flags=("--offline",)) as offline:
            saved = offline.put_object(**TARGET, **fields(B, "B"))
            revision = saved["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"]
        with local_pair(binary, pair, work) as local:
            publish(local, "select", competitor_id, revision, route)
            local.put_object(**TARGET, **fields(C, "C"))
        race = True
        with local_pair(binary, pair, work, mirror=True) as online:
            sent = publish(online, "send", competitor_id)
            require(sent["state"] == "conflict", "competitor overwritten")
        with local_pair(binary, pair, work, mirror=True) as online:
            require(publish(online, "send", competitor_id) == sent, "conflict retried")
            require(publish(online, "read", competitor_id, revision) == B, "conflict lost B")
            version(online, C, "C")
        version(upstream, B, "other")
        require(writes == [(f"/{BUCKET}/{KEY}", ["*"])] * 2, "unexpected mutation or condition")
        require(all(h == digest for method, _, h in calls if method == "PUT"), "wrong payload digest")
        print("PASS selected B, local C, uncertain -> matched, competing metadata retained")
