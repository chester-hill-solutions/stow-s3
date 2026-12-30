"""Signed loopback checks for durable PUT/DELETE ordering and version binding."""

import hashlib
from time import monotonic, sleep

from botocore.exceptions import ClientError

from concurrency import loopback_proxy
from native_process import server
from readback import admin, local_pair, stored_meta
from stores import get, require, s3_client, store


def digest(data):
    return hashlib.sha256(data).hexdigest()


def entries(client, key):
    return [entry for entry in admin(client)["outbox_entries"] if entry["key"] == key]


def wait_entries(client, key, predicate, why):
    deadline = monotonic() + 10
    last = []
    while monotonic() < deadline:
        last = entries(client, key)
        if predicate(last):
            return last
        sleep(0.05)
    raise AssertionError(f"{why}: {last}")


def failed_put(client, key, body):
    try:
        client.put_object(Bucket="bucket", Key=key, Body=body, ContentType="text/plain",
                          Metadata={"fixture": key})
    except ClientError as error:
        response = error.response
        require(response["ResponseMetadata"]["HTTPStatusCode"] == 500
                and response["Error"]["Code"] == "InternalError"
                and "local mutation completed" in response["Error"]["Message"],
                f"missing committed-local warning: {response}")
    else:
        raise AssertionError("503 write was reported as delivered")


def check_order(binary, root):
    """Check terminal-entry ordering, unrelated-key progress, and immutable versions."""
    root.mkdir(parents=True, exist_ok=True)
    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as upstream:
        upstream.create_bucket(Bucket="bucket")
        initial = b"remote-A"
        tag = upstream.put_object(Bucket="bucket", Key="ordered", Body=initial,
                                  ContentType="text/plain", Metadata={"fixture": "ordered"})["ETag"]
        requests = []

        def permit(method, path, headers):
            requests.append((method, path, headers.get_all("If-Match"), headers.get_all("If-None-Match")))
            if method in ("GET", "HEAD"):
                return path in ("/bucket/ordered", "/bucket/independent")
            # First PUT is held at a synthetic 503. The independent key is
            # allowed to prove that a blocked key does not stop queue progress.
            return method == "PUT" and path == "/bucket/independent"

        work = root / "order"
        with loopback_proxy(origin["endpoint"], permit, refusal=503) as (endpoint, _, _):
            pair = {**origin, "endpoint": endpoint}
            with local_pair(binary, pair, work) as client:
                require(get(client, "ordered", bucket="bucket")[0] == initial, "baseline read differs")
                get(client, "independent", bucket="bucket", status=404)
            with local_pair(binary, pair, work, mirror=True) as client:
                failed_put(client, "ordered", b"local-B")
                try:
                    client.delete_object(Bucket="bucket", Key="ordered")
                except ClientError as error:
                    raise AssertionError(f"local delete did not commit: {error}") from error
                independent = client.put_object(Bucket="bucket", Key="independent", Body=b"other-key",
                                                ContentType="text/plain", IfNoneMatch="*")
                require(independent.get("ETag"), "independent write has no ETag")
                pending = wait_entries(
                    client, "ordered",
                    lambda e: len(e) == 2 and e[0]["attempts"] >= 1
                    and not e[0]["terminal"] and e[1]["attempts"] == 0,
                    "did not observe pending PUT and unattempted DELETE",
                )
                require([e["operation"] for e in pending] == ["put", "delete"]
                        and all(e["version"] for e in pending),
                        f"wrong durable same-key intent order: {pending}")
            require([r for r in requests if r[0] not in ("GET", "HEAD")] == [
                ("PUT", "/bucket/ordered", [tag], None),
                ("PUT", "/bucket/independent", None, ["*"])], str(requests))

        # The upstream changes while Stow is stopped. The old PUT cannot be
        # reconstructed from the deleted local key; the queued DELETE must
        # retain its original ETag guard and leave this competitor untouched.
        competitor = b"remote-C"
        competitor_tag = upstream.put_object(Bucket="bucket", Key="ordered", Body=competitor,
                                             ContentType="text/plain",
                                             Metadata={"fixture": "competitor"})["ETag"]
        require(competitor_tag != tag, "stale DELETE needs a different validator")
        delete_requests = []

        def refuse_stale_delete(method, path, headers):
            delete_requests.append((method, path, headers.get_all("If-Match"), headers.get_all("If-None-Match")))
            return method in ("GET", "HEAD")

        with loopback_proxy(origin["endpoint"], refuse_stale_delete, refusal=412) as (endpoint, _, _):
            pair = {**origin, "endpoint": endpoint}
            with local_pair(binary, pair, work, mirror=True) as client:
                settled = wait_entries(
                    client, "ordered",
                    lambda e: len(e) == 2 and e[0]["terminal"] and e[0]["last_error"] == "not_found"
                    and e[1]["terminal"] and e[1]["attempts"] >= 1,
                    "earlier PUT did not terminalize before guarded DELETE",
                )
                require([e["operation"] for e in settled] == ["put", "delete"]
                        and settled[1]["last_error"] == "upstream_error",
                        f"unexpected terminal state after guarded conflict: {settled}")
                require([e["attempts"] for e in settled] == [2, 1]
                        and [e["id"] for e in settled] == [e["id"] for e in pending], str(settled))
                head = ("HEAD", "/bucket/ordered", None, None)
                require(delete_requests == [head, ("DELETE", "/bucket/ordered", [tag], None), head],
                        f"expected terminal refresh, guarded DELETE and conflict refresh: {delete_requests}")
                remote, remote_meta = get(upstream, "ordered", bucket="bucket")
                require(remote == competitor and remote_meta["ETag"] == competitor_tag
                        and remote_meta["Metadata"] == {"fixture": "competitor"},
                        "conditional delete removed competitor")
                require(digest(remote) == digest(competitor),
                        "competitor digest changed")

            # Terminal evidence is durable: reopening does not resend either
            # operation, and the synthetic 412 did not alter remote C.
            prior = len(delete_requests)
            with local_pair(binary, pair, work, mirror=True) as client:
                view = entries(client, "ordered")
                require(view == settled,
                        f"second reopen changed terminal evidence: {view}")
                remote, remote_meta = get(upstream, "ordered", bucket="bucket")
                require(remote == competitor and remote_meta["ETag"] == competitor_tag,
                        "second reopen changed competitor")
            require(len(delete_requests) == prior,
                    f"terminal entries generated requests on second reopen: {delete_requests}")
        with store(binary, work / "data") as local:
            require(get(local, "ordered", bucket="bucket", status=404) == (None, None),
                    "deleted local key resurrected")
            local_other = get(local, "independent", bucket="bucket")[0]
            require(local_other == b"other-key" and digest(local_other) == digest(b"other-key"),
                    "local unrelated key missing")
        remote_other, remote_other_meta = get(upstream, "independent", bucket="bucket")
        require(remote_other == b"other-key" and remote_other_meta["ContentType"] == "text/plain"
                and digest(remote_other) == digest(b"other-key"),
                "unrelated remote write did not persist")

        print(f"PASS PUT 503 -> not_found; DELETE scripted 412 {delete_requests} "
              f"versions={[e['version'] for e in settled]} local=absent remote={digest(remote)} "
              f"independent={digest(remote_other)}")

        # An unrelated later local revision cannot replace the body version
        # bound to a failed intent after restart.
        replacement_root = root / "replacement"
        old_tag = upstream.put_object(Bucket="bucket", Key="bound", Body=b"remote-old",
                                      ContentType="text/plain", Metadata={"fixture": "bound"})["ETag"]
        bound_requests = []

        def reject_bound(method, path, headers):
            bound_requests.append((method, path, headers.get_all("If-Match"),
                                       headers.get_all("If-None-Match")))
            return method in ("GET", "HEAD") and path == "/bucket/bound"

        with loopback_proxy(origin["endpoint"], reject_bound, refusal=503) as (endpoint, _, _):
            pair = {**origin, "endpoint": endpoint}
            with local_pair(binary, pair, replacement_root) as client:
                require(get(client, "bound", bucket="bucket")[0] == b"remote-old", "bound baseline differs")
            with local_pair(binary, pair, replacement_root, mirror=True) as client:
                failed_put(client, "bound", b"recorded-B")
                queued = wait_entries(client, "bound",
                                      lambda e: len(e) == 1 and e[0]["attempts"] >= 1,
                                      "bound PUT was not durably attempted")
                require(queued[0]["operation"] == "put" and queued[0]["version"],
                        f"missing recorded PUT: {queued}")
                recorded_version = queued[0]["version"]
            require(stored_meta(replacement_root, "bound")["version_id"] == recorded_version,
                    "intent not bound to original local publication")
            with store(binary, replacement_root / "data") as local:
                local.put_object(Bucket="bucket", Key="bound", Body=b"later-D", ContentType="text/plain",
                                 Metadata={"fixture": "later"})
            later = stored_meta(replacement_root, "bound")["version_id"]
            require(later != recorded_version, "replacement must be a distinct local version")
            for reopen in range(2):
                with local_pair(binary, pair, replacement_root, mirror=True) as client:
                    queued = wait_entries(client, "bound",
                                          lambda e: len(e) == 1 and e[0]["terminal"],
                                          f"reopen {reopen + 1}: old intent did not terminalize")
                    require(queued[0]["version"] == recorded_version,
                            f"reopen {reopen + 1}: intent version changed: {queued}")
                    require(get(client, "bound", bucket="bucket")[0] == b"later-D",
                            "later local replacement was not retained")
            writes = [request for request in bound_requests if request[0] not in ("GET", "HEAD")]
            require(writes == [("PUT", "/bucket/bound", [old_tag], None)],
                    f"later version was substituted or extra sends occurred: {bound_requests}")
            remote_bound = get(upstream, "bound", bucket="bucket")[0]
            require(remote_bound == b"remote-old" and digest(remote_bound) == digest(b"remote-old"),
                    "failed intent overwrote upstream")
            with store(binary, replacement_root / "data") as local:
                local_bound = get(local, "bound", bucket="bucket")[0]
            require(local_bound == b"later-D" and digest(local_bound) == digest(b"later-D")
                    and digest(local_bound) != digest(b"recorded-B"),
                    "later local version digest differs or substituted intent bytes")

    print(f"PASS bound={recorded_version} later={later} requests={bound_requests} "
          f"local={digest(local_bound)} remote={digest(remote_bound)}")
