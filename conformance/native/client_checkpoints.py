"""Exercise both shipped checkpoint clients on the same local native scenario."""

import hashlib
import json
import os
import shutil
import stat
import subprocess
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

from checkpoints import snapshot
from editor_kill import NOTE, RESOLVE, SAVE, baseline
from listeners import prepare_workspace
from mcp_checkpoint import session, tool
from native_process import child_env
from portable import workspace
from stores import get, require

PACKAGES = Path(__file__).resolve().parents[2] / "packages"


def typescript(env, verb, args):
    bridge = PACKAGES / "stow-s3/test/checkpoint-client.mjs"
    result = subprocess.run(["node", bridge], input=json.dumps(dict(verb=verb, **args)), text=True,
                            capture_output=True, check=False, env=env, timeout=30)
    require(result.returncode == 0, f"TypeScript {verb} driver failed")
    return json.loads(result.stdout)


def python(env, verb, args):
    import stow_s3

    with patch.dict(os.environ, env, clear=True):
        require(stow_s3.resolve_stow_binary() == env["STOW_BIN"], "unexpected native executable")
        call = {"checkpoint": stow_s3.checkpoint_workspace, "handoff": stow_s3.handoff_workspace,
                "adopt": stow_s3.adopt_workspace_handoff}[verb]
        try:
            return {"result": call(**args)}
        except stow_s3.WorkspaceCommandError as error:
            key = args.get("request_key")
            require(not key or key not in repr((error, vars(error))), "key exposed")
            return {"code": error.returncode, "stderr": error.stderr}
        except ValueError as error:
            require("JSON" in str(error), "unexpected Python client error")
            return {"lost": True}


def check_editor(binary):
    with baseline(binary, "before") as (root, _, flags, ack, _, _):
        with session(binary, *flags) as editor:
            read = tool(editor, "stow_workspace_file_read_for_save", {"path": NOTE})
            (root / NOTE).write_text("changed")
            stale = tool(editor, SAVE, {"path": NOTE, "request_key": "stale", "text": "old",
                                            "observation_token": read["observation_token"]}, expect_error=True)
            require(stale["error"]["code"] == "conflict" and stale["outcome"] == "not_committed"
                    and (root / NOTE).read_text() == "changed", "stale save overwrote newer data")
        with session(binary, *flags) as editor:
            prior = tool(editor, RESOLVE, {"path": NOTE, "request_key": "ack"})
            require(prior == dict(ack, replayed=True), "restart lost prior save receipt")
    print("PASS MCP stale workspace save and restart receipt", flush=True)


def scenario(client, binary, base):
    sender = base / "sender"
    sender.mkdir()
    wid, registry = prepare_workspace(binary, sender, bucket="primary", working="repo")
    root = sender / "workspace"
    scope = {"id": wid, "registry_dir": str(registry)}
    env = dict(child_env(), STOW_BIN=str(binary))

    def checkpoint(**options):
        return client(env, "checkpoint", {**scope, **options})

    legacy = checkpoint()["result"]
    require(legacy["version"] == 1 and legacy["checkpoint_id"], "legacy capture")
    with workspace(binary, wid, registry) as s3:
        s3.create_bucket(Bucket="extra")
        for bucket in ("primary", "extra"):
            s3.put_object(Bucket=bucket, Key="omit/odd?", Body=bucket.encode(),
                          ContentType="application/custom", Metadata={"project": "private-value"})
    data = b"\0\xff\x80" + "資料".encode()
    note = root / "資料.bin"
    note.write_bytes(data)
    note.chmod(0o750)
    (root / "deps").mkdir()
    (root / "deps/link").symlink_to(note)
    selection = {"portable": True, "exclude": ["omit", "deps"]}
    keyed = dict(**selection, request_key="synthetic-request-63", timeout="4s250ms")
    lookup = dict(keyed, resolve=True, exclude=["deps", "omit"])
    initial = checkpoint(**dict(keyed, request_key="fresh-request-63"))["result"]["result"]
    require(initial["outcome"] == "committed" and not initial["replayed"] and
            initial["checkpoint"]["version"] == 2, "fresh keyed capture")
    checkpoints = registry / "checkpoints"
    before = snapshot(checkpoints)
    plan = checkpoint(**selection, preview=True)["result"]
    require(plan["preview"] and not plan["truncated"] and plan["working_directory"] == "repo"
            and plan["exclude"] == ["deps", "omit"] and "private-value" not in json.dumps(plan),
            "selection preview")
    for i in range(130):
        (root / f"unexpected-{i}").touch()
    large = checkpoint(**selection, preview=True)["result"]
    require(large["truncated"] and large["file_count"] > len(large["files"]), "lost truncation")
    for item in root.glob("unexpected-*"):
        item.unlink()
    missing = checkpoint(**lookup)["result"]["result"]
    require(missing["outcome"] == "not_found" and not missing["replayed"] and
            not missing["checkpoint"]["id"], "missing receipt")
    for invalid in ("2", "0s", ".1ns", "2s junk", "9223372036854775808ns", "9223372036854775807ns1ns"):
        refused = checkpoint(**dict(keyed, timeout=invalid))
        require(refused["code"] != 0 and "invalid value for --timeout" in refused["stderr"],
                "invalid duration did not reach native validation")
        require(snapshot(checkpoints) == before, "invalid duration changed checkpoints")
    timeout = checkpoint(**dict(keyed, timeout="1ns"))
    require(timeout["code"] != 0 and "deadline exceeded" in timeout["stderr"], "deadline ignored")
    require(snapshot(checkpoints) == before, "preview, resolution or timeout published")

    # Drop stdout only after successful native exit. Count invocations without recording arguments.
    drop = base / "lose-reply"
    drop.write_text('#!/bin/sh\necho call >> "$0.calls"\nexec "$NATIVE" "$@" >/dev/null\n')
    drop.chmod(0o700)
    lost = client(dict(env, STOW_BIN=str(drop), NATIVE=str(binary)), "checkpoint", {**scope, **keyed})
    require(lost == {"lost": True} and (base / "lose-reply.calls").read_text() == "call\n",
            "lost reply did not fail exactly once")
    committed = snapshot(checkpoints)
    require(committed != before, "missing native commit")
    (root / "refuse-rescan").symlink_to(note)
    replay = checkpoint(**lookup)["result"]["result"]
    require(replay["outcome"] == "committed" and replay["replayed"], "lost receipt")
    ident = replay["checkpoint"]["id"]
    for change in ({"portable": False}, {"exclude": ["deps"]}):
        conflict = checkpoint(**dict(lookup, **change))
        require(conflict["code"] != 0 and "request_conflict" in conflict["stderr"], "options replayed")
    require(snapshot(checkpoints) == committed, "resolution changed checkpoints")
    archive, ref = base / "selected.tar.gz", base / "handoff.json"
    doc = client(env, "handoff", dict(**scope, checkpoint_id=ident, archive=str(archive), output=str(ref)))["result"]
    shutil.rmtree(sender)
    dest, remote = base / "adopted", base / "receiver"

    def adopt():
        return client(env, "adopt", {"registry_dir": str(remote), "root": str(dest), "handoff": str(ref)})

    original = archive.read_bytes()
    require(doc["archive"]["sha256"] == hashlib.sha256(original).hexdigest(), "handoff digest")
    archive.write_bytes(b"!" + original[1:])
    wrong = adopt()
    require(wrong["code"] != 0 and "digest" in wrong["stderr"] and not dest.exists(), "wrong digest accepted")
    short = original[:len(original) // 2]
    archive.write_bytes(short)
    # Bind the shortened bytes so decoding itself must reject the archive.
    binding = dict(doc["archive"], bytes=len(short), sha256=hashlib.sha256(short).hexdigest())
    ref.write_text(json.dumps(dict(doc, archive=binding)))
    require(adopt()["code"] != 0 and not dest.exists(), "truncated archive accepted")
    archive.write_bytes(original)
    ref.write_text(json.dumps(doc))
    adopted = adopt()["result"]
    restored = dest / note.name
    require(restored.read_bytes() == data and stat.S_IMODE(restored.stat().st_mode) == 0o750
            and Path(adopted["working_directory"]) == dest / "repo" and (dest / "repo").is_dir()
            and not (dest / "deps").exists(), "restored file, mode or working directory")
    with workspace(binary, adopted["workspace_id"], remote) as s3:
        get(s3, "omit/odd?", bucket="primary", status=404)
        obj = s3.get_object(Bucket="extra", Key="omit/odd?")
        require(obj["Body"].read() == b"extra" and obj["Metadata"]["project"] == "private-value"
                and obj["ContentType"] == "application/custom", "extra bucket or metadata")
    print("PASS", client.__name__, "checkpoint requests and independent adoption", flush=True)


if __name__ == "__main__":
    sys.path.insert(0, str(PACKAGES / "stow-s3-py/src"))
    check_editor(Path(sys.argv[1]).resolve(strict=True))
    for adapter in (typescript, python):
        with TemporaryDirectory() as folder:
            scenario(adapter, Path(sys.argv[1]).resolve(strict=True), Path(folder).resolve())
