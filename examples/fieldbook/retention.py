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


def files(root):
    tree = {}
    for path in (root, *root.rglob("*")):
        info = path.lstat()
        data = os.readlink(path) if path.is_symlink() else path.read_bytes() if path.is_file() else None
        tree[path] = info.st_ino, info.st_mode, info.st_mtime_ns, data
    return tree


def offline(app, root, upstream, endpoint, dest, *args, profile=()):
    before = files(root)
    result = subprocess.run([app, *profile, root, endpoint, dest, *args],
                            capture_output=True, timeout=15)
    assert not upstream.calls and files(root) == before, (args, upstream.calls)
    return result


def catalog(app, root, upstream, endpoint, dest, source, key, expected=None, *, code=None, profile=()):
    result = offline(app, root, upstream, endpoint, dest, "catalog", source, key, profile=profile)
    if expected is None:
        assert result.returncode > 0 and not result.stdout, result
        if code is not None:
            assert result.returncode == code, result
    else:
        assert result.returncode == 0 and not result.stderr, result
        assert result.stdout == f"{source}|{expected}\n".encode(), result


def check(app, root, upstream, endpoint, dest, run, b, c, mode="keep"):
    from budget import profiles, check_budget
    profile = profiles.get(mode, ())
    kept = root / "kept"
    journal = root / "cache/outbox.json"
    snapshot = root / "data/state.json"
    before = journal.read_bytes(), snapshot.read_bytes()
    first, second, other = ("1" * 32, "2" * 32, "3" * 32)
    key = "map.bin"

    def invoke(*args, error=None, lose=False, using=profile, code=1, route=(endpoint, dest)):
        live = files(root / "data"), files(root / "cache")
        if args[0].startswith("keep-"):
            args = (*route, *args)
        with open(os.devnull, "rb") as blocked:
            result = subprocess.run([app, *using, root, *args], stdout=blocked if lose else subprocess.PIPE,
                                    stderr=subprocess.PIPE, timeout=15)
        assert not upstream.calls and live == (files(root / "data"), files(root / "cache")), args
        if lose:
            assert result.returncode == 13, result
        elif error:
            assert result.returncode == code and not result.stdout, result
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

    def read(source, selected=key, expected=None, **options):
        catalog(app, root, upstream, endpoint, dest, source, selected, expected, profile=profile, **options)

    both = ("verified", "verified")
    blocked = ("unchecked", "unchecked")

    def check_set(*sources, outcomes=both, route=(endpoint, dest), code=None, using=profile):
        result = offline(app, root, upstream, *route, "readiness", *sources, profile=using)
        selected = [s if s in ("cache", "retained") else "invalid" for s in sources]
        selected.extend(["missing"] * (2 - len(selected)))
        items = [{"key": name, "source": source, "outcome": outcome}
                 for name, source, outcome in zip((key, "legend.bin"), selected, outcomes)]
        assert result.returncode == (int(outcomes != both) if code is None else code), result
        assert not result.stderr and result.stdout.count(b"\n") == 1 and result.stdout.endswith(b"\n"), result
        assert json.loads(result.stdout) == {"ready": outcomes == both, "items": items}, result

    other_endpoint = "http://127.0.0.1:1"
    route = ["stow-s3-v1", other_endpoint, "us-east-1", "bucket", "path", "origin"]
    other_dest = hashlib.sha256(json.dumps(route, separators=(",", ":")).encode()).hexdigest()
    if profile:
        return check_budget(mode, root, invoke, read, check_set, unchanged, run, files, (other_endpoint, other_dest))

    check_set("cache", "cache")
    for invalid in ((), ("cache",), ("auto", "cache"), ("cache", "map.bin"), ("cache", "cache", "extra")):
        check_set(*invalid, outcomes=blocked, code=2)
    check_set("retained", "cache", outcomes=blocked, code=6)
    read("cache", expected="map")
    read("cache", "legend.bin", "legend")
    read("retained")
    read("auto", code=2)
    read("cache", "notes.bin", code=2)
    check_set("cache", "cache", route=(endpoint, "0" * 64), outcomes=blocked, code=2)
    check_set("cache", "cache", route=(other_endpoint, other_dest), outcomes=blocked, code=8)
    for invalid_endpoint in ("http://invalid", "inspect"):
        check_set("cache", "cache", route=(invalid_endpoint, dest), outcomes=blocked, code=2)
    print("PASS readiness: all cache, missing or invalid selections and wrong routes")
    for source in ("cache", "retained"):
        catalog(app, root, upstream, endpoint, "0" * 64, source, key, code=2)
        catalog(app, root, upstream, other_endpoint, other_dest, source, key, code=8)
    print("PASS signed catalog GET before retention; unknown source, key and route refused")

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
    invoke("inspect", using=profiles["pair"], error="WrongProfile")
    invoke("keep-map", first, using=profiles["pair"], error="WrongProfile")
    invoke("keep-map", first, lose=True)
    invoke("keep-legend", other, using=profiles["pair"], error="WrongProfile")
    old = invoke("resolve", key, first)
    assert len(old) == 32 and old == invoke("keep-map", first)
    original = inspect()
    assert original["version_id"] == old
    read("retained", expected="map")
    read("retained", "legend.bin")
    check_set("retained", "cache")
    check_set("cache", "retained", outcomes=("verified", "unverified"))
    check_set("retained", "retained", outcomes=("verified", "unverified"))
    for folder, code in (("data", 3), ("cache", 4), ("kept", 1)):
        with (root / folder / ".stow.lock").open("rb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            check_set("retained", "cache", outcomes=blocked, code=6 if folder == "kept" else code)
            if folder == "kept":
                check_set("cache", "cache")
            read("retained", code=code)
            read("cache", expected="map" if folder == "kept" else None, code=code)

    # A valid private copy cannot turn damaged cache bytes into a successful GET.
    body_name = hashlib.sha256(b"bucket|map.bin").hexdigest()
    cached = root / "cache/bodies" / body_name
    saved = cached.rename(root / "saved")
    try:
        cached.write_bytes(b"bad")
        check_set("cache", "cache", outcomes=("http_500", "verified"))
        check_set("retained", "cache")
        read("cache", code=1)
    finally:
        saved.replace(cached)
    read("cache", expected="map")

    # Corrupt only the second item's edition, leaving its checksum valid.
    cache_state = root / "cache/state.json"
    saved_state = cache_state.read_bytes()
    try:
        damaged = json.loads(saved_state)
        legend, = [obj["meta"] for obj in damaged["buckets"][0]["objects"] if obj["meta"]["key"] == "legend.bin"]
        legend["metadata"][0]["value"] = "atlas-2"
        cache_state.write_text(json.dumps(damaged, separators=(",", ":")))
        check_set("cache", "cache", outcomes=("verified", "unverified"))
    finally:
        cache_state.write_bytes(saved_state)

    # Exercise the ordinary outbox refusal, independently of the pending publication.
    try:
        journal.write_text(json.dumps({"entries": [{"id": "outbox-1", "operation": "delete",
                                                    "bucket": "bucket", "key": key}]}))
        for source in ("cache", "retained"):
            read(source, code=8)
            check_set(source, "cache", outcomes=blocked, code=8)
        journal.write_bytes(b"damaged")
        for source in ("cache", "retained"):
            read(source, code=7)
            check_set(source, "cache", outcomes=blocked, code=7)
    finally:
        journal.write_bytes(before[0])

    # A catalog read must not bind a legacy snapshot, create a lock, or
    # initialize missing evidence, even with verified retained bytes available.
    try:
        legacy = json.loads(before[1])
        legacy["store_id"] = ""
        snapshot.write_text(json.dumps(legacy, separators=(",", ":")))
        read("cache")
        read("retained")
    finally:
        snapshot.write_bytes(before[1])
    for path in (journal, root / "cache/outbox.json.lock", root / "cache/state.json"):
        saved = path.rename(root / "missing")
        try:
            read("cache")
            read("retained")
            if path == journal:
                check_set("retained", "cache", outcomes=("unobserved", "unobserved"))
            else:
                check_set("retained", "cache", outcomes=blocked, code=5 if path.name == "state.json" else 7)
        finally:
            saved.rename(path)

    # Give the working store a valid local override under the catalog key.
    local = json.loads(before[1])
    local["buckets"][0]["objects"][0]["meta"]["key"] = key
    bodies = root / "data/bodies"
    draft = bodies / hashlib.sha256(b"bucket|draft").hexdigest()
    override = draft.rename(bodies / body_name)
    try:
        snapshot.write_text(json.dumps(local, separators=(",", ":")))
        assert run("read-map") == (c, "C")
        for source in ("cache", "retained"):
            read(source, code=5)
            check_set(source, "cache", outcomes=("local_override", "verified"))
    finally:
        override.rename(draft)
        snapshot.write_bytes(before[1])
    print("PASS catalog contention, pending delete, damaged journal and local override refusal")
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
    legend_version = invoke("keep-legend", "4" * 32)
    check_set("cache", "retained")
    assert invoke("release", "legend.bin", legend_version) == "released"
    new = invoke("keep-map", second)
    assert new != old and inspect()["etag"] == original["etag"]
    invoke("release", key, old, error="Stale")
    invoke("read", key, old, error="Stale")
    read("retained", expected="map")
    invoke("resolve", key, first, error="Stale")
    check_set("retained", "cache")
    assert invoke("read", key, new) == "map"
    unchanged()
    print("PASS guarded keep, full refusal, ownership, lost replies and same-byte stale release")

    assert run("read-legend")[1] == "legend"
    assert run("pressure")[1] == "legend"
    assert "<Code>NoSuchKey</Code>" in run("read-map", code=404)[1]
    check_set("cache", "cache", outcomes=("http_404", "verified"))
    check_set("retained", "cache")
    check_set("cache", "cache", outcomes=("http_404", "verified"))
    print("PASS readiness: partial after eviction, mixed after restart, no refill")
    read("cache", code=1)
    read("retained", expected="map")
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

    path = kept / "bodies" / body_name
    saved = path.rename(root / "saved")
    try:
        for damage in ("missing", "substituted"):
            if damage == "substituted":
                path.write_bytes(b"bad")
            read("retained", code=1)
            check_set("retained", "cache", outcomes=blocked, code=6)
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
        read("retained", code=1)
        check_set("retained", "cache", outcomes=("unverified", "verified"))
        invoke("inspect", error="*")
        invoke("release", key, new, error="*")
    finally:
        original_state.replace(state)
    assert invoke("release", key, new) == "released"
    assert invoke("inspect") == "empty"
    run("read-map", code=404)
    read("retained", code=1)
    read("cache", code=1)
    check_set("retained", "cache", outcomes=("unverified", "verified"))
    last = invoke("keep-legend", other)
    check_set("cache", "retained", outcomes=("http_404", "verified"))
    read("retained", "legend.bin", "legend")
    read("retained", code=1)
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
    catalog(app, root, upstream, endpoint, dest, "cache", "map.bin")
    if upstream.fault != "checksum":
        result = offline(app, root, upstream, endpoint, dest, "readiness", "cache", "cache")
        assert result.returncode == 1 and json.loads(result.stdout) == {
            "ready": False, "items": [
                {"key": "map.bin", "source": "cache", "outcome": "unverified"},
                {"key": "legend.bin", "source": "cache", "outcome": "unobserved"},
            ]}, result
    result = subprocess.run([app, root, endpoint, dest, "keep-map", "a"*32], capture_output=True, timeout=15)
    assert result.returncode == 1 and not result.stdout and not upstream.calls, result
    empty = subprocess.check_output([app, root, "inspect"], timeout=15)
    assert empty == b"empty\n" and not upstream.calls
    assert result.stderr.strip() == (b"Full" if upstream.fault == "oversized" else b"Unverified")
    print("PASS rejected source", upstream.fault, result.stderr.decode().strip())
