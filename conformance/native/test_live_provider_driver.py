"""Fail-closed controls for the bounded live-provider qualification driver."""

import os
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from cleanup import CleanupError, cleanup_live, verify_empty_prefix
from live_provider_driver import (
    LiveProviderError, classify_endpoint, normalize_prefix, normalize_run_id,
    parse_settings, redact,
)


BASE = {
    "STOW_CONFORMANCE_UPSTREAM": "1", "STOW_CONFORMANCE_DISPOSABLE": "1",
    "STOW_CONFORMANCE_PROVIDER": "custom", "STOW_LIVE_PROFILE": "custom",
    "STOW_ENDPOINT": "https://provider.invalid", "STOW_ACCESS_KEY_ID": "live-access-key",
    "STOW_SECRET_ACCESS_KEY": "live-secret-key", "STOW_LIVE_BUCKET": "bucket",
    "STOW_LIVE_BUCKET_PREFIX": "ci/live", "STOW_CONFORMANCE_RUN_ID": "run/1",
    "STOW_REGION": "auto", "STOW_UPSTREAM_ADDRESSING": "virtual-hosted",
}


class LiveProviderDriverTests(unittest.TestCase):
    def settings(self, extra=None, clear=()):
        with tempfile.TemporaryDirectory() as directory:
            binary = Path(directory) / "stow-s3"
            binary.write_text("#!/bin/sh\n")
            binary.chmod(0o700)
            env = dict(BASE, STOW_BLOOD_APP=str(binary))
            env.update(extra or {})
            for name in clear:
                env.pop(name, None)
            with patch.dict(os.environ, env, clear=True):
                return parse_settings()

    def test_settings_require_explicit_consent_and_matching_profile(self):
        for change, message in [
            ({"STOW_CONFORMANCE_UPSTREAM": "0"}, "STOW_CONFORMANCE_UPSTREAM=1"),
            ({"STOW_CONFORMANCE_DISPOSABLE": "false"}, "STOW_CONFORMANCE_DISPOSABLE=1"),
            ({"STOW_CONFORMANCE_DRY_RUN": "true"}, "refuses dry-run"),
            ({"STOW_CONFORMANCE_PROVIDER": "aws-s3"}, "do not match"),
            ({"STOW_LIVE_PROFILE": "aws-s3", "STOW_CONFORMANCE_PROVIDER": "custom"}, "do not match"),
            ({"STOW_ENDPOINT": "http://provider.invalid"}, "https"),
            ({"STOW_ENDPOINT": "https://s3.us-east-1.amazonaws.com"}, "does not match"),
            ({"STOW_UPSTREAM_ADDRESSING": "unsupported"}, "STOW_UPSTREAM_ADDRESSING"),
            ({"STOW_BLOOD_APP": ""}, "STOW_BLOOD_APP"),
            ({"STOW_BLOOD_APP": "/nonexistent/stow"}, "executable file"),
        ]:
            with self.subTest(change=change), self.assertRaisesRegex(LiveProviderError, message):
                self.settings(change)
        for name in ("STOW_ENDPOINT", "STOW_ACCESS_KEY_ID", "STOW_SECRET_ACCESS_KEY",
                     "STOW_LIVE_BUCKET", "STOW_LIVE_BUCKET_PREFIX"):
            with self.subTest(missing=name), self.assertRaisesRegex(LiveProviderError, f"missing: {name}"):
                self.settings(clear=(name,))

    def test_settings_normalize_provider_values_and_redact_secrets(self):
        settings = self.settings({"STOW_LIVE_BUCKET_PREFIX": "ci/live/", "STOW_CONFORMANCE_RUN_ID": "run/1 ok"})
        self.assertEqual(settings["prefix"], "ci/live")
        self.assertEqual(settings["run_id"], "run-1-ok")
        self.assertEqual(settings["addressing_style"], "virtual")
        self.assertEqual(settings["blood_addressing"], "virtual-hosted")
        self.assertEqual(redact("a live-secret-key b live-access-key", settings), "a <redacted> b <redacted>")
        self.assertEqual(normalize_run_id("run/1ok"), "run-1ok")
        self.assertTrue(normalize_run_id(""))

    def test_prefix_and_endpoint_classification_fail_closed(self):
        for prefix in ("", " /ci", "ci\\\\live", "ci/../live", "ci//live", "ci/./live", "ci/\x00live"):
            with self.subTest(prefix=prefix), self.assertRaises(LiveProviderError):
                normalize_prefix(prefix)
        self.assertEqual(classify_endpoint("https://account.r2.cloudflarestorage.com"), "cloudflare-r2")
        self.assertEqual(classify_endpoint("https://s3.us-east-1.amazonaws.com"), "aws-s3")
        self.assertEqual(classify_endpoint("https://provider.invalid"), "custom")
        for endpoint in ("http://provider.invalid", "https://", "https://user@provider.invalid", "https://bad host"):
            with self.subTest(endpoint=endpoint), self.assertRaises(LiveProviderError):
                classify_endpoint(endpoint)

    def test_live_cleanup_rejects_unsafe_clients_and_scopes_before_requests(self):
        class Meta:
            endpoint_url = "https://provider.invalid"
            config = SimpleNamespace(retries={"total_max_attempts": 1}, proxies={})

        client = SimpleNamespace(meta=Meta())
        with self.assertRaisesRegex(CleanupError, "HTTPS"):
            cleanup_live(SimpleNamespace(meta=SimpleNamespace(endpoint_url="http://127.0.0.1:1", config=Meta.config)),
                         "bucket", "prefix/key", '"tag"', prefix="prefix/")
        with self.assertRaisesRegex(CleanupError, "exactly one request attempt"):
            cleanup_live(SimpleNamespace(meta=SimpleNamespace(
                endpoint_url="https://provider.invalid",
                config=SimpleNamespace(retries={"total_max_attempts": 2}, proxies={}))),
                "bucket", "prefix/key", '"tag"', prefix="prefix/")
        with self.assertRaisesRegex(CleanupError, "proxy-configured"):
            cleanup_live(SimpleNamespace(meta=SimpleNamespace(
                endpoint_url="https://provider.invalid",
                config=SimpleNamespace(retries={"total_max_attempts": 1}, proxies={"https": "http://proxy"}))),
                "bucket", "prefix/key", '"tag"', prefix="prefix/")
        with self.assertRaisesRegex(CleanupError, "verified disposable prefix"):
            cleanup_live(client, "bucket", "other/key", '"tag"', prefix="prefix/")
        with self.assertRaisesRegex(CleanupError, "concrete nonempty ETag"):
            cleanup_live(client, "bucket", "prefix/key", "*", prefix="prefix/")
        with self.assertRaisesRegex(CleanupError, "nonempty bucket and prefix"):
            verify_empty_prefix(client, "bucket", "")

    def test_live_cleanup_conditionally_deletes_and_confirms_absence(self):
        calls = []
        present = {"value": True}

        class Client:
            meta = SimpleNamespace(
                endpoint_url="https://provider.invalid",
                config=SimpleNamespace(retries={"total_max_attempts": 1}, proxies={}),
            )

            def __getattr__(self, name):
                def method(**options):
                    calls.append((name, options))
                    if name == "head_object":
                        if present["value"]:
                            return {"ETag": '"tag"', "ResponseMetadata": {"HTTPStatusCode": 200}}
                        raise __import__("botocore.exceptions", fromlist=["ClientError"]).ClientError(
                            {"Error": {"Code": "404"}, "ResponseMetadata": {"HTTPStatusCode": 404}}, name)
                    if name == "delete_object":
                        if present["value"] and options.get("IfMatch") == '"tag"':
                            present["value"] = False
                            return {"ResponseMetadata": {"HTTPStatusCode": 204}}
                        raise AssertionError("unexpected conditional delete")
                    if name == "list_objects_v2":
                        prefix = options["Prefix"]
                        return {"Name": "bucket", "Prefix": prefix, "KeyCount": 0, "IsTruncated": False,
                                "Contents": [], "ResponseMetadata": {"HTTPStatusCode": 200}}
                    raise AssertionError(f"unexpected call {name}")
                return method

        client = Client()
        cleanup_live(client, "bucket", "prefix/key", '"tag"', prefix="prefix/")
        self.assertFalse(present["value"])
        self.assertEqual([c[0] for c in calls], ["head_object", "delete_object", "head_object", "list_objects_v2"])
        self.assertEqual(calls[1][1]["IfMatch"], '"tag"')
        verify_empty_prefix(client, "bucket", "prefix/")


if __name__ == "__main__":
    unittest.main()
