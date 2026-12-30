"""Negative and fault controls for the signed application revision inquiry."""
from hashlib import sha256

from checkpoints import snapshot
from concurrency import loopback_proxy
from native_process import server
from publication_controls import ID, OTHER, raw, save
from readback import local_pair, pair_server
from reconnect import B, C, KEY, version
from revision_status import inquiry
from selected_publication import destination, publish
from stores import require, s3_client


def invalid(client, rev, route):
    query = f"stow-revision=status&revision={rev}"
    for suffix in ("&uploads", "&delete", "&versionId=x", "&stow-publish=cancel",
                   "&stow-revision=status", f"&revision={rev}", f"&id={ID}",
                   f"&destination={route}", f"&destination={route}&id={ID}", "&extra=1"):
        require(raw(client, query + suffix) >= 400, "mixed revision selector")
    for method in ("GET", "HEAD", "PUT", "DELETE"):
        for name in ("stow-revision", "STOW-REVISION", "%73tow-revision"):
            require(raw(client, query.replace("stow-revision", name), method) >= 400, "ordinary fallback")
    for options in (dict(unsigned=True), dict(presign=True), dict(no_auth=True), dict(body=b"x"),
                    dict(extra={"If-None-Match": "*"}), dict(extra={"x-amz-copy-source": "/bucket/other"})):
        require(raw(client, query, **options) >= 400, "invalid revision request")
    require(raw(client, query, bucket="_stow", key="outbox/retry") == 400, "admin fallback")
    require(raw(client, query, bucket="outside") == 403, "bucket grant widened")
    for malformed in ("", "1", "A" * 32, "0" * 33):
        require(raw(client, "stow-revision=status&revision=" + malformed) >= 400, "invalid revision")


def check_revision_controls(binary, root):
    calls = []

    def allow(method, path, headers):
        calls.append(method)
        return method == "GET"

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], allow) as (url, _, _):
        pair = dict(origin, endpoint=url)
        route = destination(pair)
        remote.create_bucket(Bucket="bucket")
        selector = "stow-revision=status&revision=" + "1" * 32
        require(raw(remote, selector) == 403, "non-run-through inquiry")
        with local_pair(binary, pair, root, flags=("--offline",)) as client:
            for size in (0, 1 << 20, (1 << 20) + 1):
                data = b"z" * size
                rev = save(client, data)
                status = inquiry(client, rev)
                require(status["commit"] == "confirmed" and status["delivery"] == "unknown", "commit evidence")
                if size <= 1 << 20:
                    require(status["readability"] == "working" and
                            status["sha256"] == sha256(data).hexdigest(), "verification boundary")
                else:
                    require(status["readability"] == "unknown" and "sha256" not in status, "over-limit read")
            rev = save(client)
            state = root / "data/state.json"
            original_state = state.rename(root / "saved-snapshot")
            try:
                missing = inquiry(client, rev)
                require(missing["commit"] == missing["readability"] == "unknown" and
                        not state.exists(), "missing snapshot treated as committed")
            finally:
                original_state.rename(state)
            before = snapshot(root)
            invalid(client, rev, route)
            require(snapshot(root) == before and not calls, "invalid controls changed state")
            version(client, B, "B")
        with local_pair(binary, pair, root) as client:
            publish(client, "select", ID, rev, route)
            require(calls == ["GET"], "expected selection observation only")
            before = snapshot(root)
            errors = [inquiry(client, rev, OTHER, route, status=404),
                      inquiry(client, rev, ID, "0" * 64, status=404),
                      inquiry(client, rev, ID, route, key="other", status=404),
                      inquiry(client, "0" * 32, ID, route, status=404)]
            require(len(set(errors)) == 1 and ID.encode() not in errors[0], "mismatch disclosed details")
            require(snapshot(root) == before, "mismatch changed disk")
            journal = root / "cache/outbox.json"
            original = journal.read_bytes()
            body = root / "data/bodies" / sha256(f"bucket|{KEY}".encode()).hexdigest()
            require(body.read_bytes() == B, "body fixture")
            original_body = body.rename(root / "saved-body")
            for fault in ("damage", "missing"):
                if fault == "damage":
                    body.write_bytes(b"x" * len(B))
                else:
                    body.unlink()
                before = snapshot(root)
                working = inquiry(client, rev)
                require(working["commit"] == "confirmed" and working["readability"] == "unknown"
                        and "sha256" not in working, "damaged body trusted")
                retained = inquiry(client, rev, ID, route)
                require(retained["readability"] == "retained" and retained["sha256"] == sha256(B).hexdigest(),
                        "retained fallback")
                require(snapshot(root) == before, "inquiry repaired damage")
            original_body.rename(body)
            for fault in ("damage", "missing", "oversized"):
                if fault == "damage":
                    journal.write_bytes(original[:-1] + bytes([original[-1] ^ 1]))
                elif fault == "missing":
                    journal.unlink()
                else:
                    journal.write_bytes(b"x" * (2 << 20) + b"x")
                before = snapshot(root)
                inquiry(client, rev, ID, route, status=404)
                require(inquiry(client, rev)["delivery"] == "unknown", "working query inherited receipt")
                require(snapshot(root) == before, "inquiry rewrote journal")
            journal.write_bytes(original)
            require(inquiry(client, rev, ID, route)["readability"] == "working", "working preference")
            same = save(client)
            require(same != rev and inquiry(client, same)["delivery"] == "unknown", "same-byte delivery leak")
            require(inquiry(client, rev, ID, route)["readability"] == "retained", "ETag replaced identity")
            inquiry(client, same, ID, route, status=404)
            publish(client, "cancel", ID)
            save(client, C, "C")
            cancelled = inquiry(client, rev, ID, route)
            require(cancelled["readability"] == "unavailable" and cancelled["delivery"] == "not_attempted"
                    and cancelled["commit"] == "confirmed", "cancelled evidence")
        with pair_server(binary, pair, root, flags=("--read-only",)) as (ready, _), s3_client(ready) as client:
            require(raw(client, selector) == 403, "read-only grant widened")
        with pair_server(binary, dict(pair, access_key="changed"), root, flags=("--offline",)) as (ready, _), \
                s3_client(ready) as client:
            inquiry(client, rev, ID, route, status=404)
        require(calls == ["GET"], "inquiry contacted origin")
        print("PASS revision limits, isolation, wrong controls, damage, fallback, cancellation and changed destination")
