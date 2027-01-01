"""Exercise the fixed-bucket MCP bridge against a disposable durable store."""

import argparse
import base64
import tempfile
from pathlib import Path

from mcp_checkpoint import session, tool
from stores import require


def encoded(data):
    return base64.b64encode(data).decode("ascii")


def check_guarded(binary, root):
    for protocol in ("2025-11-25", "2026-07-28"):
        check_version(binary, root / protocol, protocol)


def check_version(binary, root, protocol):
    root.mkdir()

    def start(*flags):
        return session(binary, "--object-dir", root, "--bucket", "bucket",
                       "--max-bytes", "8", "--max-objects", "1", *flags, protocol=protocol)

    def call(operation, error=None, outcome=None, **args):
        result = tool(client, "stow_object_" + operation, args, expect_error=error is not None)
        if error:
            require(result["error"]["code"] == error, f"{operation}: {result}")
        if outcome:
            require(result["outcome"] == outcome, f"{operation}: {result}")
        return result

    def read():
        return call("read_for_save", key="report")

    def save(request, data, token=None, error=None, outcome="committed", key="report"):
        guard = {"observation_token": token} if token else {"replace": True}
        return call("save", error, outcome, key=key, request_key=request, data_base64=encoded(data),
                    content_type="text/plain", metadata={"reviewed": "yes"}, **guard)

    def resolve():
        result = call("resolve_save", outcome="committed", key="report", request_key="original")
        require(result["replayed"] is True and result["object"] == original, "receipt changed")

    def capabilities():
        caps = call("capabilities")["capabilities"]
        require(all(caps[k] is True for k in ("persistent", "guarded_saves", "durable_save_requests"))
                and caps["observation_ttl_seconds"] > 0, "missing durable guard capabilities")

    with start("--create-bucket") as client:
        require(len(client.request("tools/list", {})["tools"]) == 5, "unexpected object tools")
        capabilities()
        absent = read()
        token = absent["observation_token"]
        require(absent["absent"] is True and token, "missing absence guard")
        original = save("original", b"original", token)["object"]
        require(original["size"] == 8 and original["content_type"] == "text/plain"
                and original["metadata"]["reviewed"] == "yes", "missing metadata")
        require(save("original", b"original", token)["replayed"] is True, "missing replay")
        save("original", b"changed", token, "request_conflict", "unknown")
        save("missing", b"x", token, "conflict", "not_committed")
    require((root / "state.json").is_file(), "store was not persisted")

    with start() as client:
        resolve()
        save("expired", b"x", token, "invalid_observation", "unknown")
        observed = read()
        require(observed["object"]["data_base64"] == encoded(b"original"), "reopen changed bytes")
        token = observed["observation_token"]
        save("bytes", b"123456789", error="quota_exceeded", outcome="not_committed")
        save("count", b"", key="other", error="quota_exceeded", outcome="not_committed")
        save("later", b"later")
        save("stale", b"stale", token, "conflict", "not_committed")
        resolve()
        latest = read()
        require(latest["object"]["data_base64"] == encoded(b"later"), "stale write changed bytes")
        capabilities()
        require(latest["observation_token"] and call("release_observation", observation_token=latest["observation_token"])["released"] is True,
                "latest release failed")
        back = save("back", b"original")
        require(back["object"]["etag"] == original["etag"], "changed-back fixture needs equal ETags")
        save("aba", b"stale", token, "conflict", "not_committed")
        latest = read()["observation_token"]
        require(call("release_observation", observation_token=latest)["released"] is True, "release failed")
        save("released", b"x", latest, "invalid_observation", "unknown")

    with start("--read-only") as client:
        read()
        save("denied", b"denied", error="denied", outcome="unknown")
    with start() as client:
        require(read()["object"]["data_base64"] == encoded(b"original"), "refusal changed bytes")
        resolve()
        # Leave one reply unread. The next process must resolve it without another write.
        client._send({"jsonrpc": "2.0", "id": 1000, "method": "tools/call", "params": {
            "name": "stow_object_save", "arguments": {
                "key": "report", "request_key": "unread", "replace": True, "data_base64": encoded(b"new")
            }
        }})
    with start() as client:
        receipt = call("resolve_save", outcome="committed", key="report", request_key="unread")
        require(receipt["replayed"] is True and read()["object"]["data_base64"] == encoded(b"new"),
                "unread reply could not be resolved")
    print(f"verified guarded MCP lifecycle {protocol}")

    # Start from a blind replacement in a separate store with default limits.
    def fresh(*flags):
        return session(binary, "--object-dir", root.with_name(protocol + "-readonly"), "--bucket", "objects", *flags, protocol=protocol)

    with fresh("--create-bucket") as client:
        call("save", outcome="committed", key="report", request_key="rk-initial",
             replace=True, data_base64=encoded(b"original"))
    with fresh("--read-only") as client:
        require(read()["object"]["data_base64"] == encoded(b"original"), "read-only read changed bytes")
        call("save", "denied", "unknown", key="report", request_key="rk-denied",
             replace=True, data_base64=encoded(b"denied"))
    with fresh() as client:
        require(read()["object"]["data_base64"] == encoded(b"original"), "denial changed bytes")
    print(f"verified guarded MCP read-only {protocol}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    with tempfile.TemporaryDirectory() as folder:
        check_guarded(parser.parse_args().binary.resolve(strict=True), Path(folder))
    print("PASS guarded MCP lifecycle, quota and reopen")
