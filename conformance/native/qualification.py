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


def verify_safety(lines):
    verify(REQUIRED, lines, sys.platform, require_runs=True)
    # The expiry jobs share one five-minute wait. Each must finish independently.
    modes = Counter(line for line in lines if line.startswith("verified reader "))
    expected = Counter({
        "verified reader setup refusal, graceful close and SIGKILL lease release": 1,
        "verified reader integrity": 1, "verified reader stdio": 3, "verified reader http": 1,
    })
    if modes != expected:
        raise ValueError(f"unexpected reader completions: {modes}")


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
