"""Exercise the Linux wheel tag check with GNU and LLVM readelf output."""

import runpy
from pathlib import Path

import pytest


def test_linux_wheel_covers_both_symbols_and_loader() -> None:
    script = Path(__file__).resolve().parents[3] / "scripts/build-python-wheel.py"
    packer = runpy.run_path(str(script))
    check = packer["check_linux_abi"]
    symbols = "Name: GLIBC_2.2.5\nName: GLIBC_2.9\nName: GLIBC_2.34"
    for target in ("linux-amd64", "linux-arm64"):
        tag = packer["PLATFORM_TAGS"][target]
        check(tag, symbols)
        with pytest.raises(SystemExit, match="2.35"):
            check(tag, symbols + "\nName: GLIBC_2.35")
        for marker in ("Name: GLIBC_ABI_DT_RELR", "0x0000000000000024 (RELR) 0x1488"):
            with pytest.raises(SystemExit, match="2.36"):
                check(tag, symbols + "\n" + marker)
        with pytest.raises(SystemExit, match="GLIBC"):
            check(tag, "No version information found")
