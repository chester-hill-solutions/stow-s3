"""Synthetic loopback-only tests for conditional object cleanup."""

from __future__ import annotations

from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import threading
from types import SimpleNamespace
import unittest
from urllib.parse import parse_qs, urlsplit

from cleanup import CleanupError, cleanup
from stores import s3_client


ETAG = '"synthetic-object-v1"'
BUCKET = "synthetic-only"
KEY = "nested/object.bin"


class SyntheticStore:
    def __init__(self) -> None:
        self.present = True
        self.etag = ETAG
        self.delete_mode = "success"
        self.list_mode = "normal"
        self.head_mode = "normal"
        self.stale_list_remaining = 0
        self.delete_requests: list[str | None] = []
        self.list_requests: list[dict[str, list[str]]] = []
        self.head_requests = 0


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    @property
    def store(self) -> SyntheticStore:
        return self.server.store  # type: ignore[attr-defined]

    def log_message(self, format: str, *args: object) -> None:
        return

    def _send(self, status: int, body: bytes = b"", headers: dict[str, str] | None = None) -> None:
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Connection", "close")
        for name, value in (headers or {}).items():
            self.send_header(name, value)
        self.end_headers()
        if body and self.command != "HEAD":
            self.wfile.write(body)
        self.close_connection = True

    def _path_key(self) -> str | None:
        parts = urlsplit(self.path).path.split("/", 2)
        if len(parts) != 3 or parts[1] != BUCKET:
            return None
        return parts[2]

    def do_HEAD(self) -> None:
        self.store.head_requests += 1
        if self.store.head_mode == "fail" or (
            self.store.head_mode == "fail-after-delete" and not self.store.present
        ):
            self._send(500, b"<Error><Code>InternalError</Code></Error>")
        elif self._path_key() == KEY and self.store.present:
            self._send(200, headers={"ETag": self.store.etag})
        else:
            self._send(404, b"<Error><Code>NoSuchKey</Code></Error>")

    def do_GET(self) -> None:
        query = parse_qs(urlsplit(self.path).query)
        if self.store.list_mode == "fail":
            self._send(500, b"<Error><Code>InternalError</Code></Error>")
            return
        if self.store.list_mode == "malformed":
            self._send(200, b"<ListBucketResult/>")
            return
        if self.store.list_mode in ("missing-token", "repeat-token") or (
                self.store.list_mode == "later-page" and "continuation-token" not in query):
            token = query.get("continuation-token", [None])[0]
            next_token = "same-token"
            body = (
                "<?xml version='1.0' encoding='UTF-8'?>"
                "<ListBucketResult xmlns='http://s3.amazonaws.com/doc/2006-03-01/'>"
                "<Name>synthetic-only</Name><Prefix>nested/object.bin</Prefix>"
                "<KeyCount>0</KeyCount><IsTruncated>true</IsTruncated>"
            )
            if self.store.list_mode == "repeat-token" or token is None:
                body += f"<NextContinuationToken>{next_token}</NextContinuationToken>"
            body += "</ListBucketResult>"
            self._send(200, body.encode())
            return
        self.store.list_requests.append(query)
        prefix = query.get("prefix", [""])[0]
        stale = self.store.stale_list_remaining > 0 or self.store.list_mode == "later-page"
        include_key = prefix and (self.store.present or stale) and KEY.startswith(prefix)
        if stale:
            self.store.stale_list_remaining -= 1
        content = (
            "<Contents><Key>nested/object.bin</Key><LastModified>2026-01-01T00:00:00.000Z</LastModified>"
            f"<ETag>{self.store.etag}</ETag><Size>1</Size><StorageClass>STANDARD</StorageClass></Contents>"
            if include_key
            else ""
        )
        body = (
            "<?xml version='1.0' encoding='UTF-8'?>"
            "<ListBucketResult xmlns='http://s3.amazonaws.com/doc/2006-03-01/'>"
            f"<Name>{BUCKET}</Name><Prefix>{prefix}</Prefix><KeyCount>{1 if include_key else 0}</KeyCount>"
            f"<IsTruncated>false</IsTruncated>{content}</ListBucketResult>"
        )
        self._send(200, body.encode())

    def do_DELETE(self) -> None:
        match = self.headers.get("If-Match")
        self.store.delete_requests.append(match)
        if match is None:
            self._send(428, b"<Error><Code>PreconditionRequired</Code></Error>")
            return
        if self.store.delete_mode == "lost-before":
            self.close_connection = True
            self.connection.close()
            return
        if self.store.delete_mode == "refuse" or match != self.store.etag or not self.store.present:
            self._send(412, b"<Error><Code>PreconditionFailed</Code></Error>")
            return
        self.store.present = False
        if self.store.delete_mode == "lost-after":
            self.close_connection = True
            self.connection.close()
            return
        self._send(204)


@contextmanager
def synthetic_client(store: SyntheticStore):
    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    server.store = store  # type: ignore[attr-defined]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        host, port = server.server_address
        if host != "127.0.0.1":
            raise AssertionError(f"synthetic server escaped loopback: {host!r}")
        ready = {
            "endpoint": f"http://127.0.0.1:{port}",
            "access_key": "synthetic-test",
            "secret_key": "synthetic-only",
        }
        with s3_client(ready) as client:
            yield client
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=2)
        if thread.is_alive():
            raise AssertionError("synthetic loopback HTTP server did not stop")


class ConditionalCleanupTests(unittest.TestCase):
    def test_success_uses_one_conditional_delete_and_confirms_absence(self) -> None:
        store = SyntheticStore()
        with synthetic_client(store) as client:
            cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])
        self.assertGreaterEqual(store.head_requests, 2)
        self.assertGreaterEqual(len(store.list_requests), 1)
        self.assertTrue(all(request.get("prefix") == [KEY] for request in store.list_requests))

    def test_refusal_is_not_retried_and_live_object_fails_closed(self) -> None:
        store = SyntheticStore()
        store.delete_mode = "refuse"
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "outcome.*not verified"):
                cleanup(client, BUCKET, KEY, ETAG)
        self.assertTrue(store.present)
        self.assertEqual(store.delete_requests, [ETAG])

    def test_already_absent_is_confirmed_without_delete(self) -> None:
        store = SyntheticStore()
        store.present = False
        with synthetic_client(store) as client:
            cleanup(client, BUCKET, KEY, ETAG)
        self.assertEqual(store.delete_requests, [])
        self.assertGreaterEqual(store.head_requests, 2)
        self.assertGreaterEqual(len(store.list_requests), 1)

    def test_lost_request_before_mutation_is_not_retried(self) -> None:
        store = SyntheticStore()
        store.delete_mode = "lost-before"
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "outcome.*not verified"):
                cleanup(client, BUCKET, KEY, ETAG)
        self.assertTrue(store.present)
        self.assertEqual(store.delete_requests, [ETAG])

    def test_lost_response_after_mutation_succeeds_only_after_absence_checks(self) -> None:
        store = SyntheticStore()
        store.delete_mode = "lost-after"
        with synthetic_client(store) as client:
            cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])
        self.assertGreaterEqual(store.head_requests, 2)
        self.assertGreaterEqual(len(store.list_requests), 1)

    def test_stale_prefix_list_must_converge_before_success(self) -> None:
        store = SyntheticStore()
        store.stale_list_remaining = 2
        with synthetic_client(store) as client:
            cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])
        self.assertEqual(len(store.list_requests), 3)

    def test_stale_prefix_list_that_does_not_converge_fails_closed(self) -> None:
        store = SyntheticStore()
        store.stale_list_remaining = 10
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "absence was not verified"):
                cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])
        self.assertEqual(len(store.list_requests), 3)

    def test_changed_etag_never_sends_delete(self) -> None:
        store = SyntheticStore()
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "ETag changed"):
                cleanup(client, BUCKET, KEY, '"stale-etag"')
        self.assertTrue(store.present)
        self.assertEqual(store.delete_requests, [])

    def test_head_failure_after_delete_fails_closed(self) -> None:
        store = SyntheticStore()
        store.head_mode = "fail-after-delete"
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "HEAD verification failed"):
                cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])

    def test_prefix_list_failure_after_delete_fails_closed(self) -> None:
        store = SyntheticStore()
        store.list_mode = "fail"
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "prefix LIST verification failed"):
                cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])

    def test_truncated_listing_without_token_fails_closed(self) -> None:
        store = SyntheticStore()
        store.list_mode = "missing-token"
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "omitted its continuation token"):
                cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])

    def test_repeated_pagination_token_fails_closed(self) -> None:
        store = SyntheticStore()
        store.list_mode = "repeat-token"
        with synthetic_client(store) as client:
            with self.assertRaisesRegex(CleanupError, "repeated a continuation token"):
                cleanup(client, BUCKET, KEY, ETAG)
        self.assertFalse(store.present)
        self.assertEqual(store.delete_requests, [ETAG])

    def test_lost_response_needs_both_views(self):
        for mode in ("head", "list"):
            store = SyntheticStore()
            store.delete_mode = "lost-after"
            if mode == "head":
                store.head_mode = "fail-after-delete"
            else:
                store.stale_list_remaining = 10
            with self.subTest(mode=mode), synthetic_client(store) as client:
                with self.assertRaises(CleanupError):
                    cleanup(client, BUCKET, KEY, ETAG)
            self.assertEqual(store.delete_requests, [ETAG])

    def test_malformed_list_and_later_page_are_not_absence(self):
        for mode in ("malformed", "later-page"):
            store = SyntheticStore()
            store.list_mode = mode
            with self.subTest(mode=mode), synthetic_client(store) as client:
                with self.assertRaises(CleanupError):
                    cleanup(client, BUCKET, KEY, ETAG)
            self.assertEqual(store.delete_requests, [ETAG])
            if mode == "later-page":
                self.assertGreaterEqual(len(store.list_requests), 1)

    def test_missing_or_wildcard_etag_never_sends_delete(self) -> None:
        for etag in ("", "*", '"one","two"', 'W/"weak"'):
            store = SyntheticStore()
            with self.subTest(etag=etag), synthetic_client(store) as client:
                with self.assertRaisesRegex(CleanupError, "concrete nonempty ETag"):
                    cleanup(client, BUCKET, KEY, etag)
            self.assertEqual(store.delete_requests, [])

    def test_non_loopback_clients_are_rejected_before_any_request(self) -> None:
        class RemoteClient:
            meta = SimpleNamespace(
                endpoint_url="https://example.invalid",
                config=SimpleNamespace(retries={"total_max_attempts": 1}),
            )

            def __getattr__(self, name):
                raise AssertionError(f"unexpected external client method: {name}")

        with self.assertRaisesRegex(CleanupError, "127.0.0.1"):
            cleanup(RemoteClient(), BUCKET, KEY, ETAG)

    def test_client_with_automatic_retries_is_rejected(self) -> None:
        class RetryingLocalClient:
            meta = SimpleNamespace(
                endpoint_url="http://127.0.0.1:12345",
                config=SimpleNamespace(retries={"total_max_attempts": 2}),
            )

            def __getattr__(self, name):
                raise AssertionError(f"unexpected HTTP request: {name}")

        with self.assertRaisesRegex(CleanupError, "exactly one request attempt"):
            cleanup(RetryingLocalClient(), BUCKET, KEY, ETAG)

    def test_proxy_configured_clients_are_rejected(self) -> None:
        class ProxiedLocalClient:
            meta = SimpleNamespace(
                endpoint_url="http://127.0.0.1:12345",
                config=SimpleNamespace(
                    retries={"total_max_attempts": 1},
                    proxies={"http": "http://proxy.invalid"},
                ),
            )

            def __getattr__(self, name):
                raise AssertionError(f"unexpected HTTP request: {name}")

        with self.assertRaisesRegex(CleanupError, "proxy-configured"):
            cleanup(ProxiedLocalClient(), BUCKET, KEY, ETAG)


if __name__ == "__main__":
    unittest.main()
