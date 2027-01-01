"""Checkpoint reader retention while pruning and draining a read at stdin EOF."""

import json
import subprocess
import tempfile
from pathlib import Path

from checkpoints import command
from native_process import child_env
from reader import Checkpoint, message, reader, resource
from stores import require


def prune(binary):
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        cp = Checkpoint(binary, root)
        record = cp.registry / f"{cp.wid}.json"
        original = Path(json.loads(record.read_text())["dir"])
        require(original.is_absolute() and original.resolve() == (root / "workspace").resolve(),
                "unexpected workspace directory")
        with reader(binary, cp.flags()) as request:
            cp.check_leases(True)
            original.rename(root / "workspace.moved")
            result = json.loads(command(binary, "prune", "--registry-dir", cp.registry, "--include-adopted"))
            entries = [item for item in result["results"] if item["id"] == cp.wid]
            require(result["removed"] == 0 and len(entries) == 1 and entries[0]["removed"] is False
                    and record.is_file(), f"prune removed attached workspace: {result!r}")
            msg = message(cp.file)
            require(resource(request(msg), msg) == "saved", "reader lost data during prune")
        cp.check_leases(False)
    print("verified reader prune")


def close_with_read(binary):
    with tempfile.TemporaryDirectory() as folder:
        cp = Checkpoint(binary, Path(folder), "a" * 131073)
        msg = message(cp.base + "ranges/v1/YS50eHQ/65535/2")

        def check(reply):
            require(json.loads(resource(reply, msg))["text"] == "aa", "incomplete range read")

        # communicate writes the single request and closes stdin without waiting for a reply.
        output = subprocess.check_output([binary, "mcp", *cp.flags()], env=child_env(),
                                         input=(json.dumps(msg) + "\n").encode(), timeout=10)
        check(json.loads(output))
        cp.check_leases(False)
        with reader(binary, cp.flags()) as request:
            check(request(msg))
        cp.check_leases(False)
    print("verified reader EOF and reattachment")
