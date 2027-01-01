"""Observe the first HTTP response, including 100 Continue, without automatic retries."""

import socket
import time
from contextlib import contextmanager
from dataclasses import dataclass
from http.client import parse_headers
from urllib.parse import urlsplit
from xml.etree import ElementTree

from listeners import listener

MODES = ("plain", "tls", "workspace")
EXPECT = "Content-Length: 32\r\nExpect: 100-continue\r\n"
CHUNKED = "Transfer-Encoding: chunked\r\n"


@dataclass
class Response:
    status: int
    headers: dict
    body: bytes

    def __str__(self):
        return f"HTTP {self.status} headers={self.headers} body={self.body[:256]!r}"


def read_response(stream):
    # HTTPResponse.begin() discards interim responses, precisely what we need here.
    line = stream.readline(8192)
    fields = line.split()
    if len(fields) < 2 or fields[0] != b"HTTP/1.1":
        raise AssertionError(f"bad response: {line!r}")
    status = int(fields[1])
    headers = {k.lower(): v for k, v in parse_headers(stream).items()}
    if status == 100:
        return Response(status, headers, b"")
    # These probes request connection close and expect only small XML or health replies.
    length = int(headers.get("content-length", "65537"))
    if length < 0 or length > 65537:
        raise AssertionError(f"invalid length: {length}")
    body = stream.read(length)
    if len(body) > 65536 or ("content-length" in headers and len(body) != length):
        raise AssertionError(f"invalid body length: {len(body)}")
    return Response(status, headers, body)


@contextmanager
def wire(endpoint, tls, method, path, headers="", body=""):
    target = urlsplit(endpoint)
    if target.hostname != "127.0.0.1" or target.scheme != ("https" if tls else "http"):
        raise AssertionError(f"unexpected test endpoint: {endpoint}")
    with socket.create_connection((target.hostname, target.port), timeout=3) as raw:
        conn = tls.wrap_socket(raw, server_hostname="localhost") if tls else raw
        with conn, conn.makefile("rb") as reader:
            conn.sendall((f"{method} {path} HTTP/1.1\r\nHost: {target.netloc}\r\n"
                          f"{headers}Connection: close\r\n\r\n{body}").encode())
            yield conn, reader, read_response(reader)


def assert_slow_down(response, context):
    try:
        error = ElementTree.fromstring(response.body)
    except (ElementTree.ParseError, LookupError, ValueError) as exc:
        raise AssertionError(f"{context}: expected SlowDown, got {response}") from exc
    if (response.status != 503 or response.headers.get("retry-after") != "1"
            or error.tag != "Error" or len(error.findall("Code")) != 1
            or error.findtext("Code") != "SlowDown"):
        raise AssertionError(f"{context}: expected SlowDown, got {response}")


def slow_down(endpoint, tls, method, path):
    with wire(endpoint, tls, method, path, EXPECT if method == "PUT" else "") as (_, _, reply):
        assert_slow_down(reply, f"{method} {path}")


def await_admission(endpoint, tls):
    deadline = time.monotonic() + 3
    while True:
        with wire(endpoint, tls, "GET", "/_stow/health") as (_, _, reply):
            if reply.status == 200:
                return
            assert_slow_down(reply, "awaiting release")
        if time.monotonic() >= deadline:
            raise AssertionError(f"slot not released: {reply}")
        time.sleep(0.02)


def abandoned_upload(endpoint, tls, mode):
    for iteration in (1, 2):
        first = None
        try:
            with wire(endpoint, tls, "PUT", "/workspace/unfinished", EXPECT) as (conn, _, first):
                if first.status != 100:
                    raise AssertionError("expected 100 Continue")
                conn.sendall(b"partial")
                slow_down(endpoint, tls, "PUT", "/workspace/another")
                slow_down(endpoint, tls, "GET", "/_stow/health")
            await_admission(endpoint, tls)
        except Exception as error:
            raise AssertionError(f"{mode} iteration={iteration} first PUT={first}: {error}") from error


def check_upload(binary):
    for mode in MODES:
        with listener(binary, mode, 1) as (ready, tls):
            abandoned_upload(ready["endpoint"], tls, mode)


def check_size(binary):
    for mode in MODES:
        for name, headers, body in (
            ("declared", "Content-Length: 5\r\n", ""),
            ("expect", EXPECT, ""),
            ("chunked", CHUNKED, "3\r\nabc\r\n2\r\nde\r\n0\r\n\r\n"),
            ("chunk-declaration", CHUNKED, "1000\r\n"),
            ("split-chunk", CHUNKED + "Expect: 100-continue\r\n", ""),
            ("exact", "Content-Length: 4\r\n", "abcd"),
        ):
            # A preceding connection can still own the slot after the client sees its reply.
            with listener(binary, mode, 1, 4) as (ready, tls):
                endpoint = ready["endpoint"]
                with wire(endpoint, tls, "PUT", "/workspace/key", headers, body) as (conn, reader, reply):
                    if name == "split-chunk" and reply.status == 100:
                        conn.sendall(b"1000\r\n")
                        late = read_response(reader)
                        if late.status != 413 or late.headers.get("connection", "").lower() != "close":
                            raise AssertionError(f"{mode}/{name} late refusal: {late}")
                    elif name == "exact" and reply.status == 403:
                        continue
                    elif (name in ("exact", "split-chunk") or reply.status != 400
                          or b"<Code>EntityTooLarge</Code>" not in reply.body):
                        raise AssertionError(f"{mode}/{name} first PUT: {reply}")
                await_admission(endpoint, tls)
