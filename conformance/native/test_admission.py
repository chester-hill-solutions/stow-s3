import unittest
from contextlib import nullcontext
from io import BytesIO
from unittest.mock import Mock, patch

from admission import abandoned_upload, await_admission, read_response, Response
from revision_status import inquiry


class AdmissionTests(unittest.TestCase):
    def test_revision_retries_only_one_valid_slow_down_with_a_fresh_signature(self):
        client = Mock()
        client.meta.endpoint_url = "http://127.0.0.1:1"
        busy = b"<Error><Code>SlowDown</Code></Error>"
        for code, delay, body, expected, result in (
            (503, "1", busy, 200, {"revision": "saved"}),
            (503, "1", busy, 503, busy),
            (503, "1", busy, None, None),
            (503, None, busy, 200, AssertionError),
            (503, "2", busy, 200, AssertionError),
            (503, "1", b"unavailable", 200, AssertionError),
            (503, "1", b"<Error><Code>Other</Code><!--<Code>SlowDown</Code>--></Error>", 200, AssertionError),
            (503, "1", b"<Error><Code>SlowDown</Code><Code>Other</Code></Error>", 200, AssertionError),
            (503, "1", b"<Code>SlowDown</Code>", 200, AssertionError),
            (500, "1", busy, 200, AssertionError),
        ):
            with self.subTest(code=code, delay=delay, body=body, expected=expected), \
                    patch("publication_controls.HTTPConnection") as conn, \
                    patch("publication_controls.SigV4Auth") as signer, \
                    patch("revision_status.time.sleep") as wait:
                first = Mock(status=code)
                first.getheader.return_value = delay
                first.read.return_value = body
                second = Mock(status=200)
                second.read.return_value = b'{"revision":"saved"}'
                conn.return_value.getresponse.side_effect = [nullcontext(first), nullcontext(second)]
                if result is AssertionError:
                    with self.assertRaises(AssertionError):
                        inquiry(client, "saved")
                else:
                    self.assertEqual(inquiry(client, "saved", status=expected), result)
                if code == 503:
                    first.getheader.assert_called_once_with("Retry-After")
                if result == {"revision": "saved"}:
                    wait.assert_called_once_with(1)
                    self.assertEqual(signer.return_value.add_auth.call_count, 2)
                else:
                    wait.assert_not_called()
                    signer.return_value.add_auth.assert_called_once()

    def test_persistent_revision_contention_fails(self):
        with patch("revision_status.raw", return_value=(503, b"<Code>SlowDown</Code>")) as request, \
                patch("revision_status.time.sleep") as wait:
            with self.assertRaisesRegex(AssertionError, "revision inquiry: HTTP 503"):
                inquiry(None, "saved")
            self.assertEqual(request.call_count, 2)
            wait.assert_called_once_with(1)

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
            Response(503, {"retry-after": "1"}, b"<Error><Code>SlowDown</Code></Error>"),
            Response(200, {}, b"ok"),
        ]
        with patch("admission.wire", side_effect=lambda *args, **kwargs: nullcontext((None, None, replies.pop(0)))) as wire:
            await_admission("unused", None)
        self.assertEqual(wire.call_count, 2)
