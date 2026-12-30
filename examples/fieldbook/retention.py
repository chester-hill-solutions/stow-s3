"""Check the private retention store across independent Fieldbook invocations."""
import base64
import fcntl
import hashlib
import json
import os
import subprocess


def headers(handler, data):
    fault = handler.server.fault
    handler.send_header("Content-Type", "text/plain" if fault == "type" else "application/octet-stream")
    handler.send_header("x-amz-meta-edition", "other" if fault == "metadata" else "atlas-1")
    if fault != "missing":
        digest = hashlib.sha256(b"bad" if fault == "checksum" else data).digest()
        handler.send_header("x-amz-checksum-sha256", base64.b64encode(digest).decode())


def check(app, root, upstream, endpoint, dest, run, b, c):
    kept = root / "kept"
    journal = root / "cache/outbox.json"
    snapshot = root / "data/state.json"
    before = journal.read_bytes(), snapshot.read_bytes()
    first, second, other = ("1" * 32, "2" * 32, "3" * 32)
    key = "map.bin"

    def invoke(*args, error=None, lose=False):
        if args[0].startswith("keep-"):
            args = (endpoint, dest, *args)
        with open(os.devnull, "rb") as blocked:
            result = subprocess.run([app, root, *args], stdout=blocked if lose else subprocess.PIPE,
                                    stderr=subprocess.PIPE, timeout=15)
        assert not upstream.calls and before == (journal.read_bytes(), snapshot.read_bytes()), args
        if lose:
            assert result.returncode == 13, result
        elif error:
            assert result.returncode == 1 and not result.stdout, result
            assert error == "*" or result.stderr.decode().strip() == error, result
        else:
            assert result.returncode == 0 and not result.stderr, result
            return result.stdout.decode().strip()

    def inspect():
        info = json.loads(invoke("inspect"))
        assert info["bucket"] == "bucket" and info["key"] == key and info["size"] == 3
        assert info["content_type"] == "application/octet-stream"
        assert info["metadata"] == [{"key": "edition", "value": "atlas-1"}]
        assert info["checksum_algorithm"] == "SHA256"
        assert info["checksum_value"] == base64.b64encode(hashlib.sha256(b"map").digest()).decode()
        return info

    def unchanged():
        assert run("current") == (c, "C")
        evidence = json.loads(run("publication", b)[1])
        assert evidence["commit"] == "confirmed" and evidence["revision"] == b
        assert evidence["readability"] == "retained" and evidence["delivery"] == "not_attempted"
        assert evidence["sha256"] == hashlib.sha256(b"B").hexdigest()
        assert before == (journal.read_bytes(), snapshot.read_bytes())

    invoke("inspect", error="PrivateDirectoryRequired")
    assert not kept.exists()
    kept.mkdir(mode=0o700)
    invoke("inspect", error="MissingState")
    assert not (kept / "state.json").exists()
    kept.chmod(0o755)
    invoke("init", error="PrivateDirectoryRequired")
    kept.chmod(0o700)
    assert invoke("init") == "ready"
    assert invoke("inspect") == "empty"
    invoke("keep-map", first, lose=True)
    old = invoke("resolve", key, first)
    assert len(old) == 32 and old == invoke("keep-map", first)
    original = inspect()
    assert original["version_id"] == old
    invoke("keep-map", second, error="SaveConflict")
    invoke("keep-legend", first, error="SaveRequestConflict")
    invoke("keep-legend", other, error="Full")
    invoke("resolve", key, other, error="SaveRequestNotFound")
    assert inspect() == original and invoke("read", key, old) == "map"
    with (kept / ".stow.lock").open("rb") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        invoke("release", key, old, error="Busy")
        invoke("inspect", error="Busy")
    assert inspect() == original
    invoke("init", error="AlreadyInitialized")
    invoke("release", key, old, lose=True)
    assert invoke("inspect") == "empty"
    invoke("keep-map", first, error="ObjectNotFound")
    assert invoke("inspect") == "empty"
    new = invoke("keep-map", second)
    assert new != old and inspect()["etag"] == original["etag"]
    invoke("release", key, old, error="Stale")
    invoke("read", key, old, error="Stale")
    invoke("resolve", key, first, error="Stale")
    assert invoke("read", key, new) == "map"
    unchanged()
    print("PASS guarded keep, full refusal, ownership, lost replies and same-byte stale release")

    assert run("read-legend")[1] == "legend"
    assert run("pressure")[1] == "legend"
    run("read-map", code=404)
    assert invoke("read", key, new) == "map"
    # Recovery and inspection need neither live directory lock.
    with (root / "data/.stow.lock").open("rb") as data, (root / "cache/.stow.lock").open("rb") as cache:
        for owner in (data, cache):
            fcntl.flock(owner, fcntl.LOCK_EX | fcntl.LOCK_NB)
        assert invoke("read", key, new) == "map"
        assert invoke("resolve", key, second) == new and inspect()["version_id"] == new
    invoke("keep-map", other, error="Unverified")
    invoke("keep-legend", other, error="Full")
    assert inspect()["version_id"] == new
    unchanged()
    print("PASS cached map evicted; verified private map survives offline")

    path = kept / "bodies" / hashlib.sha256(b"bucket|map.bin").hexdigest()
    saved = path.rename(root / "saved")
    try:
        for damage in ("missing", "substituted"):
            if damage == "substituted":
                path.write_bytes(b"bad")
            invoke("inspect", error="*")
            invoke("read", key, new, error="*")
            invoke("resolve", key, second, error="*")
            invoke("release", key, new, error="*")
            if damage == "missing":
                assert not path.exists()
            else:
                assert path.read_bytes() == b"bad"
    finally:
        saved.replace(path)
    assert invoke("read", key, new) == "map"
    state = kept / "state.json"
    original_state = state.rename(root / "stopped-state")
    try:
        invoke("inspect", error="MissingState")
        invoke("release", key, new, error="MissingState")
        assert not state.exists()
        state.write_bytes(original_state.read_bytes().replace(b"atlas-1", b"atlas-2"))
        invoke("inspect", error="*")
        invoke("release", key, new, error="*")
    finally:
        original_state.replace(state)
    assert invoke("release", key, new) == "released"
    assert invoke("inspect") == "empty"
    run("read-map", code=404)
    last = invoke("keep-legend", other)
    assert invoke("read", "legend.bin", last) == "legend"
    assert invoke("release", "legend.bin", last) == "released"
    unchanged()
    assert "/bucket/draft" not in upstream.objects
    print("PASS damaged copy refused; release frees one slot; C and pending B unchanged")


def reject(app, root, upstream, endpoint, dest, run):
    (root / "kept").mkdir(mode=0o700, parents=True)
    subprocess.run([app, root, "init"], check=True, stdout=subprocess.PIPE, timeout=15)
    _, body = run("fill-map", calls=[("GET", "/bucket/map.bin")], code=500 if upstream.fault == "checksum" else 200)
    if upstream.fault == "checksum":
        assert "checksum mismatch" in body
    upstream.calls.clear()
    result = subprocess.run([app, root, endpoint, dest, "keep-map", "a"*32], capture_output=True, timeout=15)
    assert result.returncode == 1 and not result.stdout and not upstream.calls, result
    empty = subprocess.check_output([app, root, "inspect"], timeout=15)
    assert empty == b"empty\n" and not upstream.calls
    assert result.stderr.strip() == (b"Full" if upstream.fault == "oversized" else b"Unverified")
    print("PASS rejected source", upstream.fault, result.stderr.decode().strip())
