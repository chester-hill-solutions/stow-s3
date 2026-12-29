"""Native parent-watch, lock and shared-store checks after make build blood-app-plain blood-build."""

import fcntl
import os
import signal
import subprocess
import sys
import tempfile
from functools import partial
from pathlib import Path

from checkpoints import snapshot
from identity import ROOT
from listeners import prepare_workspace
from native_process import child_env, run, running, server
from receipts import run_verified
from stores import get, ok, refuse_serve, require, s3_client, store

PARENTS = (
    "TestBloodServeExitsWhenParentGone",
    "TestBloodWorkspaceServeExitsWhenParentGone",
)
REQUIRED = (
    *PARENTS,
    "TestStoreLockExcludesAnotherProcess",
    "TestPlainEmbeddedReopen",
    "TestEmbeddedRevisions",
)


def sdk_read(ready, seed):
    with s3_client(ready) as client:
        if seed:
            require(get(client, "seed.txt", bucket="workspace")[0] == b"seed", "workspace reopen")
        else:
            ok(client.list_buckets())


def curl_read(ready, seed):
    # Mixed Go test jobs already have curl but no Python SDK environment.
    import re
    from xml.etree import ElementTree

    endpoint = ready["endpoint"].rstrip("/")
    require(re.fullmatch(r"http://127\.0\.0\.1:[0-9]+", endpoint), "expected loopback server")
    key = ready.get("access_key") or ready["access_key_id"]
    secret = ready.get("secret_key") or ready["secret_access_key"]
    url = endpoint + ("/workspace/seed.txt" if seed else "/")
    reply = subprocess.check_output(["curl", "-q", "-fsS", "--noproxy", "*", "--aws-sigv4",
                                     "aws:amz:us-east-1:s3", "-u", f"{key}:{secret}",
                                     "-w", "%{http_code}", url], env=child_env(), timeout=15)
    require(reply[-3:] == b"200", "expected HTTP 200")
    if seed:
        require(reply[:-3] == b"seed", "workspace reopen")
    else:
        require(ElementTree.fromstring(reply[:-3]).tag.endswith("ListAllMyBucketsResult"), "bucket list")


def parent_exit(binary, workspace, read_ready=sdk_read):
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
                    read_ready(ready, False)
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
            with running(binary, args, workspace=True) as ready:
                read_ready(ready, True)
    print(f"verified parent {'workspace' if workspace else 'memory'} {binary}")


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
    from multipart import refused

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


def parent_probes(read_ready):
    return {
        "TestBloodServeExitsWhenParentGone": partial(parent_exit, workspace=False, read_ready=read_ready),
        "TestBloodWorkspaceServeExitsWhenParentGone": partial(parent_exit, workspace=True, read_ready=read_ready),
    }


def check_processes(binary):
    import editor_kill
    from identity import digest, read
    from qualification import EDITOR_DETAILS, EXPIRY, EXPIRY_DETAILS, READER_DETAILS, reader_probes

    sha = digest(read(binary))
    editor = "TestBloodEditorKillBoundaries"
    expiry = os.getenv("STOW_TEST_READER_EXPIRY") == "1"
    names = (*PARENTS, editor, *READER_DETAILS) + ((EXPIRY,) if expiry else ())
    lines = run_verified(binary, names, {
        **parent_probes(curl_read), editor: editor_kill.check, **reader_probes(expiry),
    })
    expected = [line for name, mode in zip(PARENTS, ("memory", "workspace"))
                for line in (f"RUN {name}", f"verified parent {mode} {binary}", f"PASS {name}")]
    expected.extend([f"RUN {editor}", *EDITOR_DETAILS, f"editor binary {binary}", f"PASS {editor}"])
    for name, details in READER_DETAILS.items():
        expected.extend([f"RUN {name}", *details, f"PASS {name}"])
    if expiry:
        expected.extend([f"RUN {EXPIRY}", *EXPIRY_DETAILS, f"PASS {EXPIRY}"])
    require(lines == expected and digest(read(binary)) == sha, "wrong or incomplete process checks")
    suffix = " including expiry" if expiry else ""
    print(f"Verified parent watches, editor recovery and readers{suffix}: {sha} {binary}")


def probes(executable):
    return {
        **parent_probes(sdk_read),
        "TestStoreLockExcludesAnotherProcess": owner_death,
        "TestPlainEmbeddedReopen": lambda _: exchange(ROOT / "bin/stow-blood-plain", executable),
        "TestEmbeddedRevisions": partial(revisions, executable=executable),
    }


def check_cases(executable):
    run_verified(ROOT / "bin/stow-s3", REQUIRED, probes(executable))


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
    if len(sys.argv) == 1:
        main()
    elif len(sys.argv) == 3 and sys.argv[1] == "--processes":
        check_processes(Path(sys.argv[2]).absolute())
    else:
        sys.exit("usage: lifecycle.py [--processes /path/to/binary]")
