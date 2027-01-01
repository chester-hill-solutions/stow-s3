"""Real checkpoint reader integrity, lease and idle-expiry probes (loopback only)."""

import argparse
import fcntl
import http.client
import json
import re
import select
import signal
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from datetime import datetime
from pathlib import Path

from checkpoints import command
from listeners import prepare_workspace
from mcp_checkpoint import StdioMCP, session
from native_process import child_env, run
from stores import require


def leases(registry, wid, checkpoint, held):
    for name, key in (("readers", wid), ("checkpoint-locks", checkpoint)):
        with (registry / ".stow" / name / "capture-locks" / (key + ".lock")).open("rb") as file:
            try:
                fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                require(held, f"leaked {name} lock")
            else:
                require(not held, f"missing {name} lock")


@contextmanager
def reader(binary, flags, http_mode=False):
    if not http_mode:
        with session(binary, *flags) as client:
            def request(message):
                client._send(message)
                return json.loads(client._line(10))
            yield request
        return

    with subprocess.Popen([binary, "mcp", *flags, "--http-addr", "127.0.0.1:0"],
                          env=child_env(), stdout=subprocess.PIPE, bufsize=0) as process:
        try:
            require(select.select([process.stdout], [], [], 10)[0], "no HTTP reader")
            match = re.fullmatch(rb"mcp http listening on http://127\.0\.0\.1:(\d+)\n",
                                 process.stdout.readline(256))
            require(match, "invalid reader address")

            def request(message):
                connection = http.client.HTTPConnection("127.0.0.1", int(match[1]), timeout=10)
                try:
                    connection.request("POST", "/", json.dumps(message), {
                        "Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
                    response = connection.getresponse()
                    require(response.status == 200, f"HTTP {response.status}")
                    return json.loads(response.read())
                finally:
                    connection.close()
            yield request
        finally:
            process.kill()
            process.wait(timeout=5)


def lifecycle(binary, flags, registry, wid, checkpoint):
    run(binary, "mcp", *flags, "--read-root", "missing", home=registry.parent,
        refusal="checkpoint resources unavailable")
    leases(registry, wid, checkpoint, False)
    with session(binary, *flags):
        leases(registry, wid, checkpoint, True)
    leases(registry, wid, checkpoint, False)
    with tempfile.TemporaryFile() as errors, subprocess.Popen(
        [binary, "mcp", *flags], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        stderr=errors, env=child_env()
    ) as process:
        try:
            uri = f"stow://workspaces/{wid}/checkpoints/{checkpoint}/v1"
            client = StdioMCP(process, errors)
            require(client.request("resources/read", {"uri": uri})["contents"], "reader not ready")
            leases(registry, wid, checkpoint, True)
        finally:
            process.kill()
            require(process.wait(timeout=5) == -signal.SIGKILL, "reader escaped SIGKILL")
    leases(registry, wid, checkpoint, False)
    print("verified reader setup refusal, graceful close and SIGKILL lease release")


class Checkpoint:
    def __init__(self, binary, root, data="saved", *, second=False):
        self.wid, self.registry = prepare_workspace(binary, root, "a.txt", data)
        if second:
            (root / "workspace/b.txt").write_text("saved")
        self.capture = ("checkpoint", "--registry-dir", self.registry, "--id", self.wid)
        self.ident = json.loads(command(binary, *self.capture))["checkpoint_id"]
        require(self.ident, "missing checkpoint ID")
        self.base = f"stow://workspaces/{self.wid}/checkpoints/{self.ident}/"
        self.file = self.base + "files/YS50eHQ"

    def flags(self, timeout="10s", *, resources_only=True):
        args = ["--registry-dir", self.registry, "--workspace-id", self.wid, "--timeout", timeout,
                "--workspace-files", "--checkpoint-id", self.ident]
        return args + (["--resources-only"] if resources_only else [])

    def check_leases(self, held):
        leases(self.registry, self.wid, self.ident, held)


def message(uri, number=1):
    return {"jsonrpc": "2.0", "id": number, "method": "resources/read", "params": {"uri": uri}}


def resource(response, request, *, refuse=False):
    require(response["jsonrpc"] == "2.0" and response["id"] == request["id"], "wrong reply")
    if refuse:
        require(isinstance(response.get("error"), dict) and "result" not in response,
                "reader disclosed refused data")
        return
    require("error" not in response, str(response.get("error")))
    item, = response["result"]["contents"]
    require(item["uri"] == request["params"]["uri"], "wrong URI")
    return item["text"]


def check(binary, root, mode):
    integrity = mode == "integrity"
    data = "x" * 65535 + "AB" + "y" * 65536 if integrity else "saved"
    cp = Checkpoint(binary, root, data, second=True)
    wid, registry, checkpoint = cp.wid, cp.registry, cp.ident
    flags = cp.flags()
    number = 100

    def read(path, refuse=False):
        nonlocal number
        number += 1
        msg = message(cp.base + path, number)
        return resource(request(msg), msg, refuse=refuse)

    if integrity:
        lifecycle(binary, flags, registry, wid, checkpoint)
    with reader(binary, flags, mode == "http") as request:
        overview = json.loads(read("v1"))
        leases(registry, wid, checkpoint, True)
        if integrity:
            directory = registry / "checkpoints" / checkpoint
            file = directory / "files/a.txt"
            window = "ranges/v1/YS50eHQ/65535/2"
            require(json.loads(read(window))["text"] == "AB", "cross-block bytes")
            require(read("files/Yi50eHQ") == "saved", "second file")
            require(json.loads(read("ranges/v1/YS50eHQ/131073/1"))["length"] == 0, "EOF")
            file.chmod(0o777)
            read(window, refuse=True)
            file.write_text(data[:-1] + "z")
            file.chmod(0o400)
            read(window, refuse=True)
            file.chmod(0o600)
            file.write_text(data)
            file.chmod(0o400)
            require(json.loads(read(window))["text"] == "AB", "restored range")
            old = directory.rename(directory.with_suffix(".old"))
            directory.mkdir(mode=0o700)
            for name in ("files", "manifest.json"):
                (old / name).rename(directory / name)
            read(window, refuse=True)
        else:
            expires = datetime.fromisoformat(overview["expires_at"].replace("Z", "+00:00")).timestamp()
            require(240 <= expires - time.time() <= 300, "wrong lifetime")
            require(json.loads(command(binary, *cp.capture))["checkpoint_id"], "second checkpoint failed")
            run(binary, "workspace", "destroy", "--registry-dir", registry, "--id", wid,
                home=root, refusal="live session")
            print(f"reader {mode}: both leases held until {overview['expires_at']}", file=sys.stderr, flush=True)
            time.sleep(max(0, expires + 2 - time.time()))
            leases(registry, wid, checkpoint, False)
            read("v1", refuse=True)
            with reader(binary, flags) as request:
                require(read("files/YS50eHQ") == "saved", "fresh reader failed")
    leases(registry, wid, checkpoint, False)
    return mode


def probe(binary, mode):
    with tempfile.TemporaryDirectory() as tmp:
        require(check(binary, Path(tmp), mode) == mode, "incomplete reader check")
    if mode == "integrity":
        print("verified reader integrity", flush=True)
    else:
        return mode


def expiry(binary):
    with ThreadPoolExecutor(4) as pool:
        jobs = [(mode, pool.submit(probe, binary, mode)) for mode in ("http", "stdio", "stdio", "stdio")]
        for mode, job in jobs:
            require(job.result() == mode, "wrong expiry transport")
            print(f"verified reader {mode}", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--expiry", action="store_true", help="also wait out actual five-minute leases")
    args = parser.parse_args()
    probe(args.binary, "integrity")
    if args.expiry:
        expiry(args.binary)
