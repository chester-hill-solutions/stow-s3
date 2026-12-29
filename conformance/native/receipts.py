"""Compare the standalone archive receipts with the existing release job's minimum."""

import re
import sys
from collections import Counter
from pathlib import Path


def required(workflow):
    lines = workflow.replace("\\\n", " ").splitlines()
    names = [word for line in lines if line.strip().startswith("require_tests ./conformance")
             for word in line.split() if word.startswith("Test")]
    if len(names) < 30 or len(set(names)) != len(names):
        raise ValueError("missing or duplicate release requirements")
    return set(names)


def discover(directory):
    # Mirror release.yml's broader migration selector during the parallel run.
    pattern = re.compile(r"^func (TestBlood(?:Migration|Released)\w*)\(", re.MULTILINE)
    return {name for path in directory.glob("*_test.go") for name in pattern.findall(path.read_text())}


def verify(names, lines, platform):
    receipts = Counter()
    for line in lines:
        if line == "WAIVED TestBloodMigrationRefusesInvalidFilenames filesystem rejects non-UTF-8 names":
            if platform != "darwin":
                raise ValueError("filename exception only applies to macOS")
            receipts["TestBloodMigrationRefusesInvalidFilenames"] += 1
        elif re.fullmatch(r"PASS Test\w+", line):
            receipts[line.split()[1]] += 1
        elif line.startswith(("SKIP", "FAIL", "WAIVED", "PASS")):
            raise ValueError(f"unexpected native receipt: {line}")
    if receipts != Counter(names):
        raise ValueError(f"missing: {Counter(names) - receipts}; extra: {receipts - Counter(names)}")


if __name__ == "__main__":
    root = Path(__file__).resolve().parents[2]
    selectors = required((root / ".github/workflows/release.yml").read_text())
    selectors.update(discover(root / "conformance/bloodapp"))
    verify(selectors, sys.stdin.read().splitlines(), sys.platform)
    print(f"Accounted for {len(selectors)} required native archive checks")
