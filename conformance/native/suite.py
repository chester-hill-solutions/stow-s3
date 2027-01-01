"""Local native gates. Only loopback probes may run from this entry point."""
import argparse
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from identity import ROOT, check, digest, read
from native_process import child_env
from receipts import archive_selectors

NATIVE = ROOT / "conformance/native"


def probe(script, *args):
    subprocess.run([sys.executable, "-EsB", NATIVE / script, *args], cwd=ROOT,
                   env=child_env(), check=True)


def workspace_policy(binary):
    """Reopen a private registry and exercise the persisted grant over SigV4."""
    import json
    from listeners import prepare_workspace
    from multipart import refused
    from native_process import run, server
    from stores import get, require, s3_client

    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        wid, registry = prepare_workspace(binary, root)
        path = registry / f"{wid}.json"
        record = json.loads(path.read_text())
        args = ["--id", wid, "--registry-dir", registry]
        path.write_text(json.dumps(dict(record, policy_version=0)))
        run(binary, "workspace", "resume", *args, home=root, refusal="no supported persisted access policy")
        path.write_text(json.dumps(dict(record, policy_version=1, authority_mask=73)))
        expected = ["bucket.list", "object.list", "object.read"]
        view = json.loads(run(binary, "workspace", "resume", *args, home=root))
        require(view["authority"] == expected, "resume changed read-only policy")
        with server(binary, ["workspace", "serve", *args], workspace=True) as (ready, _), s3_client(ready) as client:
            require(ready["authority"] == expected, "server widened grant")
            from publication_controls import raw, ID
            require(raw(client, f"stow-publish=read&id={ID}", bucket="workspace", key="seed.txt") >= 400,
                    "workspace treated publication as ordinary GET")
            require(raw(client, f"stow-revision=status&revision={ID}", bucket="workspace", key="seed.txt") >= 400,
                    "workspace admitted revision inquiry")
            with refused("AccessDenied", 403):
                client.put_object(Bucket="workspace", Key="blocked.txt", Body=b"no")
            require(get(client, "seed.txt", bucket="workspace")[0] == b"seed", "read denied")
            listing = client.list_objects_v2(Bucket="workspace")
            require([entry["Key"] for entry in listing["Contents"]] == ["seed.txt"], "unexpected publication")
        stored = json.loads(path.read_text())
        require(stored["policy_version"] == 1 and stored["authority_mask"] == 73, "grant changed on disk")
    print("PASS persisted workspace authority, signed read and denied write")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("gate", choices=("unit", "conformance", "loopback", "race", "restart"))
    gate = parser.parse_args().gate
    retired = ["STOW_CONFORMANCE_BACKEND", "STOW_CONFORMANCE_RUNTIME_BACKEND",
               "STOW_CONFORMANCE_EXTERNAL", "STOW_CONTRACT_BINARY"]
    if gate in ("conformance", "restart"):
        retired.append("STOW_BLOOD_APP")
    for name in retired:
        if os.environ.get(name):
            parser.error(f"unsupported selector: {name}")
    if gate == "unit":
        suite = unittest.defaultTestLoader.discover(str(NATIVE))
        result = unittest.TextTestRunner().run(suite)
        check(result.wasSuccessful() and not result.skipped and result.testsRun >= 95,
              "incomplete native controls")
        check(len(archive_selectors(ROOT)) >= 30, "missing archive selectors")
        return
    if gate == "race":
        check(sys.platform == "linux", "native ThreadSanitizer requires Linux")
        import tsan
        tsan.main()
        return
    from readback import check_mirror_create, check_readback
    from reconnect import check_reconnect
    from outbox_faults import check_faults
    from outbox_legacy import check_legacy
    from outbox_order import check_order
    from publication_workflow import check_publication
    from selected_publication import check_selected
    from selective_cache import check_selective_cache
    from revision_status import check_revision_status
    from revision_controls import check_revision_controls
    from publication_controls import check_accepted, check_admission, check_controls, check_reclamation
    from recovery_boundaries import check_boundaries
    candidate = ROOT / "bin/stow-s3"
    before = digest(read(candidate))
    for case in (check_readback, check_mirror_create, check_reconnect, check_faults,
                 check_legacy, check_order, check_publication, check_boundaries, check_selected, check_controls, check_admission, check_reclamation,
                 check_accepted, check_revision_status, check_revision_controls, check_selective_cache):
        with tempfile.TemporaryDirectory() as directory:
            case(candidate, Path(directory))
        print("PASS", case.__name__, flush=True)
    if gate == "restart":
        import editor_kill
        editor_kill.check(candidate)
        probe("startup.py", candidate)
    if gate == "conformance":
        from delete_batch import check_delete_batch
        from checkpoint_selection import check_selection
        check_selection(candidate)
        from lifecycle import check_processes
        from protocol_edges import check_edges
        with tempfile.TemporaryDirectory() as directory:
            check_edges(candidate, Path(directory))
        from multipart import competing_completions
        workspace_policy(candidate)
        competing_completions(candidate)
        check_processes(candidate)
        probe("lifecycle.py")
        for binary in (candidate, ROOT / "bin/stow-blood-plain"):
            check_delete_batch(binary, candidate)
            probe("protocol.py", binary)
        for script in ("registry.py", "workspace.py", "checks.py", "offline.py"):
            probe(script, candidate)
    check(before == digest(read(candidate)), "native candidate changed during checks")


if __name__ == "__main__":
    main()
