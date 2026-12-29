"""Bounded POSIX lifecycle for native archive checks."""

import json
import os
import select
import signal
import subprocess
import tempfile
import time
from contextlib import contextmanager
from pathlib import Path


def child_env():
    return {k: v for k, v in os.environ.items() if not k.startswith(("AWS_", "STOW_"))}


def _ready(stream, workspace):
    deadline = time.monotonic() + 10
    data = b""
    while len(data) < 65536:
        remaining = deadline - time.monotonic()
        if remaining <= 0 or not select.select([stream], [], [], remaining)[0]:
            raise TimeoutError("native server readiness timed out")
        block = os.read(stream.fileno(), 4096)
        if not block:
            raise RuntimeError("native server exited before readiness")
        data += block
        while b"\n" in data:
            line, data = data.split(b"\n", 1)
            if workspace:
                return json.loads(line)
            if line.startswith(b"STOW_READY "):
                return dict(field.split("=", 1) for field in line.decode().split()[1:])
    raise RuntimeError("oversized readiness line")


@contextmanager
def server(binary: Path, args, *, workspace=False, extra_env=None):
    with tempfile.TemporaryFile() as errors, subprocess.Popen(
        [binary.resolve(), *args], env={**child_env(), **(extra_env or {})}, stdout=subprocess.PIPE, stderr=errors
    ) as process:
        try:
            try:
                ready = _ready(process.stdout, workspace)
            except Exception as error:
                errors.seek(0)
                raise RuntimeError(f"{error}: {errors.read(4096)!r}") from error
            yield ready, process
            if process.poll() is None:
                process.send_signal(signal.SIGINT)
            if process.wait(timeout=10):
                errors.seek(0)
                raise RuntimeError(f"native shutdown failed: {errors.read(4096)!r}")
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()


@contextmanager
def running(binary, args, *, workspace=False):
    with server(binary, args, workspace=workspace) as (ready, process):
        yield ready
        if process.poll() is not None:
            raise RuntimeError("native server exited before interrupt")
