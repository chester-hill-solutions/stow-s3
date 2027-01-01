"""Run Blood native tests and M4 competition/shutdown probes on a private TSAN build."""

import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
from pathlib import Path

from identity import ROOT, check
from native_process import child_env
from parity import stage, terminate
from qualification import RACE_DETAILS


def checked_run(command, cwd, env, timeout):
    lines = stage(command, env, timeout, cwd=cwd, stderr=subprocess.STDOUT)
    check(not any(re.search(r"ThreadSanitizer|WARNING: TSAN|FATAL: TSAN", line, re.I) for line in lines),
          "sanitizer diagnostic in command output")
    return lines


def verify_tests(lines):
    summaries = [line for line in lines if line.startswith("ok listed=")]
    check(len(summaries) == 1 and re.fullmatch(
        r"ok listed=0 picked=([1-9]\d*) executed=\1 passed=\1 failed=0 skipped=0 refused=0",
        summaries[0]), "expected one complete, nonempty Blood test run")


def verify_probes(output):
    check(output == list(RACE_DETAILS), "unexpected or incomplete safety.py receipts")


def instrumented(binary):
    # Linking the runtime alone can put every hook in the symbol table.
    # Require actual calls to both load and store instrumentation.
    hooks = set()
    with subprocess.Popen(["objdump", "-d", binary], stdout=subprocess.PIPE) as disassembly:
        for line in disassembly.stdout:
            if b"__tsan_" in line and (match := re.search(rb"\bcallq?\s+\w+ <__tsan_(read|write)\d+>", line)):
                hooks.add(match[1])
        check(disassembly.wait() == 0 and hooks == {b"read", b"write"}, "missing TSAN memory access calls")
    print("Verified TSAN read and write calls in the private server", flush=True)


def main():
    blood = shutil.which(os.environ.get("BLOOD", "blood"))
    check(blood, "set BLOOD to the pinned compiler")
    blood = Path(blood).resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="stow-tsan-") as tmp:
        root = Path(tmp)
        source = shutil.copytree(ROOT / "blood", root / "blood", ignore=shutil.ignore_patterns(".blood", "target", "pkg"))
        sys.path.insert(0, str(ROOT / "scripts"))
        import http507
        http507.prepare(source)
        app = root / "stow-tsan"
        env = dict(child_env(), TMPDIR=tmp, BLOOD_TEST_CC="clang", BLOOD_NO_VERDICT_CACHE="1",
                   TSAN_OPTIONS=f"log_path={root}/diagnostic")
        try:
            output = checked_run([blood, "test", "--tsan", "--engine", "native", "--show-output",
                                  "core", "app", "cabi", "wasm"], source, env, 1800)
            verify_tests(output)
            checked_run([blood, "build", "stow_blood.main", "--dev", "--tsan", "-o", app], source, env, 900)
            instrumented(app)
            output = checked_run([sys.executable, "-B", ROOT / "conformance/native/safety.py", app],
                                 root, env, 180)
            verify_probes(output)
        finally:
            reports = list(root.glob("diagnostic*"))
            for path in reports:
                print(path.read_text(errors="replace"), file=sys.stderr)
            check(not reports, "ThreadSanitizer diagnostics emitted")
    print("Native TSAN tests and six safety variants passed")


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, terminate)
    main()
