"""Prove legacy JSON outbox conditions survive native reopen and delivery."""

import hashlib
import json
import re
import shutil
import subprocess
import sys
from pathlib import Path

from concurrency import loopback_proxy
from native_process import child_env, server
from readback import admin, local_pair, pair_server, stored_meta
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
            pair = {**origin, "endpoint": endpoint}
            journal = root / "cache" / "outbox.json"
            backup = root / "outbox.json.backup"
            shutil.copyfile(journal, backup)
            original = journal.read_bytes()
            env = {"STOW_ENDPOINT": endpoint, "STOW_ACCESS_KEY_ID": origin["access_key"],
                   "STOW_SECRET_ACCESS_KEY": origin["secret_key"], "STOW_REGION": "us-east-1",
                   "STOW_BUCKET": "bucket", "STOW_ALLOW_LIVE_WRITES": "true"}

            def bind(*, fingerprint=None, settings=None):
                command = [str(binary.resolve()), "bind-outbox", str((root / "data").resolve()),
                           str((root / "cache").resolve()), str(backup.resolve())]
                if fingerprint is not None:
                    command.append(fingerprint)
                return subprocess.run(command, env={**child_env(), **env, **(settings or {})},
                                      capture_output=True, text=True, timeout=15)

            # An unbound legacy queue is held before an operator explicitly
            # authorizes its destination. Inspection/retry must not rewrite it.
            with pair_server(binary, pair, root, mirror=True, flags=("--admin-token=private",)) as (ready, _), \
                    s3_client(ready) as held:
                state = admin(held)
                require(state.get("last_upstream_error") == "destination_unbound",
                        f"legacy destination was not held: {state}")
                admin(held, "outbox/retry", token="private", status=500)
            require(journal.read_bytes() == original, "unbound open/retry mutated legacy journal")

            preview = bind()
            require(preview.returncode == 0 and re.fullmatch(r"[0-9a-f]{64}\n?", preview.stdout),
                    f"bind preview must print one hex fingerprint: {preview.stdout!r} {preview.stderr!r}")
            fingerprint = preview.stdout.strip()
            wrong = bind(fingerprint="0" * 64)
            require(wrong.returncode != 0 and journal.read_bytes() == original,
                    "wrong confirmation changed the legacy journal")
            changed_route = bind(fingerprint=fingerprint, settings={"STOW_BUCKET": "other"})
            require(changed_route.returncode != 0 and journal.read_bytes() == original,
                    "changed destination route accepted stale confirmation")
            bad_backup = root / "cache" / "bad-backup.json"
            bad_backup.write_bytes(original + b" ")
            invalid = subprocess.run([str(binary.resolve()), "bind-outbox", str((root / "data").resolve()),
                                      str((root / "cache").resolve()), str(bad_backup.resolve()), fingerprint],
                                     env={**child_env(), **env},
                                     capture_output=True, text=True, timeout=15)
            require(invalid.returncode != 0 and journal.read_bytes() == original,
                    "invalid independent backup accepted or mutated journal")
            journal.write_bytes(original + b" ")
            stale = bind(fingerprint=fingerprint)
            journal.write_bytes(original)
            require(stale.returncode != 0 and journal.read_bytes() == original,
                    "stale input fingerprint accepted")

            # The lock held by a live pair must prevent even preview/bind work.
            with pair_server(binary, pair, root, mirror=True, flags=("--offline",)):
                locked = bind(fingerprint=fingerprint)
                require(locked.returncode != 0, "binding ignored the active store lock")
            fingerprint = bind().stdout.strip()
            bound = bind(fingerprint=fingerprint)
            require(bound.returncode == 0, f"explicit binding failed: {bound.stderr}")
            require(journal.read_bytes().endswith(original) and backup.read_bytes() == original and not calls, "explicit binding did not persist provenance")
            rebound = bind(fingerprint=fingerprint)
            require(rebound.returncode != 0, "already-bound legacy journal was rebound")

            # Opening with live-write consent triggers normal outbox recovery.
            for cycle in range(2):
                with local_pair(binary, pair, root,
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


def _binding_matrix(binary, origin, root, old=None):
    """Exercise real files without a recovery-capable writer during conversion."""
    root.mkdir(parents=True)
    key = "held"
    _seed_local(binary, origin, root, key, b"local")
    path = root / "cache/outbox.json"
    backup = root / "journal.backup"
    calls = []

    def refuse(method, target, headers):
        calls.append((method, target))
        return False

    with loopback_proxy(origin["endpoint"], refuse) as (endpoint, _, _):
        pair = dict(origin, endpoint=endpoint)
        env = dict(child_env(), STOW_ENDPOINT=endpoint, STOW_REGION="us-east-1", STOW_BUCKET="bucket",
                   STOW_ACCESS_KEY_ID=origin["access_key"], STOW_SECRET_ACCESS_KEY=origin["secret_key"],
                   STOW_ALLOW_LIVE_WRITES="true")
        args = [binary, "bind-outbox", root / "data", root / "cache", backup]

        def command(*extra, ok=True, prefix=()):
            result = subprocess.run([*prefix, *args, *extra], env=env, capture_output=True, timeout=10)
            require((result.returncode == 0) == ok, str(result.stderr))
            return result.stdout.strip()

        # Use only isolated test snapshots. The old reader is optional and
        # supplied by the verifier from a staged pre-transition build.
        def check_old():
            if old is None:
                return
            original = path.read_bytes()
            try:
                with pair_server(old, pair, root, mirror=True, flags=("--offline",)):
                    raise AssertionError("old reader accepted schema 5")
            except RuntimeError as error:
                require("invalid outbox journal" in str(error), str(error))
            require(path.read_bytes() == original, "old reader changed newer journal")
            print("PASS pre-M38 reader refused schema 5")

        # Schema 4, absence baseline only, retained sequence and claim counters.
        raw = b"STOWOUT4\x16\0\0\0\x08\x04\x12\x0e\x0a\x0abucket\0key\x18\x01\x28\x09\x30\x0a"
        for invalid in (b"", raw[:-1], raw.replace(b"\x08\x04", b"\x08\x06"), b"null"):
            path.write_bytes(invalid)
            backup.write_bytes(invalid)
            command(ok=False)
            require(path.read_bytes() == backup.read_bytes() == invalid, "damaged input changed")
        path.write_bytes(raw)
        backup.write_bytes(raw)
        with local_pair(binary, pair, root, mirror=True) as client:
            require(admin(client)["last_upstream_error"] == "destination_unbound", "adopted legacy provenance")
        token = command()
        require(len(token) == 64 and path.read_bytes() == raw, "review changed provenance")
        # Interrupt the durable temp-file write before rename.
        prefix = [sys.executable, "-ISB", "-c",
                  "import os,resource,signal,sys;signal.signal(signal.SIGXFSZ,signal.SIG_DFL);"
                  "resource.setrlimit(resource.RLIMIT_FSIZE,(64,64));os.execv(sys.argv[1],sys.argv[1:])"]
        command(token, ok=False, prefix=prefix)
        require(path.read_bytes() == backup.read_bytes() == raw, "interruption lost original")
        command(token)
        require(path.read_bytes().startswith(b"STOWOUT5") and path.read_bytes().endswith(raw), "lost v4 fields")
        check_old()
        with local_pair(binary, pair, root, mirror=True, flags=("--offline",)) as client:
            require(not admin(client)["last_upstream_error"], "bound provenance did not reopen")
        require(not calls, str(calls))
        print("PASS v4 provenance-only, damaged input, interrupted bind and offline reopen")


def _mixed(binary, origin, root):
    root.mkdir(parents=True)
    key = "unversioned"
    _seed_local(binary, origin, root, key, b"never substitute")
    path = root / "cache/outbox.json"
    backup = root / "legacy.backup"
    entry = dict(id="one", bucket="bucket", key=key, operation="put", upstream_absent=True)
    prepared = dict(entry, id="two", key="prepared", prepared=True, prepared_token=7)
    terminal = dict(entry, id="three", key="terminal", terminal=True, attempts=3, last_error="timeout")
    data = dict(version=3, seq=41, next_token=72, entries=[entry, terminal], prepared=[prepared],
                provenance={"bucket\0unknown": {"unknown": True}})
    calls = []

    def refuse(method, target, headers):
        calls.append((method, target))
        return False

    with loopback_proxy(origin["endpoint"], refuse) as (url, _, _):
        pair = dict(origin, endpoint=url)
        env = dict(child_env(), STOW_ENDPOINT=url, STOW_REGION="us-east-1", STOW_BUCKET="bucket",
                   STOW_ACCESS_KEY_ID=origin["access_key"], STOW_SECRET_ACCESS_KEY=origin["secret_key"])
        args = [binary, "bind-outbox", root / "data", root / "cache", backup]
        entry["version"] = "different-store"
        # A newer inactive record cannot hide contradictory version evidence.
        for newer in (prepared, terminal):
            original_key = newer["key"]
            newer["key"] = key
            path.write_text(json.dumps(data))
            shutil.copyfile(path, backup)
            refused = subprocess.run(args, env=env, capture_output=True, timeout=10)
            require(refused.returncode != 0 and b"contradicts" in refused.stderr, "wrong local version")
            newer["key"] = original_key
        del entry["version"]
        path.write_text(json.dumps(data))
        shutil.copyfile(path, backup)
        with local_pair(binary, pair, root, mirror=True) as client:
            view = admin(client)
            require(view["outbox_prepared"][0]["id"] == "two" and len(view["outbox_entries"]) == 2, str(view))
        token = subprocess.check_output(args, env=env, timeout=10).strip()
        subprocess.check_output([*args, token], env=env, timeout=10)
        require(path.read_bytes().endswith(backup.read_bytes()), "bind changed reviewed records")
        with local_pair(binary, pair, root, mirror=True, flags=("--offline",)) as client:
            require(admin(client)["outbox_prepared"][0]["id"] == "two", "offline recovery consumed legacy prepare")
        for _ in range(2):
            with local_pair(binary, pair, root, mirror=True) as client:
                entries = {e["id"]: e for e in admin(client)["outbox_entries"]}
                require(set(entries) == {"one", "two", "three"} and all(e["terminal"] for e in entries.values()),
                        str(entries))
                require(all(entries[i]["last_error"] == "recovery_held" for i in ("one", "two"))
                        and entries["three"]["attempts"] == 3 and entries["three"]["last_error"] == "timeout",
                        str(entries))
                require(get(client, key, bucket="bucket")[0] == b"never substitute", "lost local bytes")
        require(not calls, str(calls))
        print("PASS legacy prepared and unversioned held; terminal retained; no sends")


def check_binding_help(binary, root):
    def help_text(*args):
        return subprocess.check_output([binary.resolve(), *args], cwd=root, timeout=10, text=True,
                                       env=dict(child_env(), HOME=str(root), STOW_ALLOW_LIVE_WRITES="true"))

    require("bind-outbox" in help_text("--help"), "top-level help omits binding")
    for flag in ("-h", "--help"):
        usage = help_text("bind-outbox", flag)
        require(all(part in usage for part in ("usage: stow-s3 bind-outbox", "stopped original",
                                               "verified separate backup", "review fingerprint",
                                               "No network", "consent")) and "--from" not in usage, usage)
        require("--from COPY --to NEW" in help_text("migrate", flag), "migrate usage changed")
    require(not any(root.iterdir()), "help created local state")
    print("PASS top-level, bind-outbox and migrate help; no local state")


def check_legacy(binary, root: Path):
    """Test offline legacy destination binding and guarded reopen behavior."""
    require(isinstance(root, Path), "root must be a fresh Path")
    require(not root.exists() or not any(root.iterdir()), "root must be fresh or empty")
    root.mkdir(parents=True, exist_ok=True)
    check_binding_help(binary, root)
    args = ["serve", "--host=127.0.0.1", "--port=0", "--backend=memory",
            "--data-dir", root / "origin"]

    with server(binary, args) as (origin, _):
        with s3_client(origin) as setup:
            setup.create_bucket(Bucket="bucket")
        _binding_matrix(binary, origin, root / "binding")
        _mixed(binary, origin, root / "mixed")
        _case(binary, origin, root / "guarded", "legacy-guarded", guarded=True)
        _case(binary, origin, root / "unknown", "legacy-unknown", guarded=False)
