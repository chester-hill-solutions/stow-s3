"""Checkpoint-specific validation and response types for the Python wrapper."""

from __future__ import annotations

from collections.abc import Sequence
from typing import Literal, TypedDict

_MAX_REQUEST_KEY_BYTES = 256


class WorkspaceCheckpointRecord(TypedDict, total=False):
    """Checkpoint fields nested in a keyed request response."""

    version: int
    id: str
    workspace_id: str
    parent_id: str
    created: str
    files: int
    bytes: int
    excluded: list[str] | None
    objects: int


class WorkspaceCheckpointRequestResult(TypedDict):
    checkpoint: WorkspaceCheckpointRecord
    replayed: bool
    outcome: Literal["committed", "not_found"]


class WorkspaceCheckpointRequestResponse(TypedDict):
    version: Literal[1]
    result: WorkspaceCheckpointRequestResult


class WorkspaceCheckpointCaptureResult(TypedDict, total=False):
    """Historical unkeyed ``wca_result_json`` response shape."""

    version: int
    checkpoint_id: str
    workspace_id: str
    parent_checkpoint_id: str
    created: str
    files: int
    bytes: int
    objects: int
    excluded_sensitive_paths: list[str]


class WorkspaceCheckpointPreview(TypedDict, total=False):
    """Bounded native preview; inventory arrays may be partial when truncated."""

    preview: Literal[True]
    version: int
    profile: Literal["files", "portable"]
    truncated: bool
    max_files: int
    max_bytes: int
    include_sensitive: bool
    workspace_max_checkpoints: int
    workspace_max_checkpoint_bytes: int
    registry_max_checkpoints: int
    registry_max_checkpoint_bytes: int
    bytes: int
    payload_count: int
    file_count: int
    files: list[dict[str, object]]
    object_count: int
    objects: list[dict[str, object]]
    bucket_count: int
    buckets: list[str]
    excluded_count: int
    excluded: list[str]
    exclude: list[str]
    primary_bucket: str
    working_directory: str
    omissions: list[str]


WorkspaceCheckpointOutput = (
    WorkspaceCheckpointCaptureResult
    | WorkspaceCheckpointRequestResponse
    | WorkspaceCheckpointPreview
)


def _checkpoint_options(
    *,
    portable: bool,
    include_sensitive: bool,
    request_key: str | None,
    resolve: bool,
    timeout: str | None,
    preview: bool,
    exclude: Sequence[str],
) -> tuple[str | None, str | None, tuple[str, ...]]:
    for name, value in (
        ("portable", portable),
        ("include_sensitive", include_sensitive),
        ("resolve", resolve),
        ("preview", preview),
    ):
        if not isinstance(value, bool):
            raise TypeError(f"{name} must be a bool")

    if request_key is not None:
        if not isinstance(request_key, str) or not request_key or request_key.strip() != request_key:
            raise ValueError("request_key must be nonempty and unpadded")
        try:
            key_bytes = request_key.encode("utf-8")
        except UnicodeEncodeError:
            raise ValueError("request_key must be valid UTF-8") from None
        if b"\0" in key_bytes:
            raise ValueError("request_key must not contain NUL")
        if len(key_bytes) > _MAX_REQUEST_KEY_BYTES:
            raise ValueError("request_key exceeds 256 UTF-8 bytes")
    if resolve and request_key is None:
        raise ValueError("resolve requires request_key")
    if preview and (request_key is not None or resolve):
        raise ValueError("preview cannot be combined with request_key or resolve")
    if request_key is None:
        if timeout is not None:
            raise ValueError("timeout is only valid with request_key")
    elif timeout is None:
        raise ValueError("request_key requires a positive timeout")
    else:
        if not isinstance(timeout, str):
            raise ValueError("timeout must be a CLI duration string")
        timeout = timeout.strip()
        if not timeout or timeout.startswith("-") or "\0" in timeout:
            raise ValueError("timeout must be nonempty and safe for the CLI")
        try:
            timeout.encode("utf-8")
        except UnicodeEncodeError as error:
            raise ValueError("timeout must be valid UTF-8") from error

    if isinstance(exclude, (str, bytes, bytearray)) or not isinstance(exclude, Sequence):
        raise TypeError("exclude must be a sequence of path strings")
    if len(exclude) > 64:
        raise ValueError("exclude accepts at most 64 paths")
    roots = tuple(exclude)
    seen: set[str] = set()
    total_bytes = 0
    for root in roots:
        if not isinstance(root, str) or not root or "\0" in root:
            raise ValueError("exclude entries must be nonempty strings without NUL")
        try:
            size = len(root.encode("utf-8"))
        except UnicodeEncodeError as error:
            raise ValueError("exclude entries must be valid UTF-8") from error
        if size > 1024:
            raise ValueError("exclude path exceeds 1,024 UTF-8 bytes")
        total_bytes += size
        if total_bytes > 8192:
            raise ValueError("exclude paths exceed 8,192 aggregate UTF-8 bytes")
        if root in seen:
            raise ValueError("exclude entries must be unique")
        seen.add(root)
    return request_key, timeout, roots
