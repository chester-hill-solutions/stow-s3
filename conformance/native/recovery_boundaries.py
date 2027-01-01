"""Fence retries across route and metadata changes."""

import tempfile
from pathlib import Path
from threading import Event

from botocore.exceptions import ClientError

from concurrency import loopback_proxy
from native_process import server
from outbox_order import wait_entries
from readback import admin, local_pair
from reconnect import A, B, KEY, TARGET, TOKEN, blocked_same_key, fields, version
from stores import get, require, s3_client


def _case(binary, root, name):
    def origin(directory):
        return server(binary, ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / directory])

    changed = name == "changed-endpoint"
    unavailable = name == "metadata-after-503"
    body = A if name == "metadata-after-lost-reply" else B
    calls, replies = [], []
    done = Event()

    def route(label):
        def permit(method, path, headers):
            calls.append((label, method, path, headers.get_all("If-Match"), headers.get_all("If-None-Match")))
            if unavailable and method == "HEAD" and len(calls) == 2:
                replies.append(503)
                return False
            if method in ("GET", "HEAD"):
                return True
            if unavailable and len(calls) == 1:
                replies.append(503)
                return False
            return calls[-1] == (label, "PUT", "/bucket/" + KEY, [tag], None)
        return permit

    def after(method, path, headers, status):
        if method == "HEAD":
            done.set()
        if method == "PUT":
            replies.append(status)
            if len(calls) == 1:
                return True  # Suppress only the first committed reply.
            done.set()
        return False

    with origin("primary") as (one, _), origin("secondary") as (two, _), \
            s3_client(one) as remote, s3_client(two) as other, \
            loopback_proxy(one["endpoint"], route("one"), refusal=503, drop_reply=after) as (first, _, _), \
            loopback_proxy(two["endpoint"], route("two"), drop_reply=after) as (second, _, _):
        source = dict(one, endpoint=first)
        remote.create_bucket(Bucket="bucket")
        other.create_bucket(Bucket="bucket")
        tag = remote.put_object(**TARGET, **fields(A, "A"))["ETag"]
        require(other.put_object(**TARGET, **fields(A, "A"))["ETag"] == tag, "baseline mismatch")
        with local_pair(binary, source, root) as client:
            version(client, A, "A")
        require(calls == [("one", "GET", "/bucket/" + KEY, None, None)], str(calls))
        calls.clear()

        with local_pair(binary, source, root, mirror=True) as client:
            try:
                client.put_object(**TARGET, **fields(body, "B"))
            except ClientError as error:
                require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 500
                        and "local mutation completed" in str(error), str(error))
            else:
                raise AssertionError("missing local-commit warning")
            pending, = admin(client)["outbox_entries"]
            require(pending["attempts"] == 1 and not pending["terminal"] and pending["version"], str(pending))
        require(replies == [503 if unavailable else 200], str(replies))
        version(remote, A if unavailable else body, "A" if unavailable else "B")
        if not changed:
            competitor = remote.put_object(**TARGET, **fields(A, "other"), IfMatch=tag)
            require(competitor["ETag"] == tag, "competitor changed validator")
            version(remote, A, "other")

        for flags in (("--offline",), ("--allow-live-writes=false",)):
            with local_pair(binary, source, root, mirror=True, flags=flags) as client:
                version(client, body, "B")
                require(admin(client)["outbox_entries"] == [pending], "paused intent changed")
            require(len(calls) == 1, f"retry escaped pause: {calls}")

        flags = ("--admin-token", TOKEN)
        if changed:
            journal = root / "cache/outbox.json"
            original = journal.read_bytes()
            for settings in ({"STOW_ENDPOINT": second}, {"STOW_ENDPOINT": first + "/elsewhere"},
                             {"STOW_UPSTREAM_ADDRESSING": "virtual-hosted"}, {"STOW_REGION": "us-west-2"},
                             {"STOW_ACCESS_KEY_ID": "another-principal"}):
                with local_pair(binary, source, root, mirror=True, settings=settings, flags=flags) as client:
                    view = admin(client, token=TOKEN)
                    require(view["last_upstream_error"] == "destination_mismatch"
                            and view["outbox_entries"] == [pending], str(view))
                    admin(client, "outbox/retry", token=TOKEN, status=500)
                    blocked_same_key(client)
                    version(client, B, "B")
                require(journal.read_bytes() == original and len(calls) == 1, str(calls))

        with local_pair(binary, source, root, mirror=True, flags=flags) as client:
            require(done.wait(8), str(calls))
            version(client, body, "B")
            entries = admin(client, token=TOKEN)["outbox_entries"]
            if changed:
                require(not entries, "matching original target did not reconcile")
            else:
                held, = entries
                require(held["id"] == pending["id"] and held["version"] == pending["version"]
                        and held["terminal"] and held["last_error"] == "recovery_held", str(held))
                admin(client, "outbox/retry", token=TOKEN, status=500)
                blocked_same_key(client)
                require(admin(client, token=TOKEN)["outbox_entries"] == entries, "hold changed")
        path = "/bucket/" + KEY
        heads = [("one", "HEAD", path, None, None)] * (2 if unavailable else 1)
        require(calls == [("one", "PUT", path, [tag], None), *heads], str(calls))
        if unavailable:
            require(replies == [503, 503] and held["attempts"] == 3, str(held))
        version(remote, B if changed else A, "B" if changed else "other")
        version(other, A, "A")
        print(f"PASS {name}: paused sends=0 responses={replies} calls={calls} secondary=A", flush=True)


def _delete_after_503(binary, root, absent):
    """Reconcile absence; refuse to delete a same-validator competitor."""
    calls, responses = [], []

    def record(method, path, headers, status):
        if method != "GET":
            responses.append(status)
        return False

    def permit(method, path, headers):
        if method != "GET":
            calls.append((method, path, headers.get_all("If-Match"), headers.get_all("If-None-Match")))
        return method in ("GET", "HEAD") or (method == "DELETE" and len(calls) > 1)

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit, refusal=503, drop_reply=record) as (url, _, _):
        pair = dict(origin, endpoint=url)
        remote.create_bucket(Bucket="bucket")
        tag = remote.put_object(**TARGET, **fields(A, "A"))["ETag"]
        with local_pair(binary, pair, root) as client:
            version(client, A, "A")
        with local_pair(binary, pair, root, mirror=True) as client:
            try:
                client.delete_object(**TARGET)
            except ClientError as error:
                require("local mutation completed" in str(error), str(error))
            else:
                raise AssertionError("missing DELETE warning")
            pending, = admin(client)["outbox_entries"]
            require(pending["operation"] == "delete" and pending["attempts"] == 1 and not pending["terminal"], str(pending))
            try:
                client.put_object(**TARGET, **fields(B, "blocked"))
            except ClientError as error:
                require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 409, str(error))
            else:
                raise AssertionError("same-key PUT was accepted while DELETE was attempted")
        delete = ("DELETE", "/bucket/" + KEY, [tag], None)
        head = ("HEAD", "/bucket/" + KEY, None, None)
        require(calls == [delete], str(calls))
        if absent:
            remote.delete_object(**TARGET)
        else:
            replacement = remote.put_object(**TARGET, **fields(A, "other"), IfMatch=tag)
            require(replacement["ETag"] == tag, "different validator")
        with local_pair(binary, pair, root, mirror=True, flags=("--offline",)) as client:
            blocked_same_key(client)
        with local_pair(binary, pair, root, mirror=True) as client:
            settled = wait_entries(client, KEY, lambda items: not items or items[0]["terminal"], "DELETE did not reconcile")
        print(f"DELETE after 503 absent={absent} calls={calls} responses={responses}", flush=True)
        if absent:
            require(not settled and calls == [delete, head] and responses == [404], str(calls))
            get(remote, KEY, bucket="bucket", status=404)
        else:
            require(calls == [delete, head] and responses == [200], str((calls, responses)))
            require(len(settled) == 1 and settled[0]["id"] == pending["id"]
                    and settled[0]["terminal"] and settled[0]["last_error"] == "recovery_held", str(settled))
            version(remote, A, "other")


def _delete_conflict(binary, root):
    """The very first conditional DELETE can still receive a deterministic 412."""
    requests = []

    def permit(method, path, headers):
        requests.append((method, path, headers.get_all("If-Match")))
        return method in ("GET", "HEAD")

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit, refusal=412) as (url, _, _):
        pair = dict(origin, endpoint=url)
        remote.create_bucket(Bucket="bucket")
        tag = remote.put_object(**TARGET, **fields(A, "A"))["ETag"]
        with local_pair(binary, pair, root) as client:
            version(client, A, "A")
        remote.put_object(**TARGET, **fields(B, "other"))
        with local_pair(binary, pair, root, mirror=True) as client:
            try:
                client.delete_object(**TARGET)
            except ClientError as error:
                require("local mutation completed" in str(error), str(error))
            else:
                raise AssertionError("missing DELETE warning")
            failed, = admin(client)["outbox_entries"]
            require(failed["terminal"] and failed["attempts"] == 1, str(failed))
        path = "/bucket/" + KEY
        require(requests == [("GET", path, None), ("DELETE", path, [tag]), ("HEAD", path, None)], str(requests))
        version(remote, B, "other")
        print(f"PASS fresh DELETE scripted 412: {requests}")


def check_boundaries(binary, root):
    _delete_conflict(binary, root / "conflict")
    for name in ("metadata-after-lost-reply", "metadata-after-503", "changed-endpoint"):
        _case(binary, root / name, name)
    for absent in (True, False):
        _delete_after_503(binary, root / f"delete-{absent}", absent)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as folder:
        check_boundaries(Path("bin/stow-s3").resolve(strict=True), Path(folder))
