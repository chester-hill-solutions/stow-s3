"""A disposable S3 session backed by the native stow server.

The session owns the child process. Closing it stops the server and, for a
directory the session created itself, attempts empty removal. The server watches the
parent so that a client which is killed rather than closed does not leave an
orphan behind.

A session is deliberately narrow: it holds the endpoint and credentials and owns
the process, but performs no S3 I/O of its own. That is what lets an async
session be added later without changing anything here.
"""

from __future__ import annotations

import contextlib
import os
import secrets
import subprocess
import tempfile
import threading
import time
from collections.abc import Iterator
from dataclasses import dataclass, field
from pathlib import Path
from typing import IO, Any

from ._session_directory import SessionDirectory, warn_cleanup
from .bin import require_stow_binary
from .ready import PROTOCOL_MISMATCH, StowProtocolError, StowReady, parse_ready_message

#: Defaults derived from measurement, not chosen by feel. See
#: docs/benchmarks/session-baseline.md.
DEFAULT_SESSION_MAX_BYTES = 16 * 1024 * 1024
DEFAULT_SESSION_MAX_OBJECTS = 1000

# Ordinary readiness is bounded on the wire, including CR (if present) and LF.
_MAX_READY_BYTES = 256 * 1024

#: How long to wait for the server to report readiness.
STARTUP_TIMEOUT_SECONDS = 15.0

#: Grace period between SIGTERM and SIGKILL when stopping the child. The Go
#: server allows itself 10s of shutdown budget, so this is longer than that.
STOP_GRACE_SECONDS = 10.0
STOP_WAIT_SECONDS = 15.0

#: Only the diagnostic tail is kept. A server that misbehaves can print a great
#: deal, and an unbounded buffer in a long test run is a leak.
MAX_DIAGNOSTIC_BYTES = 64 * 1024

#: Environment prefixes a session must not inherit. A stray credential in the
#: caller's shell would otherwise turn a local session into a run-through one.
_ISOLATED_ENV_PREFIXES = ("STOW_", "S3_", "AWS_")

#: The Go collector target a session's own server runs with. A session is
#: short-lived and one of many on the machine, so its peak memory is what matters
#: and its throughput rarely is: at GOGC=50 a session's peak RSS per MiB of
#: payload falls from 4.19 to 3.27 for roughly 6% more put latency. The
#: TypeScript client must use the same value; check-version.mjs fails if the two
#: drift.
SESSION_GOGC = "50"


def build_child_env(extra: dict[str, str] | None = None) -> dict[str, str]:
    """The child environment, with ambient cloud configuration removed."""
    env = {key: value for key, value in os.environ.items() if not key.startswith(_ISOLATED_ENV_PREFIXES)}
    # A caller who set GOGC themselves keeps their value: an explicit choice in
    # the environment outranks a default. GOGC does not match the prefixes above,
    # so it survives the strip and can be honoured.
    env.setdefault("GOGC", SESSION_GOGC)
    if extra:
        env.update(extra)
    return env


def _read_tail(handle: IO[bytes] | None, limit: int = MAX_DIAGNOSTIC_BYTES) -> str:
    """Read the tail of a log the server is still writing to.

    The child's output goes to temporary files rather than pipes precisely so
    this can be called while the server is still running. Reading a pipe from a
    live child blocks until the buffer fills or the child exits, which is a
    deadlock rather than a slow read.
    """
    if handle is None:
        return ""
    try:
        # The child's writer shares this file offset. Read a bounded snapshot
        # without seeking underneath it or following a continuously growing log.
        fd = handle.fileno()
        size = os.fstat(fd).st_size
        return os.pread(fd, limit, max(0, size - limit)).decode(errors="replace")
    except (OSError, ValueError):
        return ""


@dataclass(frozen=True)
class Session:
    """A running stow server and the parameters needed to reach it.

    The session performs no S3 I/O. It reports what the server is, hands back a
    client, and owns the process. Keeping I/O out is what lets an async session
    be added later without changing this type, and it is what keeps boto3 a truly
    optional extra rather than something every session needs.
    """

    endpoint: str
    access_key_id: str
    secret_access_key: str
    region: str
    data_dir: Path
    max_bytes: int
    max_objects: int
    mode: str
    backend: str
    binary_version: str
    protocol_version: int
    capabilities: Any
    owns_data_dir: bool
    _process: subprocess.Popen[bytes] = field(repr=False)
    _stdout_log: IO[bytes] | None = field(default=None, repr=False)
    _stderr_log: IO[bytes] | None = field(default=None, repr=False)
    _closed: bool = field(default=False, repr=False)

    _directory: SessionDirectory | None = field(default=None, init=False, repr=False, compare=False)
    _close_lock: Any = field(default_factory=threading.RLock, init=False, repr=False, compare=False)

    @property
    def stdout_text(self) -> str:
        """Whatever the server wrote to stdout so far.

        A session asks for the versioned readiness channel, so this must never
        contain the credentials that the legacy STOW_READY line would have put
        there. It is exposed so a test can assert that.
        """
        return _read_tail(self._stdout_log)

    @property
    def stderr_text(self) -> str:
        return _read_tail(self._stderr_log)

    def new_bucket_name(self) -> str:
        """A bucket name that is very unlikely to collide with another session.

        Creating the bucket is left to the caller, so this is a name and nothing
        more. It is a convenience, not a claim that the bucket exists.
        """
        return f"stow-session-{secrets.token_hex(8)}"

    def s3_client(self, **kwargs: Any) -> Any:
        """Build a boto3 S3 client for this session.

        boto3 is an optional extra, so the import is deferred and the failure is
        an instruction rather than an ImportError at module load.
        """
        try:
            import boto3
        except ImportError as error:  # pragma: no cover - depends on the install
            raise ImportError(
                "stow_s3.s3_client needs boto3. Install it with "
                "`pip install stow-s3[boto3]`, or build your own client from "
                "session.endpoint, session.access_key_id and "
                "session.secret_access_key."
            ) from error
        return boto3.client(
            "s3",
            endpoint_url=self.endpoint,
            aws_access_key_id=self.access_key_id,
            aws_secret_access_key=self.secret_access_key,
            region_name=self.region,
            **kwargs,
        )

    def close(self) -> None:
        """Stop the server and attempt to remove its own empty temporary directory.

        Cleanup is best effort and idempotent. A retained directory is reported
        through RuntimeWarning, without replacing a caller's exception.
        """
        with self._close_lock:
            if self._closed:
                return
            object.__setattr__(self, "_closed", True)
            _dispose(self._process, self._directory, self._stdout_log, self._stderr_log)


def _dispose(
    process: subprocess.Popen[bytes] | None,
    directory: SessionDirectory | None,
    stdout_log: IO[bytes] | None,
    stderr_log: IO[bytes] | None,
    *,
    spawn_attempted: bool = True,
    failure: BaseException | None = None,
    started: float = 0,
) -> None:
    deadline = time.monotonic() + STOP_GRACE_SECONDS + STOP_WAIT_SECONDS
    stopped = not spawn_attempted
    try:
        if process is not None:
            _stop_process(process)
            stopped = process.poll() is not None
    except BaseException as error:
        # A wait can itself be interrupted. Make a final bounded attempt,
        # but never authorize directory removal on this uncertain path.
        if process is not None:
            with contextlib.suppress(BaseException):
                process.kill()
            with contextlib.suppress(BaseException):
                remaining = max(0.0, deadline - time.monotonic())
                process.wait(timeout=min(STOP_WAIT_SECONDS, remaining))
        if not isinstance(error, Exception):
            raise
        warn_cleanup(f"Could not stop session server: {error}")
    finally:
        try:
            if directory is not None:
                directory.dispose(stopped)
            elif process is not None and not stopped:
                warn_cleanup("Session server shutdown unconfirmed")
        finally:
            if failure is not None:
                with contextlib.suppress(Exception):
                    _attach_diagnostics(failure, stderr_log, started)
            for handle in (stdout_log, stderr_log):
                if handle is not None:
                    with contextlib.suppress(Exception):
                        handle.close()


def _stop_process(process: subprocess.Popen[bytes], grace_seconds: float = STOP_GRACE_SECONDS) -> None:
    if process.poll() is not None:
        return
    with contextlib.suppress(OSError):
        process.terminate()
    try:
        process.wait(timeout=grace_seconds)
        return
    except subprocess.TimeoutExpired:
        pass
    with contextlib.suppress(OSError):
        process.kill()
    with contextlib.suppress(subprocess.TimeoutExpired):
        process.wait(timeout=STOP_WAIT_SECONDS)


def _read_ready_line(
    read_fd: int,
    process: subprocess.Popen[bytes],
    stdout_log: IO[bytes] | None,
    stderr_log: IO[bytes] | None,
    timeout: float,
    *,
    max_bytes: int | None = None,
) -> str:
    """Read one line from the readiness pipe without letting a hang block us.

    A blocking read on a pipe cannot carry its own timeout, so a reader thread
    is used and the process is left to be killed by the caller's cleanup if it
    never writes. This function owns ``read_fd`` and closes it exactly once.
    """
    # Workspace probes one byte past its explicit limit. Ordinary records
    # must already include LF when the buffer fills.
    read_size = _MAX_READY_BYTES if max_bytes is None else max_bytes + 1
    captured: list[bytes] = []
    failure: list[BaseException] = []

    # The starting thread and reader compete for a single descriptor only
    # if start() fails or is interrupted. Never close a live reader's fd.
    pending = [read_fd]

    def read() -> None:
        try:
            if not pending:
                return
            fd = pending.pop()
            with contextlib.ExitStack() as cleanup:
                cleanup.callback(os.close, fd)
                stream = cleanup.enter_context(os.fdopen(fd, "rb", closefd=False))
                captured.append(stream.readline(read_size))
        except BaseException as error:  # noqa: BLE001 - surfaced on the main thread
            failure.append(error)

    try:
        reader = threading.Thread(target=read, name="stow-ready-reader", daemon=True)
        reader.start()
    except BaseException:
        with contextlib.suppress(IndexError, OSError):
            os.close(pending.pop())
        raise
    reader.join(timeout)
    # The descriptor is closed by the reader's own context manager, so there is
    # deliberately nothing to close here. If the reader is still blocked, closing
    # the descriptor from this thread would race with that read.
    if reader.is_alive():
        raise TimeoutError(
            f"the stow server did not report readiness within {timeout:.0f}s.\n"
            f"stdout:\n{_read_tail(stdout_log)}\n"
            f"stderr:\n{_read_tail(stderr_log)}"
        )
    if failure:
        raise failure[0]
    raw = captured.pop() if captured else b""
    try:
        if max_bytes is not None and len(raw) > max_bytes:
            raise ValueError("workspace readiness exceeds limit")
        if raw and not raw.endswith(b"\n"):
            if max_bytes is None and len(raw) == _MAX_READY_BYTES:
                raise StowProtocolError(PROTOCOL_MISMATCH, "readiness exceeds limit")
            raise StowProtocolError(PROTOCOL_MISMATCH, "readiness record ended without a newline")
        line = raw.decode("utf-8")
    except UnicodeDecodeError:
        if max_bytes is not None:
            raise
        line = None
    finally:
        del raw  # Keep credentials out of traceback locals.

    # Raising inside the handler would chain the decoder error and its input.
    if line is None:
        raise StowProtocolError(PROTOCOL_MISMATCH, "readiness is not valid UTF-8")
    if not line.strip():
        raise StowProtocolError(
            "internal",
            "the stow server exited before reporting readiness: "
            f"exit={process.poll()}\nstderr:\n{_read_tail(stderr_log)}",
        )
    return line


def _server_args(binary: str, data_dir: Path, ready_fd: int, max_bytes: int, max_objects: int, backend: str) -> list[str]:
    return [
        binary,
        "serve",
        "--port", "0",
        "--host", "127.0.0.1",
        "--data-dir", str(data_dir),
        "--backend", backend,
        "--mode", "local",
        "--max-bytes", str(max_bytes),
        "--max-objects", str(max_objects),
        # Credentials are written to this descriptor rather than stdout, where
        # they would be captured by logs and CI output. The descriptor number is
        # whatever the pipe got: CPython closes inherited descriptors above 2
        # unless they are named in pass_fds, so pinning it to a fixed number
        # would need a preexec_fn hook and would be closed anyway.
        "--ready-fd", str(ready_fd),
        # If this process is killed rather than closed, the server must not
        # outlive it.
        "--parent-pid", str(os.getpid()),
    ]


def open_session(
    *,
    max_bytes: int = DEFAULT_SESSION_MAX_BYTES,
    max_objects: int = DEFAULT_SESSION_MAX_OBJECTS,
    data_dir: str | Path | None = None,
    max_request_bytes: int | None = None,
    max_concurrent_requests: int | None = None,
) -> Session:
    """Start a server and return a session that owns it.

    With no ``data_dir`` the session creates a temporary directory, uses the
    memory backend, and tries to remove the empty directory on close.
    Stored objects expire with the process. When the caller supplies
    ``data_dir``, that directory is the caller's storage and the session uses the
    filesystem backend, so objects persist and a later session opened on the same
    directory reads them. The session does not remove a caller-supplied
    directory.

    The caller is responsible for calling :meth:`Session.close`, which
    :func:`with_session` does for you.
    """
    if max_bytes < 0 or max_objects < 0:
        raise ValueError("session limits must not be negative")
    if max_concurrent_requests is not None and (type(max_concurrent_requests) is not int or max_concurrent_requests <= 0):
        raise ValueError("max_concurrent_requests must be a positive integer")
    if max_request_bytes is not None and (type(max_request_bytes) is not int or max_request_bytes <= 0):
        raise ValueError("max_request_bytes must be a positive integer")
    binary = require_stow_binary()
    directory = None
    process = None
    stdout_log = stderr_log = None
    read_fd = write_fd = -1
    spawn_attempted = False
    started = time.monotonic()
    try:
        if data_dir is None:
            directory = SessionDirectory()
            target = directory.path
        else:
            target = Path(data_dir)
            target.mkdir(parents=True, exist_ok=True)

        read_fd, write_fd = os.pipe()
        backend = "memory" if directory is not None else "filesystem"
        command = _server_args(binary.path, target, write_fd, max_bytes, max_objects, backend)
        if max_concurrent_requests is not None:
            command.extend(["--max-concurrent-requests", str(max_concurrent_requests)])
        if max_request_bytes is not None:
            command.extend(["--max-request-bytes", str(max_request_bytes)])
        # File-backed logs cannot block a child on a full pipe.
        stdout_log = tempfile.TemporaryFile()
        stderr_log = tempfile.TemporaryFile()
        env = build_child_env()
        # Interruption inside Popen can leave a child without a returned handle.
        spawn_attempted = True
        process = subprocess.Popen(
            command,
            stdout=stdout_log,
            stderr=stderr_log,
            pass_fds=(write_fd,),
            env=env,
        )
        writer, write_fd = write_fd, -1
        os.close(writer)
        reader, read_fd = read_fd, -1
        line = _read_ready_line(reader, process, stdout_log, stderr_log, STARTUP_TIMEOUT_SECONDS)
        ready: StowReady = parse_ready_message(line)
        session = Session(
            endpoint=ready.endpoint,
            access_key_id=ready.access_key_id,
            secret_access_key=ready.secret_access_key,
            region=ready.region,
            data_dir=target,
            max_bytes=max_bytes,
            max_objects=max_objects,
            mode=ready.mode,
            backend=ready.backend,
            binary_version=ready.binary_version,
            protocol_version=ready.protocol_version,
            capabilities=ready.capabilities,
            owns_data_dir=directory is not None,
            _process=process,
            _stdout_log=stdout_log,
            _stderr_log=stderr_log,
        )
        object.__setattr__(session, "_directory", directory)
        return session
    except BaseException as error:
        for fd in (write_fd, read_fd):
            if fd >= 0:
                with contextlib.suppress(BaseException):
                    os.close(fd)
        with contextlib.suppress(BaseException):
            _dispose(
                process, directory, stdout_log, stderr_log,
                spawn_attempted=spawn_attempted, failure=error, started=started,
            )
        raise


def _attach_diagnostics(error: BaseException, stderr_log: IO[bytes] | None, started: float) -> None:
    """Attach the server's own output to a failure.

    A session that will not start produces a stack trace, which is the exact
    thing `stow doctor` and this message exist to improve on.
    """
    # Timeout and empty-pipe errors already include a live stderr snapshot.
    detail = _read_tail(stderr_log)
    if not detail.strip() or str(error).endswith("stderr:\n" + detail):
        return
    note = f"the stow server reported after {time.monotonic() - started:.1f}s:\n{detail.strip()}"
    if hasattr(error, "add_note"):
        error.add_note(note)
    else:  # Python 3.10
        setattr(error, "__notes__", [*getattr(error, "__notes__", []), note])


@contextlib.contextmanager
def with_session(
    *,
    max_bytes: int = DEFAULT_SESSION_MAX_BYTES,
    max_objects: int = DEFAULT_SESSION_MAX_OBJECTS,
    data_dir: str | Path | None = None,
    max_request_bytes: int | None = None,
    max_concurrent_requests: int | None = None,
) -> Iterator[Session]:
    """Run a session for the duration of a block, then always clean up."""
    session = open_session(max_bytes=max_bytes, max_objects=max_objects, data_dir=data_dir, max_request_bytes=max_request_bytes, max_concurrent_requests=max_concurrent_requests)
    try:
        yield session
    except BaseException:
        with contextlib.suppress(BaseException):
            session.close()
        raise
    else:
        session.close()
