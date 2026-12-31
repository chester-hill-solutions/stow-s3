"""Thin Python wrappers around the canonical ``stow-s3 workspace`` CLI."""

from __future__ import annotations

import json
import os
import selectors
import subprocess
from collections.abc import Sequence
from pathlib import Path
from typing import Literal, cast, overload

from ._workspace_checkpoint import (
    WorkspaceCheckpointCaptureResult,
    WorkspaceCheckpointOutput,
    WorkspaceCheckpointPreview,
    WorkspaceCheckpointRequestResponse,
    _checkpoint_options,
)
from .bin import require_stow_binary

WorkspaceJSON = dict[str, object]
_MAX_OUTPUT_BYTES = 16 * 1024 * 1024


class WorkspaceCommandError(RuntimeError):
    """A workspace CLI command failed and returned a nonzero exit status."""

    def __init__(self, command: Sequence[str], returncode: int, stderr: str) -> None:
        safe_command: list[str] = []
        hide_next = False
        for item in command:
            if hide_next:
                safe_command.append("<redacted>")
                hide_next = False
            elif item == "--request-key":
                safe_command.append(item)
                hide_next = True
            elif item.startswith("--request-key="):
                safe_command.append("--request-key=<redacted>")
            else:
                safe_command.append(item)
        detail = stderr.strip() or "no error details were returned"
        super().__init__(f"stow-s3 {' '.join(safe_command)} failed ({returncode}): {detail}")
        self.command = tuple(safe_command)
        self.returncode = returncode
        self.stderr = stderr


def _capture_workspace(argv: list[str]) -> subprocess.CompletedProcess[str]:
    """Drain both pipes concurrently, limiting each independently in bytes."""
    streams = {"stdout": bytearray(), "stderr": bytearray()}
    with selectors.DefaultSelector() as ready, subprocess.Popen(
        argv, stdout=subprocess.PIPE, stderr=subprocess.PIPE
    ) as child:
        try:
            stdout, stderr = child.stdout, child.stderr
            assert stdout is not None and stderr is not None
            ready.register(stdout, selectors.EVENT_READ, "stdout")
            ready.register(stderr, selectors.EVENT_READ, "stderr")
            while ready.get_map():
                for key, _ in ready.select():
                    target = streams[key.data]
                    block = os.read(key.fd, min(65536, _MAX_OUTPUT_BYTES + 1 - len(target)))
                    if not block:
                        ready.unregister(key.fd)
                    elif len(target) + len(block) > _MAX_OUTPUT_BYTES:
                        raise ValueError(f"workspace {key.data} exceeds limit")
                    else:
                        target.extend(block)
            status = child.wait()
        except BaseException:
            # Popen.__exit__ closes both pipes and reaps even on overflow or cancellation.
            child.kill()
            raise
    return subprocess.CompletedProcess(
        argv, status,
        stdout=streams["stdout"].decode() if status == 0 else "",
        stderr=streams["stderr"].decode(errors="replace"),
    )


def _run_workspace_command(*args: str) -> subprocess.CompletedProcess[str]:
    """Run a workspace CLI command directly, without a shell, and check it succeeded.

    The raw result, not the decoded one. A command that writes its output to a
    named file has nothing on stdout, so decoding is the caller's decision rather
    than something every caller inherits.
    """

    command = ("workspace", *args)
    result = _capture_workspace([require_stow_binary().path, *command])
    if result.returncode != 0:
        raise WorkspaceCommandError(command, result.returncode, result.stderr)
    return result


def _decode_workspace_json(raw: str) -> WorkspaceJSON:
    try:
        value = json.loads(raw)
    except json.JSONDecodeError as error:
        raise ValueError("stow-s3 workspace command returned invalid JSON") from error
    if isinstance(value, dict):
        return value
    raise ValueError("stow-s3 workspace command returned a non-object JSON value")


def _read_workspace_json(path: str) -> WorkspaceJSON:
    with Path(path).open("rb") as document:
        data = document.read(_MAX_OUTPUT_BYTES + 1)
    if len(data) > _MAX_OUTPUT_BYTES:
        raise ValueError("workspace document exceeds limit")
    return _decode_workspace_json(data.decode())


def run_workspace_command(*args: str) -> WorkspaceJSON:
    """Run a workspace CLI command directly, without a shell, and decode JSON."""

    return _decode_workspace_json(_run_workspace_command(*args).stdout)


def prepare_workspace(manifest_path: str) -> WorkspaceJSON:
    return run_workspace_command("prepare", "--manifest", manifest_path)


def resume_workspace(
    *, id: str | None = None, handoff: str | None = None, registry_dir: str | None = None
) -> WorkspaceJSON:
    args = ["resume"]
    _append_flag(args, "--id", id)
    _append_flag(args, "--handoff", handoff)
    _append_flag(args, "--registry-dir", registry_dir)
    return run_workspace_command(*args)


def destroy_workspace(id: str, *, registry_dir: str | None = None) -> WorkspaceJSON:
    args = ["destroy", "--id", id]
    _append_flag(args, "--registry-dir", registry_dir)
    return run_workspace_command(*args)


def list_workspaces(
    *,
    registry_dir: str | None = None,
    team: str | None = None,
) -> WorkspaceJSON:
    """Enumerate the workspaces this machine knows about, quietest first.

    Every other verb needs an id, and there was no way to get one short of having
    kept a note of it. ``readable`` is false for an entry whose directory is gone,
    which is the state a crashed or hand-cleaned run leaves behind and the thing a
    list is most useful for finding — so every entry is reported, and filtering out
    the unreadable ones is the caller's one line rather than a flag it has to know
    about.
    """
    args = ["list"]
    _append_flag(args, "--registry-dir", registry_dir)
    _append_flag(args, "--team", team)
    return run_workspace_command(*args)


def prune_workspaces(
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    include_adopted: bool = False,
) -> WorkspaceJSON:
    """Remove registry entries whose workspace directory no longer exists.

    ``collect_workspaces`` asks whether a workspace is finished with, a judgement
    about time and ownership, and destroys directories. This asks whether there is
    anything there at all, and removes stow's own records and nothing else — so it
    cannot delete user data, and it needs no lock support.

    An adopted entry whose directory is gone is the record that the caller ever
    adopted that project, so it is kept unless ``include_adopted`` asks otherwise. A
    registry can reach a size where a listing is mostly records for directories that
    no longer exist, and there is otherwise no way to clear them.
    """
    args = ["prune"]
    _append_flag(args, "--registry-dir", registry_dir)
    _append_flag(args, "--team", team)
    _append_bool(args, "--include-adopted", include_adopted)
    return run_workspace_command(*args)


def collect_workspaces(*, registry_dir: str | None = None) -> WorkspaceJSON:
    args = ["collect"]
    _append_flag(args, "--registry-dir", registry_dir)
    return run_workspace_command(*args)


def handoff_workspace(
    id: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    checkpoint_id: str | None = None,
    archive: str | None = None,
    output: str | None = None,
) -> WorkspaceJSON:
    args = ["handoff", "--id", id]
    _append_flag(args, "--registry-dir", registry_dir)
    _append_flag(args, "--team", team)
    _append_flag(args, "--checkpoint-id", checkpoint_id)
    _append_flag(args, "--archive", archive)
    _append_flag(args, "--output", output)
    result = _run_workspace_command(*args)
    if output is not None:
        # `handoff --output` is the whole point of a handoff: the document is the
        # artifact the receiving machine gets, and the command writes it to the
        # named path and prints nothing. There is no JSON on stdout to decode, so
        # the document the caller asked for is the one on disk. Reading it back is
        # what makes this wrapper return the same value whether or not a path was
        # given.
        return _read_workspace_json(output)
    return _decode_workspace_json(result.stdout)


def adopt_workspace_handoff(
    handoff: str,
    root: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
) -> WorkspaceJSON:
    """Adopt a portable handoff on the machine that received it.

    The document and the archive it names are verified before anything is
    written, so a handoff that arrived over a channel is checked rather than
    trusted.
    """
    args = ["adopt", "--handoff", handoff, "--root", root]
    _append_archive_options(args, registry_dir, max_bytes, max_files, include_sensitive)
    _append_flag(args, "--team", team)
    return run_workspace_command(*args)


def create_workspace_delta(
    *,
    from_id: str,
    to_id: str,
    output: str,
    registry_dir: str | None = None,
    team: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
) -> WorkspaceJSON:
    """Write the difference between two checkpoints to a document the other side can apply."""
    args = ["delta", "--from", from_id, "--to", to_id, "--output", output]
    _append_archive_options(args, registry_dir, max_bytes, max_files, include_sensitive)
    _append_flag(args, "--team", team)
    return run_workspace_command(*args)


def apply_workspace_delta(
    delta: str,
    *,
    base: str,
    expect_sha256: str | None = None,
    registry_dir: str | None = None,
    team: str | None = None,
) -> WorkspaceJSON:
    """Bring a base checkpoint to the state a delta describes.

    The base is named rather than defaulted, because a delta states what a path
    was and is now and the point it applies to is part of that meaning.

    ``expect_sha256`` is the digest ``create_workspace_delta`` reported for the
    document. The digests inside a delta cover its content bytes and nothing
    else, so a document altered in transit keeps them and simply names a
    different destination. Passing this makes the change list verifiable: a
    document that does not hash to it is refused before anything is staged.
    """
    args = ["apply", "--delta", delta, "--base", base]
    _append_flag(args, "--expect-sha256", expect_sha256)
    _append_flag(args, "--registry-dir", registry_dir)
    # The CLI takes --team on apply, and a checkpoint filed under a team partition
    # is invisible without it, so omitting this made every apply against a
    # partitioned registry fail to find its own base.
    _append_flag(args, "--team", team)
    return run_workspace_command(*args)


@overload
def checkpoint_workspace(
    id: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    parent: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
    portable: bool = False,
    request_key: None = None,
    resolve: Literal[False] = False,
    timeout: None = None,
    preview: Literal[True],
    exclude: Sequence[str] = (),
) -> WorkspaceCheckpointPreview: ...


@overload
def checkpoint_workspace(
    id: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    parent: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
    portable: bool = False,
    request_key: str,
    resolve: bool = False,
    timeout: str,
    preview: Literal[False] = False,
    exclude: Sequence[str] = (),
) -> WorkspaceCheckpointRequestResponse: ...


@overload
def checkpoint_workspace(
    id: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    parent: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
    portable: bool = False,
    request_key: None = None,
    resolve: Literal[False] = False,
    timeout: None = None,
    preview: Literal[False] = False,
    exclude: Sequence[str] = (),
) -> WorkspaceCheckpointCaptureResult: ...


@overload
def checkpoint_workspace(
    id: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    parent: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
    portable: bool = False,
    request_key: str | None = None,
    resolve: bool = False,
    timeout: str | None = None,
    preview: bool = False,
    exclude: Sequence[str] = (),
) -> WorkspaceCheckpointOutput: ...


def checkpoint_workspace(
    id: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
    parent: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
    portable: bool = False,
    request_key: str | None = None,
    resolve: bool = False,
    timeout: str | None = None,
    preview: bool = False,
    exclude: Sequence[str] = (),
) -> WorkspaceCheckpointOutput:
    """Capture or preview a workspace checkpoint.

    A request key makes capture idempotent and requires a positive native CLI
    duration. Set ``resolve=True`` with that same key to look up its receipt
    without capturing. Exclusions are literal workspace-relative roots; the
    native CLI validates their path syntax. Request keys are never included in
    command-error diagnostics.
    """
    request_key, timeout, exclusions = _checkpoint_options(
        portable=portable,
        include_sensitive=include_sensitive,
        request_key=request_key,
        resolve=resolve,
        timeout=timeout,
        preview=preview,
        exclude=exclude,
    )
    args = ["checkpoint", "--id", id]
    _append_flag(args, "--registry-dir", registry_dir)
    _append_flag(args, "--team", team)
    _append_flag(args, "--parent", parent)
    _append_flag(args, "--max-bytes", max_bytes)
    _append_flag(args, "--max-files", max_files)
    _append_bool(args, "--include-sensitive", include_sensitive)
    _append_bool(args, "--portable", portable)
    _append_bool(args, "--preview", preview)
    for root in exclusions:
        args.extend(("--exclude", root))
    if request_key is not None:
        # Equals form keeps flag-like keys as one value through legacy CLI
        # normalization, without exposing the key in wrapper diagnostics.
        args.append(f"--request-key={request_key}")
        _append_bool(args, "--resolve", resolve)
        _append_flag(args, "--timeout", timeout)
    return cast(WorkspaceCheckpointOutput, run_workspace_command(*args))


def diff_workspaces(
    from_id: str, to_id: str, *, registry_dir: str | None = None, team: str | None = None
) -> WorkspaceJSON:
    args = ["diff", "--from", from_id, "--to", to_id]
    _append_flag(args, "--registry-dir", registry_dir)
    _append_flag(args, "--team", team)
    return run_workspace_command(*args)


def restore_workspace_checkpoint(
    checkpoint_id: str,
    root: str,
    *,
    registry_dir: str | None = None,
    team: str | None = None,
) -> WorkspaceJSON:
    args = ["restore", "--checkpoint-id", checkpoint_id, "--root", root]
    _append_flag(args, "--registry-dir", registry_dir)
    _append_flag(args, "--team", team)
    return run_workspace_command(*args)


def export_workspace_checkpoint(
    checkpoint_id: str,
    output: str,
    *,
    registry_dir: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
) -> WorkspaceJSON:
    args = ["export", "--checkpoint-id", checkpoint_id, "--output", output]
    _append_archive_options(args, registry_dir, max_bytes, max_files, include_sensitive)
    return run_workspace_command(*args)


def import_workspace_checkpoint(
    archive: str,
    *,
    registry_dir: str | None = None,
    max_bytes: int | None = None,
    max_files: int | None = None,
    include_sensitive: bool = False,
) -> WorkspaceJSON:
    args = ["import", "--archive", archive]
    _append_archive_options(args, registry_dir, max_bytes, max_files, include_sensitive)
    return run_workspace_command(*args)


def _append_archive_options(
    args: list[str],
    registry_dir: str | None,
    max_bytes: int | None,
    max_files: int | None,
    include_sensitive: bool,
) -> None:
    _append_flag(args, "--registry-dir", registry_dir)
    _append_flag(args, "--max-bytes", max_bytes)
    _append_flag(args, "--max-files", max_files)
    _append_bool(args, "--include-sensitive", include_sensitive)


def _append_flag(args: list[str], name: str, value: str | int | None) -> None:
    if value is not None:
        args.extend((name, str(value)))


def _append_bool(args: list[str], name: str, value: bool) -> None:
    if value:
        args.append(name)
