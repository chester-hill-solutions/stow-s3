"""Synthetic upstream only. Each launch is a separate embedded application lifetime."""
import fcntl
import hashlib
import json
import subprocess
import sys
import tempfile
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from threading import Thread


# The isolated runner omits the script directory from sys.path.
sys.path.insert(0, str(Path(__file__).resolve().parent))
import retention
import sync_check
import recovery_check
import collection_check
from budget import profiles


class Origin(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, data=b""):
        self.send_response(code)
        self.send_header("Content-Length", str(len(data)))
        if code == 200 and self.path in self.server.attributes:
            collection_check.headers(self, data)
        elif code == 200 and self.path in ("/bucket/map.bin", "/bucket/legend.bin"):
            retention.headers(self, data)
        else:
            self.send_header("Content-Type", "application/octet-stream")
        if code == 200:
            self.send_header("ETag", '"' + hashlib.sha256(data).hexdigest() + '"')
        self.end_headers()
        self.wfile.write(data)

    def parse_request(self):
        if not super().parse_request():
            return False
        self.server.calls.append((self.command, self.path))
        return True

    def request_ok(self):
        if not self.headers.get("Authorization", "").startswith("AWS4-HMAC-SHA256 Credential=origin/"):
            self.reply(403)
            return False
        return True

    def do_GET(self):
        if not self.request_ok():
            return
        if self.path in self.server.objects:
            self.reply(200, self.server.objects[self.path])
        else:
            self.reply(404, (f"<Error><Code>NoSuchKey</Code><Message>missing</Message>"
                             f"<Resource>{self.path}</Resource></Error>").encode())

    def do_PUT(self):
        if not self.request_ok():
            return
        if self.path != "/bucket/draft" or self.headers.get("If-None-Match") != "*":
            return self.reply(403)
        body = self.rfile.read(int(self.headers["Content-Length"]))
        if self.server.fault == "race":
            self.server.objects[self.path] = b"other"
        if self.path in self.server.objects:
            return self.reply(412)
        self.server.objects[self.path] = body
        if self.server.loss:
            self.close_connection = True
        else:
            self.reply(200)


def scenario(app, root, upstream, mode):
    endpoint = f"http://127.0.0.1:{upstream.server_port}"
    route = ["stow-s3-v1", endpoint, "us-east-1", "bucket", "path", "origin"]
    dest = hashlib.sha256(json.dumps(route, separators=(",", ":")).encode()).hexdigest()
    draft = "/bucket/draft"
    upstream.attributes = {}
    upstream.fault = mode
    upstream.loss = mode in ("loss", "competing")
    upstream.objects = {"/bucket/map.bin": b"map", "/bucket/legend.bin": b"legend", "/bucket/notes.bin": b"never"}
    upstream.calls = []

    def run(action, *values, calls=(), code=200):
        upstream.calls.clear()
        result = subprocess.run([app, root, endpoint, dest, action, *values], capture_output=True,
                                text=True, timeout=15, check=True)
        assert upstream.calls == list(calls), (action, upstream.calls)
        print(action, result.stdout.split("|", 1)[0], upstream.calls)
        status, revision, body = result.stdout.rstrip("\n").split("|", 2)
        assert int(status) == code, (action, status, body)
        return revision, body

    if mode in ("type", "metadata", "missing", "checksum", "bytes", "oversized"):
        if mode in ("bytes", "oversized"):
            upstream.objects["/bucket/map.bin"] = b"bad" if mode == "bytes" else b"toolong"
        return retention.reject(app, root, upstream, endpoint, dest, run)

    fill_order = ("legend", "map") if mode == "reverse" else ("map", "legend")
    for key in fill_order:
        assert run("fill-" + key, calls=[("GET", "/bucket/" + key + ".bin")])[1] == key
    for key in ("map", "legend"):
        assert run("read-" + key)[1] == key
    b, _ = run("save-B")
    assert len(b) == 32
    assert run("online") == (b, "B")
    if mode == "lost-select":
        recovery_check.lost_select(app, root, upstream, endpoint, dest, b)
    else:
        assert json.loads(run("select", b, calls=[("GET", draft)])[1])["state"] == "selected"
    if mode == "identities":
        sync_check.check(app, root, upstream, endpoint, dest, "1" * 32, b, "selected", "not_attempted",
                         code=1, working="unavailable", selected="working")
    c, _ = run("save-C")
    assert c != b and len(c) == 32
    if mode in collection_check.MODES:
        return collection_check.check(app, sys.argv[2], root, upstream, endpoint, dest, c, b, run, mode)
    if mode == "keep" or mode in profiles:
        return retention.check(app, root, upstream, endpoint, dest, run, b, c, mode)
    sync_check.check(app, root, upstream, endpoint, dest, c, b, "selected", "not_attempted")
    if mode in ("lost-select", "lost-send", "race", "identities"):
        return recovery_check.recovery(app, root, upstream, endpoint, dest, c, b, run, mode)
    journal = root / "cache/outbox.json"
    before = journal.read_bytes()
    run("denied", code=403)
    run("no-consent", code=403)
    run("changed", code=409)
    assert journal.read_bytes() == before
    if mode == "conflict":
        upstream.objects[draft] = b"other"
    traffic = [("GET", draft)] + ([] if mode == "conflict" else [("PUT", draft)])
    sent = json.loads(run("send", calls=traffic)[1])
    if mode == "competing":
        assert sent["state"] == "uncertain" and upstream.objects[draft] == b"B"
        return recovery_check.recovery(app, root, upstream, endpoint, dest, c, b, run, mode, sent)
    assert sent["revision"] == b and sent["sha256"] == hashlib.sha256(b"B").hexdigest()
    assert sent["state"] == {"ack": "acknowledged", "conflict": "conflict", "loss": "uncertain"}[mode]
    sync_check.after_send(app, root, upstream, endpoint, dest, c, b, sent)
    assert run("online") == (c, "C")
    assert run("current") == (c, "C")
    assert upstream.objects[draft] == (b"other" if mode == "conflict" else b"B")
    for rev, action, source, delivery in [
        (c, "working", "working", "unknown"),
        (b, "publication", "unavailable" if mode == "ack" else "retained",
         {"ack": "acknowledged", "loss": "unknown", "conflict": "not_attempted"}[mode])
    ]:
        status = json.loads(run(action, rev)[1])
        assert status["scope"] == action
        if source == "unavailable":
            assert "sha256" not in status
        else:
            assert status["sha256"] == hashlib.sha256(b"C" if rev == c else b"B").hexdigest()
        print(status["scope"], status["commit"], status["readability"], status["delivery"])
        assert (status["commit"], status["revision"], status["readability"], status["delivery"]) == (
            "confirmed", rev, source, delivery)

    if mode in ("conflict", "loss"):
        recovery_check.recovery(app, root, upstream, endpoint, dest, c, b, run, mode, sent)

    # The application also refuses a directory already leased by another owner.
    def refuse(code, *args):
        upstream.calls.clear()
        result = subprocess.run([app, root, endpoint, dest, *args], timeout=15)
        assert result.returncode == code and not upstream.calls, (args, result.returncode, upstream.calls)

    for name, code in (("data", 3), ("cache", 4)):
        with (root / name / ".stow.lock").open("rb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            refuse(code, "current")
        assert run("current") == (c, "C")
    refuse(2, "publication", "x" * 1024)
    assert "<Code>EntityTooLarge</Code>" in run("too-large", code=400)[1]
    assert run("current") == (c, "C")
    upstream.objects["/bucket/large"] = b"x" * 4097
    upstream.calls.clear()
    result = subprocess.run([app, root, endpoint, dest, "fill-large"], capture_output=True, timeout=15)
    assert result.returncode == 12 and not result.stdout and upstream.calls == [("GET", "/bucket/large")]
    assert run("current") == (c, "C")
    assert upstream.objects[draft] == (b"other" if mode == "conflict" else b"B")
    print("PASS", mode)


if not __debug__:
    raise RuntimeError("Fieldbook checks require assertions")

with tempfile.TemporaryDirectory() as tmp, HTTPServer(("127.0.0.1", 0), Origin) as upstream:
    worker = Thread(target=upstream.serve_forever)
    worker.start()
    try:
        for mode in (*collection_check.MODES, "lost-select", "lost-send", "race", "competing", "ack", "conflict", "loss", "identities", "keep", *profiles, "type", "metadata", "missing", "checksum", "bytes", "oversized"):
            scenario(Path(sys.argv[1]).resolve(), Path(tmp) / mode, upstream, mode)
    finally:
        upstream.shutdown()
        worker.join()
