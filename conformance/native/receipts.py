"""Compare the standalone archive receipts with the existing release job's minimum."""

import hashlib
import io
import re
import shlex
import sys
from collections import Counter
from contextlib import redirect_stdout
from pathlib import Path

from checks import ADMISSION, DESTINATIONS, run_required


_CONFORMANCE_SELECTORS = (
    "TestSharedCorpus",
    "TestWorkspaceContractHoldsInTheCLI",
    "TestTheRegistryFlagTableMatchesTheBinary",
)
# Independent minimum for the historical runner. Future selectors may extend it.
_HISTORICAL = {
    "TestBloodMCPWorkspacePortableCheckpointObjectsAndDiff",
    "TestBloodMigrationBodyOwnership",
    "TestBloodMigrationCommand",
    "TestBloodMigrationInterruptedPublication",
    "TestBloodMigrationPartTimestampAndChecksum",
    "TestBloodMigrationRefusesAdditionalStageMembers",
    "TestBloodMigrationRefusesAmbiguousState",
    "TestBloodMigrationRefusesDuplicateObjectKeys",
    "TestBloodMigrationRefusesInvalidFilenames",
    "TestBloodMigrationRefusesLinksAndLiveSources",
    "TestBloodMigrationRejectsMixedMarkers",
    "TestBloodReleasedCompositeETag",
    "TestBloodReleasedDowngradeGuard",
    "TestBloodReleasedStoreMigration",
    "TestBloodReleasedWorkspaceRecovery",
    "TestBloodWorkspaceCheckpointDeltaIntegrity",
    "TestBloodWorkspaceCheckpointPermissionsAcross044",
    "TestBloodWorkspaceCheckpointReadsRC4",
    "TestBloodWorkspacePortableCheckpointRoundTrip",
}
_WAIVER = "WAIVED TestBloodMigrationRefusesInvalidFilenames filesystem rejects non-UTF-8 names"
_NAME = re.compile(r"Test[A-Za-z0-9_]+\Z")
_FAILURE = re.compile(
    r"^(?:---\s*)?(?:FAIL(?:\s|:)|SKIP(?:PED)?(?:\s|:|$))"
    r"|^ok\b.*#\s*skip\b|^not ok(?:\s|$)|^FAILED(?:\s|$)|^ERROR(?:\s|:)"
    r"|^(?:ℹ|#)\s+fail\s+[1-9][0-9]*\b"
    r"|^(?:ℹ|#)\s+skip(?:ped)?\s+[1-9][0-9]*\b|^OK \(skipped=[1-9]",
    re.IGNORECASE,
)


def required(workflow):
    """Validate each release group independently before comparing its receipts."""
    normalized = re.sub(r"\\\r?\n[ \t]*", " ", workflow)
    calls = []
    for line in normalized.splitlines():
        stripped = line.strip()
        if not stripped.startswith("require_tests "):
            continue
        try:
            words = shlex.split(stripped)
        except ValueError as error:
            raise ValueError(f"malformed require_tests command: {stripped}") from error
        if len(words) < 3 or words[0] != "require_tests":
            raise ValueError(f"malformed require_tests command: {stripped}")
        package, *arguments = words[1:]
        migration = bool(arguments and arguments[0] == "--migration")
        if "--migration" in arguments and (not migration or arguments.count("--migration") != 1):
            raise ValueError(f"misplaced --migration selector: {stripped}")
        names = tuple(arg for arg in arguments if arg != "--migration")
        if any(_NAME.fullmatch(name) is None for name in names):
            raise ValueError(f"malformed test selector in: {stripped}")
        if len(names) != len(set(names)):
            raise ValueError(f"duplicate selector in: {stripped}")
        calls.append((package, migration, names))

    conformance = [names for package, migration, names in calls
                   if package == "./conformance" and not migration]
    admission = [names for package, migration, names in calls
                 if package == "./conformance/bloodapp" and not migration]
    historical = [names for package, migration, names in calls
                  if package == "./conformance/bloodapp" and migration]
    if conformance != [_CONFORMANCE_SELECTORS]:
        raise ValueError("release conformance selector group changed or is duplicated")
    if admission != [ADMISSION]:
        raise ValueError("release admission selectors must exactly match checks.ADMISSION")
    if len(historical) != 1 or not _HISTORICAL.union(DESTINATIONS).issubset(historical[0]):
        raise ValueError("missing required migration selectors")
    selected = (*_CONFORMANCE_SELECTORS, *ADMISSION, *historical[0])
    if len(selected) != len(set(selected)):
        raise ValueError("duplicate selector across release native checks")
    return set(selected)


def discover(directory):
    # A filtered export keeps the same historical floor, even with no test
    # directory. In a mixed tree also require the original declarations.
    prefixes = ("TestBloodMigration", "TestBloodReleased")
    minimum = {name for name in _HISTORICAL if name.startswith(prefixes)}
    pattern = re.compile(r"^func (TestBlood(?:Migration|Released)\w*)\(", re.MULTILINE)
    paths = list(directory.glob("*_test.go"))
    found = {name for path in paths for name in pattern.findall(path.read_text())}
    missing = minimum - found
    if missing and (paths or (directory.parent.parent / "go.mod").exists()):
        raise ValueError(f"missing migration declarations: {sorted(missing)}")
    return minimum | found


def archive_selectors(root):
    workflow = (root / ".github/workflows/release.yml").read_text()
    return required(workflow) | discover(root / "conformance/bloodapp")


def run_verified(binary, required, probes):
    output = io.StringIO()
    try:
        with redirect_stdout(output):
            run_required(binary, required, probes)
    finally:
        print(output.getvalue(), end="")
    lines = output.getvalue().splitlines()
    verify(required, lines, sys.platform, require_runs=True)
    return lines


def probe_pass(name, count, binary):
    if type(count) is not int or count <= 0:
        raise ValueError(f"empty probe: {name}")
    print(f"PROBE {name} {count} {hashlib.sha256(binary.read_bytes()).hexdigest()}")
    print(f"PASS {name}")


def verify(names, lines, platform, *, require_runs=False, candidate_sha=None):
    expected = tuple(names)
    if not expected or len(expected) != len(set(expected)):
        raise ValueError("empty or duplicate expected native receipt")
    # The shell runs these three serially before admission and history.
    # A zero exit, a summary, or even RUN/PASS alone is insufficient.
    if require_runs and set(expected).intersection(_CONFORMANCE_SELECTORS):
        if not candidate_sha:
            raise ValueError("missing archive identity")
        primary = [line for name, count in zip(reversed(_CONFORMANCE_SELECTORS), (17, 26, 55))
                   for line in (f"RUN {name}", f"PROBE {name} {count} {candidate_sha}", f"PASS {name}")]
        lines = list(lines)
        events = [line.strip() for line in lines if line.lstrip().startswith(("RUN ", "PROBE", "PASS ", "WAIVED "))]
        if events[:len(primary)] != primary or any(line.startswith("PROBE") for line in events[len(primary):]):
            raise ValueError("missing, out-of-order or mismatched archive probe")
    expected_receipts = Counter(expected)
    receipts = Counter()
    running = set()
    started = set()
    for raw_line in lines:
        line = raw_line.rstrip("\r\n")
        if line == _WAIVER:
            if platform != "darwin":
                raise ValueError("filename exception only applies to macOS")
            name = "TestBloodMigrationRefusesInvalidFilenames"
            if name not in expected or name in receipts:
                raise ValueError(f"unexpected or duplicate native waiver: {line}")
            receipts[name] += 1
            running.discard(name)
            continue

        match = re.fullmatch(r"(RUN|PASS) (Test[A-Za-z0-9_]+)", line)
        if match:
            state, name = match.groups()
            if name not in expected:
                raise ValueError(f"unexpected native receipt: {line}")
            if state == "RUN":
                if name in running or name in receipts:
                    raise ValueError(f"duplicate or late native RUN receipt: {line}")
                running.add(name)
                started.add(name)
            else:
                if name in receipts:
                    raise ValueError(f"duplicate native result: {line}")
                receipts[name] += 1
                running.discard(name)
            continue

        if _FAILURE.search(line.strip()) or line.strip().startswith(("Traceback (", "✖ ")):
            raise ValueError(f"failed or skipped native check in output: {line}")
        if line.lstrip().startswith(("RUN", "PASS", "SKIP", "FAIL", "WAIVED", "=== RUN", "--- PASS", "--- SKIP")):
            raise ValueError(f"unexpected native receipt: {line}")
    if running:
        raise ValueError(f"native checks started without a result: {sorted(running)}")
    if require_runs:
        expected_runs = set(expected)
        if started != expected_runs:
            raise ValueError(
                f"missing RUN: {sorted(expected_runs - started)}; unexpected RUN: {sorted(started - expected_runs)}"
            )
    if receipts != expected_receipts:
        raise ValueError(f"missing: {expected_receipts - receipts}; extra: {receipts - expected_receipts}")


if __name__ == "__main__":
    root = Path(__file__).resolve().parents[2]
    selectors = archive_selectors(root)
    verify(selectors, sys.stdin.read().splitlines(), sys.platform, require_runs=True,
           candidate_sha=hashlib.sha256(Path(sys.argv[1]).read_bytes()).hexdigest())
    print(f"Accounted for {len(selectors)} required native archive checks")
