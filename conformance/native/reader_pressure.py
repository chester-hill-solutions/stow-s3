"""Checkpoint reader request deadlines before admission and during stdout pressure."""

import json
import os
import select
import subprocess
import tempfile
import time
from pathlib import Path

from mcp_checkpoint import StdioMCP
from native_process import child_env
from reader import Checkpoint, message, reader, resource
from stores import require


def deadline(binary):
    with tempfile.TemporaryDirectory() as folder:
        cp = Checkpoint(binary, Path(folder))
        slot = cp.registry / ".stow/mcp-locks" / f"{cp.wid}-active-0.lock"
        msg = message(cp.file)
        for http in (False, True):
            with reader(binary, cp.flags("1ns"), http_mode=http) as request:
                resource(request(msg), msg, refuse=True)
                require(not os.path.lexists(slot), "expired read reached admission")
        with reader(binary, cp.flags()) as request:
            require(resource(request(msg), msg) == "saved", "live read failed after deadline refusal")
            require(slot.is_file(), "live read did not take admission slot")
        cp.check_leases(False)
    print("verified reader stdio and HTTP deadlines")


def backpressure(binary):
    with tempfile.TemporaryDirectory() as folder, tempfile.TemporaryFile() as errors:
        cp = Checkpoint(binary, Path(folder))
        args = [binary, "mcp", *cp.flags("250ms", resources_only=False)]
        read_fd, write_fd = os.pipe()
        with os.fdopen(read_fd, "rb", buffering=0) as output, os.fdopen(write_fd, "wb", buffering=0) as writer:
            os.set_blocking(write_fd, False)
            filled = 0
            while True:
                try:
                    filled += os.write(write_fd, bytes(512))
                except BlockingIOError:
                    break
            os.set_blocking(write_fd, True)
            require(filled > 0, "stdout pipe was not filled")
            end = time.monotonic() + 10
            with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=writer,
                                  stderr=errors, env=child_env()) as process:
                writer.close()
                process.stdout = output
                client = StdioMCP(process, errors)
                try:
                    msg = message(cp.file)
                    client._send(msg)
                    time.sleep(1)  # Same forced hold as the original, beyond the 250 ms deadline.
                    cp.check_leases(True)
                    while filled:
                        require(select.select([output], [], [], max(0, end - time.monotonic()))[0],
                                "timed out draining padding")
                        chunk = output.read(min(filled, 65536))
                        require(chunk and not any(chunk), "missing stdout padding")
                        filled -= len(chunk)
                    late = client._line(end - time.monotonic())
                    require(b"saved" not in late, "late reply disclosed saved bytes")
                    resource(json.loads(late), msg, refuse=True)
                    fresh = message(cp.file, 2)
                    client._send(fresh)
                    reply = json.loads(client._line(end - time.monotonic()))
                    require(resource(reply, fresh) == "saved", "expiry retired the attachment")
                finally:
                    process.kill()
                    process.wait(timeout=5)
        cp.check_leases(False)
    print("verified reader backpressure and reuse")
