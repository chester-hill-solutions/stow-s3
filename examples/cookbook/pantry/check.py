"""Run the actual Pantry commands in separate processes against disposable stores."""

import hashlib
import os
import select
import signal
import subprocess
import sys
import tempfile
from pathlib import Path

SEED = Path(__file__).resolve().parents[1] / "seed"
OLD = SEED / "buttermilk-pancakes.v1.md"
NEW = SEED / "buttermilk-pancakes.md"
PASTA = SEED / "weeknight-tomato-pasta.md"


def checklist(path):
    section = path.read_bytes().split(b"## Ingredients\n")[1].split(b"## Method")[0]
    return b"".join(b"- [ ] " + line[2:] + b"\n" for line in section.splitlines() if line.startswith(b"- "))


def check(exe, interrupted, root):
    store = root / "book"

    def call(*args, error=None):
        result = subprocess.run([exe, store, *args], capture_output=True, timeout=15)
        if error:
            assert result.returncode == 1 and result.stderr.strip() == error.encode() and not result.stdout, result
        else:
            assert result.returncode == 0 and not result.stderr, result
        return result.stdout

    def status():
        version, guard, etag = call("status", "cakes").decode().split()
        assert version and len(guard) == 64 and etag
        return version, guard, etag

    call("init")
    create = ("cakes", OLD, "absent", "first")
    receipt = call("save", *create)
    a, basis, tag = status()
    assert receipt == f"committed {a}\n".encode()
    assert call("show", "cakes", basis) == OLD.read_bytes()
    call("save", "cakes", OLD, "absent", "duplicate", error="SaveConflict")
    call("save", "cakes", OLD, basis, "same-bytes")
    second = status()
    assert second[0] != a and second[1] != basis and second[2] == tag
    call("show", "cakes", basis, error="SaveConflict")
    call("save", "cakes", NEW, basis, "stale", error="SaveConflict")
    assert status() == second and call("show", "cakes") == OLD.read_bytes()
    print("PASS create, equal ETag, new generation, stale refusal", a, second[0], tag)

    # Only the staged test build stops between successful PUT and reply.
    edit = ("cakes", NEW, second[1], "edit")
    with subprocess.Popen([interrupted, store, "save", *edit], stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE) as child:
        try:
            assert select.select([child.stderr], [], [], 15)[0], "no post-PUT barrier"
            assert child.stderr.readline() == b"committed barrier\n"
            call("status", "cakes", error="LockUnavailable")
        finally:
            child.kill()
            out, err = child.communicate(timeout=15)
        assert child.returncode == -signal.SIGKILL and not out and not err

    recovered = call("resolve", *edit)
    b, guard, _ = status()
    assert b != second[0] and recovered == f"committed {b}\n".encode()
    assert call("show", "cakes") == NEW.read_bytes()
    assert call("resolve", *create) == receipt
    for wrong in [("cakes", OLD, second[1]), ("cakes", NEW, basis), ("other", NEW, second[1])]:
        call("resolve", *wrong, "edit", error="SaveRequestConflict")
    call("resolve", *edit[:-1], "missing", error="unknown")
    assert status()[0] == b
    print("PASS second owner refused, SIGKILL before reply, resolved", b, hashlib.sha256(NEW.read_bytes()).hexdigest())

    # Force output failure in the unmodified executable after the save.
    dinner = ("pasta", PASTA, "absent", "dinner")
    with open(os.devnull, "rb") as unwritable:
        failed = subprocess.run([exe, store, "save", *dinner], stdout=unwritable,
                                stderr=subprocess.PIPE, timeout=15)
    assert failed.returncode == 1 and not failed.stderr, failed
    pasta = call("status", "pasta").split()[0]
    assert call("resolve", *dinner) == b"committed " + pasta + b"\n"
    print("PASS stdout failure, reopened dinner receipt", pasta.decode())
    assert call("shop", "cakes", "pasta") == checklist(NEW) + checklist(PASTA)
    call("save", "cakes", OLD, guard, "restore")
    later = status()
    assert later[0] != b and call("resolve", *edit) == recovered
    assert status() == later and call("show", "cakes") == OLD.read_bytes()
    invalid = root / "invalid.md"
    invalid.write_text("# Missing ingredients\n")
    call("save", "cakes", invalid, later[1], "bad", error="InvalidRecipe")
    assert status() == later
    print("PASS shopping list, invalid input, wrong identity, unknown, old receipt vs current", later[0])

    # Reach the exact byte limit across two keys, then exceed it by one.
    large = root / "large.md"
    exact = NEW.read_bytes().ljust(65536 - PASTA.stat().st_size, b" ")
    large.write_bytes(exact)
    call("save", "cakes", large, later[1], "full")
    full = status()
    large.write_bytes(exact + b"x")
    over = ("cakes", large, full[1], "excess")
    call("save", *over, error="QuotaExceeded")
    call("resolve", *over, error="unknown")
    assert status() == full and call("show", "cakes") == exact
    assert call("show", "pasta") == PASTA.read_bytes()
    call("save", "cakes", OLD, full[1], "shrink")
    for i in range(30):
        call("save", f"r{i}", OLD, "absent", f"add-{i}")
    call("save", "extra", OLD, "absent", "extra", error="QuotaExceeded")
    call("show", "extra", error="ObjectNotFound")
    assert call("show", "r29") == OLD.read_bytes()
    print("PASS byte limit 65536, object limit 32, replacement credit, refused state unchanged")


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Assertions required")
    with tempfile.TemporaryDirectory() as directory:
        check(sys.argv[1], sys.argv[2], Path(directory))
