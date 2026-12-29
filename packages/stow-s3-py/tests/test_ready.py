"""Tests for the readiness protocol parser.

These run without the native binary, because protocol parsing is worth testing
on its own: a bug here is the difference between a clear error and a session
that half-works.
"""

from __future__ import annotations

import json
import os
import sys

import pytest

from stow_s3 import BinarySource, ResolvedBinary, session, workspace_serve
from stow_s3 import READY_PROTOCOL_VERSION, StowCapabilities, StowProtocolError, parse_ready_message


def ready_payload(**overrides: object) -> str:
    message = {
        "protocolVersion": READY_PROTOCOL_VERSION,
        "binaryVersion": "0.2.0",
        "endpoint": "http://127.0.0.1:9000",
        "region": "us-east-1",
        "accessKeyId": "AKIAEXAMPLE",
        "secretAccessKey": "secret",
        "mode": "local",
        "backend": "filesystem",
        "capabilities": {
            "persistent": True,
            "multipart": True,
            "upstream": False,
            "conditionalWrites": True,
            "presignedUrls": True,
            "maxBytes": 16 * 1024 * 1024,
            "maxMultipartUploads": 1024,
            "maxObjects": 1000,
            "maxRequestBytes": 8 * 1024 * 1024,
        },
    }
    message.update(overrides)
    return json.dumps(message)


@pytest.mark.parametrize("workspace", [False, True])
@pytest.mark.parametrize("malformed", [False, True])
def test_failed_readiness_preserves_stderr_tail(tmp_path, monkeypatch, workspace, malformed):
    record = ready_payload()
    if workspace:
        record = json.dumps(dict(version=1, workspace_id="ws", root="/", bucket="test",
                                 endpoint="local", region="test", access_key_id="id", secret_access_key="key"))
    if malformed:
        record = "invalid JSON\n"
    padding = session.MAX_DIAGNOSTIC_BYTES - len("tail marker")
    binary = tmp_path / "stow"
    binary.write_text(f"""#!{sys.executable}
import os, sys
sys.stderr.write("discard" + "x" * {padding} + "tail marker")
sys.stderr.flush()
os.write(int(sys.argv[sys.argv.index("--ready-fd") + 1]), {record.encode()!r})
""")
    binary.chmod(0o700)
    module = workspace_serve if workspace else session
    monkeypatch.setattr(module, "require_stow_binary", lambda: ResolvedBinary(str(binary), BinarySource.PATH))
    expected = json.JSONDecodeError if workspace and malformed else StowProtocolError
    with pytest.raises(expected) as failure:
        if workspace:
            workspace_serve.serve_workspace("ws")
        else:
            session.open_session(data_dir=tmp_path)
    if not malformed:
        assert "newline" in str(failure.value)
    diagnostics = "\n".join([str(failure.value), *getattr(failure.value, "__notes__", [])])
    assert diagnostics.split("\n")[-1] == "x" * padding + "tail marker"


@pytest.fixture
def ready_child(tmp_path, monkeypatch):
    """Write through the inherited pipe, then await teardown."""
    binary = tmp_path / "stow"
    record = tmp_path / "record"
    binary.write_text(f"""#!{sys.executable}
import os, signal, sys
from pathlib import Path
data = Path({str(record)!r}).read_bytes()
fd = int(sys.argv[sys.argv.index("--ready-fd") + 1])
if data:
    split = data.find(bytes([0xc3])) + 1
    with os.fdopen(fd, "wb") as pipe:
        pipe.write(data[:split])
        pipe.flush()
        pipe.write(data[split:])
        pipe.flush()
        signal.pause()
else:
    os.close(fd)
""")
    binary.chmod(0o700)
    monkeypatch.setattr(session, "require_stow_binary", lambda: ResolvedBinary(str(binary), BinarySource.PATH))
    monkeypatch.setattr(session, "STARTUP_TIMEOUT_SECONDS", 3)
    children = []
    popen = session.subprocess.Popen

    def spawn(*args, **kwargs):
        child = popen(*args, **kwargs)
        children.append(child)
        return child

    monkeypatch.setattr(session.subprocess, "Popen", spawn)
    yield record
    assert len(children) == 1 and children[0].returncode is not None


def padded_record(size):
    payload = ready_payload(region="MARK").encode().replace(b"MARK", "é".encode())
    return payload.ljust(size - 2) + b"\r\n"


def test_ready_exact_limit_ignores_invalid_tail(ready_child, tmp_path):
    ready_child.write_bytes(padded_record(256 * 1024) + b"\xff\n")
    with session.with_session(data_dir=tmp_path, max_bytes=1) as opened:
        assert opened.region == "é"


@pytest.mark.parametrize("case", ["over", "unterminated", "invalid", "truncated"])
def test_bad_ready_bytes_stop_child(ready_child, tmp_path, case):
    if case == "over":
        data = padded_record(256 * 1024 + 1)
    elif case == "unterminated":
        data = b"x" * (256 * 1024)  # Writer stays open; no room remains for LF.
    else:
        data = b"private-marker" + (b"\xff" if case == "invalid" else b"\xe2\x82") + b"\n"
    ready_child.write_bytes(data)
    with pytest.raises(StowProtocolError) as caught:
        with session.with_session(data_dir=tmp_path):
            pass
    assert caught.value.code == "protocol_mismatch"
    assert caught.value.__context__ is None
    assert "private-marker" not in str(caught.value)
    if case == "unterminated":
        assert "limit" in str(caught.value)


def test_empty_ready_pipe_is_internal(ready_child, tmp_path):
    ready_child.write_bytes(b"")
    with pytest.raises(StowProtocolError) as caught:
        session.open_session(data_dir=tmp_path)
    assert caught.value.code == "internal"


@pytest.mark.parametrize("record, error", [(b"abcd\n", ValueError), (b"\xff\n", UnicodeDecodeError)])
def test_workspace_explicit_limit_keeps_errors(record, error):
    reader, writer = os.pipe()
    with os.fdopen(writer, "wb") as stream:
        stream.write(record)
    with pytest.raises(error) as caught:
        session._read_ready_line(reader, None, None, None, 3, max_bytes=4)
    assert type(caught.value) is error


def test_parses_a_complete_message() -> None:
    ready = parse_ready_message(ready_payload())
    assert ready.endpoint == "http://127.0.0.1:9000"
    assert ready.backend == "filesystem"
    assert ready.capabilities.max_bytes == 16 * 1024 * 1024
    assert ready.capabilities.max_multipart_uploads == 1024
    assert ready.capabilities.max_objects == 1000
    assert ready.capabilities.upstream is False


def test_rejects_a_different_protocol_version() -> None:
    with pytest.raises(StowProtocolError) as caught:
        parse_ready_message(ready_payload(protocolVersion=99))
    assert caught.value.code == "protocol_mismatch"
    assert "99" in str(caught.value)
    assert str(READY_PROTOCOL_VERSION) in str(caught.value)


def test_rejects_invalid_json() -> None:
    with pytest.raises(StowProtocolError) as caught:
        parse_ready_message("not json at all")
    assert caught.value.code == "protocol_mismatch"


def test_rejects_a_json_array() -> None:
    with pytest.raises(StowProtocolError):
        parse_ready_message("[1, 2, 3]")


@pytest.mark.parametrize(
    "field",
    ["binaryVersion", "endpoint", "region", "accessKeyId", "secretAccessKey", "mode", "backend"],
)
def test_rejects_a_missing_string_field(field: str) -> None:
    message = json.loads(ready_payload())
    del message[field]
    with pytest.raises(StowProtocolError) as caught:
        parse_ready_message(json.dumps(message))
    assert field in str(caught.value)


def test_rejects_missing_capabilities() -> None:
    message = json.loads(ready_payload())
    del message["capabilities"]
    with pytest.raises(StowProtocolError) as caught:
        parse_ready_message(json.dumps(message))
    assert "capabilities" in str(caught.value)


def test_rejects_a_boolean_where_a_number_is_required() -> None:
    # bool is a subclass of int in Python, so a naive isinstance check would let
    # True through as the number 1 and the caller would get a nonsense limit.
    message = json.loads(ready_payload())
    message["capabilities"]["maxBytes"] = True
    with pytest.raises(StowProtocolError) as caught:
        parse_ready_message(json.dumps(message))
    assert "maxBytes" in str(caught.value)


def test_rejects_a_number_where_a_boolean_is_required() -> None:
    message = json.loads(ready_payload())
    message["capabilities"]["persistent"] = 1
    with pytest.raises(StowProtocolError) as caught:
        parse_ready_message(json.dumps(message))
    assert "persistent" in str(caught.value)


def test_rejects_an_empty_string_field() -> None:
    message = json.loads(ready_payload())
    message["endpoint"] = ""
    with pytest.raises(StowProtocolError) as caught:
        parse_ready_message(json.dumps(message))
    assert "endpoint" in str(caught.value)


def test_zero_limits_are_carried_through_unchanged() -> None:
    # 0 means the server reported no limit. It must not be confused with a
    # missing field or turned into None, because a caller cannot tell those
    # apart and would guess.
    message = json.loads(ready_payload())
    message["capabilities"]["maxBytes"] = 0
    message["capabilities"]["maxObjects"] = 0
    ready = parse_ready_message(json.dumps(message))
    assert ready.capabilities.max_bytes == 0
    assert ready.capabilities.max_objects == 0


def test_capabilities_preserve_existing_positional_concurrency_argument() -> None:
    capabilities = StowCapabilities(True, True, False, True, True, 10, 20, 30, 4)
    assert capabilities.max_concurrent_requests == 4
    assert capabilities.max_multipart_uploads == 0
