"""Each operation below is a new Fieldbook process on the same dedicated Stores."""
import fcntl
import hashlib
import json

profiles = {
    "pair": ("--keep-budget", "2", "9"),
    "reverse": ("--keep-budget", "2", "9"),
    "bytes-short": ("--keep-budget", "2", "8"),
    "count-short": ("--keep-budget", "1", "9"),
}


def check_budget(mode, root, invoke, read, check_set, unchanged, run, files, other_route):
    _, count, limit = profiles[mode]
    bucket = f"fieldbook-{count}-{limit}"
    private = root / "kept"
    private.mkdir(mode=0o700)
    first, second = ("legend", "map") if mode in ("reverse", "count-short") else ("map", "legend")
    a, b, replacement = "5" * 32, "6" * 32, "7" * 32
    one, two = first + ".bin", second + ".bin"
    partial = ("verified", "unverified") if first == "map" else ("unverified", "verified")
    blocked = ("unchecked", "unchecked")

    def inventory(*keys):
        entries = json.loads(invoke("inspect"))
        assert [entry["key"] for entry in entries] == sorted(keys)
        assert len(entries) <= int(count) and sum(e["size"] for e in entries) <= int(limit)
        for entry in entries:
            assert entry["bucket"] == bucket and entry["size"] == len(entry["key"].removesuffix(".bin"))
            assert entry["metadata"] == [{"key": "edition", "value": "atlas-1"}]
        return {entry["key"]: entry["version_id"] for entry in entries}

    def refused(*args, **options):
        before = files(root)
        invoke(*args, **options)
        assert files(root) == before, args

    for bounds in (("0", "9"), ("2", "0"), ("3", "9"), ("2", "10"), ("02", "9"), ("x", "9")):
        refused("init", using=("--keep-budget", *bounds), code=2, error="*")
    assert invoke("init") == "ready"
    assert inventory() == {}
    refused("init", using=(), error="AlreadyInitialized")
    refused("inspect", using=(), error="WrongProfile")
    refused("keep-" + first, a, using=(), error="WrongProfile")
    check_set("retained", "retained", using=(), outcomes=blocked, code=6)
    invoke("keep-" + first, a, lose=True)
    # Stop after the first process. A missing reply does not authorize a second save.
    check_set("retained", "retained", outcomes=partial)
    old = invoke("resolve", one, a)
    assert len(old) == 32 and inventory(one) == {one: old}
    assert invoke("keep-" + first, a) == old
    refused("keep-" + second, a, error="SaveRequestConflict")
    refused("release", one, old, using=(), error="WrongProfile")
    if mode.endswith("-short"):
        refused("keep-" + second, b, error="Full")
        refused("keep-" + second, b, using=profiles["pair"], error="WrongProfile")
        refused("resolve", two, b, error="SaveRequestNotFound")
        assert inventory(one) == {one: old} and invoke("resolve", one, a) == old
        assert invoke("read", one, old) == first
        check_set("retained", "retained", outcomes=partial)
        unchanged()
        print("PASS", mode, "Full preserves the first object and receipt")
        return

    other = invoke("keep-" + second, b)
    assert inventory(one, two) == {one: old, two: other}
    check_set("retained", "retained")
    if mode == "pair":
        refusal_controls(root, first, a, refused, check_set, other_route)
    assert invoke("release", one, old) == "released"
    assert inventory(two) == {two: other} and invoke("resolve", two, b) == other
    check_set("retained", "retained", outcomes=partial[::-1])
    refused("keep-" + first, a, error="ObjectNotFound")
    new = invoke("keep-" + first, replacement)
    assert new != old and inventory(one, two) == {one: new, two: other}
    refused("release", one, old, error="Stale")
    refused("read", one, old, error="Stale")
    refused("resolve", one, a, error="Stale")

    # The first fixture filled is evicted on reopen with a one-object cache.
    cache = ("http_404", "verified") if first == "map" else ("verified", "http_404")
    run("pressure", code=404 if first == "legend" else 200)
    check_set("cache", "cache", outcomes=cache)
    check_set("retained", "retained")
    refused("keep-" + first, "8" * 32, error="Unverified")
    for key, version, request in ((one, new, replacement), (two, other, b)):
        text = key.removesuffix(".bin")
        read("retained", key, text)
        assert invoke("resolve", key, request) == version
        assert invoke("read", key, version) == text
    check_set("cache", "cache", outcomes=cache)
    if mode == "pair":
        state = private / "state.json"
        original = state.read_bytes()
        try:
            damaged = json.loads(original)
            objects = damaged["buckets"][0]["objects"]
            target, = [obj["meta"] for obj in objects if obj["meta"]["key"] == two]
            target["metadata"][0]["value"] = "atlas-2"
            state.write_text(json.dumps(damaged, separators=(",", ":")))
            check_set("retained", "retained", outcomes=partial)
            refused("inspect", error="Unverified")
            refused("release", one, new, error="Unverified")
            refused("read", two, other, error="Unverified")
        finally:
            state.write_bytes(original)
    assert invoke("release", one, new) == "released"
    assert inventory(two) == {two: other}
    check_set("retained", "retained", outcomes=partial[::-1])
    assert invoke("read", two, other) == second
    assert invoke("release", two, other) == "released"
    assert inventory() == {}
    refused("inspect", using=(), error="WrongProfile")
    unchanged()
    print("PASS", first, "then", second, "lost reply, partial restart, exact release, stale refusal and eviction")


def refusal_controls(root, first, request, refused, check_set, other_route):
    capture = ("keep-" + first, request)
    for directory, code in (("data", 3), ("cache", 4), ("kept", 1)):
        with (root / directory / ".stow.lock").open("rb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            refused(*capture, error="*", code=code)
            check_set("retained", "retained", outcomes=("unchecked", "unchecked"),
                      code=6 if directory == "kept" else code)
    refused(*capture, route=other_route, error="*", code=8)
    blocked = ("unchecked", "unchecked")
    check_set("retained", "retained", route=other_route, outcomes=blocked, code=8)
    journal = root / "cache/outbox.json"
    saved = journal.read_bytes()
    try:
        journal.write_text(json.dumps({"entries": [{"id": "outbox-1", "operation": "delete",
                                                     "bucket": "bucket", "key": "map.bin"}]}))
        refused(*capture, error="*", code=8)
        check_set("retained", "retained", outcomes=blocked, code=8)
        journal.write_bytes(b"invalid")
        refused(*capture, error="*", code=7)
        check_set("retained", "retained", outcomes=blocked, code=7)
    finally:
        journal.write_bytes(saved)
    state = root / "data/state.json"
    saved = state.read_bytes()
    local = json.loads(saved)
    local["buckets"][0]["objects"][0]["meta"]["key"] = "map.bin"
    bodies = root / "data/bodies"
    draft = bodies / hashlib.sha256(b"bucket|draft").hexdigest()
    override = draft.rename(bodies / hashlib.sha256(b"bucket|map.bin").hexdigest())
    try:
        state.write_text(json.dumps(local, separators=(",", ":")))
        refused(*capture, error="*", code=5)
        check_set("retained", "retained", outcomes=("local_override", "verified"))
    finally:
        override.rename(draft)
        state.write_bytes(saved)
    print("PASS budgeted capture refuses contention, route mismatch, pending delete, damaged journal and local override")
