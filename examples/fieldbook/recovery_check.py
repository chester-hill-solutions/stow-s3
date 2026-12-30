"""Recover one known draft across application restarts; no live endpoints."""
import fcntl
import hashlib
import json
import os
import shutil
import subprocess
import time

import sync_check
from retention import files, offline

DRAFT = "/bucket/draft"
GET = ("GET", DRAFT)
PUT = ("PUT", DRAFT)
SHA = hashlib.sha256(b"B").hexdigest()
CONSENT = "--allow-create"


def lost_select(app, root, upstream, endpoint, dest, b):
    upstream.calls.clear()
    with open(os.devnull, "rb") as blocked:
        result = subprocess.run([app, root, endpoint, dest, "select", b], stdout=blocked,
                                stderr=subprocess.PIPE, timeout=15)
    assert result.returncode == 13 and not result.stderr and upstream.calls == [GET], result
    assert DRAFT not in upstream.objects
    # Before editing again, establish the selection by exact operation while B
    # is still current. M40 prefers that verified working body.
    upstream.calls.clear()
    answer = offline(app, root, upstream, endpoint, dest, "publication", b)
    assert answer.returncode == 0 and not answer.stderr and answer.stdout.startswith(b"200||"), answer
    assert json.loads(answer.stdout.split(b"|", 2)[2]) == sync_check.evidence(
        "publication", b, "confirmed", "working", "not_attempted")


def recovery(app, root, upstream, endpoint, dest, c, b, run, mode, sent=None):
    args = app, root, upstream, endpoint, dest, c, b
    intent = ("draft", c, b, sync_check.ID, SHA)
    selected = ("selected", CONSENT)

    def inspect(state, delivery, retained=True):
        sync_check.check(*args, state, delivery, selected="retained" if retained else "unavailable")
        assert run("current") == (c, "C")

    def local(action, *values, expected=None, route=(endpoint, dest)):
        upstream.calls.clear()
        before = upstream.objects.copy()
        result = offline(app, root, upstream, *route, action, *values)
        assert upstream.objects == before
        if expected is None:
            assert result.returncode > 0 and not result.stdout, result
        else:
            assert result.returncode == 0 and result.stdout == expected and not result.stderr, result

    def denied(values=intent, route=(endpoint, dest)):
        local("recover-read", *values, route=route)
        local("recover-send", *values, *selected, route=route)

    def send(state, calls, *, outcome=None, lose=False):
        upstream.calls.clear()
        before = files(root / "data")
        cache = files(root / "cache")
        with open(os.devnull, "rb") as blocked:
            result = subprocess.run([app, root, endpoint, dest, "recover-send", *intent, state, CONSENT],
                                    stdout=blocked if lose else subprocess.PIPE, stderr=subprocess.PIPE, timeout=15)
        assert upstream.calls == calls and not result.stderr, (result, upstream.calls)
        assert files(root / "data") == before
        after = files(root / "cache")
        assert cache.keys() == after.keys()
        for path in cache:
            if path not in (root / "cache", root / "cache/outbox.json"):
                assert cache[path] == after[path], path
        if lose:
            assert result.returncode == 13, result
        else:
            assert result.returncode == int(outcome not in ("acknowledged", "matched")), result
            report = json.loads(result.stdout)
            assert report["state"] == outcome and report["id"] == sync_check.ID
            assert report["working"]["revision"] == c and report["publication"]["revision"] == b
            assert report["destination"] == dest and report["key"] == "draft"
            assert report["publication"]["delivery"] == ("unknown" if outcome == "conflict" else outcome)

    if mode == "identities":
        current, another = sync_check.controls(*args, run)
        denied()  # C has since been saved again with identical bytes.
        denied(("draft", current, another, sync_check.ID, SHA))
        local("recover-read", "draft", current, b, sync_check.ID, SHA, expected=b"B")
        assert DRAFT not in upstream.objects and run("current") == (current, "C")
        print("PASS recovery rejects identical-byte generations for either revision")
        return
    if mode == "lost-select":
        local("recover-read", *intent, expected=b"B")
        for i, wrong in enumerate(("map.bin", "1" * 32, "2" * 32, "3" * 32, "4" * 64)):
            denied((*intent[:i], wrong, *intent[i + 1:]))
        denied(route=(endpoint, "0" * 64))
        other = "http://127.0.0.1:1"
        route = ["stow-s3-v1", other, "us-east-1", "bucket", "path", "origin"]
        denied(route=(other, hashlib.sha256(json.dumps(route, separators=(",", ":")).encode()).hexdigest()))
        for consent in ((), ("selected",), ("selected", "yes"), ("uncertain", CONSENT)):
            local("recover-send", *intent, *consent)
        for folder in ("data", "cache"):
            with (root / folder / ".stow.lock").open("rb") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                denied()
        cache = root / "cache"
        original = cache.rename(root / "original")
        try:
            shutil.copytree(original, cache)
            denied()
        finally:
            shutil.rmtree(cache)
            original.rename(cache)
        journal = cache / "outbox.json"
        saved = journal.read_bytes()
        try:
            journal.write_bytes(saved[:-1])
            denied()
            journal.unlink()
            denied()
        finally:
            journal.write_bytes(saved)
        inspect("selected", "not_attempted")
        assert DRAFT not in upstream.objects
        send("selected", [GET, PUT], outcome="acknowledged")
        inspect("acknowledged", "acknowledged", False)
        denied()
        assert upstream.objects[DRAFT] == b"B"
        print("PASS recovery lost selection reply, exact offline B, refusals and authorized conditional create")
        return
    if mode == "race":
        send("selected", [GET, PUT], outcome="conflict")
        inspect("conflict", "unknown")
        local("recover-read", *intent, expected=b"B")
        local("recover-send", *intent, *selected)
        assert upstream.objects[DRAFT] == b"other"
        print("PASS recovery intervening create won, conditional PUT refused, C and B intact")
        return
    if mode == "lost-send":
        send("selected", [GET, PUT], lose=True)
        inspect("acknowledged", "acknowledged", False)
        denied()
        assert upstream.objects[DRAFT] == b"B"
        print("PASS recovery lost application send reply, recorded acknowledgement, no resend")
        return
    if mode == "conflict":
        local("recover-read", *intent, expected=b"B")
        local("recover-send", *intent, *selected)
        local("recover-send", *intent, "conflict", CONSENT)
        inspect("conflict", "not_attempted")
        assert upstream.objects[DRAFT] == b"other"
        print("PASS recovery conflict preserves local C, selected B and competing object")
        return

    inspect("uncertain", "unknown")
    local("recover-read", *intent, expected=b"B")
    # An obsolete state with consent must not authorize uncertain work.
    local("recover-send", *intent, *selected)
    inspect("uncertain", "unknown")
    local("recover-read", *intent, expected=b"B")
    local("recover-send", *intent, "uncertain")
    inspect("uncertain", "unknown")
    print("PASS uncertain restart: C current, B retained, stale or missing consent, zero origin calls")
    # Fixture only: obey the original receipt deadline before a separate decision.
    delay = int(sent["retry_after_ns"]) - time.time_ns()
    assert delay <= 2_000_000_000
    if delay > 0:
        time.sleep(delay / 1e9)
    if mode == "competing":
        upstream.objects[DRAFT] = b"other"
        send("uncertain", [GET], outcome="conflict")
        inspect("conflict", "unknown")
        local("recover-read", *intent, expected=b"B")
        local("recover-send", *intent, "uncertain", CONSENT)
        assert upstream.objects[DRAFT] == b"other"
        print("PASS recovery competing object after uncertainty, no PUT, original B still verified")
    else:
        send("uncertain", [GET], outcome="matched")
        inspect("matched", "matched", False)
        denied()
        assert upstream.objects[DRAFT] == b"B"
        print("PASS recovery lost upstream PUT reply, explicit match via one GET, no second PUT")
