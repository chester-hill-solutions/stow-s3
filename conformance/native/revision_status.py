"""Application proof of independent local, retained and delivery evidence."""
import json
import time
from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
from threading import Barrier, Event

from checkpoints import snapshot
from concurrency import loopback_proxy
from native_process import server
from publication_controls import ID, raw, save
from readback import local_pair, pair_server
from reconnect import B, C, KEY, version
from selected_publication import destination, publish
from stores import require, s3_client


def inquiry(client, revision, operation=None, route=None, *, status=200, key=KEY):
    require((operation is None) == (route is None), "operation and route must be supplied together")
    query = f"stow-revision=status&revision={revision}"
    if operation is not None:
        query += f"&id={operation}&destination={route}"
    code, body = raw(client, query, key=key, capture=True)
    # The outbox worker can hold the runtime lock even on an offline
    # listener. raw verifies SlowDown and Retry-After: 1. Sign one fresh
    # read after that delay; races and explicit refusals observe one reply.
    if code == 503:
        if status is None:
            return None
        if status == 200:
            time.sleep(1)
            code, body = raw(client, query, key=key, capture=True)
    require(code == (status or 200), f"revision inquiry: HTTP {code}")
    return json.loads(body) if code == 200 else body


def expected(rev, source, body=None, delivery="unknown", *, publication=False, commit="confirmed"):
    reply = dict(scope="publication" if publication else "working", revision=rev,
                 commit=commit, readability=source, delivery=delivery)
    if body is not None:
        reply["sha256"] = sha256(body).hexdigest()
    return reply


def timeline(binary, root, lose):
    calls = []
    entered, release = Event(), Event()

    def permit(method, path, headers):
        calls.append((method, headers.get("If-None-Match")))
        if method == "PUT":
            entered.set()
            if not release.wait(6):
                return False
        return path == f"/bucket/{KEY}" and method in ("GET", "PUT")

    def drop(method, path, headers, status):
        return lose and method == "PUT" and status == 200

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit, drop_reply=drop) as (url, _, _):
        remote.create_bucket(Bucket="bucket")
        pair = dict(origin, endpoint=url)
        route = destination(pair)
        with local_pair(binary, pair, root, flags=("--offline",)) as local:
            previous = save(local)
            b = save(local)
            require(b != previous, "same bytes reused generation")
            require(inquiry(local, previous) == expected(previous, "unavailable", commit="unknown"),
                    "same bytes proved previous generation")
        with local_pair(binary, pair, root) as local:
            selected = publish(local, "select", ID, b, route)
            working = expected(b, "working", B, "not_attempted", publication=True)
            require(inquiry(local, b, ID, route) == working, "working source not preferred")
        retained = expected(b, "retained", B, "not_attempted", publication=True)
        with local_pair(binary, pair, root, flags=("--offline",)) as local:
            barrier = Barrier(2, timeout=5)

            def race():
                barrier.wait()
                return inquiry(local, b, ID, route, status=None)

            with ThreadPoolExecutor(1) as pool:
                check = pool.submit(race)
                barrier.wait()
                c = save(local, C, "C")
                require(check.result() in (None, working, retained), "mixed generations during replacement")
        current = expected(c, "working", C)
        with pair_server(binary, pair, root, flags=("--offline",)) as (ready, _), s3_client(ready) as local:
            before = snapshot(root)
            require(inquiry(local, b, ID, route) == retained, "B unavailable after restart")
            require(inquiry(local, c) == current, "wrong current C")
            require(inquiry(local, b) == expected(b, "unavailable", commit="unknown"), "scope leak")
            require(snapshot(root) == before, "inquiry changed stopped-pair contents")
            require(publish(local, "read", ID, b) == B, "retained read")
            version(local, C, "C")
        with local_pair(binary, pair, root, mirror=True) as local:
            require(inquiry(local, b, ID, route) == retained and inquiry(local, c) == current, "online mismatch")
            require(publish(local, "status", ID) == selected and calls == [("GET", None)], "implicit send")
            with ThreadPoolExecutor(1) as pool:
                sending = pool.submit(publish, local, "send", ID)
                try:
                    require(entered.wait(5), "conditional PUT not admitted")
                    busy = inquiry(local, b, ID, route, status=503)
                    require(b"<Code>SlowDown</Code>" in busy, "inquiry waited behind upstream")
                finally:
                    release.set()
                sent = sending.result()
        traffic = [("GET", None), ("GET", None), ("PUT", "*")]
        if lose:
            require(sent["state"] == "uncertain", "lost success wrongly acknowledged")
            with local_pair(binary, pair, root, mirror=True) as local:
                before = snapshot(root)
                require(inquiry(local, b, ID, route) == dict(retained, delivery="unknown"), "lost reply evidence")
                require(calls == traffic and snapshot(root) == before, "inquiry reconciled or retried")
                time.sleep(max(0, (int(sent["retry_after_ns"]) - time.time_ns()) / 1e9))
                sent = publish(local, "send", ID)
                traffic.append(("GET", None))
        outcome = "matched" if lose else "acknowledged"
        require(sent["state"] == outcome, "wrong M39 outcome")
        with local_pair(binary, pair, root, flags=("--offline",)) as local:
            before = snapshot(root)
            released = expected(b, "unavailable", delivery=outcome, publication=True)
            require(inquiry(local, b, ID, route) == released, "released B evidence")
            require(inquiry(local, c) == current, "C inherited B delivery")
            require(snapshot(root) == before, "receipt lookup changed disk")
            require(publish(local, "status", ID) == sent, "M39 receipt changed")
            version(local, C, "C")
            journal = root / "cache/outbox.json"
            saved = journal.rename(root / "saved-journal")
            try:
                inquiry(local, b, ID, route, status=404)
                require(not journal.exists(), "released receipt recreated from memory")
            finally:
                saved.rename(journal)
        require(calls == traffic, "inquiry contacted origin")
        version(remote, B, "B")


def check_revision_status(binary, root):
    for loss in (False, True):
        case = root / ("loss" if loss else "ack")
        case.mkdir()
        timeline(binary, case, loss)
    print("PASS revision evidence, concurrent save, offline restart, acknowledged and matched delivery")
