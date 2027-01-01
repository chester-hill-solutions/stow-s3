"""Signed replacement and reconnect checks against isolated native stores."""
import hashlib
import tempfile
from pathlib import Path
from threading import Event
from urllib.parse import urlencode

from botocore.exceptions import ClientError

from concurrency import loopback_proxy
from native_process import server
from offline import BODIES
from readback import admin, local_pair, stored_meta
from stores import checksum, get, require, s3_client, store

KEY = "map.bin"
TARGET = dict(Bucket="bucket", Key=KEY)
A = BODIES[KEY]
B = b"edited\0map"
C = b"competing\0map"
TOKEN = "private-loopback-admin"


def fields(body, revision):
    return dict(Body=body, ContentType="application/octet-stream",
                Metadata={"revision": revision}, ChecksumSHA256=checksum(body))


def stored_version(root):
    return stored_meta(root, KEY)["version_id"]


def version(client, expected, revision, *, content_type="application/octet-stream", sha=True):
    body, _ = read_version(client, expected, revision, content_type=content_type, sha=sha)
    return hashlib.sha256(body).hexdigest()


def read_version(client, expected, revision, *, content_type="application/octet-stream", sha=True):
    body, meta = get(client, KEY, bucket="bucket", ChecksumMode="ENABLED")
    require(body == expected and meta["Metadata"] == {"revision": revision}
            and meta["ContentType"] == content_type
            and (meta.get("ChecksumSHA256") == checksum(expected) if sha else "ChecksumSHA256" not in meta),
            f"{revision}: unexpected read {hashlib.sha256(body).hexdigest()} {meta.get('Metadata')}")
    return body, meta


def edit(client, status):
    try:
        reply = client.put_object(**TARGET, **fields(B, "B"))
    except ClientError as error:
        reply = error.response
        code = reply["Error"]["Code"]
        message = reply["Error"]["Message"]
        require((status == 500 and code == "InternalError" and "local mutation completed" in message)
                or (status == 403 and code == "AccessDenied"), str(error))
    require(reply["ResponseMetadata"]["HTTPStatusCode"] == status, str(reply))


def blocked_same_key(client):
    for operation in ("put", "delete"):
        try:
            if operation == "put":
                client.put_object(**TARGET, **fields(C, "blocked"))
            else:
                client.delete_object(**TARGET)
        except ClientError as error:
            require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 409,
                    f"attempted same-key {operation} was not blocked: {error}")
        else:
            raise AssertionError(f"attempted same-key {operation} was accepted")


def entries(client):
    view = admin(client, token=TOKEN)
    require(not view["outbox_prepared"], "unexpected prepared mutation")
    return view["outbox_entries"]


def intervention(client, entry, *, discard=False):
    path = "outbox/discard?" + urlencode({"id": entry["id"]})
    for route in ("outbox/retry", path):
        for token in (None, "wrong"):
            admin(client, route, token=token, status=404)
    require(entries(client) == [entry], "unauthorized intervention changed evidence")
    if discard:
        require(admin(client, path, token=TOKEN) == {"status": "ok"} and not entries(client),
                "authorized discard failed")


def local_only(binary, pair, root, case, calls):
    offline = case == "offline"
    denied = case == "mirror-refused"
    flags = ("--offline",) if offline else ("--allow-live-writes=false",)
    policy = "readThroughCache" if case == "read-through" else "mirrorWrites"
    with local_pair(binary, pair, root, mirror=True, flags=flags, settings={"STOW_POLICY": policy}) as client:
        if offline:
            version(client, A, "A")
        edit(client, 403 if denied else 200)
        require(not entries(client), "local edit queued")
    require(not calls, f"unexpected origin contact {calls}")
    saved = "absent" if denied else stored_version(root)
    for _ in range(2):
        with local_pair(binary, pair, root, mirror=True) as client:
            require(not entries(client), "intent appeared on reconnect")
            if not denied:
                version(client, B, "B")
        if not denied:
            require(stored_version(root) == saved, "local revision changed on reconnect")
    with store(binary, root / "data") as client:
        if denied:
            get(client, KEY, bucket="bucket", status=404)
            return saved, "absent"
        return saved, version(client, B, "B")


def check_case(binary, root, case):
    divergent = case in ("metadata", "type", "checksum")
    lost = case == "lost" or divergent
    competing = case == "conflict"
    local = case in ("offline", "mirror-refused", "read-through")
    retry = Event()
    observed = Event()
    calls, writes, outcomes, heads = [], [], [], []
    dropped = Event()

    def permit(method, path, headers):
        calls.append((method, path))
        if path != "/bucket/" + KEY or not headers.get("Authorization", "").startswith("AWS4-HMAC-SHA256 "):
            return False
        if method in ("GET", "HEAD"):
            return True
        writes.append((method, headers.get_all("If-Match"), headers.get_all("If-None-Match"),
                       headers.get_all("x-amz-checksum-sha256")))
        if local or writes[-1] != ("PUT", [tag], None, [checksum(B)]):
            return False
        if not retry.is_set() and not lost:
            outcomes.append(503)
            return False
        return True

    def drop(method, path, headers, status):
        if method == "HEAD":
            heads.append(status)
        if method == "PUT":
            outcomes.append(status)
        if retry.is_set() and method == "HEAD":
            observed.set()
        if lost and not retry.is_set() and method == "PUT" and status == 200:
            dropped.set()
            return True
        return False

    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit, refusal=503, drop_reply=drop) as (url, _, _):
        pair = dict(origin, endpoint=url)
        remote.create_bucket(Bucket="bucket")
        tag = remote.put_object(**TARGET, **fields(A, "A"))["ETag"]
        with local_pair(binary, pair, root) as client:
            version(client, A, "A")
        require(calls == [("GET", "/bucket/" + KEY)], str(calls))
        calls.clear()
        if local:
            saved, digest = local_only(binary, pair, root, case, calls)
            other = version(remote, A, "A")
            require(not calls and not writes, str(calls))
            print(f"PASS {case} status={403 if digest == 'absent' else 200} reopens=2 intents=0 "
                  f"requests=0 version={saved} local={digest} remote={other}", flush=True)
            return

        with local_pair(binary, pair, root, mirror=True) as client:
            edit(client, 500)
            pending, = entries(client)
            require(pending["key"] == KEY and pending["operation"] == "put" and pending["version"]
                    and pending["attempts"] == 1 and not pending["terminal"] and pending["next_attempt"],
                    str(pending))
            blocked_same_key(client)
        require(dropped.is_set() == lost and outcomes == [200 if lost else 503] and len(writes) == 1, str((outcomes, writes)))
        require(stored_version(root) == pending["version"], "intent does not name local version")
        with store(binary, root / "data") as client:
            digest = version(client, B, "B")
        version(remote, B if lost else A, "B" if lost else "A")
        print(f"{case} local=500 committed version={pending['version']} pending "
              f"If-Match={tag} first={outcomes[0]} dropped={lost}", flush=True)
        if competing:
            remote.put_object(**TARGET, **fields(C, "C"))
            version(remote, C, "C")
        revision = "other" if case == "metadata" else "B"
        content_type = "text/plain" if case == "type" else "application/octet-stream"
        if divergent:
            tag_b = remote.head_object(**TARGET)["ETag"]
            require(tag_b != tag, "divergence needs a stale original validator")
            change = fields(B, revision)
            change["ContentType"] = content_type
            if case == "checksum":
                del change["ChecksumSHA256"]
                change["ChecksumAlgorithm"] = "CRC32"
            changed = remote.put_object(**TARGET, **change)
            require(changed["ETag"] == tag_b, "divergence control changed validator")
            version(remote, B, revision, content_type=content_type, sha=case != "checksum")
        flags = ("--admin-token", TOKEN)
        if case == "consent":
            before = len(calls)
            for settings in ({"STOW_ALLOW_LIVE_WRITES": "false"}, {"STOW_BUCKET": "other"}):
                with local_pair(binary, pair, root, mirror=True, flags=flags, settings=settings) as client:
                    intervention(client, pending)
                    admin(client, "outbox/retry", token=TOKEN, status=500 if "STOW_BUCKET" in settings else 200)
                    require(entries(client) == [pending], "loss of consent or scope consumed intent")
            require(len(calls) == before, "retry escaped consent or scope")
            print("PASS consent and scope withheld: admin retry=200/500 requests=0 pending unchanged")

        terminal = case != "lost"
        retry.set()
        settings = {"STOW_SECRET_ACCESS_KEY": "no-longer-authorized"} if case == "revoked" else {}
        body, revision = (C, "C") if competing else (A, "A") if not lost else (B, revision)
        for cycle in range(2):
            with local_pair(binary, pair, root, mirror=True, flags=flags,
                            settings=settings if cycle == 0 else {}) as client:
                require(observed.wait(8), f"{case}: no recovery {calls} {writes} {outcomes}")
                current = entries(client)
                if terminal:
                    failed, = current
                    require(failed["terminal"] and failed["version"] == pending["version"]
                            and failed["id"] == pending["id"]
                            and failed["attempts"] == 2
                            and (case == "revoked" or failed["last_error"] == "recovery_held")
                            and not failed["next_attempt"] and failed["last_error"], str(current))
                    intervention(client, failed, discard=case == "revoked" and cycle == 1)
                else:
                    require(not current, f"{case}: recovery incomplete {current}")
                require(version(client, B, "B") == digest, "local version changed")
            require(stored_version(root) == pending["version"], "reopen changed local version")
            other = version(remote, body, revision, content_type=content_type, sha=case != "checksum")
        expected = [200 if lost else 503]
        expected_heads = [403, 403] if case == "revoked" else [200]
        methods = ["PUT", "HEAD"]
        if case == "revoked":
            methods.append("HEAD")
        require(heads == expected_heads and calls == [(method, "/bucket/" + KEY) for method in methods],
                f"{case}: unexpected recovery requests {heads} {calls}")
        require(outcomes == expected and len(writes) == len(expected)
                and all(write == writes[0] for write in writes), str((calls, outcomes, writes)))
        print(f"PASS {case} reopens=2 terminal={terminal} responses={outcomes} HEAD={heads} requests={len(calls)} "
              f"writes={len(writes)} local={digest} remote={other} metadata={revision} "
              f"type={content_type} sha256={case != 'checksum'}", flush=True)


def check_reconnect(binary, root):
    for case in ("offline", "mirror-refused", "read-through", "replacement", "conflict",
                 "lost", "metadata", "type", "checksum", "consent", "revoked"):
        check_case(binary, root / case, case)


if __name__ == "__main__":
    import sys
    with tempfile.TemporaryDirectory() as directory:
        check_reconnect(Path(sys.argv[1]).resolve(strict=True), Path(directory))
