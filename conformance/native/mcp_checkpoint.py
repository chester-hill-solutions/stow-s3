"""Direct stdio JSON-RPC gate for portable workspace checkpoint objects and diff."""

from __future__ import annotations

import json
import os
import select
import signal
import subprocess
import tempfile
import time
from pathlib import Path

from listeners import prepare_workspace
from native_process import child_env


_PROTOCOL_VERSION = "2025-11-25"
_LINE_LIMIT = 1 << 20
_READ_TIMEOUT = 15


class StdioMCP:
    def __init__(self, process: subprocess.Popen[bytes], stderr) -> None:
        self.process = process
        self.stderr = stderr
        self._buffer = bytearray()
        self._next_id = 1

    def _stderr_tail(self) -> str:
        self.stderr.flush()
        size = self.stderr.seek(0, os.SEEK_END)
        self.stderr.seek(max(0, size - 4096))
        return self.stderr.read(4096).decode("utf-8", errors="replace")

    def _line(self, timeout: float) -> bytes:
        deadline = time.monotonic() + timeout
        while True:
            newline = self._buffer.find(b"\n")
            if newline >= 0:
                line = bytes(self._buffer[:newline]).rstrip(b"\r")
                del self._buffer[: newline + 1]
                return line
            if len(self._buffer) > _LINE_LIMIT:
                raise RuntimeError("MCP stdio response exceeded the 1 MiB line limit")
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"MCP stdio response timed out with partial line {bytes(self._buffer)!r}")
            stdout = self.process.stdout
            if stdout is None:
                raise RuntimeError("MCP child has no stdout pipe")
            ready, _, _ = select.select([stdout], [], [], remaining)
            if not ready:
                raise TimeoutError(
                    f"MCP stdio response timed out with partial line {bytes(self._buffer)!r}"
                )
            chunk = os.read(stdout.fileno(), min(65536, _LINE_LIMIT + 1 - len(self._buffer)))
            if not chunk:
                raise RuntimeError(
                    f"MCP child closed stdout (exit={self.process.poll()}); "
                    f"partial line={bytes(self._buffer)!r}; stderr={self._stderr_tail()!r}"
                )
            self._buffer.extend(chunk)

    def _send(self, message: dict[str, object]) -> None:
        if self.process.poll() is not None or self.process.stdin is None:
            raise RuntimeError(f"MCP child exited before request: {message!r}")
        wire = json.dumps(message, separators=(",", ":")).encode("utf-8") + b"\n"
        self.process.stdin.write(wire)
        self.process.stdin.flush()

    def request(self, method: str, params: dict[str, object], timeout: float = _READ_TIMEOUT) -> dict:
        request_id = self._next_id
        self._next_id += 1
        deadline = time.monotonic() + timeout
        self._send({"jsonrpc": "2.0", "id": request_id, "method": method, "params": params})
        while True:
            line = self._line(max(0, deadline - time.monotonic()))
            if not line:
                continue
            try:
                response = json.loads(line)
            except (UnicodeDecodeError, json.JSONDecodeError) as error:
                raise RuntimeError(f"invalid MCP JSON-RPC line: {line!r}") from error
            if not isinstance(response, dict) or response.get("jsonrpc") != "2.0":
                raise RuntimeError(f"invalid MCP JSON-RPC response: {response!r}")
            if "method" in response and "id" not in response:
                continue
            if response.get("id") != request_id:
                raise RuntimeError("unexpected MCP response id")
            if "error" in response:
                raise RuntimeError(f"MCP {method} returned error: {response['error']!r}")
            result = response.get("result")
            if not isinstance(result, dict):
                raise RuntimeError(f"MCP {method} returned no result object: {response!r}")
            return result

    def notify(self, method: str, params: dict[str, object] | None = None) -> None:
        message: dict[str, object] = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            message["params"] = params
        self._send(message)

    def close(self, body_failed: bool) -> None:
        try:
            self.notify("notifications/exit")
        except (BrokenPipeError, OSError, RuntimeError):
            pass
        if self.process.stdin is not None:
            try:
                self.process.stdin.close()
            except OSError:
                pass
        try:
            status = self.process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            self.process.send_signal(signal.SIGTERM)
            try:
                status = self.process.wait(timeout=2)
            except subprocess.TimeoutExpired:
                self.process.kill()
                status = self.process.wait()
        if status and not body_failed:
            raise RuntimeError(
                f"MCP child exited with status {status}; stderr={self._stderr_tail()!r}"
            )


def _start_mcp(binary: Path, registry: Path, workspace_id: str) -> StdioMCP:
    args = [
        str(binary),
        "mcp",
        "--registry-dir",
        str(registry),
        "--workspace-id",
        workspace_id,
        "--timeout",
        "10s",
        "--workspace-files",
        "--workspace-edit",
        "--read-root",
        "docs",
        "--write-root",
        "docs",
        "--coordination",
        "host_quiesced",
    ]
    stderr = tempfile.TemporaryFile()
    try:
        process = subprocess.Popen(
            args,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=stderr,
            env=child_env(),
        )
    except OSError:
        stderr.close()
        raise
    client = StdioMCP(process, stderr)
    try:
        initialized = client.request(
            "initialize",
            {
                "protocolVersion": _PROTOCOL_VERSION,
                "capabilities": {},
                "clientInfo": {"name": "stow-native-conformance", "version": "1"},
            },
            timeout=10,
        )
        if initialized.get("protocolVersion") != _PROTOCOL_VERSION:
            raise RuntimeError(
                f"unexpected MCP protocol version: {initialized.get('protocolVersion')!r}"
            )
        client.notify("notifications/initialized")
        return client
    except BaseException:
        client.close(body_failed=True)
        stderr.close()
        raise


def _tool(client: StdioMCP, name: str, arguments: dict[str, object]) -> dict:
    response = client.request(
        "tools/call", {"name": name, "arguments": arguments}
    )
    if response.get("isError") is True:
        raise RuntimeError(f"MCP tool {name} returned an error: {response!r}")
    content = response.get("content")
    if not isinstance(content, list):
        raise RuntimeError(f"MCP tool {name} returned no content list: {response!r}")
    for item in content:
        if isinstance(item, dict) and item.get("type") == "text" and isinstance(item.get("text"), str):
            try:
                result = json.loads(item["text"])
            except json.JSONDecodeError as error:
                raise RuntimeError(f"MCP tool {name} returned invalid JSON: {item['text']!r}") from error
            if isinstance(result, dict):
                return result
            raise RuntimeError(f"MCP tool {name} returned a non-object result: {result!r}")
    raise RuntimeError(f"MCP tool {name} returned no text result: {response!r}")


def _required_map(value: object, context: str) -> dict:
    if not isinstance(value, dict):
        raise AssertionError(f"{context} must be an object, got {value!r}")
    return value


def _required_list(value: object, context: str) -> list:
    if not isinstance(value, list):
        raise AssertionError(f"{context} must be an array, got {value!r}")
    return value


def check_mcp(candidate: Path, previous: Path, base: Path) -> None:
    """Check portable checkpoint modes, MCP object capture, inspect, and diff."""
    candidate = Path(candidate).resolve(strict=True)
    previous = Path(previous).resolve(strict=True)
    base = Path(base).resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="stow-mcp-checkpoint-", dir=base) as directory:
        fixture_base = Path(directory)
        workspace_id, registry = prepare_workspace(
            candidate, fixture_base, "docs/note.txt", "seed"
        )
        client = _start_mcp(candidate, registry, workspace_id)
        body_failed = True
        try:
            created = _tool(
                client,
                "stow_checkpoint_create",
                {"workspace_id": workspace_id, "request_key": "mcp-portable-one"},
            )
            capture = _required_map(created.get("capture"), "checkpoint create capture")
            checkpoint = _required_map(capture.get("checkpoint"), "checkpoint create checkpoint")
            first = checkpoint.get("id")
            if created.get("outcome") != "committed" or capture.get("replayed") is not False:
                raise AssertionError(f"first checkpoint create was not a fresh commit: {created!r}")
            if not isinstance(first, str) or not first:
                raise AssertionError(f"first checkpoint id is missing: {created!r}")

            from portable import check_modes

            check_modes(previous, registry, first, fixture_base)

            observed = _tool(
                client,
                "stow_workspace_file_read_for_save",
                {"path": "docs/note.txt"},
            )
            token = observed.get("observation_token")
            if not isinstance(token, str) or not token:
                raise AssertionError(f"workspace observation has no token: {observed!r}")
            saved = _tool(
                client,
                "stow_workspace_file_save",
                {
                    "path": "docs/note.txt",
                    "text": "later",
                    "request_key": "mcp-portable-save",
                    "observation_token": token,
                },
            )
            if saved.get("outcome") != "committed":
                raise AssertionError(f"workspace file save was not committed: {saved!r}")

            created = _tool(
                client,
                "stow_checkpoint_create",
                {"workspace_id": workspace_id, "request_key": "mcp-portable-two"},
            )
            capture = _required_map(created.get("capture"), "second checkpoint create capture")
            checkpoint = _required_map(capture.get("checkpoint"), "second checkpoint create checkpoint")
            second = checkpoint.get("id")
            if created.get("outcome") != "committed" or capture.get("replayed") is not False:
                raise AssertionError(f"second checkpoint create was not a fresh commit: {created!r}")
            if not isinstance(second, str) or not second or second == first:
                raise AssertionError(f"second checkpoint id is missing or reused: {created!r}")

            inspected = _tool(
                client, "stow_checkpoint_inspect", {"checkpoint_id": first}
            )
            entries = _required_list(inspected.get("entries"), "checkpoint inspect entries")
            kinds = {
                _required_map(entry, "checkpoint inspect entry").get("kind")
                for entry in entries
            }
            missing = {"file", "object", "bucket"} - kinds
            if missing:
                raise AssertionError(
                    f"checkpoint inspect omitted kinds {sorted(missing)!r}: {entries!r}"
                )

            diff = _tool(
                client,
                "stow_checkpoint_diff",
                {"from_id": first, "to_id": second},
            )
            diff_entries = _required_list(diff.get("entries"), "checkpoint diff entries")
            found_file_change = False
            found_object_change = False
            for raw in diff_entries:
                entry = _required_map(raw, "checkpoint diff entry")
                if entry.get("kind") == "change":
                    change = _required_map(entry.get("change"), "file change")
                    found_file_change |= change.get("path") == "docs/note.txt"
                elif entry.get("kind") == "object_change":
                    change = _required_map(entry.get("object_change"), "object change")
                    found_object_change |= (
                        change.get("key") == "docs/note.txt"
                        and change.get("kind") == "changed"
                    )
            if not found_file_change or not found_object_change:
                raise AssertionError(
                    "checkpoint diff omitted the note file/object change: "
                    f"file={found_file_change}, object={found_object_change}, "
                    f"entries={diff_entries!r}"
                )
            body_failed = False
        finally:
            try:
                client.close(body_failed=body_failed)
            finally:
                client.stderr.close()
