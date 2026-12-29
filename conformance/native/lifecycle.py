"""Native parent-watch, lock and shared-store checks after make build blood-app-plain blood-build."""

import fcntl
import io
import signal
import subprocess
import sys
import tempfile
from contextlib import redirect_stdout
from functools import partial
from pathlib import Path

from checkpoints import snapshot
from checks import run_required
from identity import ROOT
from listeners import prepare_workspace
from multipart import refused
from native_process import child_env, run, running, server
from receipts import verify
from stores import get, ok, refuse_serve, require, s3_client, store

REQUIRED = (
    "TestBloodServeExitsWhenParentGone",
    "TestBloodWorkspaceServeExitsWhenParentGone",
    "TestStoreLockExcludesAnotherProcess",
    "TestPlainEmbeddedReopen",
    "TestEmbeddedRevisions",
)


def parent_exit(binary, workspace):
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        args = ["serve", "--port", "0", "--backend", "memory"]
        if workspace:
            wid, registry = prepare_workspace(binary, root)
            identity = ["--id", wid, "--registry-dir", registry]
            args = ["workspace", "serve", *identity]
        # The watched PID is a sibling, not the server's actual parent. Both
        # belong to this harness. EOF releases the sibling only after readiness.
        with subprocess.Popen(["cat"], stdin=subprocess.PIPE, env=child_env()) as watched:
            try:
                with server(binary, [*args, "--parent-pid", str(watched.pid)], workspace=workspace) as (ready, app):
                    with s3_client(ready) as client:
                        ok(client.list_buckets())
                    if workspace:
                        run(binary, "workspace", "checkpoint", *identity, home=root)
                        for op in ("serve", "resume", "destroy"):
                            run(binary, "workspace", op, *identity, refusal="live session", home=root)
                    require(app.poll() is None and watched.poll() is None, "premature exit")
                    watched.stdin.close()
                    require(watched.wait(timeout=2) == 0, "watched PID failed")
                    require(app.wait(timeout=5) == 0, "server failed on parent exit")
            finally:
                if watched.poll() is None:
                    watched.kill()
        if workspace:
            with running(binary, args, workspace=True) as ready, s3_client(ready) as client:
                require(get(client, "seed.txt", bucket="workspace")[0] == b"seed", "workspace reopen")


def busy(binary, root):
    before = snapshot(root)
    refuse_serve(binary, root, "data directory is already in use")
    require(snapshot(root) == before, "refused opener changed the store")


def owner_death(binary):
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        with (root / ".stow.lock").open("wb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            busy(binary, root)
        args = ["serve", "--port", "0", "--data-dir", root]
        with server(binary, args, expected_exit=-signal.SIGKILL) as (ready, app):
            with s3_client(ready) as client:
                ok(client.create_bucket(Bucket="persist"))
            busy(binary, root)
            app.kill()
            require(app.wait(timeout=5) == -signal.SIGKILL, "owner was not killed")
        with store(binary, root) as client:
            ok(client.head_bucket(Bucket="persist"))


def fixture(executable, root, *mode):
    result = subprocess.check_output([executable, root, *mode], env=child_env(), timeout=30, text=True)
    require(result == (mode[0] if mode else "revisions") + " OK\n", "missing C fixture receipt")


def exchange(plain, executable):
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        target = dict(Bucket="persist", Key="dir/object.txt")
        with store(plain, root) as client:
            ok(client.create_bucket(Bucket="persist"))
            tag = ok(client.put_object(**target, Body=b"durable", ContentType="text/plain",
                                       Metadata={"owner": "blood"}))["ETag"]
            fixture(executable, root, "busy")
        require(b"ZHVyYWJsZQ==" not in (root / "state.json").read_bytes() and
                [p.read_bytes() for p in (root / "bodies").iterdir()] == [b"durable"], "expected one raw body")
        with store(plain, root) as client:
            data, meta = get(client, target["Key"], bucket="persist")
            require(data == b"durable" and meta["ETag"] == tag and
                    meta["ContentType"] == "text/plain" and meta["Metadata"] == {"owner": "blood"},
                    "plain reopen lost bytes, ETag or metadata")
            require([b["Name"] for b in client.list_buckets()["Buckets"]] == ["persist"], "bucket list")
            with refused("PreconditionFailed", 412):
                client.put_object(**target, Body=b"wrong", IfNoneMatch="*")
        fixture(executable, root, "exchange")
        with store(plain, root) as client:
            data, meta = get(client, target["Key"], bucket="persist")
            require(data == b"a\n\0" and meta["Metadata"] == {"owner": "embedded"}, "embedded write lost")
            require(get(client, target["Key"], bucket="persist", Range="bytes=1-9", status=206)[0] == b"\n\0",
                    "clipped HTTP range differs")
        require((root / "state.json").is_file() and not (root / ".multipart").exists(), "wrong layout")


def revisions(_, executable):
    with tempfile.TemporaryDirectory() as folder:
        fixture(executable, Path(folder))


def probes(executable):
    return {
        "TestBloodServeExitsWhenParentGone": partial(parent_exit, workspace=False),
        "TestBloodWorkspaceServeExitsWhenParentGone": partial(parent_exit, workspace=True),
        "TestStoreLockExcludesAnotherProcess": owner_death,
        "TestPlainEmbeddedReopen": lambda _: exchange(ROOT / "bin/stow-blood-plain", executable),
        "TestEmbeddedRevisions": partial(revisions, executable=executable),
    }


def check_cases(executable):
    output = io.StringIO()
    try:
        with redirect_stdout(output):
            run_required(ROOT / "bin/stow-s3", REQUIRED, probes(executable))
    finally:
        print(output.getvalue(), end="")
    verify(REQUIRED, output.getvalue().splitlines(), sys.platform, require_runs=True)


def main():
    bridge = ROOT / "internal/storage/blood"
    target = ROOT / "blood/target"
    with tempfile.TemporaryDirectory() as folder:
        executable = Path(folder) / "revisions"
        subprocess.run(["cc", "-O2", "-I", bridge, "-I", target, bridge / "testdata/revisions.c",
                        target / "libstow_blood.a", "-o", executable,
                        *(["-lpthread", "-ldl", "-lm"] if sys.platform == "linux" else [])],
                       check=True, timeout=60)
        check_cases(executable)


if __name__ == "__main__":
    main()
