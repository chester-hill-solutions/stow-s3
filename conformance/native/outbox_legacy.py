"""Prove legacy JSON outbox conditions survive native reopen and delivery."""

import hashlib
import json
from pathlib import Path

from concurrency import loopback_proxy
from native_process import server
from readback import admin, local_pair, stored_meta
from stores import get, require, s3_client


def _seed_local(binary, origin, root, key, body):
    """Create a local object and read its real durable version_id and ETag."""
    with local_pair(binary, origin, root, flags=("--offline",)) as client:
        result = client.put_object(Bucket="bucket", Key=key, Body=body,
                                   ContentType="text/plain")
        meta = client.head_object(Bucket="bucket", Key=key)
        require(meta["ETag"] == result["ETag"], "local version changed during seed")
    stored = stored_meta(root, key)
    require(stored["etag"] == result["ETag"] and stored["version_id"] != stored["etag"],
            "state.json does not contain the expected distinct version_id and ETag")
    return stored["version_id"], stored["etag"]


def _legacy_journal(root, key, local_version, *, upstream_version=None):
    """Write the supported pre-v4 version-3 JSON journal shape."""
    entry = {
        "id": "outbox-1",
        "operation": "put",
        "bucket": "bucket",
        "key": key,
        "version": local_version,
        "prepared": False,
    }
    if upstream_version is not None:
        entry["upstream_version"] = upstream_version
    path = root / "cache" / "outbox.json"
    require(path.parent.is_dir() and not path.parent.is_symlink(), "local cache directory missing")
    path.write_text(json.dumps({"version": 3, "seq": 1, "entries": [entry]}))


def _case(binary, origin, root, key, *, guarded):
    root.mkdir(parents=True)
    local_body = ("legacy local " + key).encode()
    remote_body = ("legacy remote " + key).encode()
    with s3_client(origin) as remote:
        remote_etag = remote.put_object(Bucket="bucket", Key=key, Body=remote_body,
                                        ContentType="text/plain")["ETag"]
        local_version, local_etag = _seed_local(binary, origin, root, key, local_body)
        require(local_version != remote_etag and local_etag != "",
                "fixture does not distinguish local version_id from validators")
        _legacy_journal(root, key, local_version,
                        upstream_version=remote_etag if guarded else None)

        requests = []
        calls = []

        def permit(method, path, headers):
            calls.append((method, path))
            if path != "/bucket/" + key:
                return False
            if method in ("GET", "HEAD"):
                return True
            if method == "PUT":
                requests.append((method, headers.get_all("If-Match"),
                                 headers.get_all("If-None-Match")))
                return (guarded and requests == [("PUT", [remote_etag], None)])
            return False

        with loopback_proxy(origin["endpoint"], permit, refusal=403) as (endpoint, _, _):
            # Opening with live-write consent triggers normal outbox recovery.
            for cycle in range(2):
                with local_pair(binary, {**origin, "endpoint": endpoint}, root,
                                mirror=True) as reopened:
                    local_data, _ = get(reopened, key, bucket="bucket")
                    require(local_data == local_body, f"reopen {cycle + 1} changed committed local bytes")
                    entries = admin(reopened)["outbox_entries"]
                    if guarded:
                        require(not entries, f"completed legacy intent still present: {entries}")
                    else:
                        entry, = entries
                        require(entry["version"] == local_version and entry["terminal"]
                                and entry["attempts"] == 1,
                                f"unknown legacy condition not retained as terminal: {entry}")

        if guarded:
            require(requests == [("PUT", [remote_etag], None)] and calls == [("PUT", "/bucket/" + key)],
                    f"legacy guard was not retained exactly: calls={calls}, requests={requests}, entries={entries}")
            result, meta = get(remote, key, bucket="bucket")
            require(result == local_body and meta["ContentType"] == "text/plain",
                    "guarded legacy delivery did not publish local version")
            print(f"PASS legacy guarded reopens=2 version_id={local_version} If-Match={remote_etag} puts=1")
        else:
            require(requests == [] and calls == [("HEAD", "/bucket/" + key)],
                    f"unknown legacy condition authorized a write: {requests}")
            result, _ = get(remote, key, bucket="bucket")
            require(result == remote_body, "unknown legacy condition changed remote bytes")
            print(f"PASS legacy unknown reopens=2 version_id={local_version} puts=0 calls={calls}")
        print(f"legacy local={hashlib.sha256(local_body).hexdigest()} remote={hashlib.sha256(result).hexdigest()}")


def check_legacy(binary, root: Path):
    """Test retained legacy If-Match and fail-closed missing-condition control."""
    require(isinstance(root, Path), "root must be a fresh Path")
    require(not root.exists() or not any(root.iterdir()), "root must be fresh or empty")
    root.mkdir(parents=True, exist_ok=True)
    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory",
            "--data-dir", root / "origin"]

    with server(binary, args) as (origin, _):
        with s3_client(origin) as setup:
            setup.create_bucket(Bucket="bucket")
        _case(binary, origin, root / "guarded", "legacy-guarded", guarded=True)
        _case(binary, origin, root / "unknown", "legacy-unknown", guarded=False)
