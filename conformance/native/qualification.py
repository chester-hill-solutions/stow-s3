"""Additional native safety checks; the archive has its own independent receipts."""

import argparse
import sys
import tempfile
from collections import Counter
from functools import partial
from pathlib import Path

from checks import run_required
from receipts import verify

REQUIRED = (
    "TestGuardedMCP",
    "TestLoopbackReadback",
    "TestBloodNativeConcurrentConditionalPut",
    "TestBloodTransportStopDuringUpload",
    "TestBloodEditorKillBoundaries",
    "TestCheckpointReaderIntegrityAndLifecycle",
    "TestBloodCheckpointReaderPrune",
    "TestBloodCheckpointReaderCloseWithRead",
    "TestBloodCheckpointReaderRequestDeadline",
    "TestBloodCheckpointReaderBackpressure",
    "TestBloodServePipelineReturnsDownloadCredit",
    "TestBloodServeTLSOverlappingDownloads",
    "TestBloodServeMultipartReservations",
    "TestBloodServeNativeMultipartRecovery",
    "TestCheckpointReaderIdleStdioAndHTTP",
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

DETAILS = (
    *RACE_DETAILS,
    *EDITOR_DETAILS,
    "verified reader setup refusal, graceful close and SIGKILL lease release",
    "verified reader integrity",
    "verified reader http",
    *(["verified reader stdio"] * 3),
    *(f"verified pipeline credit {mode}" for mode in ("plain", "tls", "workspace")),
    "verified TLS overlap 1",
    "verified TLS overlap 2",
    "verified multipart reservations workspace",
    "verified multipart reservations native",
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


def probes():
    import downloads
    import editor_kill
    import multipart
    import reader
    import reader_close
    import reader_pressure
    import safety
    from guarded import check_guarded
    from readback import check_readback

    return {
        "TestGuardedMCP": partial(in_store, check_guarded),
        "TestLoopbackReadback": partial(in_store, check_readback),
        "TestBloodNativeConcurrentConditionalPut": safety.competition,
        "TestBloodTransportStopDuringUpload": safety.partial_uploads,
        "TestBloodEditorKillBoundaries": editor_kill.check,
        "TestCheckpointReaderIntegrityAndLifecycle": partial(reader.probe, mode="integrity"),
        "TestBloodCheckpointReaderPrune": reader_close.prune,
        "TestBloodCheckpointReaderCloseWithRead": reader_close.close_with_read,
        "TestBloodCheckpointReaderRequestDeadline": reader_pressure.deadline,
        "TestBloodCheckpointReaderBackpressure": reader_pressure.backpressure,
        "TestBloodServePipelineReturnsDownloadCredit": downloads.pipeline_credit,
        "TestBloodServeTLSOverlappingDownloads": downloads.tls_overlap,
        "TestBloodServeMultipartReservations": multipart.reservations,
        "TestBloodServeNativeMultipartRecovery": multipart.recovery,
        "TestCheckpointReaderIdleStdioAndHTTP": reader.expiry,
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    run_required(parser.parse_args().binary.resolve(strict=True), REQUIRED, probes())
