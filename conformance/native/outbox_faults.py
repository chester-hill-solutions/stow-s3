"""Interrupt signed mutations on either side of local publication."""
import hashlib
import signal
import sys
from pathlib import Path
from threading import Event, Thread

from botocore.exceptions import ClientError, ConnectionClosedError

from concurrency import loopback_proxy
from native_process import server
from offline import BODIES
from readback import absent, admin, local_pair, pair_server, stored_meta
from stores import get, require, s3_client, store


def no_intent(client):
    snapshot = admin(client)
    require(not snapshot["outbox_entries"] and not snapshot["outbox_prepared"],
            "failed mutation left an intent")


def refused(binary, root, origin, fault):
    key = fault
    calls = []

    def permit(method, path, headers):
        calls.append((method, path))
        return method == "GET"

    with loopback_proxy(origin["endpoint"], permit) as (endpoint, _, _):
        pair = dict(origin, endpoint=endpoint)
        with local_pair(binary, pair, root) as client:
            require(absent(client, key), "expected confirmed absence")
        journal = root / "cache/outbox.json"
        valid = journal.read_bytes()
        require(valid.startswith(b"STOWOUT4"), "missing original provenance")
        damaged = {"empty": b"", "truncated": valid[:-1]}.get(fault)
        executable, prefix = binary, []
        if damaged is None:
            # Exhaust only the child's file budget. Small journal records fit;
            # the 68,000-byte payload cannot finish. No shared volume is filled.
            executable = Path(sys.executable)
            prefix = ["-ISB", "-c", "import os,resource,signal,sys;"
                      "signal.signal(signal.SIGXFSZ, signal.SIG_IGN);"
                      "resource.setrlimit(resource.RLIMIT_FSIZE,(4096,4096));"
                      "os.execv(sys.argv[1],sys.argv[1:])", binary]
        with pair_server(executable, pair, root, mirror=True, prefix=prefix) as (ready, _), \
                s3_client(ready) as client:
            if damaged is not None:
                journal.write_bytes(damaged)
            try:
                client.put_object(Bucket="bucket", Key=key, Body=BODIES["map.bin"], IfNoneMatch="*")
            except ClientError as error:
                require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 500
                        and error.response["Error"]["Code"] == "InternalError"
                        and "local mutation completed" not in str(error), str(error))
            else:
                raise AssertionError(f"{fault}: reported success")
            if damaged is None:
                no_intent(client)
        if damaged is not None:
            for _ in range(2):
                try:
                    with local_pair(binary, pair, root, mirror=True):
                        raise AssertionError("accepted damaged journal")
                except RuntimeError as error:
                    require("outbox journal" in str(error), str(error))
                require(journal.read_bytes() == damaged, "damaged evidence changed")
            journal.write_bytes(valid)  # Restore the known stopped pre-mutation snapshot.
        for _ in range(2):
            with local_pair(binary, pair, root, mirror=True) as client:
                no_intent(client)
            with store(binary, root / "data") as local:
                require(absent(local, key), "failed publication survived reopen")
        require(calls == [("GET", "/bucket/" + key)], str(calls))
        with s3_client(origin) as remote:
            require(absent(remote, key), "failed mutation changed origin")
        print(f"PASS {fault} status=500 local=absent remote=absent writes=0 reopens=2")


def crash(binary, root, origin, boundary):
    key, body = "crash-" + boundary, b"committed before upstream interruption"
    arrived, release = Event(), Event()
    calls, result = [], []
    after = boundary == "PUT"

    def permit(method, path, headers):
        calls.append((method, path, headers.get_all("If-None-Match"), headers.get_all("If-Match")))
        if method == boundary:
            arrived.set()
            release.wait(15)
            return False
        return method == "HEAD"

    with loopback_proxy(origin["endpoint"], permit, refusal=503) as (endpoint, _, _):
        pair = dict(origin, endpoint=endpoint)
        with local_pair(binary, pair, root):
            pass
        with pair_server(binary, pair, root, mirror=True, expected_exit=-signal.SIGKILL) as (ready, process), \
                s3_client(ready) as client:
            def put():
                try:
                    result.append(client.put_object(Bucket="bucket", Key=key, Body=body, IfNoneMatch="*"))
                except Exception as error:
                    result.append(error)

            request = Thread(target=put, daemon=True)
            request.start()
            try:
                require(arrived.wait(10), f"missing {boundary} barrier")
                process.kill()
                require(process.wait(timeout=5) == -signal.SIGKILL, "crash failed")
            finally:
                release.set()
                request.join(timeout=5)
            require(len(result) == 1 and isinstance(result[0], ConnectionClosedError), str(result))
        expected = [("HEAD", "/bucket/" + key, None, None)]
        if after:
            expected.append(("PUT", "/bucket/" + key, ["*"], None))
        for _ in range(2):
            with store(binary, root / "data") as local:
                if after:
                    require(get(local, key, bucket="bucket")[0] == body, "lost committed bytes")
                else:
                    require(absent(local, key), "premature local publication")
            # Inspect the outstanding claim without waiting for lease expiry.
            with local_pair(binary, pair, root, mirror=True, flags=("--offline",) if after else ()) as client:
                if after:
                    entry, = admin(client)["outbox_entries"]
                    meta = stored_meta(root, key)
                    require(entry["key"] == key and entry["version"] == meta["version_id"]
                            and entry["claim_owner"] and entry["claim_until"]
                            and not entry["prepared"] and not entry["terminal"], str(entry))
                else:
                    no_intent(client)
        require(calls == expected, str(calls))
        with s3_client(origin) as remote:
            require(absent(remote, key), "blocked origin changed")
        print(f"PASS {key} calls={calls} local={hashlib.sha256(body).hexdigest() if after else 'absent'} "
              f"version={entry['version'] if after else 'none'} remote=absent reopens=2")


def check_faults(binary, root):
    for fault in ("limit", "empty", "truncated", "HEAD", "PUT"):
        work = root / fault
        args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", work / "origin"]
        with server(binary, args) as (origin, _), s3_client(origin) as upstream:
            upstream.create_bucket(Bucket="bucket")
            case = crash if fault in ("HEAD", "PUT") else refused
            case(binary, work, origin, fault)
