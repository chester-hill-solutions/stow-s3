#!/usr/bin/env python3
"""Bounded live-provider qualification through the native Blood executable.

This driver runs only after the shell gate has confirmed disposable consent.
It exercises one disposable prefix with real provider requests: a conditional
mirror create, raw and native readback, a competing-writer refusal followed by
a retry, and conditional cleanup with verified absence. It never logs or
stores credentials and writes a revision-bound receipt only after every check.
"""

from __future__ import annotations

import json
import os
import re
import sys
import tempfile
import time
from contextlib import contextmanager
from pathlib import Path
from unittest.mock import patch

from botocore.exceptions import ClientError, HTTPClientError

from cleanup import CleanupError, cleanup_live, verify_empty_prefix
from identity import digest as sha256_digest, read as read_identity_file
from native_process import server
from stores import get, require, s3_client, store

SCOPE = "mirror-write-readback-conflict-retry-cleanup"
TRUE_VALUES = {"1", "true", "yes", "on"}


class LiveProviderError(RuntimeError):
    """A bounded live qualification invariant was not met."""


def verify_binary_identity(binary: Path, expected: str) -> str:
    """Fail closed if the selected executable is not the attested regular file."""
    if binary.is_symlink() or not binary.is_file() or not os.access(binary, os.X_OK):
        raise LiveProviderError("STOW_BLOOD_APP must be an executable file")
    actual = sha256_digest(read_identity_file(binary))
    if actual != expected:
        raise LiveProviderError("STOW_BLOOD_APP SHA-256 does not match STOW_CONFORMANCE_BINARY_SHA256")
    return actual


def enabled(name: str) -> bool:
    return os.environ.get(name, "").strip().lower() in TRUE_VALUES


def classify_endpoint(endpoint: str) -> str:
    if not isinstance(endpoint, str) or not endpoint.startswith("https://"):
        raise LiveProviderError("live endpoint must use https")
    authority = endpoint[len("https://"):].split("/", 1)[0].split("?", 1)[0]
    if not authority or any(char.isspace() for char in authority) or "@" in authority:
        raise LiveProviderError("live endpoint is not a valid HTTPS endpoint")
    host = authority.lower()
    if (host in ("amazonaws.com", "amazonaws.com.cn")
            or host.endswith(".amazonaws.com") or host.endswith(".amazonaws.com.cn")):
        return "aws-s3"
    if host.endswith(".r2.cloudflarestorage.com"):
        return "cloudflare-r2"
    return "custom"


def normalize_prefix(raw: str) -> str:
    prefix = raw.strip()
    if not prefix:
        raise LiveProviderError("STOW_LIVE_BUCKET_PREFIX is required for live conformance")
    if prefix.startswith("/"):
        raise LiveProviderError("STOW_LIVE_BUCKET_PREFIX must be relative to the bucket")
    if "\\" in prefix:
        raise LiveProviderError("STOW_LIVE_BUCKET_PREFIX must use S3 forward slashes")
    if any(ord(char) < 0x20 or ord(char) == 0x7f for char in prefix):
        raise LiveProviderError("STOW_LIVE_BUCKET_PREFIX must not contain control characters")
    prefix = prefix.strip("/")
    for segment in prefix.split("/"):
        if segment in ("", ".", ".."):
            raise LiveProviderError("STOW_LIVE_BUCKET_PREFIX must contain canonical, non-traversing path segments")
    return prefix


def normalize_run_id(raw: str) -> str:
    normalized = "".join(char if char.isascii() and (char.isalnum() or char in "-_.") else "-"
                         for char in raw.strip())
    return normalized or str(time.time_ns())


def release_fields(version: str, provider: str, endpoint: str, addressing: str, prefix: str) -> dict:
    if not version:
        return {}
    # 0.5.0 receipts remain a historical release-gate concern. The live driver
    # must never authorize a fresh run for that version.
    if version != "0.5.1":
        raise LiveProviderError("unsupported STOW_CONFORMANCE_RELEASE_VERSION")
    if prefix not in ("conformance/live", "conformance/live/"):
        raise LiveProviderError("release STOW_LIVE_BUCKET_PREFIX must be conformance/live")
    if provider == "cloudflare-r2" and re.fullmatch(
            r"https://[0-9a-f]{32}\.r2\.cloudflarestorage\.com/?", endpoint):
        if addressing != "path":
            raise LiveProviderError("Cloudflare R2 requires path addressing")
        endpoint_class = "cloudflare-r2"
    elif provider == "custom" and endpoint in ("https://t3.storageapi.dev", "https://t3.storageapi.dev/"):
        if addressing != "virtual-hosted":
            raise LiveProviderError("Railway requires virtual-hosted addressing")
        endpoint_class = "railway"
    else:
        raise LiveProviderError("provider or endpoint is not approved for release qualification")
    return {"release_version": version, "endpoint_class": endpoint_class}


def parse_settings() -> dict:
    if not enabled("STOW_CONFORMANCE_UPSTREAM"):
        raise LiveProviderError("STOW_CONFORMANCE_UPSTREAM=1 is required for live conformance")
    if not enabled("STOW_CONFORMANCE_DISPOSABLE"):
        raise LiveProviderError("STOW_CONFORMANCE_DISPOSABLE=1 is required for live conformance")
    if enabled("STOW_CONFORMANCE_DRY_RUN"):
        raise LiveProviderError("live provider qualification refuses dry-run mode")

    version = os.environ.get("STOW_CONFORMANCE_RELEASE_VERSION", "")

    def profile_value(name: str, default: str = "") -> str:
        raw = os.environ.get(name, default)
        return raw if version else raw.strip().lower()

    provider = profile_value("STOW_CONFORMANCE_PROVIDER")
    if provider not in {"aws-s3", "cloudflare-r2", "custom"}:
        raise LiveProviderError("STOW_CONFORMANCE_PROVIDER must be aws-s3, cloudflare-r2, or custom")
    profile = profile_value("STOW_LIVE_PROFILE")
    if profile not in {"aws-s3", "cloudflare-r2", "custom"}:
        raise LiveProviderError("STOW_LIVE_PROFILE must be aws-s3, cloudflare-r2, or custom")
    if profile != provider:
        raise LiveProviderError("live profile and provider do not match")
    receipt_profile = profile_value("STOW_CONFORMANCE_PROFILE", "" if version else profile)
    if receipt_profile != profile:
        raise LiveProviderError("receipt profile and provider do not match")

    endpoint = os.environ.get("STOW_ENDPOINT", "")
    addressing = os.environ.get("STOW_UPSTREAM_ADDRESSING", "path")
    prefix_raw = os.environ.get("STOW_LIVE_BUCKET_PREFIX", "")
    release = release_fields(version, provider, endpoint, addressing, prefix_raw)
    endpoint = endpoint.strip()
    access_key = os.environ.get("STOW_ACCESS_KEY_ID", "").strip()
    secret_key = os.environ.get("STOW_SECRET_ACCESS_KEY", "").strip()
    session_token = os.environ.get("STOW_SESSION_TOKEN", "").strip()
    bucket = os.environ.get("STOW_LIVE_BUCKET", "").strip()
    missing = [name for name, value in (
        ("STOW_ENDPOINT", endpoint), ("STOW_ACCESS_KEY_ID", access_key),
        ("STOW_SECRET_ACCESS_KEY", secret_key), ("STOW_LIVE_BUCKET", bucket),
        ("STOW_LIVE_BUCKET_PREFIX", prefix_raw.strip()),
    ) if not value]
    if missing:
        raise LiveProviderError("live provider configuration is required (missing: " + ",".join(missing) + ")")
    if "\n" in bucket or "\r" in bucket:
        raise LiveProviderError("STOW_LIVE_BUCKET must not contain control characters")
    if classify_endpoint(endpoint) != provider:
        raise LiveProviderError("configured endpoint does not match the selected provider profile")

    addressing = addressing.strip().lower()
    if addressing in ("", "path"):
        addressing_style, blood_addressing = "path", "path"
    elif addressing in ("virtual-hosted", "virtualhosted", "vhost"):
        addressing_style, blood_addressing = "virtual", "virtual-hosted"
    else:
        raise LiveProviderError("STOW_UPSTREAM_ADDRESSING must be path or virtual-hosted")

    binary_raw = os.environ.get("STOW_BLOOD_APP", "").strip()
    if not binary_raw:
        raise LiveProviderError("STOW_BLOOD_APP must name the native executable")
    binary = Path(binary_raw)
    if not binary.is_file() or not os.access(binary, os.X_OK):
        raise LiveProviderError("STOW_BLOOD_APP must be an executable file")
    binary_sha256 = ""
    if version == "0.5.1":
        if binary.is_symlink():
            raise LiveProviderError("STOW_BLOOD_APP must be a non-symlink executable file")
        binary_sha256 = os.environ.get("STOW_CONFORMANCE_BINARY_SHA256", "")
        if not re.fullmatch(r"[0-9a-f]{64}", binary_sha256):
            raise LiveProviderError("STOW_CONFORMANCE_BINARY_SHA256 must be 64 lowercase hexadecimal characters")

    return {
        "release": release,
        "provider": provider, "profile": profile, "receipt_profile": receipt_profile,
        "endpoint": endpoint, "access_key": access_key, "secret_key": secret_key,
        "session_token": session_token, "bucket": bucket,
        "prefix": normalize_prefix(prefix_raw),
        "run_id": normalize_run_id(os.environ.get("STOW_CONFORMANCE_RUN_ID", "")),
        "region": os.environ.get("STOW_REGION", "us-east-1").strip() or "us-east-1",
        "addressing_style": addressing_style, "blood_addressing": blood_addressing,
        "binary": binary.resolve(), "receipt": os.environ.get("STOW_CONFORMANCE_RECEIPT", "").strip(),
        "binary_sha256": binary_sha256,
    }


def redact(text: str, settings: dict) -> str:
    for key in ("access_key", "secret_key", "session_token"):
        secret = settings.get(key, "")
        if secret:
            text = text.replace(secret, "<redacted>")
    return text


@contextmanager
def live_client(settings: dict):
    import boto3
    from botocore.config import Config

    with patch.dict(os.environ, {
        "AWS_CONFIG_FILE": os.devnull, "AWS_SHARED_CREDENTIALS_FILE": os.devnull,
        "AWS_EC2_METADATA_DISABLED": "true", "HOME": os.devnull,
    }, clear=True):
        kwargs = {
            "endpoint_url": settings["endpoint"], "region_name": settings["region"],
            "aws_access_key_id": settings["access_key"], "aws_secret_access_key": settings["secret_key"],
            "config": Config(
                s3={"addressing_style": settings["addressing_style"]},
                retries={"total_max_attempts": 1}, proxies={},
                connect_timeout=10, read_timeout=30, signature_version="s3v4",
                request_checksum_calculation="when_required",
                response_checksum_validation="when_required",
            ),
        }
        if settings["session_token"]:
            kwargs["aws_session_token"] = settings["session_token"]
        client = boto3.Session().client("s3", **kwargs)
    try:
        yield client
    finally:
        client.close()


def server_environment(settings: dict, *, mirror: bool) -> dict:
    env = {
        "STOW_ENDPOINT": settings["endpoint"], "STOW_ACCESS_KEY_ID": settings["access_key"],
        "STOW_SECRET_ACCESS_KEY": settings["secret_key"], "STOW_REGION": settings["region"],
        "STOW_BUCKET": settings["bucket"], "STOW_UPSTREAM_ADDRESSING": settings["blood_addressing"],
    }
    if settings["session_token"]:
        env["STOW_SESSION_TOKEN"] = settings["session_token"]
    if mirror:
        env.update(STOW_POLICY="mirrorWrites", STOW_ALLOW_LIVE_WRITES="true")
    return env


@contextmanager
def local_server(settings: dict, root: Path, *, mirror: bool):
    root.mkdir(parents=True, exist_ok=True, mode=0o700)
    args = ["serve", "--host=127.0.0.1", "--port=0", "--mode=run-through",
            "--data-dir", root / "data", "--cache-dir", root / "cache"]
    with server(settings["binary"], args, extra_env=server_environment(settings, mirror=mirror)) as (ready, _), \
            s3_client(ready) as client:
        yield client


def prepare_local_bucket(settings: dict, root: Path) -> None:
    with local_server(settings, root, mirror=False) as client:
        response = client.create_bucket(Bucket=settings["bucket"])
        require(response["ResponseMetadata"]["HTTPStatusCode"] == 200, "could not create disposable local bucket")


def inspect_outbox(client) -> dict:
    from readback import admin

    view = admin(client)
    require(isinstance(view, dict), "invalid local inspection response")
    entries = view.get("outbox_entries")
    require(entries == [] and view.get("outbox_pending", 0) == 0 and view.get("outbox_terminal", 0) == 0,
            "live mirror left an unresolved or terminal outbox entry")
    return view


def is_missing(error: ClientError) -> bool:
    response = error.response
    status = response.get("ResponseMetadata", {}).get("HTTPStatusCode")
    code = response.get("Error", {}).get("Code")
    return status == 404 and code in {"404", "NoSuchKey", "NotFound"}


def require_absent(client, bucket: str, key: str) -> None:
    try:
        head = client.head_object(Bucket=bucket, Key=key)
    except ClientError as error:
        require(is_missing(error), f"could not confirm disposable key absence: {safe_client_error(error)}")
        return
    require(False, f"refuse occupied disposable key (ETag {head.get('ETag', 'unknown')})")


def readback(client, bucket: str, key: str, body: bytes, *, etag: str | None = None) -> str:
    response = client.get_object(Bucket=bucket, Key=key)
    with response["Body"] as stream:
        data = stream.read()
    require(data == body, "readback body differs")
    require(response.get("ContentType") == "text/plain", "readback content type differs")
    require(response.get("ContentLength") == len(body), "readback length differs")
    tag = response.get("ETag", "")
    require(isinstance(tag, str) and tag.strip(), "readback ETag is empty")
    if etag is not None:
        require(tag == etag, "readback ETag differs from mirror response")
    head = client.head_object(Bucket=bucket, Key=key)
    require(head.get("ETag") == tag and head.get("ContentLength") == len(body)
            and head.get("ContentType") == "text/plain", "readback HEAD metadata differs")
    return tag


def safe_client_error(error: ClientError) -> str:
    response = error.response or {}
    status = response.get("ResponseMetadata", {}).get("HTTPStatusCode", "unknown")
    code = response.get("Error", {}).get("Code", "unknown")
    return f"HTTP {status} {code}"


def put_competitor(remote, bucket: str, key: str, body: bytes) -> str:
    require_absent(remote, bucket, key)
    response = remote.put_object(Bucket=bucket, Key=key, Body=body, ContentType="text/plain", IfNoneMatch="*")
    tag = response.get("ETag", "")
    require(isinstance(tag, str) and tag.strip(), "competitor PUT returned an empty ETag")
    return tag


def expect_precondition(error: ClientError) -> None:
    response = error.response or {}
    require(response.get("ResponseMetadata", {}).get("HTTPStatusCode") == 412
            and response.get("Error", {}).get("Code") == "PreconditionFailed",
            "expected precondition failure, got " + safe_client_error(error))


def run_qualification(settings: dict) -> None:
    binary = settings["binary"]
    bucket = settings["bucket"]
    provider = settings["provider"]
    run_id = settings["run_id"]
    root = f"{settings['prefix']}/{provider}/{run_id}/{time.time_ns()}"
    prefix = root + "/"
    keys = {"mirror": root + "/mirror", "conflict": root + "/conflict"}
    bodies = {
        "mirror": f"stow live qualification provider={provider} run={run_id} step=mirror".encode(),
        "conflict": f"stow live qualification provider={provider} run={run_id} step=conflict".encode(),
    }
    receipt = Path(settings["receipt"]) if settings["receipt"] else None
    if receipt is not None:
        try:
            receipt.unlink()
        except FileNotFoundError:
            pass

    if settings["release"]:
        verify_binary_identity(binary, settings["binary_sha256"])
    with tempfile.TemporaryDirectory(prefix="stow-live-provider-") as directory, live_client(settings) as remote:
        base = Path(directory)
        created: dict[str, str] = {}
        try:
            # Mirror create, durable outbox drain, raw upstream and local readback.
            require_absent(remote, bucket, keys["mirror"])
            mirror_root = base / "mirror"
            prepare_local_bucket(settings, mirror_root)
            with local_server(settings, mirror_root, mirror=True) as local:
                response = local.put_object(Bucket=bucket, Key=keys["mirror"], Body=bodies["mirror"],
                                            ContentType="text/plain", IfNoneMatch="*")
                require(response["ResponseMetadata"]["HTTPStatusCode"] == 200, "mirror PUT did not return 200")
                tag = response.get("ETag", "")
                require(isinstance(tag, str) and tag.strip(), "mirror PUT returned an empty ETag")
                created[keys["mirror"]] = tag
                inspect_outbox(local)
                readback(remote, bucket, keys["mirror"], bodies["mirror"], etag=tag)
                readback(local, bucket, keys["mirror"], bodies["mirror"], etag=tag)

            if enabled("STOW_CONFORMANCE_NATIVE_READBACK"):
                cold_root = base / "native-readback"
                with local_server(settings, cold_root, mirror=False) as cold:
                    cold.create_bucket(Bucket=bucket)
                    readback(cold, bucket, keys["mirror"], bodies["mirror"], etag=tag)

            # A real competing writer blocks the same conditional create; then
            # remove the competitor and retry the same request from fresh state.
            competitor = put_competitor(remote, bucket, keys["conflict"], bodies["conflict"])
            created[keys["conflict"]] = competitor
            readback(remote, bucket, keys["conflict"], bodies["conflict"], etag=competitor)
            conflict_root = base / "conflict"
            prepare_local_bucket(settings, conflict_root)
            with local_server(settings, conflict_root, mirror=True) as local:
                try:
                    local.put_object(Bucket=bucket, Key=keys["conflict"], Body=bodies["conflict"],
                                     ContentType="text/plain", IfNoneMatch="*")
                except ClientError as error:
                    expect_precondition(error)
                else:
                    raise LiveProviderError("competing remote object was overwritten")
                inspect_outbox(local)
            readback(remote, bucket, keys["conflict"], bodies["conflict"], etag=competitor)
            with store(binary, conflict_root / "data") as local_store:
                require(get(local_store, keys["conflict"], bucket=bucket, status=404)[0] is None,
                        "conflicting create was committed locally")

            # A failed or ambiguous DELETE must not be issued a second time.
            cleanup_live(remote, bucket, keys["conflict"], created.pop(keys["conflict"]), prefix=prefix)
            verify_empty_prefix(remote, bucket, root + "/conflict")

            retry_root = base / "retry"
            prepare_local_bucket(settings, retry_root)
            with local_server(settings, retry_root, mirror=True) as local:
                response = local.put_object(Bucket=bucket, Key=keys["conflict"], Body=bodies["conflict"],
                                            ContentType="text/plain", IfNoneMatch="*")
                require(response["ResponseMetadata"]["HTTPStatusCode"] == 200, "retry PUT did not return 200")
                retry_tag = response.get("ETag", "")
                require(isinstance(retry_tag, str) and retry_tag.strip(), "retry PUT returned an empty ETag")
                created[keys["conflict"]] = retry_tag
                inspect_outbox(local)
                readback(remote, bucket, keys["conflict"], bodies["conflict"], etag=retry_tag)
                readback(local, bucket, keys["conflict"], bodies["conflict"], etag=retry_tag)
        finally:
            cleanup_error: Exception | None = None
            # A HEAD alone cannot prove we created an occupied key. Only
            # delete acknowledged writes, then require the whole prefix empty.
            for key, tag in created.items():
                try:
                    cleanup_live(remote, bucket, key, tag, prefix=prefix)
                except Exception as error:
                    cleanup_error = cleanup_error or error
            if cleanup_error is not None:
                raise cleanup_error
            verify_empty_prefix(remote, bucket, prefix)

    if settings["release"]:
        verify_binary_identity(binary, settings["binary_sha256"])

    if receipt is not None:
        payload = {
            **settings["release"],
            "profile": settings["receipt_profile"], "provider": provider, "status": "verified",
            "scope": SCOPE, "commit": os.environ.get("GITHUB_SHA", ""),
            "run": os.environ.get("GITHUB_RUN_ID", ""), "attempt": os.environ.get("GITHUB_RUN_ATTEMPT", ""),
        }
        if settings["release"]:
            payload["binary_sha256"] = settings["binary_sha256"]
        receipt.parent.mkdir(parents=True, exist_ok=True)
        temporary = receipt.with_name(receipt.name + ".tmp")
        temporary.write_text(json.dumps(payload, separators=(",", ":")))
        temporary.chmod(0o600)
        temporary.replace(receipt)
    print(f"live-provider: qualified provider={provider} scope={SCOPE}")


def main() -> int:
    settings = None
    try:
        settings = parse_settings()
        run_qualification(settings)
        return 0
    except LiveProviderError as error:
        print("live-provider: " + redact(str(error), settings or {}), file=sys.stderr)
    except CleanupError as error:
        print("live-provider: cleanup failed: " + redact(str(error), settings or {}), file=sys.stderr)
    except ClientError as error:
        message = redact(safe_client_error(error), settings or {})
        print("live-provider: provider request failed: " + message, file=sys.stderr)
    except HTTPClientError as error:
        message = redact(type(error).__name__, settings or {})
        print("live-provider: provider transport failed: " + message, file=sys.stderr)
    except Exception as error:
        message = redact(f"{type(error).__name__}: {error}", settings or {})
        print("live-provider: qualification failed: " + message, file=sys.stderr)
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
