"""Pinned native startup controls. Compile faults in a disposable source copy only."""

import json
import os
import select
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path
from urllib.parse import urlsplit

from downloads import Downloads, require
from listeners import localhost_tls, prepare_workspace
from native_process import child_env

ROOT = Path(__file__).resolve().parents[2]
MARKERS = (b"STOW_READY", b"access_key", b"accessKeyId", b"secretAccessKey", b"protocolVersion")


def inject(app, filename, old, new):
    path = app / (filename + ".blood")
    text = path.read_text()
    require(text.count(old) == 1, "startup fault seam changed")
    path.write_text(text.replace(old, new))


def fault_binary(base):
    source = base / "blood"
    shutil.copytree(ROOT / "blood", source, ignore=shutil.ignore_patterns("target", ".blood"))
    app = source / "app"
    # Two shards queue shutdown. Other counts select pool or TLS failure.
    # Force workspace through the later-shard case even on a single-worker host.
    inject(app, "workspace_serve", "resolve_http_shards(0i64)",
           "if max_concurrent == 5 { 5u64 } else { 3u64 }")
    inject(app, "http_shards", "fn prepare()", "fn prepare(bad_key: bool)")
    inject(app, "http_server", "fn prepare()", "fn prepare(bad_key: bool)")
    inject(app, "http_server", "let .Ok(identity) = load_tls_server(cli)", """
        let options = cli.clone()
        if bad_key { options.tls_key = "/dev/null" }
        let .Ok(identity) = load_tls_server(options)""")
    inject(app, "http_shards", "ShardRunner.prepare()",
           "ShardRunner.prepare(shards == 4 && handles.len() == 1)")
    inject(app, "http_shards", "let .Some(pool) = open_worker_pool(config, shards) else", """
        let fail_pool = shards == 1 || (shards == 3 && handles.len() == 1)
        let opened = if fail_pool { Option.None<http.WorkerPool> } else { open_worker_pool(config, shards) }
        let .Some(pool) = move opened else""")
    inject(app, "http_shards", "needs { ShardRunner, std.os.Libc",
           "needs { ShardRunner, std.sys.Stdio, std.os.Libc")
    inject(app, "http_shards", "handles.push_linear(server.handle())",
           'std.sys.Stdio.eprintln("prepared pool")\n        handles.push_linear(server.handle())')
    inject(app, "http_shards", "    let pending = std.sys.Signals.wait", """
    if shards == 2 { std.sys.Process.kill(std.sys.Process.pid().to_u64(), 15) ?? () }
    let pending = std.sys.Signals.wait""")
    for name in ("http_server", "http_shards"):
        inject(app, name, "needs { ShardRunner,", "needs { ShardRunner, std.sys.Process,")
    inject(app, "http_shards", "    announce()?",
           '    announce()?\n    std.sys.Stdio.eprintln("enter reactors")')
    for name, var in (("workspace_serve", "packed"), ("http_server", "move pair")):
        bound = "let (servers, port) = " + var
        inject(app, name, bound, bound + '\n    std.sys.Stdio.eprintln("bound ${port}")')
    # Count completed disposal calls before process teardown can mask a leak.
    inject(app, "http_shards", "move ch: std.sync.Channel<PreparedShard>) needs { std.sys.Net }",
           "move ch: std.sync.Channel<PreparedShard>) needs { std.sys.Net, std.sys.Stdio }")
    inject(app, "http_shards", "{ discard_shard(move item) }",
           '{ discard_shard(move item); std.sys.Stdio.eprintln("disposed pool") }')
    inject(app, "http_server", "move ch: std.sync.Channel<tls.TlsServer>) {",
           "move ch: std.sync.Channel<tls.TlsServer>) needs { std.sys.Stdio } {")
    inject(app, "http_server", "{ item.close() }",
           '{ item.close(); std.sys.Stdio.eprintln("disposed TLS") }')
    sys.path.insert(0, str(ROOT / "scripts"))
    import http507
    http507.prepare(source)
    binary = base / "fault"
    subprocess.run([os.environ["BLOOD"], "build", "stow_blood.main", "--offline", "-o", binary],
                   cwd=source, check=True, timeout=240)
    return binary


def rebind(port):
    with socket.socket() as sock:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind(("127.0.0.1", port))
        sock.listen()


def refused(binary, args, descriptor, pools, error):
    with tempfile.TemporaryFile() as record:
        fd = record.fileno()
        command = [binary, *args, *(["--ready-fd", str(fd)] if descriptor else [])]
        result = subprocess.run(command, pass_fds=(fd,), capture_output=True, env=child_env(), timeout=15)
        record.seek(0)
        require(result.returncode == (1 if error else 0) and error in result.stderr, "wrong startup refusal")
        require(not record.read() and not result.stdout, "early startup output")
        require(not any(item in result.stderr for item in (*MARKERS, b"enter reactors")), "startup escaped")
        lines = result.stderr.splitlines()
        require(lines.count(b"prepared pool") == pools, "wrong failure position")
        require(lines.count(b"disposed pool") == pools, "pool disposal")
        identities = pools + int(error == b"worker pool") if "--tls-cert" in args else 0
        require(lines.count(b"disposed TLS") == identities, "TLS disposal")
        port, = [int(line.split()[1]) for line in lines if line.startswith(b"bound ")]
        rebind(port)


def broken(binary, args, descriptor, closed, traced=False):
    read, write = os.pipe()
    os.close(read)
    try:
        with open(os.devnull, "rb") as readonly:
            fd = write if closed else readonly.fileno()
            command = [binary, *args, *(["--ready-fd", str(fd)] if descriptor else [])]
            result = subprocess.run(command, pass_fds=(fd,), stdout=subprocess.PIPE if descriptor else fd,
                                    stderr=subprocess.PIPE, env=child_env(), timeout=15)
            require(not any(item in result.stderr + (result.stdout or b"") for item in MARKERS),
                    "credentials escaped on write failure")
            require((result.returncode == 1 and b"failed to write read" in result.stderr)
                    or (closed and result.returncode == -signal.SIGPIPE), "wrong output refusal")
            if traced:
                lines = result.stderr.splitlines()
                port, = [int(line.split()[1]) for line in lines if line.startswith(b"bound ")]
                rebind(port)
                require(b"enter reactors" not in lines, "served on output refusal")
                if result.returncode == 1:
                    require(lines.count(b"disposed pool") == 5, "output refusal pool disposal")
                    if "--tls-cert" in args:
                        require(lines.count(b"disposed TLS") == 5, "output refusal TLS disposal")
    finally:
        os.close(write)


def successful(binary, args, descriptor, workspace, tls):
    read, write = os.pipe()
    with os.fdopen(read, "rb") as stream, os.fdopen(write, "wb") as output, tempfile.TemporaryFile() as other:
        command = [binary, *args, *(["--ready-fd", str(write)] if descriptor else [])]
        with subprocess.Popen(command, env=child_env(), pass_fds=(write,), stdout=other if descriptor else write,
                              stderr=subprocess.PIPE) as process:
            output.close()
            try:
                deadline = time.monotonic() + 15
                data = b""
                legacy = not workspace and not descriptor
                while not data.endswith(b"\n") or (legacy and b"STOW_READY " not in data):
                    require(len(data) < 65536 and select.select([stream], [], [], max(0, deadline - time.monotonic()))[0],
                            "readiness deadline")
                    block = os.read(read, 4096)
                    require(block, "early exit")
                    data += block
                if legacy:
                    line = data.splitlines()[-1]
                    require(line.startswith(b"STOW_READY "), "legacy prefix")
                    ready = dict(field.split("=", 1) for field in line.decode().split()[1:])
                    require(list(ready) == ["endpoint", "access_key", "secret_key", "mode"], "legacy fields")
                else:
                    ready = json.loads(data)
                    if workspace:
                        require(ready["version"] == 1 and ready["workspace_id"] == args[3], "workspace framing")
                    else:
                        require(ready["protocolVersion"] == 1 and ready["capabilities"]["multipart"], "session framing")
                        ready.update(access_key=ready["accessKeyId"], secret_key=ready["secretAccessKey"])
                client = Downloads(ready, tls)
                if not workspace:
                    client.seed("seed.txt", b"seed")
                require(client.request("GET", "seed.txt", 200)[0] == b"seed", "signed read")
                process.send_signal(signal.SIGTERM if descriptor else signal.SIGINT)
                require(process.wait(timeout=15) == 0, "shutdown")
                other.seek(0)
                require(not stream.read() and data.count(b"STOW_READY ") == int(legacy), "duplicate record")
                logs = other.read() + process.stderr.read()
                require(not any(item in logs for item in MARKERS), "wrong stream")
                rebind(urlsplit(ready["endpoint"]).port)
            finally:
                if process.poll() is None:
                    process.kill()
                    process.wait()


def main(binary, base):
    fault = fault_binary(base)
    cert, key, context = localhost_tls(base)
    wid, registry = prepare_workspace(binary, base)
    for mode in ("plain", "tls", "workspace"):
        workspace = mode == "workspace"
        tls = context if mode == "tls" else None
        args = ["workspace", "serve", "--id", wid, "--registry-dir", registry] if workspace else [
            "serve", "--backend=memory", "--host=127.0.0.1", "--port=0"]
        if tls:
            args += ["--tls-cert", cert, "--tls-key", key]
        for descriptor in (False, True):
            if not workspace:
                refused(fault, [*args, "--http-shards=2"], descriptor, 2, b"")
                refused(fault, [*args, "--http-shards=1"], descriptor, 0, b"worker pool")
            refused(fault, args if workspace else [*args, "--http-shards=3"], descriptor, 1, b"worker pool")
            if tls:
                refused(fault, [*args, "--http-shards=4"], descriptor, 1, b"TLS configuration")
            normal = args if workspace else [*args, "--http-shards=2"]
            for closed in (False, True):
                broken(binary, normal, descriptor, closed)
                option = "--max-concurrent-requests" if workspace else "--http-shards"
                broken(fault, [*args, option, "5"], descriptor, closed, traced=True)
            successful(binary, normal, descriptor, workspace, tls)
            print("PASS", mode, "fd" if descriptor else "stdout", "startup and signed read", flush=True)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        main(Path(sys.argv[1]).resolve(), Path(directory))
