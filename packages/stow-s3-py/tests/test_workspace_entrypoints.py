"""Run against the installed package, including the public discovery surface."""

import os
import sys

import pytest

import stow_s3
from stow_s3 import list_workspaces, serve_workspace, workspace, workspace_serve
from stow_s3.session import _read_tail


def test_live_diagnostics_do_not_move_child_write_offset(tmp_path):
    with (tmp_path / "stderr").open("w+b", buffering=0) as log:
        log.write(b"abcdefgh")
        log.seek(3)
        assert _read_tail(log, 4) == "efgh"
        assert log.tell() == 3


def test_workspace_exports():
    expected = {
        "WorkspaceCommandError", "WorkspaceJSON", "ServedWorkspace", "serve_workspace",
        "adopt_workspace_handoff", "apply_workspace_delta", "checkpoint_workspace",
        "collect_workspaces", "create_workspace_delta", "destroy_workspace", "diff_workspaces",
        "export_workspace_checkpoint", "handoff_workspace", "import_workspace_checkpoint",
        "list_workspaces", "prepare_workspace", "prune_workspaces", "restore_workspace_checkpoint",
        "resume_workspace", "run_workspace_command",
    }
    assert list_workspaces is workspace.list_workspaces
    assert {name for name in stow_s3.__all__ if "workspace" in name.lower()} == expected
    for name in expected:
        module = workspace_serve if name in {"serve_workspace", "ServedWorkspace"} else workspace
        assert getattr(stow_s3, name) is getattr(module, name)


@pytest.mark.parametrize("workspace_mode", [True, False])
def test_startup_log_failure_releases_ready_pipe(tmp_path, monkeypatch, workspace_mode):
    from stow_s3 import session

    module = workspace_serve if workspace_mode else session
    monkeypatch.setattr(module, "require_stow_binary",
                        lambda: stow_s3.ResolvedBinary(sys.executable, stow_s3.BinarySource.PATH))
    pipe = os.pipe
    descriptors = []

    def track_pipe():
        pair = pipe()
        descriptors.extend(pair)
        return pair

    def fail_log():
        raise OSError("cannot create log")

    monkeypatch.setattr(os, "pipe", track_pipe)
    monkeypatch.setattr(module.tempfile, "TemporaryFile", fail_log)
    with pytest.raises(OSError, match="cannot create log"):
        if workspace_mode:
            serve_workspace("wait")
        else:
            session.open_session(data_dir=tmp_path)
    leaked = []
    for fd in descriptors:
        try:
            os.close(fd)
        except OSError:
            continue
        leaked.append(fd)
    assert not leaked


def test_workspace_failed_start_timeout_and_double_close(tmp_path, monkeypatch):
    binary = tmp_path / "stow"
    binary.write_text(f"#!{sys.executable}\n" + """
import json, os, signal, sys
name = sys.argv[sys.argv.index("--id") + 1]
if name == "fail":
    sys.exit(7)
if name in ("ok", "oversize"):
    ready = dict(version=1, workspace_id=name, root="é" * 140000 if name == "oversize" else "/", bucket="test", endpoint="local",
                 region="test", access_key_id="test", secret_access_key="test")
    os.write(int(sys.argv[sys.argv.index("--ready-fd") + 1]), (json.dumps(ready, ensure_ascii=False) + "\\n").encode())
signal.pause()
""")
    binary.chmod(0o700)
    monkeypatch.setattr(workspace_serve, "require_stow_binary",
                        lambda: stow_s3.ResolvedBinary(str(binary), stow_s3.BinarySource.PATH))
    with pytest.raises(stow_s3.StowProtocolError, match="exited before"):
        serve_workspace("fail")
    with pytest.raises(TimeoutError):
        serve_workspace("wait", timeout=0.01)
    with serve_workspace("ok") as server:
        assert server.ready["workspace_id"] == "ok"
    server.close()
    assert server._process.poll() is not None
    assert server._log.closed
    with pytest.raises(ValueError, match="readiness exceeds limit"):
        with serve_workspace("oversize"):
            pass


def test_failed_handoff_never_decodes_stale_document(tmp_path, monkeypatch):
    binary = tmp_path / "stow"
    binary.write_text("#!/bin/sh\necho 'handoff refused' >&2\nexit 7\n")
    binary.chmod(0o700)
    monkeypatch.setattr(workspace, "require_stow_binary",
                        lambda: stow_s3.ResolvedBinary(str(binary), stow_s3.BinarySource.PATH))
    document = tmp_path / "handoff.json"
    document.write_text('{"stale":true}')
    for output in (None, str(document)):
        with pytest.raises(stow_s3.WorkspaceCommandError) as failure:
            stow_s3.handoff_workspace("ws_test", output=output)
        assert failure.value.returncode == 7
        assert failure.value.stderr == "handoff refused\n"


@pytest.fixture
def output_child(tmp_path, monkeypatch):
    binary = tmp_path / "stow"
    binary.write_text(f"#!{sys.executable}\n" + """
import os, signal, sys
from pathlib import Path

Path(__file__).with_suffix(".pid").write_text(str(os.getpid()))
mode = sys.argv[sys.argv.index("--id") + 1]
signal.signal(signal.SIGTERM, signal.SIG_IGN)
limit = 16 * 1024 * 1024
data = b'{}' + b' ' * (limit - 2)
if mode.startswith("stderr"):
    sys.stderr.buffer.write(data + (b" " if mode == "stderr-large" else b""))
    sys.stderr.flush()
if mode == "stderr-exit":
    sys.stdout.buffer.write(bytes([255]))
    sys.exit(9)
if "--output" in sys.argv:
    Path(sys.argv[sys.argv.index("--output") + 1]).write_bytes(data + (b" " if mode == "large" else b""))
else:
    sys.stdout.buffer.write(data + (b" " if mode == "large" else b""))
    sys.stdout.flush()
if mode == "hang":
    sys.stdout.buffer.write(b" ")
    sys.stdout.flush()
    signal.alarm(5)
    signal.pause()
""")
    binary.chmod(0o700)
    monkeypatch.setattr(workspace, "require_stow_binary",
                        lambda: stow_s3.ResolvedBinary(str(binary), stow_s3.BinarySource.PATH))
    return binary.with_suffix(".pid")


@pytest.mark.parametrize("document", [False, True])
def test_workspace_response_byte_limit(output_child, tmp_path, document):
    output = str(tmp_path / "result.json") if document else None
    assert stow_s3.handoff_workspace("stderr-exact", output=output) == {}
    with pytest.raises(ValueError, match="document" if document else "stdout"):
        stow_s3.handoff_workspace("large", output=output)


def test_workspace_stderr_byte_limit_and_exit(output_child):
    with pytest.raises(stow_s3.WorkspaceCommandError) as failure:
        stow_s3.handoff_workspace("stderr-exit")
    assert failure.value.returncode == 9
    assert len(failure.value.stderr) == 16 * 1024 * 1024
    with pytest.raises(ValueError, match="stderr"):
        stow_s3.handoff_workspace("stderr-large")


def test_workspace_reaps_child_on_overflow(output_child):
    with pytest.raises(ValueError, match="stdout"):
        stow_s3.handoff_workspace("hang")
    with pytest.raises(ChildProcessError):
        os.waitpid(int(output_child.read_text()), os.WNOHANG)
