"""Synthetic session lifecycle checks. No server or recursive cleanup needed."""

from __future__ import annotations

import os
import shutil
import subprocess
import tempfile
import warnings
from unittest.mock import Mock, call

import pytest

from stow_s3 import session as sdk
from test_ready import ready_payload


@pytest.fixture
def child(monkeypatch, tmp_path):
    parent = tmp_path / "parent"
    parent.mkdir()
    monkeypatch.setattr(tempfile, "tempdir", str(parent))
    monkeypatch.setattr(sdk, "require_stow_binary", lambda: Mock(path="synthetic"))
    process = Mock()
    process.poll.return_value = 0

    def spawn(*args, **kwargs):
        os.write(kwargs["pass_fds"][0], (ready_payload(backend="memory") + "\n").encode())
        return process

    monkeypatch.setattr(subprocess, "Popen", spawn)
    # Record unsafe attempts without permitting a recursive deletion.
    recursive = Mock()
    monkeypatch.setattr(shutil, "rmtree", recursive)
    yield process
    recursive.assert_not_called()


def test_only_empty_original_removed_once(child, monkeypatch, tmp_path):
    session = sdk.open_session()
    root = session.data_dir
    assert root.is_absolute() and root.parent == tmp_path / "parent"
    monkeypatch.chdir(tmp_path)
    remove = Mock(wraps=os.rmdir)
    monkeypatch.setattr(os, "rmdir", remove)
    session.close()
    session.close()
    assert not root.exists()
    remove.assert_called_once()
    assert remove.call_args.args == (root.name,)
    assert "dir_fd" in remove.call_args.kwargs
    assert session._stdout_log.closed and session._stderr_log.closed


@pytest.mark.parametrize("change", ["root", "parent", "symlink", "missing"])
def test_replacement_is_never_removed(child, monkeypatch, tmp_path, change):
    session = sdk.open_session()
    root = session.data_dir
    moved = tmp_path / "moved"
    if change == "parent":
        root.parent.rename(moved)
        root.mkdir(parents=True)
    else:
        root.rename(moved)
        if change == "root":
            root.mkdir()
        elif change == "symlink":
            root.symlink_to(moved, target_is_directory=True)
    remove = Mock()
    monkeypatch.setattr(os, "rmdir", remove)
    with pytest.warns(RuntimeWarning, match="Retained session directory") as reports:
        session.close()
    assert str(root) in str(reports[0].message)
    remove.assert_not_called()
    assert moved.is_dir()


def test_nonempty_reports_path_without_losing_callback(child, monkeypatch):
    primary = ValueError("callback failed")
    remove = Mock(side_effect=OSError("not empty"))
    monkeypatch.setattr(os, "rmdir", remove)
    with pytest.warns(RuntimeWarning, match="not empty") as reports, pytest.raises(ValueError) as caught:
        with sdk.with_session() as session:
            marker = session.data_dir / "keep"
            marker.write_text("caller")
            raise primary
    assert caught.value is primary and marker.read_text() == "caller"
    assert str(marker.parent) in str(reports[0].message)
    marker.unlink()


def test_named_directory_is_not_a_cleanup_candidate(child, tmp_path, monkeypatch):
    remove = Mock()
    monkeypatch.setattr(os, "rmdir", remove)
    monkeypatch.setattr(tempfile, "mkdtemp", Mock(side_effect=AssertionError("unexpected creation")))
    with sdk.with_session(data_dir=tmp_path / "named") as session:
        assert not session.owns_data_dir
    assert session.data_dir.is_dir()
    remove.assert_not_called()


@pytest.mark.parametrize("during_startup", [True, False])
def test_unconfirmed_exit_preserves_primary_and_storage(child, monkeypatch, tmp_path, during_startup):
    child.poll.return_value = None
    child.wait.side_effect = subprocess.TimeoutExpired("fake", 1)
    primary = KeyboardInterrupt()
    if during_startup:
        monkeypatch.setattr(sdk, "parse_ready_message", Mock(side_effect=primary))
    with pytest.warns(RuntimeWarning, match="shutdown unconfirmed"), pytest.raises(KeyboardInterrupt) as caught:
        with sdk.with_session():
            raise primary
    assert caught.value is primary
    assert child.wait.call_args_list == [call(timeout=10.0), call(timeout=15.0)]
    child.terminate.assert_called_once()
    child.kill.assert_called_once()
    assert len(list((tmp_path / "parent").iterdir())) == 1


def test_interrupted_spawn_cannot_prove_absence(child, monkeypatch, tmp_path):
    interrupted = KeyboardInterrupt()
    monkeypatch.setattr(subprocess, "Popen", Mock(side_effect=interrupted))
    with pytest.warns(RuntimeWarning, match="shutdown unconfirmed"), pytest.raises(KeyboardInterrupt) as caught:
        sdk.open_session()
    assert caught.value is interrupted
    assert len(list((tmp_path / "parent").iterdir())) == 1


def test_confirmed_shutdown_after_readiness_failure(child, monkeypatch, tmp_path):
    primary = TimeoutError("startup")
    monkeypatch.setattr(sdk, "parse_ready_message", Mock(side_effect=primary))
    child.poll.side_effect = [None, -9]
    child.wait.side_effect = [subprocess.TimeoutExpired("fake", 10), -9]
    with pytest.raises(TimeoutError) as caught:
        sdk.open_session()
    assert caught.value is primary
    assert not list((tmp_path / "parent").iterdir())
    child.kill.assert_called_once()


def test_warning_filter_cannot_replace_failure(child, monkeypatch):
    child.poll.side_effect = OSError("poll failed")
    primary = RuntimeError("body")
    with warnings.catch_warnings(), pytest.raises(RuntimeError) as caught:
        warnings.simplefilter("error")
        with sdk.with_session() as session:
            raise primary
    assert caught.value is primary
    assert session.data_dir.exists()


@pytest.mark.parametrize("failure", ["mkdir", "pin", "pipe"])
def test_setup_failure_closes_pins_and_only_removes_verified_root(child, monkeypatch, tmp_path, failure):
    real_open = os.open
    pins = []
    primary = OSError("setup failed")

    def track(path, flags, *args, **kwargs):
        if flags & os.O_DIRECTORY:
            if pins and failure == "pin":
                raise primary
            pins.append(real_open(path, flags, *args, **kwargs))
            return pins[-1]
        return real_open(path, flags, *args, **kwargs)

    monkeypatch.setattr(os, "open", track)
    if failure == "mkdir":
        monkeypatch.setattr(tempfile, "mkdtemp", Mock(side_effect=primary))
    if failure == "pipe":
        monkeypatch.setattr(os, "pipe", Mock(side_effect=primary))
    with warnings.catch_warnings(record=True) as reports, pytest.raises(OSError) as caught:
        sdk.open_session()
    assert caught.value is primary
    assert bool(reports) == (failure == "pin")
    assert bool(list((tmp_path / "parent").iterdir())) == (failure == "pin")
    assert len(pins) == (2 if failure == "pipe" else 1)
    for fd in pins:
        with pytest.raises(OSError):
            os.fstat(fd)


def test_thread_start_failure_closes_ready_fd(child, monkeypatch):
    real_pipe = os.pipe
    pipe = real_pipe()
    monkeypatch.setattr(os, "pipe", lambda: pipe)
    monkeypatch.setattr(sdk.threading.Thread, "start", Mock(side_effect=RuntimeError("no threads")))
    with pytest.raises(RuntimeError, match="no threads"):
        sdk.open_session()
    for fd in pipe:
        with pytest.raises(OSError):
            os.fstat(fd)


def test_interrupted_wait_forces_stop_and_preserves_interrupt(child):
    session = sdk.open_session()
    interrupt = KeyboardInterrupt()
    child.poll.return_value = None
    child.wait.side_effect = [interrupt, -9]
    with pytest.warns(RuntimeWarning, match="shutdown unconfirmed"), pytest.raises(KeyboardInterrupt) as caught:
        session.close()
    assert caught.value is interrupt
    child.kill.assert_called_once()
    assert child.wait.call_count == 2
    assert 0 <= child.wait.call_args.kwargs["timeout"] <= sdk.STOP_WAIT_SECONDS
    assert session.data_dir.is_dir()
    session.close()


def test_stderr_does_not_rewrite_interruption_args(child, monkeypatch):
    primary = KeyboardInterrupt("original", 42)
    monkeypatch.setattr(sdk, "_read_tail", lambda _: "synthetic error")
    monkeypatch.setattr(sdk, "parse_ready_message", Mock(side_effect=primary))
    with pytest.raises(KeyboardInterrupt) as caught:
        sdk.open_session()
    assert caught.value is primary
    assert primary.args == ("original", 42)
    assert "synthetic error" in primary.__notes__[-1]


def test_readiness_setup_failure_releases_pipe(child, monkeypatch):
    real_fdopen = os.fdopen
    opened = []

    def refuse(fd, *args, **kwargs):
        if args == ("rb",):
            opened.append(fd)
            raise OSError("reader failed")
        return real_fdopen(fd, *args, **kwargs)

    monkeypatch.setattr(os, "fdopen", refuse)
    with pytest.raises(OSError, match="reader failed"):
        sdk.open_session()
    assert len(opened) == 1
    with pytest.raises(OSError):
        os.fstat(opened[0])


def test_startup_replacement_survives_interrupt(child, monkeypatch, tmp_path):
    original = tmp_path / "original"
    parent = tmp_path / "parent"
    remove = Mock()

    def interrupt(_):
        root, = parent.iterdir()
        root.rename(original)
        root.mkdir()
        raise KeyboardInterrupt()

    monkeypatch.setattr(os, "rmdir", remove)
    monkeypatch.setattr(sdk, "parse_ready_message", interrupt)
    with pytest.warns(RuntimeWarning, match="identity changed"), pytest.raises(KeyboardInterrupt):
        sdk.open_session()
    remove.assert_not_called()
    assert original.is_dir() and len(list(parent.iterdir())) == 1


def test_interrupted_pipe_close_still_stops_child(child, monkeypatch):
    real_close = os.close
    real_pipe = os.pipe
    pipe = real_pipe()
    monkeypatch.setattr(os, "pipe", lambda: pipe)

    def interrupt(fd):
        real_close(fd)
        if fd == pipe[1]:
            raise KeyboardInterrupt()

    child.poll.side_effect = [None, 0]
    monkeypatch.setattr(os, "close", interrupt)
    with pytest.raises(KeyboardInterrupt):
        sdk.open_session()
    child.terminate.assert_called_once()
    for fd in pipe:
        with pytest.raises(OSError):
            os.fstat(fd)
