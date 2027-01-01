"""Fail-closed controls for the bounded live-provider qualification driver."""

import hashlib
import json
import os
import tempfile
import unittest
from contextlib import ExitStack
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from botocore.exceptions import ClientError

import live_provider_driver as driver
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
RAILWAY = {"STOW_CONFORMANCE_RELEASE_VERSION": "0.5.1", "STOW_CONFORMANCE_PROFILE": "custom",
           "STOW_ENDPOINT": "https://t3.storageapi.dev", "STOW_LIVE_BUCKET_PREFIX": "conformance/live"}
R2 = dict(RAILWAY, STOW_CONFORMANCE_PROVIDER="cloudflare-r2", STOW_LIVE_PROFILE="cloudflare-r2",
          STOW_CONFORMANCE_PROFILE="cloudflare-r2", STOW_UPSTREAM_ADDRESSING="path",
          STOW_ENDPOINT="https://" + "abcd0123" * 4 + ".r2.cloudflarestorage.com")


class LiveProviderDriverTests(unittest.TestCase):
    def settings(self, extra=None, clear=()):
        with tempfile.TemporaryDirectory() as directory:
            binary = Path(directory) / "stow-s3"
            binary.write_text("#!/bin/sh\n")
            binary.chmod(0o700)
            env = dict(BASE, STOW_BLOOD_APP=str(binary))
            env.update(extra or {})
            if env.get("STOW_CONFORMANCE_RELEASE_VERSION") == "0.5.1":
                env.setdefault("STOW_CONFORMANCE_BINARY_SHA256", hashlib.sha256(b"#!/bin/sh\n").hexdigest())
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

    def test_general_mode_keeps_aws_and_normalization(self):
        for version in ({}, {"STOW_CONFORMANCE_RELEASE_VERSION": ""}):
            settings = self.settings(dict(version, STOW_LIVE_PROFILE=" AWS-S3 ", STOW_CONFORMANCE_PROVIDER="aws-s3",
                                          STOW_ENDPOINT=" https://s3.amazonaws.com ", STOW_UPSTREAM_ADDRESSING=" VHOST "))
            self.assertEqual(settings["release"], {})
            self.assertEqual(settings["receipt_profile"], "aws-s3")
            self.assertEqual(settings["addressing_style"], "virtual")

    def test_release_requires_literal_version_profiles_and_addressing(self):
        for name, values in {
            "STOW_CONFORMANCE_RELEASE_VERSION": (" ", "0.5.1 ", "0.5.1\n", "v0.5.1", "0.5.0", "0.5.2"),
            "STOW_CONFORMANCE_PROVIDER": ("CUSTOM", "custom ", "cloudflare-r2"),
            "STOW_LIVE_PROFILE": ("Custom", " custom", "aws-s3"),
            "STOW_CONFORMANCE_PROFILE": ("", "CUSTOM", "custom\t", "cloudflare-r2"),
            "STOW_UPSTREAM_ADDRESSING": ("", "path", "vhost", "virtualhosted", "virtual-hosted ", "Virtual-Hosted"),
        }.items():
            for value in values:
                with self.subTest(name=name, value=value), self.assertRaises(LiveProviderError):
                    self.settings({**RAILWAY, name: value})
        for name in ("STOW_CONFORMANCE_PROVIDER", "STOW_LIVE_PROFILE", "STOW_CONFORMANCE_PROFILE",
                     "STOW_UPSTREAM_ADDRESSING"):
            with self.subTest(missing=name), self.assertRaises(LiveProviderError):
                self.settings(RAILWAY, clear=(name,))
        with self.assertRaises(LiveProviderError):
            self.settings(dict(RAILWAY, STOW_CONFORMANCE_PROVIDER="aws-s3", STOW_LIVE_PROFILE="aws-s3",
                               STOW_CONFORMANCE_PROFILE="aws-s3", STOW_ENDPOINT="https://s3.amazonaws.com"))
        for value in ("", "virtual-hosted", "vhost", " path", "path\n", "PATH"):
            with self.subTest(addressing=value), self.assertRaises(LiveProviderError):
                self.settings(dict(R2, STOW_UPSTREAM_ADDRESSING=value))
        self.assertEqual(self.settings(R2, clear=("STOW_UPSTREAM_ADDRESSING",))["addressing_style"], "path")

    def test_stable_051_is_the_only_live_exception_and_only_for_r2_or_railway(self):
        # Historical 0.5.0 evidence remains governed by the receipt checker;
        # it must not open a new live-provider run in this driver.
        for version, config, message in (
            ("0.5.0", RAILWAY, "unsupported STOW_CONFORMANCE_RELEASE_VERSION"),
            ("0.5.1", dict(RAILWAY, STOW_CONFORMANCE_PROVIDER="aws-s3", STOW_LIVE_PROFILE="aws-s3",
                            STOW_CONFORMANCE_PROFILE="aws-s3", STOW_ENDPOINT="https://s3.amazonaws.com"),
             "provider or endpoint is not approved"),
        ):
            with self.subTest(version=version), self.assertRaisesRegex(LiveProviderError, message):
                self.settings(dict(config, STOW_CONFORMANCE_RELEASE_VERSION=version))

        self.assertEqual(self.settings(R2)["release"], {
            "release_version": "0.5.1", "endpoint_class": "cloudflare-r2",
        })
        self.assertEqual(self.settings(RAILWAY)["release"], {
            "release_version": "0.5.1", "endpoint_class": "railway",
        })

    def test_release_binary_identity_is_required_and_verified(self):
        for value in (None, "", "A" * 64, "0" * 63, "g" * 64):
            extra = dict(RAILWAY)
            if value is not None:
                extra["STOW_CONFORMANCE_BINARY_SHA256"] = value
            with self.subTest(value=value), self.assertRaisesRegex(LiveProviderError, "STOW_CONFORMANCE_BINARY_SHA256"):
                self.settings(extra, clear=("STOW_CONFORMANCE_BINARY_SHA256",) if value is None else ())
        with tempfile.TemporaryDirectory() as directory:
            binary = Path(directory) / "stow"
            binary.write_text("#!/bin/sh\n")
            binary.chmod(0o700)
            settings = self.settings(dict(RAILWAY, STOW_BLOOD_APP=str(binary), STOW_CONFORMANCE_BINARY_SHA256="0" * 64))
            with patch.object(driver, "live_client") as client, self.assertRaisesRegex(LiveProviderError, "does not match"):
                driver.run_qualification(settings)
            client.assert_not_called()

    def test_release_binary_rejects_symlink_and_non_executable(self):
        with tempfile.TemporaryDirectory() as directory:
            binary = Path(directory) / "stow"
            binary.write_text("#!/bin/sh\n")
            binary.chmod(0o700)
            link = Path(directory) / "link"
            link.symlink_to(binary)
            common = dict(BASE, **RAILWAY, STOW_CONFORMANCE_BINARY_SHA256=hashlib.sha256(b"#!/bin/sh\n").hexdigest())
            with patch.dict(os.environ, dict(common, STOW_BLOOD_APP=str(link)), clear=True):
                with self.assertRaisesRegex(LiveProviderError, "non-symlink"):
                    parse_settings()
            binary.chmod(0o600)
            with patch.dict(os.environ, dict(common, STOW_BLOOD_APP=str(binary)), clear=True):
                with self.assertRaisesRegex(LiveProviderError, "executable file"):
                    parse_settings()

    def test_general_mode_accepts_symlinked_executable(self):
        with tempfile.TemporaryDirectory() as directory:
            link = Path(directory) / "python"
            link.symlink_to("/bin/sh")
            with patch.dict(os.environ, dict(BASE, STOW_BLOOD_APP=str(link)), clear=True):
                self.assertTrue(parse_settings()["binary"].is_file())

    def test_release_prefix_is_exact_before_normalization(self):
        for config in (R2, RAILWAY):
            for prefix in ("conformance/live", "conformance/live/"):
                settings = self.settings(dict(config, STOW_LIVE_BUCKET_PREFIX=prefix))
                self.assertEqual(settings["prefix"], "conformance/live")
            for prefix in ("", "ci/live", "conformance", "conformance/live/child", "conformance/lively",
                           "conformance/live//", "conformance//live", "/conformance/live", "Conformance/live",
                           " conformance/live", "conformance/live/ ", "conformance/live\n", "conformance/live/.."):
                with self.subTest(config=config, prefix=prefix), self.assertRaises(LiveProviderError):
                    self.settings(dict(config, STOW_LIVE_BUCKET_PREFIX=prefix))

    def test_release_requires_canonical_origin_before_normalization(self):
        for config, other in ((R2, RAILWAY), (RAILWAY, R2)):
            origin = config["STOW_ENDPOINT"]
            bad = [other["STOW_ENDPOINT"], "https://provider.invalid", origin.replace("https:", "http:"),
                   origin.replace("://", "://user@"), origin.replace("://", "://\t"), " " + origin,
                   origin.upper(), origin.replace("://", "://sub.")]
            bad.extend(origin + tail for tail in (":443", "//", "/path", "?", "#", ".invalid", "\n", "\x7f",
                                                 "\u00a0", " "))
            if config is R2:
                bad.append(origin.replace("abcd", "ABCD"))
                bad.extend("https://" + account + ".r2.cloudflarestorage.com"
                           for account in ("a" * 31, "a" * 33, "A" * 32, "g" * 32, "０" * 32))
            for endpoint in bad:
                with self.subTest(endpoint=endpoint), self.assertRaises(LiveProviderError):
                    self.settings(dict(config, STOW_ENDPOINT=endpoint))

    def test_occupied_key_is_never_taken_over_by_cleanup(self):
        with patch.object(driver, "verify_binary_identity", return_value="0" * 64), \
                patch.object(driver, "live_client") as client, patch.object(driver, "cleanup_live") as delete, \
                patch.object(driver, "verify_empty_prefix", side_effect=CleanupError("occupied")):
            remote = client.return_value.__enter__.return_value
            remote.head_object.return_value = {"ETag": '"somebody-else"'}
            with self.assertRaisesRegex(CleanupError, "occupied") as caught:
                driver.run_qualification(self.settings(RAILWAY))
            self.assertIn("refuse occupied", str(caught.exception.__context__))
            delete.assert_not_called()
            remote.delete_object.assert_not_called()

    def test_verified_receipt_uses_validated_release_fields_only_after_cleanup(self):
        for config, kind in (({}, None), (RAILWAY, "railway"), (R2, "cloudflare-r2")):
            for suffix in ("", "/"):
                with self.subTest(kind=kind, suffix=suffix), ExitStack() as stack:
                    directory = stack.enter_context(tempfile.TemporaryDirectory())
                    receipt = Path(directory) / "receipt.json"
                    origin = (config or BASE)["STOW_ENDPOINT"]
                    settings = self.settings(dict(config, STOW_ENDPOINT=origin + suffix,
                                                  STOW_CONFORMANCE_RECEIPT=str(receipt)))
                    changed = {"STOW_CONFORMANCE_RELEASE_VERSION": "ignored"}
                    stack.enter_context(patch.dict(os.environ, changed, clear=True))
                    for name in ("live_client", "prepare_local_bucket", "require_absent", "inspect_outbox",
                                 "readback", "put_competitor", "store"):
                        stack.enter_context(patch.object(driver, name))
                    binary = Path(directory) / "candidate"
                    binary.write_bytes(b"#!/bin/sh\n")
                    binary.chmod(0o700)
                    settings["binary"] = binary
                    delete = stack.enter_context(patch.object(driver, "cleanup_live"))
                    stack.enter_context(patch.object(driver, "get", return_value=(None, {})))
                    server = stack.enter_context(patch.object(driver, "local_server"))
                    local = server.return_value.__enter__.return_value
                    success = {"ResponseMetadata": {"HTTPStatusCode": 200}, "ETag": '"tag"'}
                    conflict = ClientError({"ResponseMetadata": {"HTTPStatusCode": 412},
                                            "Error": {"Code": "PreconditionFailed"}}, "PutObject")
                    local.put_object.side_effect = [success, conflict, success]
                    verify = stack.enter_context(patch.object(driver, "verify_empty_prefix"))
                    verify.side_effect = lambda *_: self.assertFalse(receipt.exists())
                    driver.run_qualification(settings)
                    self.assertEqual(verify.call_count, 2)
                    expected = {"profile": settings["profile"], "provider": settings["provider"], "status": "verified",
                                "scope": driver.SCOPE, "commit": "", "run": "", "attempt": ""}
                    if kind:
                        expected.update(release_version="0.5.1", endpoint_class=kind,
                                        binary_sha256=settings["binary_sha256"])
                    self.assertEqual(json.loads(receipt.read_text()), expected)
                    if kind:
                        local.put_object.side_effect = [success, conflict, success]
                        verify.reset_mock()

                        def replace_after_cleanup(*_):
                            if verify.call_count == 2:
                                binary.write_bytes(b"replaced")

                        verify.side_effect = replace_after_cleanup
                        with self.assertRaisesRegex(LiveProviderError, "does not match"):
                            driver.run_qualification(settings)
                        self.assertFalse(receipt.exists())
                        binary.write_bytes(b"#!/bin/sh\n")
                    local.put_object.side_effect = [success, conflict, success]
                    verify.side_effect = [None, CleanupError("prefix still occupied")]
                    with self.assertRaises(CleanupError):
                        driver.run_qualification(settings)
                    self.assertFalse(receipt.exists())
                    if kind == "railway" and not suffix:
                        for outcomes in ([CleanupError("competitor"), None], [None, CleanupError("mirror"), None]):
                            delete.reset_mock()
                            delete.side_effect = outcomes
                            verify.side_effect = None
                            local.put_object.side_effect = [success, conflict, success]
                            with self.assertRaises(CleanupError):
                                driver.run_qualification(settings)
                            self.assertEqual([c.args[2].split("/")[-1] for c in delete.call_args_list],
                                             ["conflict", "mirror", "conflict"][:len(outcomes)])
                            self.assertFalse(receipt.exists())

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
