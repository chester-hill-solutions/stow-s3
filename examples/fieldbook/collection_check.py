"""Independent catalog inputs and synthetic loopback responses for Fieldbook."""
import base64
import copy
import fcntl
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess

from retention import files, offline
from sync_check import check as sync_check

SEED = Path(__file__).resolve().parents[1] / "cookbook" / "seed"
RECIPES = ("buttermilk-pancakes.md", "chocolate-chip-cookies.md", "weeknight-tomato-pasta.md")
MODES = ("collection", "one-byte-short", "one-slot-short")


def digest(data):
    return base64.b64encode(hashlib.sha256(data).digest()).decode()


def compact(value):
    return json.dumps(value, separators=(",", ":"))


def headers(handler, data):
    kind, metadata = handler.server.attributes[handler.path]
    handler.send_header("Content-Type", kind)
    for name, value in reversed(list(metadata.items())):
        handler.send_header("x-amz-meta-" + name, value)
    handler.send_header("x-amz-checksum-sha256", digest(data))


def check(app, fill, root, upstream, endpoint, dest, c, b, run, mode):
    bodies = {name: (SEED / name).read_bytes() for name in RECIPES}
    bodies["field-" + os.urandom(5).hex() + ".dat"] = bytes(range(256))
    names = list(bodies)
    attrs = [("text/markdown", {"edition": "current", "section": "Home Cooking"}),
             ("text/markdown", {}), ("text/markdown", {"category": "dinner"}),
             ("application/x-field-data", {"custom-id": os.urandom(6).hex(), "zone": "North"})]
    entries = [dict(key=name, size=len(data), content_type=kind,
                    metadata=[dict(key=k, value=v) for k, v in meta.items()],
                    sha256=digest(data), source="cache")
               for (name, data), (kind, meta) in zip(bodies.items(), attrs)]
    total = sum(map(len, bodies.values()))
    catalog = dict(count=len(names) - int(mode == "one-slot-short"),
                   bytes=total - int(mode == "one-byte-short"), items=entries)
    retained = dict(catalog, items=[dict(e, source="retained") for e in entries])
    ids = [f"{200 + i:032x}" for i in range(len(names))]
    path = root / "kept"
    path.mkdir(mode=0o700)
    data = files(root / "data")
    journal = root / "cache/outbox.json"

    def call(doc, action, *args, code=0, change=False, lose=False, route=(endpoint, dest)):
        prefix = ("--collection", doc if isinstance(doc, str) else compact(doc))
        upstream.calls.clear()
        if change:
            before = files(root / "cache")
            with open(os.devnull, "rb") as blocked:
                result = subprocess.run([app, *prefix, root, *route, action, *args],
                                        stdout=blocked if lose else subprocess.PIPE,
                                        stderr=subprocess.PIPE, timeout=15)
            assert not upstream.calls and before == files(root / "cache")
        else:
            result = offline(app, root, upstream, *route, action, *args, profile=prefix)
        assert result.returncode == code, (action, args, result.returncode, result.stdout, result.stderr)
        if code and action != "readiness":
            assert not result.stdout
        return result

    def ready(doc, outcomes=None, *, code=None, route=(endpoint, dest)):
        if outcomes is None:
            outcomes = ["verified"] * len(doc["items"])
        complete = all(v == "verified" for v in outcomes)
        result = call(doc, "readiness", code=int(not complete) if code is None else code, route=route)
        assert result.stdout.count(b"\n") == 1 and not result.stderr, result
        assert json.loads(result.stdout) == dict(ready=complete, items=[
            dict(key=e["key"], source=e["source"], outcome=v)
            for e, v in zip(doc["items"], outcomes, strict=True)]), result

    if mode == "collection":
        invalid_inputs(call, catalog)
        call(catalog, "fixture-fill", names[0], code=2)
        ready(catalog, ["unobserved"] * len(names))
        url = "/bucket/" + names[0]
        upstream.attributes[url] = attrs[0]
        upstream.objects[url] = bodies[names[0]] + b"!"
        before = files(root / "cache")
        oversized = subprocess.run([fill, "--collection", compact(catalog), root, endpoint, dest,
                                    "fixture-fill", names[0]], capture_output=True, timeout=15)
        assert oversized.returncode == 1 and upstream.calls == [("GET", url)], oversized
        assert before == files(root / "cache")
        ready(catalog, ["unobserved"] * len(names))
        print("PASS oversized cold response refused before cache admission")
    for entry, attr in zip(entries, attrs):
        key = entry["key"]
        url = "/bucket/" + key
        upstream.objects[url] = bodies[key]
        upstream.attributes[url] = attr
        upstream.calls.clear()
        result = subprocess.run([fill, "--collection", compact(catalog), root, endpoint, dest,
                                 "fixture-fill", key], capture_output=True, timeout=15)
        assert result.returncode == 0 and upstream.calls == [("GET", url)], (result, upstream.calls)
    assert files(root / "data") == data
    saved = journal.read_bytes()
    ready(catalog)
    assert offline(app, root, upstream, endpoint, dest, "current").returncode == 7
    call(catalog, "init", change=True, lose=True, code=13)
    call(catalog, "init", code=1)
    assert json.loads(call(catalog, "inspect").stdout) == []
    for profile in ([], ["--keep-budget", "2", "9"]):
        before = files(root)
        legacy = subprocess.run([app, *profile, root, "inspect"], capture_output=True, timeout=15)
        assert legacy.returncode == 1 and legacy.stderr.strip() == b"WrongProfile"
        assert not legacy.stdout and not upstream.calls and files(root) == before
    versions = {}
    for i, key in enumerate(names):
        if mode != "collection" and i == len(names) - 1:
            assert call(catalog, "capture", key, ids[i], code=1).stderr.strip() == b"Full"
            assert call(retained, "resolve", key, ids[i], code=1).stderr.strip() == b"SaveRequestNotFound"
            break
        if i == 0:
            call(catalog, "capture", key, ids[i], code=13, change=True, lose=True)
            ready(retained, ["verified", "unverified", "unverified", "unverified"])
            version = call(retained, "resolve", key, ids[i]).stdout.strip().decode()
            assert call(catalog, "capture", key, ids[i]).stdout.strip().decode() == version
        else:
            version = call(catalog, "capture", key, ids[i], change=True).stdout.strip().decode()
        assert len(version) == 32
        versions[key] = version
    inventory = json.loads(call(dict(retained, items=retained["items"][::-1]), "inspect").stdout)
    assert {m["key"]: m["version_id"] for m in inventory} == versions
    for i, (key, version) in enumerate(versions.items()):
        assert call(retained, "read", key, version).stdout == bodies[key]
        assert call(retained, "resolve", key, ids[i]).stdout.strip().decode() == version
    if mode == "collection":
        ready(retained)
        key = names[-1]
        old = versions[key]
        call(retained, "release", key, old, change=True, lose=True, code=13)
        assert key not in {m["key"] for m in json.loads(call(retained, "inspect").stdout)}
        ready(retained, ["verified"] * 3 + ["unverified"])
        new = call(catalog, "capture", key, "e" * 32, change=True).stdout.strip().decode()
        assert new != old
        for action, value in (("read", old), ("resolve", ids[-1]), ("release", old)):
            assert call(retained, action, key, value, code=1).stderr.strip() == b"Stale"
        versions[key] = new
        assert call(retained, "read", key, new).stdout == bodies[key]
        refusals(root, endpoint, dest, call, ready, catalog, retained, versions)
    assert saved == journal.read_bytes() and data == files(root / "data")
    # Only this explicit test action lowers the cache to one object.
    run("pressure", code=404)
    misses = ["http_404"] * 3 + ["verified"]
    ready(catalog, misses)
    mixed = dict(retained, items=retained["items"][:3] + entries[3:])
    ready(mixed)
    ready(retained, ["verified"] * 3 + ["verified" if mode == "collection" else "unverified"])
    for key, version in versions.items():
        assert call(retained, "read", key, version).stdout == bodies[key]
    ready(catalog, misses)
    assert saved == journal.read_bytes() and data == files(root / "data")
    sync_check(app, root, upstream, endpoint, dest, c, b, "selected", "not_attempted")
    print("PASS", mode, len(versions), "retained, exact reads, eviction, mixed readiness, C and selected B unchanged")


def invalid_inputs(call, catalog):
    first = catalog["items"][0]
    for bad in [dict(catalog, items=[]), dict(catalog, items=[first, first]), dict(catalog, count=0),
                dict(catalog, count=9), dict(catalog, bytes=0), dict(catalog, bytes=4097),
                dict(catalog, extra=True), compact(catalog).replace('"count":', '"count":1,"count":'),
                "{" * 17000, '{"count":', dict(catalog, items=[dict(first, key=str(i)) for i in range(9)])]:
        call(bad, "init", code=2)
    for patch in (dict(key="../draft"), dict(key="unsafe?query"), dict(key="x%20"), dict(key="x/y"),
                  dict(key="x\n"), dict(key="é"), dict(key="x" * 97), dict(key=""), dict(source="auto"),
                  dict(content_type="bad"), dict(size=0), dict(size=4096), dict(sha256="!" * 44),
                  dict(metadata=first["metadata"] * 2), dict(metadata=[dict(key="Edition", value="bad")]),
                  dict(metadata=[dict(key="x-amz-meta-id", value="bad")])):
        bad = copy.deepcopy(catalog)
        bad["items"][-1].update(patch)
        call(bad, "init", code=2)
    print("PASS collection malformed, ambiguous, duplicate and over-limit input refused before writes")


def refusals(root, endpoint, dest, call, ready, catalog, retained, versions):
    key = catalog["items"][0]["key"]
    unchecked = ["unchecked"] * len(versions)
    call(catalog, "read", key, versions[key], code=2)
    call(retained, "capture", key, "f" * 32, code=2)
    call(catalog, "capture", "unknown", "f" * 32, code=2)
    for field, value in (("size", 10), ("content_type", "text/plain"), ("metadata", []),
                         ("sha256", digest(b"different"))):
        bad = copy.deepcopy(catalog)
        bad["items"][0][field] = value
        ready(bad, ["unverified"] + ["verified"] * 3)
        call(bad, "capture", key, "a" * 32, code=1)
    call(dict(catalog, bytes=4096), "inspect", code=1)
    for folder, code in (("data", 3), ("cache", 4), ("kept", 6)):
        with (root / folder / ".stow.lock").open("rb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            ready(retained, unchecked, code=code)
            if folder == "kept":
                ready(catalog)
    other = "http://127.0.0.1:1"
    route = ["stow-s3-v1", other, "us-east-1", "bucket", "path", "origin"]
    ready(retained, unchecked, code=8, route=(other, hashlib.sha256(compact(route).encode()).hexdigest()))
    ready(catalog, unchecked, code=2, route=(endpoint, "0" * 64))
    journal = root / "cache/outbox.json"
    saved = journal.read_bytes()
    try:
        for operation in ("put", "delete"):
            entry = dict(id="outbox-1", operation=operation, bucket="bucket", key=key)
            if operation == "put":
                entry["version"] = "a" * 32
            journal.write_text(compact({"entries": [entry]}))
            ready(retained, unchecked, code=8)
            call(retained, "release", key, versions[key], code=8)
            call(catalog, "capture", key, "a" * 32, code=8)
        journal.write_bytes(b"bad")
        ready(retained, unchecked, code=7)
    finally:
        journal.write_bytes(saved)
    override = copy.deepcopy(catalog)
    override["items"][0]["key"] = "draft"
    ready(override, ["local_override"] + ["verified"] * 3)
    call(override, "capture", "draft", "d" * 32, code=5)
    body = root / "cache/bodies" / hashlib.sha256(("bucket|" + key).encode()).hexdigest()
    original = body.rename(root / "original")
    try:
        body.write_bytes(b"x" * original.stat().st_size)
        ready(catalog, ["http_500"] + ["verified"] * 3)
        call(catalog, "capture", key, "b" * 32, code=1)
    finally:
        original.replace(body)
    kept = root / "kept"
    state = kept / "state.json"
    saved = state.rename(root / "saved")
    try:
        call(retained, "init", code=1)
        state.write_bytes(saved.read_bytes().replace(b"Home Cooking", b"Home Baking"))
        ready(retained, ["unverified"] + ["verified"] * 3)
        call(retained, "inspect", code=1)
        call(retained, "read", key, versions[key], code=1)
        sibling = catalog["items"][1]["key"]
        call(retained, "release", sibling, versions[sibling], code=1)
    finally:
        saved.replace(state)
    original = kept.rename(root / "original")
    try:
        shutil.copytree(original, kept)
        ready(retained, unchecked, code=6)
    finally:
        shutil.rmtree(kept)
        original.rename(kept)
    ready(retained)
    print("PASS collection exact profile, metadata, bytes, locks, routes, masks, override and stale release")
