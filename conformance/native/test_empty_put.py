"""The shipment check requires real request headers, exact errors and both listeners."""

import io
import unittest
from contextlib import redirect_stdout
from types import SimpleNamespace
from unittest.mock import Mock, call, patch

from botocore.exceptions import ClientError

from empty_put import check_empty_put, empty_put, exercise
from parity import shipment_check


class EmptyPutTests(unittest.TestCase):
    def test_automatic_expect_and_one_attempt_required_even_on_error(self):
        client = Mock()
        events = client.meta.events

        def send(**kwargs):
            self.assertEqual(kwargs["Body"], b"")
            observe = events.register_last.call_args.args[1]
            for headers in attempts:
                observe(SimpleNamespace(headers=headers))

        client.put_object.side_effect = send
        valid = {"Expect": b"100-continue", "Content-Length": "0"}
        attempts = [valid]
        empty_put(client, "bucket", "key")
        for attempts in ([], [valid, valid], [{"Content-Length": "0"}],
                         [dict(valid, Expect=b"")], [dict(valid, **{"Content-Length": "1"})]):
            with self.subTest(attempts=attempts), self.assertRaises(AssertionError):
                empty_put(client, "bucket", "key")
        self.assertEqual(events.unregister.call_count, 6)

    def test_refusal_requires_status_code_and_absence(self):
        def response(status, code):
            return ClientError({"ResponseMetadata": {"HTTPStatusCode": status},
                                "Error": {"Code": code}}, "fixture")

        ok = {"ResponseMetadata": {"HTTPStatusCode": 200}}
        full = response(507, "InsufficientStorage")
        missing = response(404, "NoSuchKey")
        client = Mock()
        client.put_object.return_value = ok
        for refusal, after in [(ok, missing), (response(500, "InsufficientStorage"), missing),
                               (response(507, "InternalError"), missing), (full, (b"", {})),
                               (full, response(404, "NoSuchBucket"))]:
            follow_up = [(b"after-507", {})] if refusal is full else []
            with (patch("empty_put.empty_put", side_effect=[ok, refusal]),
                  patch("empty_put.get", side_effect=[(b"", {}), (b"next", {}), *follow_up, after]),
                  redirect_stdout(io.StringIO()), self.assertRaises(AssertionError)):
                exercise(client, "bucket")

        for status, data in [(200, b"after-507"), (500, None), (200, b"next")]:
            client = Mock()
            client.put_object.side_effect = [ok, {"ResponseMetadata": {"HTTPStatusCode": status}}]
            client.empty.side_effect = [ok, full]
            client.read.side_effect = [(b"", {}), (b"next", {}), *([(data, {})] if data else []), missing]
            with (patch("empty_put.empty_put", client.empty), patch("empty_put.get", client.read),
                  redirect_stdout(io.StringIO())):
                if data == b"after-507":
                    exercise(client, "bucket")
                else:
                    with self.assertRaises(AssertionError):
                        exercise(client, "bucket")
            self.assertEqual(client.mock_calls[4:], [
                call.empty(client, "bucket", "overflow"),
                call.put_object(Bucket="bucket", Key="empty", Body=b"after-507"),
                *([call.read(client, "empty", bucket="bucket")] if data else []),
                call.read(client, "overflow", bucket="bucket"),
            ])

    def test_both_listeners_must_finish_and_emit_exact_receipts(self):
        with patch("empty_put.check_listener") as listener, redirect_stdout(io.StringIO()) as out:
            listener.side_effect = [RuntimeError("refused"), None]
            with self.assertRaisesRegex(AssertionError, "plain: RuntimeError"):
                check_empty_put("binary")
            self.assertEqual([call.args[-1] for call in listener.call_args_list], [False, True])
            self.assertNotIn("PASS empty PUT plain", out.getvalue())
        lines = [line for mode in ("plain", "workspace") for line in (
            f"RUN empty PUT {mode}", "verified automatic Expect, empty PUT and replacement readback",
            "verified post-refusal replacement and readback", "verified overflow key absent", f"PASS empty PUT {mode}: 507 InsufficientStorage")]
        with patch("parity.stage", return_value=lines) as stage:
            shipment_check("binary", {})
            for i in range(len(lines)):
                for bad in (lines[:i] + lines[i+1:], lines + [lines[i]], lines + ["SKIP"]):
                    stage.return_value = bad
                    with self.assertRaises(ValueError):
                        shipment_check("binary", {})
