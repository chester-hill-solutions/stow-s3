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
def server(binary: Path, args, *, workspace=False, extra_env=None, expected_exit=0):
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
            if process.wait(timeout=10) != expected_exit:
                errors.seek(0)
                raise RuntimeError(f"native shutdown failed: {errors.read(4096)!r}")
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()
            # A successful exit (or deliberate SIGKILL) can still hide a race report.
            errors.seek(0)
            if any(b"ThreadSanitizer" in line for line in errors):
                errors.seek(0)
                raise RuntimeError(errors.read().decode(errors="replace"))


@contextmanager
def running(binary, args, *, workspace=False, extra_env=None):
    with server(binary, args, workspace=workspace, extra_env=extra_env) as (ready, process):
        yield ready
        if process.poll() is not None:
            raise RuntimeError("native server exited before interrupt")


def run(binary, *args, refusal=None, home):
    response = subprocess.run(
        [binary, *args], timeout=30, env={**child_env(), "HOME": str(home),
        "XDG_CONFIG_HOME": str(home / ".config"), "APPDATA": str(home / "AppData")},
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )
    if refusal is None:
        if response.returncode:
            raise AssertionError(f"{args}: {response.stdout}")
    elif response.returncode <= 0 or refusal not in response.stdout:
        raise AssertionError(f"{args}: expected refusal {refusal!r}, got {response.stdout}")
    return response.stdout
