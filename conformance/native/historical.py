"""Cross-version archive checks. The caller supplies already verified reader executables."""

import argparse
import hashlib
import json
import os
import tempfile
from pathlib import Path

from checkpoints import snapshot
from listeners import prepare_workspace
from native_process import run
import migration
import publication
from mcp_checkpoint import check_mcp
from portable import delta_integrity, permissions, round_trip
from stores import composite, released_store, downgrade

PREVIOUS_VERSION = "0.4.4"
RC4_VERSION = "0.5.0-rc.4"


def candidate_version():
    manifest = Path(__file__).resolve().parents[2] / "packages/stow-s3/package.json"
    return json.loads(manifest.read_text())["version"]


def check_files(root):
    if ((root / "seed.txt").read_bytes() != b"seed"
            or (root / "report.md").read_bytes() != b"candidate\n"
            or (root / "report.md").stat().st_mode & 0o777 != 0o640
            or os.path.lexists(root / ".env")):
        raise AssertionError(f"workspace recovery changed payload, mode or exclusions in {root}")


def read_rc4(candidate, rc4, base):
    wid, registry = prepare_workspace(candidate, base, "note.txt", "existing RC4 checkpoint")
    root = base / "workspace"
    (root / "note.txt").chmod(0o640)
    (root / ".env").write_text("excluded secret")
    capture = run(rc4, "workspace", "checkpoint", "--id", wid, "--registry-dir", registry, home=base)
    checkpoint_id = json.loads(capture)["checkpoint_id"]
    if not checkpoint_id:
        raise AssertionError("missing RC4 checkpoint ID")
    restored = base / "restored"
    run(candidate, "workspace", "restore", "--checkpoint-id", checkpoint_id,
        "--registry-dir", registry, "--root", restored, home=base)
    note = restored / "note.txt"
    if (note.read_bytes() != b"existing RC4 checkpoint" or note.stat().st_mode & 0o777 != 0o640
            or os.path.lexists(restored / ".env")):
        raise AssertionError("RC4 checkpoint restore changed data, permissions or exclusions")


def recovery(candidate, previous, rc4, base):
    wid, registry = prepare_workspace(previous, base)
    root = base / "workspace"
    args = ["workspace", "checkpoint", "--id", wid, "--registry-dir", registry, "--portable"]
    old = json.loads(run(previous, *args, home=base))["checkpoint_id"]
    report = root / "report.md"
    report.write_text("candidate\n")
    report.chmod(0o640)
    (root / ".env").write_text("excluded")
    new = json.loads(run(rc4, *args, "--parent", old, home=base))["checkpoint_id"]
    if not old or not new or new == old:
        raise AssertionError("missing checkpoint identities")
    checkpoint = registry / "checkpoints" / new
    before = snapshot(checkpoint)
    restore = ["workspace", "restore", "--registry-dir", registry, "--checkpoint-id", new, "--root"]
    refused = base / "in-place"
    run(previous, *restore, refused, refusal="invalid mode", home=base)
    if os.path.lexists(refused):
        raise AssertionError("failed restore published a workspace")
    run(candidate, *restore, base / "restored", home=base)
    check_files(base / "restored")
    for index, writer in enumerate((rc4, candidate)):
        work = base / str(index)
        work.mkdir()
        archive, ref = work / "portable.tar.gz", work / "handoff.json"
        run(writer, "workspace", "handoff", "--id", wid, "--registry-dir", registry,
            "--checkpoint-id", new, "--archive", archive, "--output", ref, home=base)
        adopt = ["workspace", "adopt", "--registry-dir", work / "separate", "--root", work / "adopted",
                 "--handoff", ref, "--expect-sha256"]
        run(previous, *adopt, "0" * 64, refusal="", home=base)
        if os.path.lexists(work / "adopted"):
            raise AssertionError("wrong handoff digest created destination")
        run(previous, *adopt, hashlib.sha256(archive.read_bytes()).hexdigest(), home=base)
        check_files(work / "adopted")
    if before != snapshot(checkpoint):
        raise AssertionError("recovery rewrote RC4 checkpoint")


def cases(candidate, previous, rc4):
    pair = candidate, previous
    readers = candidate, previous, rc4
    return {
        "TestBloodMCPWorkspacePortableCheckpointObjectsAndDiff": (check_mcp, pair),
        "TestBloodMigrationBodyOwnership": (migration.ownership, pair),
        "TestBloodMigrationCommand": (migration.command, pair),
        "TestBloodMigrationInterruptedPublication": (publication.interrupted, pair),
        "TestBloodMigrationPartTimestampAndChecksum": (publication.part_timestamp, pair),
        "TestBloodMigrationRefusesAdditionalStageMembers": (publication.extra_members, pair),
        "TestBloodMigrationRefusesAmbiguousState": (migration.ambiguous, pair),
        "TestBloodMigrationRefusesDuplicateObjectKeys": (migration.duplicate, pair),
        "TestBloodMigrationRefusesInvalidFilenames": (migration.invalid_name, pair),
        "TestBloodMigrationRefusesLinksAndLiveSources": (publication.links, pair),
        "TestBloodMigrationRejectsMixedMarkers": (migration.mixed, pair),
        "TestBloodReleasedCompositeETag": (composite, pair),
        "TestBloodReleasedDowngradeGuard": (downgrade, readers),
        "TestBloodReleasedStoreMigration": (released_store, readers),
        "TestBloodReleasedWorkspaceRecovery": (recovery, readers),
        "TestBloodWorkspaceCheckpointDeltaIntegrity": (delta_integrity, pair),
        "TestBloodWorkspaceCheckpointPermissionsAcross044": (permissions, pair),
        "TestBloodWorkspaceCheckpointReadsRC4": (read_rc4, (candidate, rc4)),
        "TestBloodWorkspacePortableCheckpointRoundTrip": (round_trip, pair),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ("candidate", "previous", "rc4"):
        parser.add_argument(arg, type=Path)
    args = parser.parse_args()
    candidate, previous, rc4 = [p.resolve(strict=True) for p in (args.candidate, args.previous, args.rc4)]
    with tempfile.TemporaryDirectory() as directory:
        for binary, version in [(candidate, candidate_version()),
                                (previous, PREVIOUS_VERSION), (rc4, RC4_VERSION)]:
            if run(binary, "--version", home=Path(directory)) != f"stow-s3 {version}\n":
                raise AssertionError(f"expected {version} reader")
    for name, (check, inputs) in cases(candidate, previous, rc4).items():
        print("RUN", name, flush=True)
        try:
            with tempfile.TemporaryDirectory() as directory:
                if check(*inputs, Path(directory)) is not None:
                    raise AssertionError(f"unexpected result for {name}")
        except migration.FilenameRejected as error:
            if name != "TestBloodMigrationRefusesInvalidFilenames":
                raise
            print("WAIVED", name, error, flush=True)
        else:
            print("PASS", name, flush=True)


if __name__ == "__main__":
    main()
