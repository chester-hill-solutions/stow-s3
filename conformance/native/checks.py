"""Require explicit, individually completed native selectors. Never infer a pass from discovery."""

import argparse
from functools import partial
from pathlib import Path

from admission import check_size, check_upload
from checkpoints import CHECKS as CHECKPOINTS

ADMISSION = (
    "TestBloodServeGlobalConcurrencyLimitAcrossShards",
    "TestBloodServeAdmissionWhileReadingBody",
    "TestBloodServeRequestSizeBeforeAuth",
    "TestBloodServeAdmissionUntilResponseDrain",
    "TestBloodServeSharedDownloadBudget",
    "TestBloodServeDownloadSelectionUnderPressure",
)
DESTINATIONS = (
    "TestBloodWorkspaceCheckpointPreservesExistingDestination",
    "TestBloodWorkspaceImportPreservesExistingDestination",
)


def run_required(binary, required, checks):
    if not required or len(required) != len(set(required)):
        raise ValueError("expected nonempty, unique required selectors")
    missing = set(required).difference(checks)
    if missing:
        raise ValueError(f"missing native checks: {sorted(missing)}")
    for name in required:
        print(f"RUN {name}", flush=True)
        if checks[name](binary) is not None:
            raise AssertionError(f"unexpected result for {name}")
        print(f"PASS {name}", flush=True)


def main():
    from concurrency import check_concurrency
    from downloads import MIB, check_budget, check_drain, check_selection, exercise

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    binary = parser.parse_args().binary.resolve(strict=True)
    run_required(binary, ADMISSION, {
        "TestBloodServeGlobalConcurrencyLimitAcrossShards": check_concurrency,
        "TestBloodServeAdmissionWhileReadingBody": check_upload,
        "TestBloodServeRequestSizeBeforeAuth": check_size,
        "TestBloodServeAdmissionUntilResponseDrain": partial(exercise, check=check_drain, slots=1),
        "TestBloodServeSharedDownloadBudget": partial(exercise, check=check_budget, slots=2, limit=20*MIB),
        "TestBloodServeDownloadSelectionUnderPressure": partial(exercise, check=check_selection, slots=2, limit=16*MIB),
    })
    run_required(binary, DESTINATIONS, CHECKPOINTS)


if __name__ == "__main__":
    main()
