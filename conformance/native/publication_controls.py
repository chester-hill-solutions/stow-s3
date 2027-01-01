"""Signed publication: refusal boundaries, isolation and stopped snapshots."""
from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
from http.client import HTTPConnection
from urllib.parse import urlsplit

from botocore.auth import SigV4Auth, SigV4QueryAuth
from botocore.awsrequest import AWSRequest
from botocore.exceptions import ClientError

from admission import Response, assert_slow_down
from concurrency import loopback_proxy
from native_process import server
from readback import absent, admin, local_pair, pair_server
from reconnect import B, C, KEY, TARGET, TOKEN, fields, version
from selected_publication import destination, publish
from stores import require, s3_client

ID = "a" * 32
OTHER = "b" * 32


def raw(client, query, method="POST", *, body=b"", unsigned=False, presign=False,
        no_auth=False, extra=None, key=KEY, bucket="bucket", lose=False, capture=False):
    url = f"{client.meta.endpoint_url.rstrip('/')}/{bucket}/{key}?{query}"
    headers = {"x-amz-content-sha256": "UNSIGNED-PAYLOAD" if unsigned else sha256(body).hexdigest()}
    req = AWSRequest(method=method, url=url, data=body, headers={**headers, **(extra or {})})
    if not no_auth:
        auth = SigV4QueryAuth if presign else SigV4Auth
        auth(client._request_signer._credentials, "s3", "us-east-1").add_auth(req)
    parsed = urlsplit(req.url)
    conn = HTTPConnection(parsed.hostname, parsed.port, timeout=10)
    try:
        conn.request(method, parsed.path + "?" + parsed.query, body=body, headers=dict(req.headers))
        with conn.getresponse() as response:
            if capture:
                data = response.read()
                if response.status == 503:
                    retry = {"retry-after": response.getheader("Retry-After")}
                    assert_slow_down(Response(response.status, retry, data), "signed request")
                return response.status, data
            if not lose:
                response.read()
            return response.status
    finally:
        conn.close()


def invalid_requests(client):
    query = f"stow-publish=status&id={ID}"
    for suffix in ("&uploads", "&delete", "&uploadId=x", "&stow-publish=cancel",
                   f"&id={ID}", "&unused=1", "&versionId=latest"):
        require(raw(client, query + suffix) >= 400, "mixed selector")
    for method in ("PUT", "GET", "HEAD", "DELETE"):
        for selector in ("stow-publish", "STOW-PUBLISH", "%73tow-publish"):
            require(raw(client, query.replace("stow-publish", selector), method) >= 400,
                    f"ordinary fallback on {method}")
    for option in (dict(unsigned=True), dict(no_auth=True), dict(presign=True),
                   dict(body=b"x"), dict(extra={"x-amz-copy-source": "/bucket/other"})):
        require(raw(client, query, **option) >= 400, "bad request accepted")
    require(raw(client, query, key="other") == 409, "wrong key")
    version(client, B, "B")


def older_refuses(old, pair, root):
    if old is None:
        return
    path = root / "cache/outbox.json"
    before = path.read_bytes()
    try:
        with pair_server(old, pair, root, mirror=True, flags=("--offline",)):
            raise AssertionError("M38 accepted schema 6")
    except RuntimeError as error:
        require("invalid outbox journal" in str(error), "unexpected reader failure")
    require(path.read_bytes() == before, "old reader changed schema 6")
    print("PASS staged M38 reader refused schema 6")


def save(client, body=B, name="B"):
    response = client.put_object(**TARGET, **fields(body, name))
    return response["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"]


def check_controls(binary, root, old=None):
    calls = []
    deny = False

    def allow(method, path, headers):
        calls.append((method, path, headers.get("If-None-Match")))
        return not deny and (method == "GET" or method == "PUT" and headers.get("If-None-Match") == "*")

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], allow, refusal=404) as (url, _, _):
        pair = dict(origin, endpoint=url)
        route = destination(pair)
        path = root / "cache/outbox.json"
        with local_pair(binary, pair, root, flags=("--offline",)) as client:
            stale = save(client)
            current = save(client)
            require(stale != current, "identical bytes reused generation")
            publish(client, "select", ID, current, route, status=409)
        with local_pair(binary, pair, root) as client:
            publish(client, "select", ID, stale, route, status=409)
            publish(client, "select", ID, current, "0" * 64, status=409)
            require(not calls, "stale selection contacted origin")
            publish(client, "select", ID, current, route, status=502)  # NoSuchBucket
            remote.create_bucket(Bucket="bucket")
            deny = True
            publish(client, "select", ID, current, route, status=502)  # untyped proxy 404
            deny = False
            require(not path.exists() or path.read_bytes().startswith(b"STOWOUT5"), "premature upgrade")
            calls.clear()
            query = f"stow-publish=select&id={ID}&revision={current}&destination={route}"
            require(raw(client, query, lose=True) == 200, "selection not accepted")
        require(path.read_bytes().startswith(b"STOWOUT6"), "selection failed to upgrade")
        older_refuses(old, pair, root)
        with local_pair(binary, pair, root) as client:
            invalid_requests(client)
            selected = publish(client, "status", ID)
            require(selected["state"] == "selected" and selected["revision"] == current, "lost selection")
            require(publish(client, "select", ID, current, route) == selected, "duplicate selection")
            publish(client, "select", OTHER, current, route, status=409)
            publish(client, "send", ID, status=403)
        with local_pair(binary, dict(pair, endpoint=url + "/changed"), root, mirror=True) as client:
            publish(client, "send", ID, status=409)
        with local_pair(binary, pair, root, mirror=True, flags=("--admin-token", TOKEN)) as client:
            admin(client, "outbox/retry", token=TOKEN)
            require(not admin(client, token=TOKEN)["outbox_entries"], "ordinary outbox exposed capture")
            try:
                save(client, C, "C")
            except ClientError:
                version(client, B, "B")
            else:
                raise AssertionError("same-key ordinary propagation bypassed selection")
            require(calls == [("GET", "/bucket/" + KEY, None)], "unexpected dispatch")
            require(publish(client, "cancel", ID)["effect"] == "not_attempted", "cancel before dispatch")
            require(publish(client, "send", ID)["state"] == "cancelled", "cancelled send")
            publish(client, "read", ID, status=410)
        older_refuses(old, pair, root)
        with local_pair(binary, pair, root, flags=("--offline",)) as client:
            big = save(client, b"x" * (1024 * 1024 + 1))
        with local_pair(binary, pair, root) as client:
            publish(client, "select", OTHER, big, route, status=409)
            eligible = save(client)
            require(len(calls) == 1, "over-budget read reached origin")
            with ThreadPoolExecutor(2) as pool:
                jobs = [pool.submit(raw, client,
                                    f"stow-publish=select&id={i}&revision={eligible}&destination={route}")
                        for i in (OTHER, "c" * 32)]
                codes = [job.result() for job in jobs]
            require(sorted(codes) == [200, 409], "reservation race")
            winner = (OTHER, "c" * 32)[codes.index(200)]
            save(client, C, "C")
        with local_pair(binary, pair, root, mirror=True) as client:
            require(publish(client, "read", winner) == B, "race lost capture")
            require(raw(client, f"stow-publish=send&id={winner}", lose=True) == 200, "send failed")
        with local_pair(binary, pair, root, mirror=True) as client:
            require(publish(client, "status", winner)["state"] == "acknowledged", "lost send receipt")
            require(publish(client, "send", winner)["state"] == "acknowledged", "duplicate send")
            version(client, C, "C")
        version(remote, B, "B")
        require(calls[-1] == ("PUT", "/bucket/" + KEY, "*") and len(calls) == 4, "unexpected sends")
        print("PASS selection identity, strict selectors, typed absence, quotas, contention, consent, lost replies")


def check_admission(binary, root):
    """Race cancellation with a lost success; the in-flight effect owns B."""
    from threading import Event
    from admission import slow_down, wire
    from concurrent.futures import wait

    entered, release = Event(), Event()
    calls = []

    def permit(method, path, headers):
        calls.append((method, path, headers.get("If-None-Match")))
        if method == "PUT" and path == "/bucket/" + KEY:
            entered.set()
            return release.wait(6)
        return True

    def drop(method, path, headers, status):
        return method == "PUT" and path == "/bucket/" + KEY and status == 200

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit, drop_reply=drop) as (url, _, _):
        pair = dict(origin, endpoint=url)
        remote.create_bucket(Bucket="bucket")
        with local_pair(binary, pair, root, flags=("--offline",)) as client:
            revision = save(client)
        with local_pair(binary, pair, root) as client:
            publish(client, "select", ID, revision, destination(pair))
            save(client, C, "C")
        journal = root / "cache/outbox.json"
        original = journal.read_bytes()
        for fault in ("pair", "damage"):
            if fault == "pair":
                (root / "data").rename(root / "saved")
            else:
                journal.write_bytes(original[:-1] + bytes([original[-1] ^ 1]))
            try:
                with pair_server(binary, pair, root, mirror=True):
                    raise AssertionError("invalid pair admitted")
            except RuntimeError as error:
                expected = "pair mismatch" if fault == "pair" else "invalid outbox journal"
                require(expected in str(error), "unexpected startup error")
            if fault == "pair":
                (root / "data").rename(root / "empty")
                (root / "saved").rename(root / "data")
            else:
                journal.write_bytes(original)
        require(len(calls) == 1, "invalid store dispatched")
        with local_pair(binary, pair, root, mirror=True, flags=("--max-concurrent-requests=2",)) as client:
            client.put_object(Bucket="bucket", Key="other", Body=b"independent", IfNoneMatch="*")
            require(remote.get_object(Bucket="bucket", Key="other")["Body"].read() == b"independent",
                    "unrelated work blocked")
            with ThreadPoolExecutor(2) as pool:
                send = pool.submit(publish, client, "send", ID)
                try:
                    require(entered.wait(6), "no conditional send")
                    # A third request must see both server permits held before
                    # the origin drops the success. Merely scheduling cancel
                    # on a client thread would not establish that ordering.
                    endpoint = client.meta.endpoint_url
                    with wire(endpoint, None, "GET", "/_stow/health") as (_, _, health):
                        require(health.status == 200, "expected one free permit")
                    cancel = pool.submit(publish, client, "cancel", ID)
                    # Give cancellation first use of the second permit. The
                    # wire probe below establishes admission, not the timeout.
                    wait([cancel], timeout=0.2)
                    slow_down(endpoint, None, "GET", "/_stow/health")
                    require(not cancel.done() and not send.done(), "premature reservation release")
                finally:
                    release.set()
                require(send.result()["state"] == "uncertain", "lost success not uncertain")
                retired = cancel.result()
                require(retired["state"] == "cancelled" and retired["effect"] == "unknown", "effect erased")
        with local_pair(binary, pair, root, mirror=True) as client:
            require(publish(client, "send", ID) == retired, "retired operation retried")
            publish(client, "read", ID, status=410)
            version(client, C, "C")
        version(remote, B, "B")
        remote.delete_object(**TARGET)
        with local_pair(binary, pair, root) as client:
            revision = save(client)
            publish(client, "select", OTHER, revision, destination(pair))
        with local_pair(binary, dict(pair, secret_key="revoked"), root, mirror=True) as client:
            publish(client, "send", OTHER, status=502)
            denied = publish(client, "status", OTHER)
            require(denied["effect"] == "not_attempted", "revocation admitted send")
        with local_pair(binary, pair, root, mirror=True) as client:
            require(publish(client, "status", OTHER) == denied, "denied request retried")
            require(publish(client, "read", OTHER) == B, "denial lost capture")
        require([call for call in calls if call[1] == "/bucket/" + KEY] ==
                [("GET", "/bucket/" + KEY, None)] * 2 + [("PUT", "/bucket/" + KEY, "*")] +
                [("GET", "/bucket/" + KEY, None)] * 2, "wire sequence")
        require(absent(remote, KEY), "revoked authority created remote state")
        print("PASS admission, damaged record, pair change, unrelated progress, concurrent cancel and revocation")


def check_reclamation(binary, root):
    """Shift synthetic reservation times on a stopped pair; keep framing intact."""
    import json
    import time

    writes = []
    refuse = True

    def permit(method, path, headers):
        if method == "GET":
            return True
        writes.append((method, headers.get("If-None-Match"), headers.get("x-amz-content-sha256")))
        return not refuse

    def age_active(days):
        # The final field is a 64-character digest followed by the compact book.
        # Restrict this fixture to these synthetic values and fixed-width times.
        path = root / "cache/outbox.json"
        raw = path.read_bytes()
        start = raw.index(b'{"pair":')
        book = raw[start:]
        require(sha256(book).hexdigest().encode() == raw[start - 64:start], "fixture digest")
        receipt = json.loads(book)["receipts"][-1]
        for field in ("created", "expires", "forget"):
            original = str(receipt[field]).encode()
            shifted = str(receipt[field] - days * 86_400_000_000_000).encode()
            require(len(original) == len(shifted) and book.count(original) == 1, "fixture time")
            book = book.replace(original, shifted)
        path.write_bytes(raw[:start - 64] + sha256(book).hexdigest().encode() + book)

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit, refusal=503) as (url, _, _):
        remote.create_bucket(Bucket="bucket")
        pair = dict(origin, endpoint=url)
        with local_pair(binary, pair, root) as client:
            large = save(client, b"x" * (1024 * 1024))
            publish(client, "select", ID, large, destination(pair))
            save(client)
        with local_pair(binary, pair, root, mirror=True) as client:
            uncertain = publish(client, "send", ID)
            require(uncertain["state"] == "uncertain", "503 lost uncertainty")
        age_active(2)
        with local_pair(binary, pair, root, flags=("--offline",)) as client:
            expired = publish(client, "status", ID)
            require(expired["state"] == "expired" and expired["effect"] == "unknown" and
                    expired["representation"] == uncertain["representation"], "missing expiry evidence")
            publish(client, "read", ID, status=410)
            revision = save(client)
        require((root / "cache/outbox.json").stat().st_size < 8192, "expired reservation still occupies slot")
        with local_pair(binary, pair, root, mirror=True) as client:
            require(publish(client, "send", ID) == expired, "expired dispatch")
            publish(client, "select", OTHER, revision, destination(pair))
            attempt = publish(client, "send", OTHER)
            require(attempt["state"] == "uncertain", "expected retryable 503")
        refuse = False
        with local_pair(binary, pair, root, flags=("--offline",)) as client:
            save(client, C, "C")
        with local_pair(binary, pair, root, mirror=True) as client:
            time.sleep(max(0, (int(attempt["retry_after_ns"]) - time.time_ns()) / 1e9))
            require(len(writes) == 2, "automatic selected delivery")
            require(publish(client, "send", OTHER)["state"] == "acknowledged", "guarded resend failed")
            version(client, C, "C")
        version(remote, B, "B")
        require(len(writes) == 3 and writes[1:] == [("PUT", "*", sha256(B).hexdigest())] * 2,
                "wrong guarded retry")
        print("PASS full slot, offline expiry, retained uncertain digest, reclamation, explicit guarded retry")


def check_accepted(binary, root):
    """A 202 from a create-only PUT cannot release B or certify delivery."""
    writes = []

    def permit(method, path, headers):
        if method == "GET":
            return True
        writes.append((method, path, headers.get("If-None-Match")))
        return False

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit, refusal=202) as (url, _, _):
        remote.create_bucket(Bucket="bucket")
        pair = dict(origin, endpoint=url)
        with local_pair(binary, pair, root) as client:
            revision = save(client)
            publish(client, "select", ID, revision, destination(pair))
        with local_pair(binary, pair, root, mirror=True) as client:
            result = publish(client, "send", ID)
            require(result["state"] == "uncertain" and result["effect"] == "unknown", "202 acknowledged")
        with local_pair(binary, pair, root, mirror=True) as client:
            require(publish(client, "status", ID) == result, "202 lost uncertainty")
            require(publish(client, "read", ID, revision) == B, "202 released capture")
        require(writes == [("PUT", "/bucket/" + KEY, "*")] and absent(remote, KEY), "202 wire sequence")
        print("PASS HTTP 202 remains uncertain with B retained across restart")
