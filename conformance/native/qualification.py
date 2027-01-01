"""Additional native safety checks; the archive has its own independent receipts."""

import argparse
import sys
import tempfile
from collections import Counter
from functools import partial
from pathlib import Path

from checks import run_required
from receipts import verify

READER_DETAILS = {
    "TestCheckpointReaderIntegrityAndLifecycle": (
        "verified reader setup refusal, graceful close and SIGKILL lease release",
        "verified reader integrity",
    ),
    "TestBloodCheckpointReaderPrune": ("verified reader prune",),
    "TestBloodCheckpointReaderCloseWithRead": ("verified reader EOF and reattachment",),
    "TestBloodCheckpointReaderRequestDeadline": ("verified reader stdio and HTTP deadlines",),
    "TestBloodCheckpointReaderBackpressure": ("verified reader backpressure and reuse",),
}
EXPIRY = "TestCheckpointReaderIdleStdioAndHTTP"

REQUIRED = (
    "TestGuardedMCP",
    "TestLoopbackReadback",
    "TestBloodNativeConcurrentConditionalPut",
    "TestBloodTransportStopDuringUpload",
    "TestBloodEditorKillBoundaries",
    *READER_DETAILS,
    "TestBloodServePipelineReturnsDownloadCredit",
    "TestBloodServeTLSOverlappingDownloads",
    "TestBloodServeMultipartReservations",
    "TestBloodServeNativeMultipartRecovery",
    EXPIRY,
)

# A group can finish even if a loop loses a variant. Keep this minimum
# independent of the loops, including the exact outcome at each editor cut.
RACE_DETAILS = (
    *(f"verified {backend} {race} one winner, three refusals"
      for backend in ("memory", "durable SIGKILL/reopen") for race in ("same key", "quota")),
    *(f"verified SIGTERM during partial upload, {n} shard(s), unchanged after reopen" for n in (1, 2)),
)

EDITOR_DETAILS = (
    "verified editor SIGKILL prepared: not_committed",
    *(f"verified editor SIGKILL {cut}: unknown" for cut in ("publishing", "bytes", "bytes-same")),
    *(f"verified editor SIGKILL {cut}: committed" for cut in ("published", "indexed", "terminal")),
)

EXPIRY_DETAILS = ("verified reader http", *(["verified reader stdio"] * 3))

SERVER_DETAILS = {
    "TestBloodNativeConcurrentConditionalPut": RACE_DETAILS[:4],
    "TestBloodTransportStopDuringUpload": RACE_DETAILS[4:],
    "TestBloodServePipelineReturnsDownloadCredit": tuple(
        f"verified pipeline credit {mode}" for mode in ("plain", "tls", "workspace")),
    "TestBloodServeTLSOverlappingDownloads": ("verified TLS overlap 1", "verified TLS overlap 2"),
    "TestBloodServeMultipartReservations": (
        "verified multipart reservations workspace", "verified multipart reservations native"),
    "TestBloodServeNativeMultipartRecovery": ("verified native multipart repair and cleanup",),
}

PROCESS_DETAILS = {
    "TestGuardedMCP": tuple(f"verified guarded MCP {scenario} {version}"
                            for version in ("2025-11-25", "2026-07-28") for scenario in ("lifecycle", "read-only")),
    **READER_DETAILS, **SERVER_DETAILS,
}

DETAILS = (
    *(line for group in PROCESS_DETAILS.values() for line in group),
    *EDITOR_DETAILS,
    *EXPIRY_DETAILS,
)


def verify_safety(lines):
    verify(REQUIRED, lines, sys.platform, require_runs=True)
    actual = Counter(line for line in lines if line.startswith("verified "))
    expected = Counter(DETAILS)
    if actual != expected:
        raise ValueError(f"missing safety variants: {expected - actual}; extra: {actual - expected}")


def in_store(check, binary):
    with tempfile.TemporaryDirectory() as folder:
        return check(binary, Path(folder))


def process_probes(expiry=True):
    from guarded import check_guarded
    import downloads
    import multipart
    import safety
    import reader
    import reader_close
    import reader_pressure
    return {
        "TestGuardedMCP": partial(in_store, check_guarded),
        "TestCheckpointReaderIntegrityAndLifecycle": partial(reader.probe, mode="integrity"),
        "TestBloodCheckpointReaderPrune": reader_close.prune,
        "TestBloodCheckpointReaderCloseWithRead": reader_close.close_with_read,
        "TestBloodCheckpointReaderRequestDeadline": reader_pressure.deadline,
        "TestBloodCheckpointReaderBackpressure": reader_pressure.backpressure,
        **({EXPIRY: reader.expiry} if expiry else {}),
        "TestBloodNativeConcurrentConditionalPut": safety.competition,
        "TestBloodTransportStopDuringUpload": safety.partial_uploads,
        "TestBloodServePipelineReturnsDownloadCredit": downloads.pipeline_credit,
        "TestBloodServeTLSOverlappingDownloads": downloads.tls_overlap,
        "TestBloodServeMultipartReservations": multipart.reservations,
        "TestBloodServeNativeMultipartRecovery": multipart.recovery,
    }


def probes():
    import editor_kill
    from readback import check_readback

    return {
        "TestLoopbackReadback": partial(in_store, check_readback),
        "TestBloodEditorKillBoundaries": editor_kill.check,
        **process_probes(),
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    run_required(parser.parse_args().binary.resolve(strict=True), REQUIRED, probes())
