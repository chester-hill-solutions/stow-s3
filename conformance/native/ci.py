"""Verify the fresh Linux build, independently of release archive qualification."""

import json
import signal
import sys
import unittest

import lifecycle
import protocol
import tsan
from identity import ROOT, check, digest, read
from native_process import child_env
from parity import confirm_inputs, safety_check, stage, terminate
from qualification import in_store
from readback import check_mirror_create
from receipts import verify


def verify_corpus(lines):
    cases = [case for name in ("cases.json", "native.json")
             for case in json.loads((ROOT / "conformance/corpus" / name).read_text())["cases"]]
    expected = [f"PASS TestSharedCorpus/{variant}/{backend}/{case['id']}"
                for variant in ("ordinary", "plain") for backend in ("filesystem", "memory") for case in cases]
    check([s for s in lines if s.startswith(("PASS", "SKIP", "FAIL"))] == expected + ["PASS TestSharedCorpus"],
          "incomplete or unexpected corpus matrix")


def main():
    suite = unittest.defaultTestLoader.discover(str(ROOT / "conformance/native"))
    result = unittest.TextTestRunner().run(suite)
    check(result.wasSuccessful() and not result.skipped and result.testsRun >= 91, "incomplete native unit suite")

    candidate, plain = ROOT / "bin/stow-s3", ROOT / "bin/stow-blood-plain"
    expected = {path: digest(read(path)) for path in (candidate, plain)}
    confirm_inputs(expected)
    env = child_env()
    in_store(check_mirror_create, candidate)
    print("PASS mirror create-only PUT and retry", flush=True)
    verify_corpus(stage([ROOT / "scripts/check-native-parity.sh", "--corpus"], env, 600))
    python = [sys.executable, "-B"]
    lines = stage([*python, lifecycle.__file__], env, 180)
    verify(lifecycle.REQUIRED, lines, sys.platform, require_runs=True)
    for binary in (candidate, plain):
        lines = stage([*python, protocol.__file__, binary], env, 300)
        check(lines and lines[0] == f"{expected[binary]} {binary}", "wrong protocol binary")
        verify(protocol.REQUIRED, lines, sys.platform, require_runs=True)
    confirm_inputs(expected)
    lines = stage([*python, ROOT / "conformance/native/tsan.py"], env, 3000)
    tsan.verify_tests(lines)
    tsan.verify_probes([line for line in lines if line.startswith("verified ")])
    confirm_inputs(expected)
    safety_check(candidate, env, expected)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, terminate)
    main()
