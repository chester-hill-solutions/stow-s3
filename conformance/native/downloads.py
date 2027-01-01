"""Hold a real signed response open while checking other requests on the listener."""

import socket
import time
from contextlib import ExitStack, contextmanager
from http.server import BaseHTTPRequestHandler, HTTPServer
from threading import Event, Thread
from http.client import HTTPResponse, parse_headers
from pathlib import Path
from urllib.parse import urlsplit

from listeners import listener
from admission import EXPECT, MODES, assert_slow_down, await_admission, read_response, slow_down
from botocore.auth import S3SigV4Auth, S3SigV4QueryAuth
from botocore.awsrequest import AWSRequest
from botocore.credentials import Credentials

MIB = 1 << 20


def require(condition, message):
    if not condition:
        raise AssertionError(message)


class Downloads:
    def __init__(self, ready, tls):
        self.url = ready["endpoint"]
        self.host = urlsplit(self.url)
        require(self.host.hostname == "127.0.0.1", "expected loopback listener")
        self.tls = tls
        self.root = Path(ready["root"]) if "workspace_id" in ready else None
        self.bucket = "workspace" if self.root else "bucket"
        self.credentials = Credentials(
            ready["access_key_id" if self.root else "access_key"],
            ready["secret_access_key" if self.root else "secret_key"],
        )
        if not self.root:
            self.request("PUT", "", 200)

    def seed(self, key, body):
        if self.root:
            (self.root / key).write_bytes(body)
        else:
            self.request("PUT", key, 200, body=body)

    def wire(self, method, key, body, headers, close):
        url = f"{self.url}/{self.bucket}/{key}"
        request = AWSRequest(method=method, url=url, data=body, headers=headers)
        auth = S3SigV4QueryAuth if method == "GET" else S3SigV4Auth
        auth(self.credentials, "s3", "us-east-1").add_auth(request)
        parsed = urlsplit(request.url)
        target = parsed.path + ("?" + parsed.query if parsed.query else "")
        lines = [f"{method} {target} HTTP/1.1", f"Host: {parsed.netloc}"]
        lines.extend(f"{k}: {v}" for k, v in request.headers.items())
        if method == "PUT":
            lines.append(f"Content-Length: {len(body)}")
        if close:
            lines.append("Connection: close")
        return ("\r\n".join(lines) + "\r\n\r\n").encode() + body

    @contextmanager
    def connection(self, wire, pause=False, method="GET"):
        with socket.create_connection((self.host.hostname, self.host.port), timeout=5) as sock:
            sock.settimeout(30)
            if pause:
                sock.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 65536)
            stream = self.tls.wrap_socket(sock, server_hostname="localhost") if self.tls else sock
            with stream, HTTPResponse(stream, method=method) as response:
                stream.sendall(wire)
                response.begin()
                yield response

    def request(self, method, key, status, *, headers=None, body=b"", release=False):
        wire = self.wire(method, key, body, headers, True)
        deadline = time.monotonic() + 5
        while True:
            with self.connection(wire, method=method) as response:
                data = response.read()
                if response.status == 503:
                    require(response.getheader("Retry-After") == "1" and b"<Code>SlowDown</Code>" in data,
                            f"malformed SlowDown for {key}: {data[:256]!r}")
                    if release and time.monotonic() < deadline:
                        continue
                require(response.status == status,
                        f"{method} {key}: expected {status}, got {response.status}: {data[:256]!r}")
                return data, response.headers

    @contextmanager
    def paused(self, follow="keep"):
        wire = self.wire("GET", "key", b"", None, follow == "close")
        if follow == "upload":
            wire += (f"PUT /bucket/new HTTP/1.1\r\nHost: {self.host.netloc}\r\n{EXPECT}\r\n").encode()
        elif follow in ("cold", "download"):
            wire += self.wire("GET", "cold" if follow == "cold" else "key", b"", None, True)
        elif follow == "pipeline":
            wire += (f"GET /_stow/health HTTP/1.1\r\nHost: {self.host.netloc}\r\n"
                     "Connection: close\r\n\r\n").encode()
        with self.connection(wire, pause=True) as response:
            require(response.status == 200 and response.peek(1), f"paused GET: {response.status}")
            yield response


def check_drain(srv):
    body = b"01234567" * MIB
    srv.seed("key", body)
    for follow in ("keep", "pipeline", "abandon", "close"):
        with srv.paused(follow) as response:
            slow_down(srv.url, srv.tls, "GET", "/_stow/health")
            slow_down(srv.url, srv.tls, "PUT", "/bucket/new")
            if follow != "abandon":
                # Keep the same buffered reader for the pipelined headers.
                require(response.length == len(body), "incorrect download length")
                require(response.fp.read(len(body)) == body, f"{follow}: corrupted download")
                if follow == "pipeline":
                    status = response.fp.readline().split()
                    require(status[1:2] == [b"200"], f"pipeline status: {status}")
        await_admission(srv.url, srv.tls)


def check_budget(srv):
    small = b"s" * (4 * MIB)
    large = b"g" * (16 * MIB + 1)
    srv.seed("key", b"k" * (12 * MIB))
    srv.seed("exact", small)
    srv.seed("over", small + b"x")
    srv.seed("large", large)
    with srv.paused():
        for key in ("over", "large"):
            srv.request("GET", key, 503)
            require(srv.request("GET", "exact", 200)[0] == small, "exact budget failed")
    require(srv.request("GET", "large", 200, release=True)[0] == large, "exclusive download failed")
    await_admission(srv.url, srv.tls)


def check_selection(srv):
    srv.seed("key", b"a" * (12 * MIB))
    with srv.paused() as response:
        tag = response.getheader("ETag")
        require(tag, "missing validator")
        for headers, status in [
            ({"Range": "bytes=2-4194305", "If-Match": tag}, 206),
            ({"Range": "bytes=2-4194306", "If-Match": tag}, 503),
            ({"If-None-Match": tag}, 304),
            ({"If-Match": '"stale"'}, 412),
            ({"Range": "bytes=12582912-"}, 416),
        ]:
            if srv.root:
                status = 503
            data, reply = srv.request("GET", "key", status, headers=headers)
            if status == 206:
                require(data == b"a" * (4 * MIB) and reply["Content-Range"] == "bytes 2-4194305/12582912",
                        "wrong selected range")
            if status == 416:
                require(reply.get_all("Content-Range") == ["bytes */12582912"]
                        and b"<Code>InvalidRange</Code>" in data, "wrong unsatisfiable range response")
            if status == 304:
                require(not data and reply["ETag"] == tag, "wrong conditional response")


def pipeline_credit(binary):
    body = b"d" * (12 * MIB)
    for mode in MODES:
        with listener(binary, mode, 2, 20 * MIB, memory=True) as (ready, tls):
            srv = Downloads(ready, tls)
            srv.seed("key", body)
            with srv.paused("upload") as first:
                require(first.length == len(body) and first.fp.read(len(body)) == body,
                        f"{mode}: first download truncated")
                require(read_response(first.fp).status == 100, f"{mode}: expected upload Continue")
                require(srv.request("GET", "key", 200)[0] == body,
                        f"{mode}: download while upload waits was truncated")
            await_admission(srv.url, tls)
            print("verified pipeline credit", mode)


@contextmanager
def cold_origin(body):
    """Signal only after the second pipelined GET has consumed the upstream body."""
    sent = Event()
    requests = []

    class Origin(BaseHTTPRequestHandler):
        def do_GET(self):
            requests.append((self.command, self.path))
            if self.path != "/bucket/cold":
                self.send_error(400)
                return
            self.connection.settimeout(8)
            self.send_response(200)
            self.send_header("ETag", '"upstream"')
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            sent.set()

        def log_message(self, *args):
            pass

    with HTTPServer(("127.0.0.1", 0), Origin) as origin:
        thread = Thread(target=origin.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"http://127.0.0.1:{origin.server_port}", sent
        finally:
            origin.shutdown()
            thread.join(timeout=3)
            require(not thread.is_alive(), "cold origin failed to stop")
        require(requests == [("GET", "/bucket/cold")], f"unexpected cold requests: {requests}")


def tls_overlap(binary):
    body = b"abcdefgh" * MIB
    for slots in (1, 2):
        with ExitStack() as stack:
            origin, sent = stack.enter_context(cold_origin(body)) if slots == 2 else (None, None)
            ready, tls = stack.enter_context(listener(binary, "tls", slots, memory=True, origin=origin))
            srv = Downloads(ready, tls)
            srv.seed("key", body)
            srv.seed("one", b"1")
            with srv.paused("cold" if origin else "download") as first:
                if origin:
                    require(sent.wait(8), "second TLS download did not reach the origin")
                    _, headers = srv.request("HEAD", "cold", 200)
                    require(int(headers["Content-Length"]) == len(body), "retained HEAD size")
                    srv.request("GET", "one", 503)
                else:
                    slow_down(srv.url, tls, "GET", "/_stow/health")
                require(first.length == len(body) and first.fp.read(len(body)) == body,
                        "first TLS download truncated")
                if not origin:
                    assert_slow_down(read_response(first.fp), "second TLS download")
                else:
                    status = first.fp.readline(8192).split()
                    require(status[:2] == [b"HTTP/1.1", b"200"], f"second TLS download: {status}")
                    length = int(parse_headers(first.fp)["Content-Length"])
                    # Keep the second response blocked until the first one's credit is reused.
                    require(srv.request("GET", "key", 200)[0] == body, "credit not returned")
                    require(length == len(body) and first.fp.read(length) == body,
                            "second TLS download truncated")
            await_admission(srv.url, tls)
            require(srv.request("GET", "key", 200)[0] == body, "TLS recovery failed")
            print("verified TLS overlap", slots)


def exercise(binary, check, slots, limit=None):
    for mode in MODES:
        try:
            with listener(binary, mode, slots, limit, memory=True) as (ready, tls):
                check(Downloads(ready, tls))
        except Exception as error:
            raise AssertionError(f"{mode} {check.__name__}: {error}") from error
