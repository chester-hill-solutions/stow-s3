"""Stop a disposable Pantry inside a guarded PUT. Recovery uses the ordinary CLI."""
import fcntl
import hashlib
import json
import os
import select
import shutil
import signal
import subprocess
import sys
import tempfile
from pathlib import Path

from check import NEW, OLD, PASTA, checklist

BOUNDARY = '    replace_snapshot(mut s, std.json.encode(snapshot.document), plan.before != "")?'
# Only in the private copy. The parent owns the gate before the child starts.
BARRIER = '''
    if store_entry_exists("PHASE")? {
        let notice = std.sys.Fs.open("notice", .ReadWrite) ?? return .Err(publication_error())
        defer std.sys.Fs.close_quiet(move notice)
        let saves = snapshot.document.saves
        let version = saves[saves.len() - 1].meta.version_id
        std.sys.Fs.write_all(notice, "PHASE:$version") ?? return .Err(publication_error())
        let gate = ws_lock_file(".", "gate", .Exclusive)
        if gate >= 0 { unlock_dir(gate) }
        return .Err(publication_error())
    }
'''


def build(compiler, root):
    for folder in ("core", "pantry"):
        shutil.copytree(folder, root / folder)
    shutil.copyfile("workspace.blood", root / "workspace.blood")
    source = root / "core/snapshot.blood"
    original = source.read_text()
    assert original.count(BOUNDARY) == 1
    source.write_text(original.replace(BOUNDARY, BARRIER.replace("PHASE", "before") +
                                       BOUNDARY + BARRIER.replace("PHASE", "after")))
    subprocess.run([compiler, "build", "pantry.main", "--offline", "-o", root / "writer"],
                   cwd=root, check=True)


def interrupt(writer, root, store, phase, edit, call):
    (root / phase).touch()
    os.mkfifo(root / "notice")
    with (root / "gate").open("wb") as gate, (root / "notice").open("r+b", buffering=0) as notice:
        fcntl.flock(gate, fcntl.LOCK_EX)
        with subprocess.Popen([writer, store, "save", *edit], cwd=root,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE) as child:
            try:
                assert select.select([notice], [], [], 15)[0], "snapshot barrier not reached"
                label, version = notice.read(128).decode().split(":")
                assert label == phase and len(version) == 32
                call("status", "cakes", error="LockUnavailable")
            finally:
                child.kill()
                out, err = child.communicate(timeout=15)
            assert child.returncode == -signal.SIGKILL and not out and not err, (out, err)
    return version


def exercise(book, writer, root, phase, source, foreign=False):
    root.mkdir()
    store = root / "store"

    def call(*args, error=None):
        result = subprocess.run([book, store, *args], capture_output=True, timeout=15)
        if error:
            assert result.returncode == 1 and result.stderr.strip() == error.encode() and not result.stdout, result
        else:
            assert result.returncode == 0 and not result.stderr, result
        return result.stdout

    call("init")
    first = ("cakes", OLD, "absent", "first")
    side = ("pasta", PASTA, "absent", "side")
    ack = call("save", *first)
    other = call("save", *side)
    old, guard, _ = call("status", "cakes").decode().split()
    assert ack == f"committed {old}\n".encode()
    selection = ("pasta", other.split()[1], PASTA)
    original = call("plan", *selection, "cakes", old, OLD).strip()
    state = store / "state.json"
    before = state.read_bytes()
    edit = ("cakes", source, guard, "edit")
    version = interrupt(writer, root, store, phase, edit, call)
    assert old != version
    committed = phase == "after"
    journal = store / "parts/.stow-publication"
    stages = store / ".stow-stages"
    assert json.loads(journal.read_bytes())["before"] == hashlib.sha256(before).hexdigest()
    assert (state.read_bytes() != before) == committed
    if committed:
        assert json.loads(state.read_bytes())["publication"] == hashlib.sha256(journal.read_bytes()).hexdigest()
    stage, = stages.glob("*.next-*")
    assert stage.read_bytes() == source.read_bytes()
    body, = [p for p in (store / "bodies").iterdir() if p.read_bytes() == OLD.read_bytes()]
    if foreign:
        # Substitute the same bytes under a distinct inode before recovery.
        replacement = root / "replacement"
        replacement.write_bytes(OLD.read_bytes())
        identity = replacement.stat().st_ino
        assert identity != body.stat().st_ino
        replacement.replace(body)
        for _ in range(2):
            call("resolve", *edit, error="IoError")
            assert body.stat().st_ino == identity and body.read_bytes() == OLD.read_bytes()
            assert journal.exists() and stage.read_bytes() == source.read_bytes()
        print("PASS committed pending install refused twice; identical foreign owner preserved")
        return

    current, recipe = (version, source) if committed else (old, OLD)
    for _ in range(2):
        if committed:
            assert call("resolve", *edit) == f"committed {version}\n".encode()
            call("resolve", "cakes", source, "absent", "edit", error="SaveRequestConflict")
            call("shop-plan", original, error="MealUnavailable")
            call("show", "cakes", guard, error="SaveConflict")
        else:
            call("resolve", *edit, error="unknown")
        assert not journal.exists() and not list(stages.iterdir())
        assert call("resolve", *first) == ack and call("resolve", *side) == other
        assert call("status", "cakes").decode().split()[0] == current
        assert call("show", "cakes") == recipe.read_bytes()
        assert call("show", "pasta") == PASTA.read_bytes()
        plan = call("plan", *selection, "cakes", current, recipe).strip() if committed else original
        assert call("shop-plan", plan) == checklist(PASTA) + checklist(recipe)
    print("PASS filesystem SIGKILL", phase, source.name, "prior", old, "attempt", version,
          "receipt", "committed" if committed else "unknown", "reopened twice", current)


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Assertions required")
    with tempfile.TemporaryDirectory() as directory:
        base = Path(directory).resolve()
        build(sys.argv[1], base)
        for edge in ("before", "after"):
            for recipe in (NEW, OLD):
                exercise(sys.argv[2], base / "writer", base / (edge + recipe.name), edge, recipe)
        exercise(sys.argv[2], base / "writer", base / "foreign", "after", NEW, foreign=True)
