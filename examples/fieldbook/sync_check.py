"""Signed inquiries across separate Fieldbook processes, with no permitted writes."""
import fcntl
import hashlib
import json
import shutil
import time

from retention import offline

ID = "0123456789abcdef0123456789abcdef"


def evidence(scope, revision, commit="unknown", readability="unknown", delivery="unknown"):
    body = (b"C" if scope == "working" else b"B") if readability in ("working", "retained") else None
    return dict(scope=scope, revision=revision, commit=commit, readability=readability,
                delivery=delivery, sha256=hashlib.sha256(body).hexdigest() if body else "")


def check(app, root, upstream, endpoint, dest, c, b, state, delivery, *, code=0, op=ID,
          working="working", selected="retained", key="draft"):
    upstream.calls.clear()
    before = upstream.objects.copy()
    result = offline(app, root, upstream, endpoint, dest, "sync", key, c, b, op)
    assert upstream.objects == before
    assert result.returncode == code and not result.stderr, result
    assert len(result.stdout) < 1024 and result.stdout.count(b"\n") == 1, result
    if code == 2:
        c = b = op = dest = ""
    if code > 1:
        working = selected = "unknown"
    expected = dict(bucket="bucket", key="draft", destination=dest, id=op, state=state,
                    working=evidence("working", c, "confirmed" if working == "working" else "unknown", working),
                    publication=evidence("publication", b, "confirmed" if selected != "unknown" else "unknown",
                                         selected, delivery))
    assert json.loads(result.stdout) == expected, (result, expected)


def controls(app, root, upstream, endpoint, dest, c, b, run):
    def missing(current=c, selected=b, *, route=(endpoint, dest), **opts):
        check(app, root, upstream, *route, current, selected, "unknown", "unknown",
              selected="unknown", **opts)

    missing(op="f" * 32, code=1)
    missing(selected="a" * 32, code=1)
    missing(current=b, selected=c, code=1, working="unavailable")
    missing(current=b, code=2)
    missing(key="map.bin", code=2)
    missing(op="x" * 32, code=2)
    missing(current="a" * 4096, code=2)
    missing(route=(endpoint, "0" * 64), code=2)
    other = "http://127.0.0.1:1"
    route = ["stow-s3-v1", other, "us-east-1", "bucket", "path", "origin"]
    digest = hashlib.sha256(json.dumps(route, separators=(",", ":")).encode()).hexdigest()
    missing(route=(other, digest), code=8)
    for folder, code in (("data", 3), ("cache", 4)):
        with (root / folder / ".stow.lock").open("rb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            missing(code=code)
    journal = root / "cache/outbox.json"
    saved = journal.read_bytes()
    try:
        journal.unlink()
        missing(code=1)
        journal.write_bytes(b"invalid")
        missing(code=7)
        journal.write_text(json.dumps({"entries": [{"id": "outbox-1", "operation": "delete",
                                                    "bucket": "bucket", "key": "draft"}]}))
        missing(code=8)
    finally:
        journal.write_bytes(saved)
    body = root / "data/bodies" / hashlib.sha256(b"bucket|draft").hexdigest()
    original_body = body.rename(root / "original_body")
    try:
        body.write_bytes(b"X")
        missing(code=5)
    finally:
        original_body.replace(body)
    # A copied cache with byte-identical receipts is a different filesystem pair.
    cache = root / "cache"
    original = cache.rename(root / "original")
    try:
        shutil.copytree(original, cache)
        missing(code=1)
    finally:
        shutil.rmtree(cache)
        original.rename(cache)
    # Re-saving identical C invalidates only the old working-generation inquiry.
    new, _ = run("save-C")
    assert new != c
    check(app, root, upstream, endpoint, dest, c, b, "selected", "not_attempted",
          code=1, working="unavailable")
    check(app, root, upstream, endpoint, dest, new, b, "selected", "not_attempted")
    # Re-saving B creates another generation, never another receipt for this ID.
    another, _ = run("save-B")
    assert another != b
    current, _ = run("save-C")
    missing(current, another, code=1)
    check(app, root, upstream, endpoint, dest, current, b, "selected", "not_attempted")
    print("PASS sync exact identity, same-byte generations, locks, route, journal, pair and ordinary outbox")


def after_send(app, root, upstream, endpoint, dest, c, b, sent, run):
    args = app, root, upstream, endpoint, dest, c, b
    state = sent["state"]
    effect = {"uncertain": "unknown", "conflict": "not_attempted", "acknowledged": "acknowledged"}[state]
    check(*args, state, effect, selected="unavailable" if state == "acknowledged" else "retained")
    print("PASS sync", state, effect)
    if state == "uncertain":
        # Explicit online fixture preparation, after the recorded retry delay.
        delay = int(sent["retry_after_ns"]) - time.time_ns()
        assert delay <= 2_000_000_000
        if delay > 0:
            time.sleep(delay / 1e9)
        reply = json.loads(run("send", calls=[("GET", "/bucket/draft")])[1])
        assert reply["state"] == "matched" and reply["revision"] == b
        check(*args, "matched", "matched", selected="unavailable")
        print("PASS sync matched after separately authorized observation, no second PUT")
