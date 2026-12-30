"""Check the native server's global request limit across reactor shards."""

from __future__ import annotations

from contextlib import ExitStack, contextmanager
from http.client import HTTPConnection, HTTPException, RemoteDisconnected
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import signal
import socket
import tempfile
from threading import Event, Thread
import time
from pathlib import Path
from typing import Iterator
from urllib.parse import urlsplit

from botocore.auth import S3SigV4Auth
from botocore.awsrequest import AWSRequest
from botocore.credentials import Credentials

from admission import slow_down, await_admission
from native_process import server
from stores import s3_client


_TIMEOUT = 15
_BUCKET = "bucket"
_KEY = "key"


def _require_loopback(endpoint: str) -> None:
    host = urlsplit(endpoint).hostname
    if host not in {"127.0.0.1", "::1", "localhost"}:
        raise AssertionError(f"concurrency fixture endpoint must be loopback: {endpoint!r}")


@contextmanager
def loopback_proxy(origin: str, permit=None, *, refusal=403, listing=None, drop_reply=None) -> Iterator[tuple[str, Event, Event]]:
    target = urlsplit(origin)
    _require_loopback(origin)
    entered, release = Event(), Event()

    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def do_GET(self) -> None:
            self._forward()

        def do_HEAD(self) -> None:
            self._forward()

        def do_PUT(self) -> None:
            self._forward()

        def do_POST(self) -> None:
            self._forward()

        def do_DELETE(self) -> None:
            self._forward()

        def _forward(self) -> None:
            if permit is not None and not permit(self.command, self.path, self.headers):
                self.send_error(refusal, "synthetic request refused")
                return
            if listing is not None and self.command == "GET" and "list-type=2" in self.path:
                payload = listing()
                self.send_response(200)
                self.send_header("Content-Type", "application/xml")
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)
                return
            if permit is None and self.command == "GET" and urlsplit(self.path).path == f"/{_BUCKET}/{_KEY}":
                entered.set()
                if not release.wait(_TIMEOUT):
                    self.send_error(504, "local upstream hold timed out")
                    return
            length = int(self.headers.get("Content-Length", "0"))
            body = self.rfile.read(length) if length else None
            connection = HTTPConnection(target.hostname, target.port, timeout=_TIMEOUT)
            try:
                forwarded = {
                    name: value
                    for name, value in self.headers.items()
                    if name.lower() not in {"connection", "keep-alive", "transfer-encoding"}
                }
                connection.request(self.command, self.path, body=body, headers=forwarded)
                response = connection.getresponse()
                payload = response.read()
                if drop_reply and drop_reply(self.command, self.path, self.headers, response.status):
                    self.close_connection = True
                    return
                self.send_response(response.status, response.reason)
                for name, value in response.getheaders():
                    if name.lower() not in {
                        "connection", "keep-alive", "transfer-encoding", "content-length", "server", "date"
                    }:
                        self.send_header(name, value)
                if self.command == "HEAD":
                    content_length = response.getheader("Content-Length")
                    if content_length is not None:
                        self.send_header("Content-Length", content_length)
                else:
                    self.send_header("Content-Length", str(len(payload)))
                self.send_header("Connection", "close")
                self.end_headers()
                if self.command != "HEAD":
                    self.wfile.write(payload)
            finally:
                connection.close()

        def log_message(self, format: str, *args: object) -> None:
            return

    class Proxy(ThreadingHTTPServer):
        daemon_threads = True

        def handle_error(self, request: object, client_address: object) -> None:
            # A client disconnect during the held request is the case under test.
            return

    proxy = Proxy(("127.0.0.1", 0), Handler)
    thread = Thread(target=proxy.serve_forever, name="native-concurrency-proxy", daemon=True)
    thread.start()
    try:
        host, port = proxy.server_address
        yield f"http://{host}:{port}", entered, release
    finally:
        release.set()
        proxy.shutdown()
        proxy.server_close()
        thread.join(timeout=3)
        if thread.is_alive():
            raise RuntimeError("local upstream proxy did not stop")


def _read_blocked(client, entered: Event) -> tuple[Thread, list[object]]:
    outcome: list[object] = []

    def read() -> None:
        try:
            result = client.get_object(Bucket=_BUCKET, Key=_KEY)
            try:
                outcome.append(result["Body"].read())
            finally:
                result["Body"].close()
        except Exception as error:  # returned to the controlling thread
            outcome.append(error)

    thread = Thread(target=read, name="native-blocked-get", daemon=True)
    thread.start()
    if not entered.wait(5):
        raise AssertionError("GET did not reach the held local upstream")
    if outcome:
        raise AssertionError(f"GET returned before the upstream hold: {outcome[0]!r}")
    return thread, outcome


def _assert_limit_held(endpoint: str) -> None:
    for method, path in (
        ("GET", f"/{_BUCKET}/{_KEY}"),
        ("GET", "/_stow/health"),
        ("PUT", f"/{_BUCKET}/next"),
    ):
        slow_down(endpoint, None, method, path)


def _observe_idle_connection(endpoint: str) -> HTTPConnection:
    parsed = urlsplit(endpoint)
    connection = HTTPConnection(parsed.hostname, parsed.port, timeout=3)
    connection.request("GET", "/_stow/health", headers={"Connection": "keep-alive"})
    response = connection.getresponse()
    payload = response.read()
    if response.status != 200 or response.will_close:
        connection.close()
        raise AssertionError(f"drain probe did not establish keep-alive: {response.status} {payload!r}")
    return connection


def _assert_drain_started(endpoint: str, idle: HTTPConnection) -> None:
    if idle.sock is None:
        raise AssertionError("drain probe connection closed before SIGTERM")
    idle.sock.settimeout(3)
    try:
        extra = idle.sock.recv(1)
    except socket.timeout as error:
        raise AssertionError("idle keep-alive was not closed during signal drain") from error
    if extra != b"":
        raise AssertionError(f"unexpected bytes on idle keep-alive during drain: {extra!r}")
    idle.close()

    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        parsed = urlsplit(endpoint)
        probe = HTTPConnection(parsed.hostname, parsed.port, timeout=0.25)
        try:
            probe.request("GET", "/_stow/health", headers={"Connection": "close"})
            response = probe.getresponse()
            payload = response.read()
            if (
                response.status == 503
                and response.getheader("Retry-After") == "1"
                and b"<Code>SlowDown</Code>" in payload
            ):
                continue
            raise AssertionError(
                f"new request during drain got {response.status} {payload!r}, not refusal"
            )
        except (OSError, HTTPException, RemoteDisconnected, TimeoutError):
            return
        finally:
            probe.close()
    raise AssertionError("listener continued accepting requests during signal drain")


def _disconnect_signed_get(endpoint: str, ready: dict[str, str], entered: Event) -> None:
    parsed = urlsplit(endpoint)
    path = f"/{_BUCKET}/{_KEY}"
    request = AWSRequest(method="GET", url=endpoint + path, headers={"Host": parsed.netloc})
    S3SigV4Auth(
        Credentials(ready["access_key"], ready["secret_key"]), "s3", "us-east-1"
    ).add_auth(request)
    connection = HTTPConnection(parsed.hostname, parsed.port, timeout=3)
    connection.putrequest("GET", path, skip_host=True, skip_accept_encoding=True)
    for name, value in request.headers.items():
        connection.putheader(name, value)
    connection.endheaders()

    outcome: list[object] = []
    finished = Event()

    def await_response() -> None:
        try:
            response = connection.getresponse()
            outcome.append((response.status, response.read()))
        except Exception as error:
            outcome.append(error)
        finally:
            finished.set()

    reader = Thread(target=await_response, name="native-disconnected-get", daemon=True)
    reader.start()
    if not entered.wait(5):
        connection.close()
        raise AssertionError("disconnect GET did not reach the held local upstream")
    # Closing the admitted client must not release the server's global permit
    # while its upstream operation still owns the worker.
    connection.sock.shutdown(socket.SHUT_RDWR)
    connection.close()
    if not finished.wait(3):
        raise AssertionError("disconnected GET did not unblock its client")
    if len(outcome) != 1 or not isinstance(outcome[0], Exception):
        raise AssertionError(f"disconnected GET unexpectedly received a response: {outcome!r}")


def _run_case(binary: Path, name: str, shards: str, exit_mode: str) -> None:
    with tempfile.TemporaryDirectory(prefix=f"stow-native-concurrency-{name}-") as directory:
        work = Path(directory)
        with server(binary, ["serve", "--port", "0", "--backend", "memory"]) as (
            upstream,
            upstream_process,
        ):
            if upstream_process.poll() is not None:
                raise AssertionError("local upstream exited before seeding")
            with s3_client(upstream) as origin_client:
                origin_client.create_bucket(Bucket=_BUCKET)
                origin_client.put_object(Bucket=_BUCKET, Key=_KEY, Body=b"value")

            with loopback_proxy(upstream["endpoint"]) as (proxy_endpoint, entered, release):
                extra_env = {
                    "STOW_ENDPOINT": proxy_endpoint,
                    "STOW_ACCESS_KEY_ID": upstream["access_key"],
                    "STOW_SECRET_ACCESS_KEY": upstream["secret_key"],
                }
                args = [
                    "serve",
                    "--port",
                    "0",
                    "--data-dir",
                    str(work / "data"),
                    "--cache-dir",
                    str(work / "cache"),
                    "--mode",
                    "run-through",
                    "--http-shards",
                    shards,
                    "--max-concurrent-requests",
                    "1",
                ]
                with server(binary, args, extra_env=extra_env) as (ready, process):
                    endpoint = ready["endpoint"]
                    _require_loopback(endpoint)
                    idle = None
                    with s3_client(ready) as client, ExitStack() as cleanup:
                        client.create_bucket(Bucket=_BUCKET)
                        idle = _observe_idle_connection(endpoint) if exit_mode == "signal-drain" else None
                        cleanup.callback(release.set)
                        if idle is not None:
                            cleanup.callback(idle.close)
                        if exit_mode == "drop-client":
                            _disconnect_signed_get(endpoint, ready, entered)
                            _assert_limit_held(endpoint)
                            release.set()
                            await_admission(endpoint, None)
                            return

                        get_thread, outcome = _read_blocked(client, entered)
                        _assert_limit_held(endpoint)
                        if exit_mode == "signal-drain":
                            process.send_signal(signal.SIGTERM)
                            _assert_drain_started(endpoint, idle)
                            release.set()
                            get_thread.join(timeout=5)
                            if get_thread.is_alive() or outcome != [b"value"]:
                                raise AssertionError(f"blocked GET did not finish cleanly after drain: {outcome!r}")
                            if process.wait(timeout=8) != 0:
                                raise AssertionError(f"signal-drain server exited {process.returncode}")
                            return

                        release.set()
                        get_thread.join(timeout=5)
                        if get_thread.is_alive() or outcome != [b"value"]:
                            raise AssertionError(f"blocked GET did not finish after upstream release: {outcome!r}")
                        result = client.get_object(Bucket=_BUCKET, Key=_KEY)
                        try:
                            if result["ResponseMetadata"]["HTTPStatusCode"] != 200 or result["Body"].read() != b"value":
                                raise AssertionError("post-release GET returned incorrect bytes")
                        finally:
                            result["Body"].close()


def check_concurrency(binary: Path) -> None:
    """Exercise the five cross-shard global-limit and shutdown cases."""
    binary = Path(binary).resolve()
    if not binary.is_file():
        raise FileNotFoundError(f"native binary does not exist: {binary}")
    cases = (
        ("shards-1", "1", "normal"),
        ("shards-2", "2", "normal"),
        ("single-signal-drain", "1", "signal-drain"),
        ("signal-drain", "2", "signal-drain"),
        ("drop-client", "2", "drop-client"),
    )
    for name, shards, exit_mode in cases:
        print(f"== native global concurrency: {name}", flush=True)
        _run_case(binary, name, shards, exit_mode)
