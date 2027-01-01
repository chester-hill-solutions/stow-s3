"""Conditional synthetic-object cleanup with fail-closed absence verification."""

from __future__ import annotations

import re
import time

from botocore.exceptions import ClientError, HTTPClientError


_CONFIRM_ATTEMPTS = 3
_MAX_LIST_PAGES = 128
_CONFIRM_DELAY_SECONDS = 0.05


class CleanupError(RuntimeError):
    """Object removal could not be proven safe and complete."""


def _require_local_single_attempt(client) -> None:
    endpoint = getattr(getattr(client, "meta", None), "endpoint_url", None)
    if not re.fullmatch(r"http://127\.0\.0\.1:[0-9]+/?", endpoint or ""):
        raise CleanupError("cleanup accepts only a 127.0.0.1 HTTP synthetic endpoint")
    config = getattr(getattr(client, "meta", None), "config", None)
    retries = getattr(config, "retries", None)
    if not isinstance(retries, dict) or retries.get("total_max_attempts") != 1:
        raise CleanupError("cleanup requires a client configured for exactly one request attempt")
    if getattr(config, "proxies", None) != {}:
        raise CleanupError("cleanup refuses proxy-configured clients")


def _missing_head(error: ClientError) -> bool:
    response = error.response
    status = response.get("ResponseMetadata", {}).get("HTTPStatusCode")
    code = response.get("Error", {}).get("Code")
    return status == 404 and code in {"404", "NoSuchKey", "NotFound"}


def _head_object(client, bucket: str, key: str) -> dict | None:
    try:
        result = client.head_object(Bucket=bucket, Key=key)
        if not isinstance(result, dict) or result.get("ResponseMetadata", {}).get("HTTPStatusCode") != 200:
            raise CleanupError(f"HEAD returned an invalid result for {bucket}/{key}: {result!r}")
        return result
    except ClientError as error:
        if _missing_head(error):
            return None
        raise CleanupError(f"HEAD verification failed for {bucket}/{key}: {error}") from error
    except CleanupError:
        raise
    except Exception as error:
        raise CleanupError(f"HEAD verification failed for {bucket}/{key}: {error}") from error


def _head_present(client, bucket: str, key: str) -> bool:
    return _head_object(client, bucket, key) is not None


def _list_keys(client, bucket: str, prefix: str) -> list[str]:
    token = None
    seen_tokens: set[str] = set()
    keys: list[str] = []
    for _ in range(_MAX_LIST_PAGES):
        options = {"Bucket": bucket, "Prefix": prefix, "MaxKeys": 1000}
        if token is not None:
            options["ContinuationToken"] = token
        try:
            page = client.list_objects_v2(**options)
        except Exception as error:
            raise CleanupError(f"prefix LIST verification failed for {bucket}/{prefix}: {error}") from error
        if (not isinstance(page, dict) or page.get("Name") != bucket or page.get("Prefix") != prefix
                or page.get("ResponseMetadata", {}).get("HTTPStatusCode") != 200):
            raise CleanupError(f"prefix LIST returned an invalid page for {bucket}/{prefix}: {page!r}")
        entries = page.get("Contents", [])
        if not isinstance(entries, list) or page.get("KeyCount") != len(entries):
            raise CleanupError(f"prefix LIST returned invalid Contents for {bucket}/{prefix}: {page!r}")
        for entry in entries:
            if not isinstance(entry, dict) or not isinstance(entry.get("Key"), str):
                raise CleanupError(f"prefix LIST returned an invalid object entry: {entry!r}")
            if not entry["Key"].startswith(prefix):
                raise CleanupError("prefix LIST returned an unrelated object")
            keys.append(entry["Key"])
        truncated = page.get("IsTruncated")
        if not isinstance(truncated, bool):
            raise CleanupError(f"prefix LIST returned invalid IsTruncated: {page!r}")
        if not truncated:
            return keys
        next_token = page.get("NextContinuationToken")
        if not isinstance(next_token, str) or not next_token:
            raise CleanupError("truncated prefix LIST omitted its continuation token")
        if next_token in seen_tokens:
            raise CleanupError("prefix LIST repeated a continuation token")
        seen_tokens.add(next_token)
        token = next_token
    raise CleanupError(f"prefix LIST exceeded {_MAX_LIST_PAGES} pages")


def _list_contains_key(client, bucket: str, key: str) -> bool:
    return key in _list_keys(client, bucket, key)


def _confirm_absence(client, bucket: str, key: str) -> bool:
    last_head = True
    last_list = True
    for attempt in range(_CONFIRM_ATTEMPTS):
        last_head = _head_present(client, bucket, key)
        last_list = _list_contains_key(client, bucket, key)
        if not last_head and not last_list:
            return True
        if attempt + 1 < _CONFIRM_ATTEMPTS:
            time.sleep(_CONFIRM_DELAY_SECONDS)
    return False


def _validate_object(bucket: str, key: str, etag: str) -> None:
    if not isinstance(bucket, str) or not bucket or not isinstance(key, str) or not key:
        raise CleanupError("cleanup requires a nonempty bucket and key")
    if not isinstance(etag, str) or not re.fullmatch(r'"[^"\s,]+"', etag):
        raise CleanupError("cleanup requires a concrete nonempty ETag; wildcard is not allowed")


def _require_live_single_attempt(client) -> None:
    from urllib.parse import urlsplit

    endpoint = getattr(getattr(client, "meta", None), "endpoint_url", None)
    parsed = urlsplit(endpoint or "")
    if parsed.scheme != "https" or not parsed.hostname or parsed.username or parsed.password:
        raise CleanupError("live cleanup requires an HTTPS endpoint without userinfo")
    config = getattr(getattr(client, "meta", None), "config", None)
    retries = getattr(config, "retries", None)
    if not isinstance(retries, dict) or retries.get("total_max_attempts") != 1:
        raise CleanupError("live cleanup requires a client configured for exactly one request attempt")
    if getattr(config, "proxies", None) != {}:
        raise CleanupError("live cleanup refuses proxy-configured clients")


def cleanup_live(client, bucket: str, key: str, etag: str, *, prefix: str) -> None:
    """Delete one disposable live object conditionally and prove its absence.

    The client must use HTTPS and one request attempt so a conditional DELETE
    is never retried automatically. The key must belong to the caller-verified
    disposable prefix. The same fail-closed HEAD/LIST confirmation applies.
    """
    _require_live_single_attempt(client)
    _validate_object(bucket, key, etag)
    if not isinstance(prefix, str) or not prefix or not key.startswith(prefix):
        raise CleanupError("live cleanup requires a key inside the verified disposable prefix")
    _cleanup_object(client, bucket, key, etag)


def verify_empty_prefix(client, bucket: str, prefix: str) -> None:
    """Fail unless a complete, well-formed prefix listing has no objects."""
    _require_live_single_attempt(client)
    if not isinstance(bucket, str) or not bucket or not isinstance(prefix, str) or not prefix:
        raise CleanupError("prefix verification requires a nonempty bucket and prefix")
    keys = _list_keys(client, bucket, prefix)
    if keys:
        raise CleanupError(f"disposable prefix still contains {len(keys)} object(s)")


def cleanup(client, bucket: str, key: str, etag: str) -> None:
    """Delete one synthetic object conditionally and prove its absence.

    The supplied client must be the one-attempt loopback client created by
    ``stores.s3_client``. A DELETE is sent at most once and always carries the
    caller's concrete ETag in ``If-Match``. A lost reply is treated as unknown:
    only independent bounded HEAD and complete prefix-LIST absence checks can
    turn it into success. This helper never retries DELETE.
    """
    _require_local_single_attempt(client)
    _validate_object(bucket, key, etag)
    _cleanup_object(client, bucket, key, etag)


def _cleanup_object(client, bucket: str, key: str, etag: str) -> None:
    current = _head_object(client, bucket, key)
    if current is None:
        if _confirm_absence(client, bucket, key):
            return
        raise CleanupError(f"{bucket}/{key} is absent by HEAD but remains in prefix LIST")
    if current.get("ETag") != etag:
        raise CleanupError(
            f"pre-delete ETag changed for {bucket}/{key}: "
            f"expected {etag!r}, got {current.get('ETag')!r}"
        )

    delete_error = None
    try:
        result = client.delete_object(Bucket=bucket, Key=key, IfMatch=etag)
        if result.get("ResponseMetadata", {}).get("HTTPStatusCode") != 204:
            raise CleanupError("conditional DELETE returned an unexpected status")
    except ClientError as error:
        raise CleanupError("conditional DELETE refused; outcome not verified") from error
    except HTTPClientError as error:
        delete_error = error

    if _confirm_absence(client, bucket, key):
        return
    if delete_error is not None:
        raise CleanupError(
            f"conditional DELETE outcome for {bucket}/{key} was not verified; "
            f"the object remains or is still listed: {delete_error}"
        ) from delete_error
    raise CleanupError(
        f"conditional DELETE returned but absence was not verified for {bucket}/{key}"
    )
