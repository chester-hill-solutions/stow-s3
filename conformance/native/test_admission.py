import unittest
from contextlib import nullcontext
from io import BytesIO
from unittest.mock import patch

from admission import abandoned_upload, await_admission, read_response, Response


class AdmissionTests(unittest.TestCase):
    def test_first_continue_is_visible(self):
        stream = BytesIO(b"HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 413 Too Large\r\nContent-Length: 0\r\n\r\n")
        self.assertEqual(read_response(stream).status, 100)
        self.assertEqual(read_response(stream).status, 413)

    def test_first_put_503_is_never_retried(self):
        refusal = Response(503, {"retry-after": "1"}, b"<Code>SlowDown</Code>")
        with patch("admission.wire", return_value=nullcontext((None, None, refusal))) as wire:
            with self.assertRaisesRegex(AssertionError, "workspace iteration=1 first PUT=HTTP 503.*SlowDown"):
                abandoned_upload("unused", None, "workspace")
            wire.assert_called_once()

    def test_health_only_retries_valid_slow_down(self):
        with patch("admission.wire", return_value=nullcontext((None, None, Response(503, {}, b"")))):
            with self.assertRaisesRegex(AssertionError, "expected SlowDown"):
                await_admission("unused", None)

    def test_health_waits_through_valid_slow_down_then_accepts(self):
        replies = [
            Response(503, {"retry-after": "1"}, b"<Code>SlowDown</Code>"),
            Response(200, {}, b"ok"),
        ]
        with patch("admission.wire", side_effect=lambda *args, **kwargs: nullcontext((None, None, replies.pop(0)))) as wire:
            await_admission("unused", None)
        self.assertEqual(wire.call_count, 2)
