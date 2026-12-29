"""One independent plain, TLS or managed workspace listener per fixture."""

import json
import ssl
import subprocess
import sys
import tempfile
from functools import cache
from contextlib import contextmanager
from pathlib import Path

from native_process import child_env, running


@cache
def openssl():
    if sys.platform == "darwin":
        for prefix in ("/opt/homebrew", "/usr/local"):
            tool = Path(prefix) / "opt/openssl@3/bin/openssl"
            if tool.is_file():
                return tool
    if not subprocess.check_output(["openssl", "version"], timeout=5).startswith(b"OpenSSL "):
        raise RuntimeError("TLS fixtures require OpenSSL, not LibreSSL")
    return "openssl"

def prepare_workspace(binary, base, destination="seed.txt", body="seed", *, bucket="workspace", working=""):
    source = base / "seed.txt"
    source.write_text(body)
    manifest = base / "task.json"
    registry = base / "registry"
    manifest.write_text(json.dumps({
        "version": 1, "root": str(base / "workspace"), "registry_dir": str(registry),
        "bucket": bucket, "working_directory": working, "inputs": [{"source": str(source), "destination": destination}],
    }))
    prepared = subprocess.check_output(
        [binary, "workspace", "prepare", "--manifest", manifest], env=child_env(), timeout=10
    )
    return json.loads(prepared)["workspace_id"], registry


@contextmanager
def listener(binary, mode, slots, limit=None, *, memory=False, origin=None):
    with tempfile.TemporaryDirectory(prefix="stow-admission-") as directory:
        base = Path(directory)
        tls = None
        if mode == "workspace":
            wid, registry = prepare_workspace(binary, base)
            args = ["workspace", "serve", "--id", wid, "--registry-dir", registry]
        else:
            args = ["serve", "--port", "0", "--http-shards", "2"]
            args += ["--backend", "memory"] if memory else ["--data-dir", base / "data"]
            if mode == "tls":
                cert, key = base / "cert.pem", base / "key.pem"
                config = base / "localhost.cnf"
                config.write_text("[req]\ndistinguished_name=dn\nx509_extensions=ext\n"
                                  "[dn]\n[ext]\nsubjectAltName=DNS:localhost\n"
                                  "extendedKeyUsage=serverAuth\nkeyUsage=digitalSignature,keyEncipherment\n")
                subprocess.run([openssl(), "ecparam", "-name", "prime256v1", "-genkey",
                                "-noout", "-out", key], check=True, timeout=10)
                subprocess.run([openssl(), "req", "-new", "-x509", "-key", key, "-config", config,
                                "-out", cert, "-days", "1", "-subj", "/CN=localhost"],
                               check=True, timeout=10)
                args.extend(["--tls-cert", cert, "--tls-key", key])
                tls = ssl.create_default_context(cafile=str(cert))
                tls.minimum_version = ssl.TLSVersion.TLSv1_3
            elif mode != "plain":
                raise ValueError(mode)
        args += ["--max-concurrent-requests", str(slots)]
        if limit is not None:
            args += ["--max-request-bytes", str(limit)]
        env = None
        if origin:
            args.extend(["--mode=run-through", "--cache-dir", base / "cache"])
            env = {"STOW_ENDPOINT": origin, "STOW_ACCESS_KEY_ID": "AK",
                   "STOW_SECRET_ACCESS_KEY": "SK", "STOW_REVALIDATE": "false"}
        with running(binary, args, workspace=mode == "workspace", extra_env=env) as ready:
            yield ready, tls