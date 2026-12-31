from __future__ import annotations

import json

import pytest
from stow_s3 import workspace


@pytest.fixture
def calls(monkeypatch):
    recorded: list[tuple[str, ...]] = []

    def run(*args: str):
        recorded.append(args)
        return {"ok": True}

    monkeypatch.setattr(workspace, "run_workspace_command", run)
    return recorded


def test_unkeyed_call_preserves_historical_arguments_and_result(calls, monkeypatch):
    result = {
        "version": 2,
        "checkpoint_id": "cp-1",
        "parent_checkpoint_id": "cp-0",
        "workspace_id": "ws-1",
        "created": "now",
        "files": 4,
        "bytes": 17,
        "excluded_sensitive_paths": [".env"],
    }
    monkeypatch.setattr(workspace, "run_workspace_command", lambda *args: (calls.append(args), result)[1])

    actual = workspace.checkpoint_workspace(
        "ws-1", registry_dir="/registry", team="team", parent="cp-0", max_bytes=100,
        max_files=10, include_sensitive=True,
    )

    assert actual == result
    assert calls == [(
        "checkpoint", "--id", "ws-1", "--registry-dir", "/registry", "--team", "team",
        "--parent", "cp-0", "--max-bytes", "100", "--max-files", "10", "--include-sensitive",
    )]


def test_portable_preview_forwards_repeated_exclusions_and_preserves_flags(calls, monkeypatch):
    response = {"preview": True, "profile": "portable", "truncated": True, "exclude": ["a", "b"]}
    monkeypatch.setattr(workspace, "run_workspace_command", lambda *args: (calls.append(args), response)[1])

    actual = workspace.checkpoint_workspace(
        "ws-1", portable=True, preview=True, exclude=("a", "b"), include_sensitive=True
    )

    assert actual == response
    assert actual["truncated"] is True
    assert calls == [(
        "checkpoint", "--id", "ws-1", "--include-sensitive", "--portable", "--preview",
        "--exclude", "a", "--exclude", "b",
    )]


def test_keyed_capture_and_resolve_use_safe_key_arg_and_never_retry(calls, monkeypatch):
    not_found = {
        "version": 1,
        "result": {
            "checkpoint": {"id": "", "excluded": None},
            "replayed": False,
            "outcome": "not_found",
        },
    }
    monkeypatch.setattr(workspace, "run_workspace_command", lambda *args: (calls.append(args), not_found)[1])

    actual = workspace.checkpoint_workspace(
        "ws-1", portable=True, request_key="--later", resolve=True, timeout=" 10s "
    )

    assert actual == not_found
    assert actual["result"]["outcome"] == "not_found"
    assert calls == [(
        "checkpoint", "--id", "ws-1", "--portable", "--request-key=--later", "--resolve",
        "--timeout", "10s",
    )]


@pytest.mark.parametrize(
    "options",
    [
        {"request_key": ""},
        {"request_key": " key"},
        {"request_key": "key "},
        {"request_key": "k" * 257},
        {"request_key": "nul\0key"},
        {"request_key": "\ud800"},
        {"request_key": "key", "timeout": None},
        {"timeout": "5s"},
        {"resolve": True},
        {"request_key": "key", "timeout": "5s", "preview": True},
        {"request_key": "key", "timeout": "5s", "resolve": 1},
        {"preview": 1},
        {"portable": "yes"},
        {"include_sensitive": 1},
    ],
)
def test_invalid_options_fail_before_command(calls, options):
    flags = {"portable", "include_sensitive", "preview", "resolve"}
    invalid_flag = any(not isinstance(options[name], bool) for name in flags.intersection(options))
    with pytest.raises(TypeError if invalid_flag else ValueError):
        workspace.checkpoint_workspace("ws-1", **options)
    assert calls == []


@pytest.mark.parametrize("timeout", [None, 2, "", "   ", "-5s", "5s\0", "5s\ud800"])
def test_keyed_timeout_requires_safe_trimmed_string(calls, timeout):
    with pytest.raises(ValueError):
        workspace.checkpoint_workspace("ws-1", request_key="key", timeout=timeout)
    assert calls == []


@pytest.mark.parametrize("timeout", ["0s", "0.5ns", "not-a-duration", "999999999999999999999999999h"])
def test_duration_syntax_is_passed_to_native_for_validation(calls, timeout):
    workspace.checkpoint_workspace("ws-1", request_key="key", timeout=timeout)
    assert calls[0][-3:] == ("--request-key=key", "--timeout", timeout)


@pytest.mark.parametrize(
    "exclude",
    [
        "one-path",
        b"one-path",
        None,
        ("",),
        ("a", "a"),
        ("x" * 1025,),
        ("x\0y",),
        ("\ud800",),
        tuple(f"p{i}" for i in range(65)),
        tuple(str(i) + "x" * 1023 for i in range(8)) + ("x",),
        ("valid", 1),
    ],
)
def test_malformed_exclusion_collections_fail_before_command(calls, exclude):
    with pytest.raises(ValueError if isinstance(exclude, tuple) else TypeError):
        workspace.checkpoint_workspace("ws-1", exclude=exclude)
    assert calls == []


def test_exclusion_syntax_is_left_to_native_and_utf8_bounds_are_inclusive(calls):
    # Literal path rules belong to the executable; the wrapper enforces only
    # collection shape, encoding, count and byte budgets.
    workspace.checkpoint_workspace("ws-1", exclude=("../native-check", "é" * 512))
    assert calls[0][-4:] == ("--exclude", "../native-check", "--exclude", "é" * 512)
    paths = tuple(f"{index:02d}" + "x" * 126 for index in range(64))
    workspace.checkpoint_workspace("ws-1", exclude=paths)
    assert len(calls[1]) == 3 + 2 * 64


def test_key_is_redacted_from_argv_but_cli_error_detail_is_preserved():
    error = workspace.WorkspaceCommandError(
        ("workspace", "checkpoint", "--request-key=private-key"), 2, "native diagnostic"
    )
    assert error.command[-1] == "--request-key=<redacted>"
    assert "private-key" not in str(error)
    assert error.stderr == "native diagnostic"


def test_checkpoint_request_response_flags_are_not_normalized(calls, monkeypatch):
    response = json.loads(
        '{"version":1,"result":{"checkpoint":{"excluded":null},'
        '"replayed":false,"outcome":"not_found"}}'
    )
    monkeypatch.setattr(workspace, "run_workspace_command", lambda *args: (calls.append(args), response)[1])

    result = workspace.checkpoint_workspace("ws-1", request_key="lookup", timeout="5s", resolve=True)

    assert result["result"]["outcome"] == "not_found"
    assert result["result"]["checkpoint"]["excluded"] is None
