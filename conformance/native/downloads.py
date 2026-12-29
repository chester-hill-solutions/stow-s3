"""Hold a real signed response open while checking other requests on the listener."""

import socket
import time
from contextlib import contextmanager
from http.client import HTTPResponse
from pathlib import Path
from urllib.parse import urlsplit

from listeners import listener
from admission import slow_down, await_admission, MODES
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
    def connection(self, wire, pause=False):
        with socket.create_connection((self.host.hostname, self.host.port), timeout=5) as sock:
            sock.settimeout(30)
            if pause:
                sock.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 65536)
            stream = self.tls.wrap_socket(sock, server_hostname="localhost") if self.tls else sock
            with stream, HTTPResponse(stream) as response:
                stream.sendall(wire)
                response.begin()
                yield response

    def request(self, method, key, status, *, headers=None, body=b"", release=False):
        wire = self.wire(method, key, body, headers, True)
        deadline = time.monotonic() + 5
        while True:
            with self.connection(wire) as response:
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
        if follow == "pipeline":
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
            if status == 304:
                require(not data and reply["ETag"] == tag, "wrong conditional response")

def exercise(binary, check, slots, limit=None):
    for mode in MODES:
        try:
            with listener(binary, mode, slots, limit, memory=True) as (ready, tls):
                check(Downloads(ready, tls))
        except Exception as error:
            raise AssertionError(f"{mode} {check.__name__}: {error}") from error
