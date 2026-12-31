"""Pre-capture discovery, request replay and a selected portable handoff."""

import fcntl
import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory

from checkpoints import command, snapshot
from listeners import prepare_workspace
from portable import workspace
from stores import get, require


def check_selection(binary):
    with TemporaryDirectory() as directory:
        base = Path(directory)
        wid, registry = prepare_workspace(binary, base, bucket="primary", working="repo")
        root = base / "workspace"
        scope = ("--id", wid, "--registry-dir", registry)

        def checkpoint(*args, refuse=False):
            return command(binary, "checkpoint", *scope, *args, refuse=refuse)

        with workspace(binary, wid, registry) as client:
            client.create_bucket(Bucket="secondary")
            for bucket, key in (("primary", "build/odd?"), ("primary", "builder"),
                                ("secondary", "build/odd?")):
                client.put_object(Bucket=bucket, Key=key, Body=bucket.encode(),
                                  Metadata={"secret": "private-value"})
            listed = client.list_objects_v2(Bucket="primary")["Contents"]
            require("build/odd?" in {o["Key"] for o in listed}, "escaped fixture missing")
        (root / "build").mkdir(exist_ok=True)
        (root / "build/output").write_text("omit")
        (root / "empty").mkdir()
        (root / ".gitignore").write_text("ignored\n")
        (root / "ignored").write_text("unexpected")
        (root / ".env").write_text("private-value")
        deps = root / "node_modules/.bin"
        deps.mkdir(parents=True)
        unfiltered = json.loads(checkpoint("--preview"))
        require(unfiltered["exclude"] == [] and "build/output" in {f["path"] for f in unfiltered["files"]},
                "preview without exclusions")
        (deps / "tool").symlink_to(base / "seed.txt")
        selected = ("--exclude", "node_modules", "--exclude=build")
        preview = ("--preview", *selected)
        checkpoint("--preview", refuse=True)  # Unpruned .bin/tool is a symlink.
        checkpoint("--request-key", "-preview", "--timeout", "5s", refuse=True)
        checkpoint("--request-key", "--preview", "--timeout", "5s", refuse=True)
        checkpoint("--preview", "--exclude=" + "x" * 1025, refuse=True)
        checkpoint("--preview", *(f"--exclude={i}" + "x" * 999 for i in range(9)), refuse=True)
        checkpoint(*preview, "--portable", "--exclude", "repo", refuse=True)
        checkpoint(*preview, "--max-bytes", "1", refuse=True)
        checkpoint(*preview, "--max-files", "1", refuse=True)
        checkpoint(*preview, "--policy", base / "absent", refuse=True)
        for bad in (("--resolve",), ("--resolve=false",), ("--request-key=",),
                    ("--request-key", "key", "--timeout", "5s"), ("--preview=false",),
                    ("--exclude", "build"), ("--exclude", "../x"), ("--exclude=",),
                    ("--parent", "--preview"), tuple(f"--exclude=x{i}" for i in range(63))):
            checkpoint(*preview, *bad, refuse=True)
        for lock in (registry / ".stow/capture-locks/registry_mutation.lock",
                     registry / f"capture-locks/{wid}.lock"):
            with lock.open("r+") as handle:
                fcntl.flock(handle, fcntl.LOCK_EX)
                checkpoint(*preview, refuse=True)
        marker = root / ".stow/file-saves"
        marker.write_text("invalid journal")
        checkpoint(*preview, refuse=True)
        marker.unlink()
        identity = root / ".stow/manifest.json"
        saved = identity.read_bytes()
        identity.write_text("{}")
        checkpoint(*preview, refuse=True)
        identity.write_bytes(saved)
        policy = registry / ".stow/policy.json"
        policy.write_text('{"version":1,"max_checkpoints":4,"max_checkpoint_bytes":10000}')
        before = snapshot(registry)
        plain = json.loads(checkpoint(*preview, "--max-files=4", "--max-bytes=1024"))
        require(plain["max_files"] == 4 and plain["max_bytes"] == 1024 and
                plain["registry_max_checkpoints"] == 4 and plain["registry_max_checkpoint_bytes"] == 10000,
                "missing admission limits")
        require(plain["version"] == 1 and not plain["objects"] and
                "working_directory" in plain["omissions"], "file-only profile")
        raw = checkpoint(*preview, "--portable")
        plan = json.loads(raw)
        require(b"private-value" not in raw and str(base).encode() not in raw and
                plan["preview"] and not plan["truncated"] and plan["working_directory"] == "repo"
                and plan["exclude"] == ["build", "node_modules"]
                and set(plan["buckets"]) == {"primary", "secondary"}, "portable preview")
        paths = {f["path"] for f in plan["files"]}
        require(paths == {"seed.txt", ".gitignore", "ignored", "builder"} and
                {"build", "node_modules", ".env", "s3://primary/build/odd?"} <= set(plan["excluded"]),
                "selection mismatch")
        require(snapshot(registry) == before and not (registry / "checkpoints").exists(),
                "preview mutated registry")
        outside = root / "outside"
        outside.symlink_to(base / "seed.txt")
        checkpoint(*preview, refuse=True)
        checkpoint(*selected, "--portable", refuse=True)
        outside.unlink()
        request = ("--portable", "--request-key", "chosen", "--timeout", "10s")
        result = json.loads(checkpoint(*request, *selected))
        ident = result["result"]["checkpoint"]["id"]
        cp = registry / "checkpoints" / ident
        manifest = json.loads((cp / "manifest.json").read_bytes())
        require(sum(f["size"] for f in manifest["files"] + manifest["payloads"]) == plan["bytes"]
                and manifest["excluded"] == plan["excluded"]
                and [f["path"] for f in manifest["files"]] == [f["path"] for f in plan["files"]]
                and [(o["bucket"], o["key"]) for o in manifest["objects"]] ==
                [(o["bucket"], o["key"]) for o in plan["objects"]], "preview/capture disagreement")
        outside.symlink_to(base)
        replay = json.loads(checkpoint(*request, "--resolve", "--exclude=build", "--exclude=node_modules"))
        require(replay["result"]["checkpoint"]["id"] == ident, "resolution rescanned")
        require(b"request_conflict" in checkpoint(*request, *selected, "--exclude=other", refuse=True),
                "changed selection replayed")
        outside.unlink()
        archive, ref = base / "selected.tar.gz", base / "handoff.json"
        command(binary, "handoff", *scope, "--checkpoint-id", ident, "--archive", archive, "--output", ref)
        require(json.loads(command(binary, "preview", "--archive", archive))["bytes"] == plan["bytes"],
                "archive preview changed")
        dest, remote = base / "adopted", base / "remote"
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        adopted = json.loads(command(binary, "adopt", "--registry-dir", remote, "--root", dest,
                                     "--handoff", ref, "--expect-sha256", digest))
        require((dest / "repo").is_dir() and (dest / "ignored").read_text() == "unexpected"
                and not any((dest / p).exists() for p in ("empty", "build", "node_modules", ".env")),
                "unexpected restored tree")
        with workspace(binary, adopted["workspace_id"], remote) as client:
            get(client, "build/odd?", bucket="primary", status=404)
            for bucket, key in (("secondary", "build/odd?"), ("primary", "builder")):
                obj = client.get_object(Bucket=bucket, Key=key)
                require(obj["Body"].read() == bucket.encode() and obj["Metadata"]["secret"] == "private-value",
                        "portable object or metadata lost")
        with workspace(binary, wid, registry) as client:
            listed = client.list_objects_v2(Bucket="primary")["Contents"]
            require("build/odd?" in {o["Key"] for o in listed}, "capture filtered ordinary listing")
        (deps / "tool").unlink()
        legacy = json.loads(checkpoint("--portable", "--request-key=legacy", "--timeout=10s"))
        old = registry / "checkpoints" / legacy["result"]["checkpoint"]["id"]
        receipt = json.loads((old / "receipt.json").read_bytes())
        require(receipt["options_digest"] == hashlib.sha256(b'{"portable_objects":true}').hexdigest(),
                "historical portable digest changed")
        for i in range(130):
            (root / f"unexpected-{i}").touch()
        large = json.loads(checkpoint(*preview))
        require(large["truncated"] and large["file_count"] == len(paths) + 130 and
                len(large["files"]) == 128, "partial list reported complete")
        print("PASS checkpoint selection", flush=True)
