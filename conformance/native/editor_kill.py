"""Kill a native workspace editor after dispatch, before its reply can drain."""

import hashlib
import json
import os
import resource
import select
import signal
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager
from pathlib import Path

from checkpoints import command
from listeners import prepare_workspace
from mcp_checkpoint import session, tool
from native_process import child_env
from stores import require

NOTE = "docs/note.txt"
SAVE = "stow_workspace_file_save"
RESOLVE = "stow_workspace_file_resolve_save"


def save(text, key="kill", path=NOTE):
    return dict(path=path, request_key=key, text=text, replace=True)


@contextmanager
def baseline(binary, before):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        wid, registry = prepare_workspace(binary, root, NOTE, "initial")
        flags = ["--registry-dir", registry, "--workspace-id", wid, "--timeout", "10s",
                 "--workspace-files", "--workspace-edit", "--read-root", "docs",
                 "--write-root", "docs", "--coordination", "host_quiesced"]
        with session(binary, *flags) as client:
            ack = tool(client, SAVE, save(before, "ack"))
            require(ack["outcome"] == "committed" and ack["generation"], "missing baseline ack")
        work = root / "workspace"
        receipt = work / ".stow/file-saves/receipts" / (hashlib.sha256(b"kill").hexdigest() + ".json")
        yield work, receipt, flags, ack, wid, registry


@contextmanager
def limited_save(binary, flags, limit, text):
    # The child execs the candidate with its own file size limit. Leave both
    # pipes open: the large reply ID blocks the writer after the save dispatch.
    args = [sys.executable, "-B", __file__, "--child", str(limit), binary, "mcp", *flags]
    message = {"jsonrpc": "2.0", "id": "k" * 200000, "method": "tools/call",
               "params": {"name": SAVE, "arguments": save(text)}}
    with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          env=child_env(), bufsize=0) as process:
        try:
            deadline = time.monotonic() + 15
            wire = memoryview((json.dumps(message) + "\n").encode())
            os.set_blocking(process.stdin.fileno(), False)
            while wire:
                require(select.select([], [process.stdin], [], max(0, deadline - time.monotonic()))[1],
                        "save dispatch write timed out")
                wire = wire[os.write(process.stdin.fileno(), wire):]
            require(select.select([process.stdout], [], [], max(0, deadline - time.monotonic()))[0]
                    and process.stdout.read(1) == b"{", "missing dispatch barrier")
            yield
        finally:
            process.kill()
            require(process.wait(timeout=5) == -signal.SIGKILL, "editor escaped SIGKILL")


def recover(binary, flags, wid, registry, name, ack, generation, text, outcome):
    if name != "terminal":
        for verb in ("resume", "checkpoint", "destroy"):
            command(binary, verb, "--registry-dir", registry, "--id", wid, refuse=True)
        flags = [*flags, "--recover-file-saves"]
    with session(binary, *flags) as client:
        prior = tool(client, RESOLVE, {"path": NOTE, "request_key": "ack"})
        require(prior == {**ack, "replayed": True}, f"{name}: lost prior receipt")
        for op, args in ((RESOLVE, {"path": NOTE, "request_key": "kill"}), (SAVE, save(text))):
            reply = tool(client, op, args, expect_error=outcome != "committed")
            require(reply["outcome"] == outcome, f"{name}: {op}: {reply}")
            if outcome == "committed":
                require(reply["generation"] == generation and reply["replayed"] is True,
                        f"{name}: wrong generation")
        if outcome == "unknown":
            blocked = tool(client, SAVE, save("must not publish", "different"), expect_error=True)
            require(blocked["outcome"] == "unknown", "admitted another save")


def cut(binary, name, phase, before, text, outcome, limit):
    with baseline(binary, before) as (work, receipt, flags, ack, wid, registry):
        index = work / ".stow/index.json"
        pending = work / ".stow/file-saves/pending.json"
        payload = work / NOTE
        if name == "published":
            with session(binary, *flags) as client:
                for i in range(5):
                    key = f"pad-{i:02d}"
                    tool(client, SAVE, save("pad", key, "docs/" + key + "x" * 200))
            require(index.stat().st_size > limit, "index too small for publication fault")
        original, old_index = payload.stat(), index.read_bytes()
        evidence, absent = (receipt, pending) if name == "terminal" else (pending, receipt)
        with limited_save(binary, flags, limit, text):
            require(not os.path.lexists(absent), f"{name}: conflicting evidence")
            raw = evidence.read_bytes()
            record = json.loads(raw)
            gen = record["planned_entry"]["version_id"]
            require(record["phase"] == phase and gen, f"{name}: wrong phase or missing generation")
            indexed = name in ("indexed", "terminal")
            require(gen.encode() in index.read_bytes() if indexed else index.read_bytes() == old_index,
                    f"{name}: wrong index at cut")
            at_cut = payload.stat()
            untouched = name in ("prepared", "publishing")
            expected = before if untouched else text
            require(os.path.samestat(original, at_cut) == untouched and payload.read_bytes() == expected.encode(),
                    f"{name}: payload identity or bytes at cut")
        require(evidence.read_bytes() == raw, f"{name}: lost evidence")
        recover(binary, flags, wid, registry, name, ack, gen, text, outcome)
        if outcome == "unknown":
            require(pending.read_bytes() == raw and not os.path.lexists(receipt), "lost unknown intent")
        else:
            require(not os.path.lexists(pending) and gen.encode() in receipt.read_bytes(), "lost receipt")
        final = index.read_bytes()
        require(gen.encode() in final if outcome == "committed" else final == old_index, "wrong index")
        after = payload.stat()
        require(os.path.samestat(at_cut, after) and after.st_mtime_ns == at_cut.st_mtime_ns
                and payload.read_bytes() == expected.encode(), f"{name}: recovery rewrote payload")
        print(f"verified editor SIGKILL {name}: {outcome}", flush=True)


def check(binary):
    with baseline(binary, "before") as (_, receipt, flags, _, _, _):
        with session(binary, *flags) as client:
            tool(client, SAVE, save("after"))
        raw = receipt.read_bytes()
        plan, proof = raw.split(b',"published":', 1)
        require(b',"meta":' in proof, "missing publication proof")
        prepared = len(plan + b"}") + len("prepared") - len("committed")
        published = len(raw.split(b',"meta":', 1)[0] + b"}") + 32
    cut(binary, "prepared", "prepared", "before", "after", "not_committed", prepared)
    cut(binary, "publishing", "publishing", "before", "x" * 8192, "unknown", 4096)
    cut(binary, "bytes", "publishing", "before", "after", "unknown", prepared + 32)
    cut(binary, "bytes-same", "publishing", "after", "after", "unknown", prepared + 32)
    for name in ("published", "indexed"):
        cut(binary, name, "published", "before", "after", "committed", published)
    cut(binary, "terminal", "committed", "before", "after", "committed", 65536)
    print(f"editor binary {binary}")


if __name__ == "__main__":
    if sys.argv[1:2] == ["--child"]:
        limit = int(sys.argv[2])
        signal.signal(signal.SIGXFSZ, signal.SIG_IGN)
        resource.setrlimit(resource.RLIMIT_FSIZE, (limit, limit))
        os.execv(sys.argv[3], sys.argv[3:])
    check(Path(sys.argv[1]).resolve(strict=True))
