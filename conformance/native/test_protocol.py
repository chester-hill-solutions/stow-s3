"""Protocol groups need completed operations as well as exact RUN/PASS lines."""

import io
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import Mock, patch

import protocol
from paging import pages
from stores import listed_parts


class ProtocolTests(unittest.TestCase):
    def test_empty_partial_or_substituted_observations_never_pass(self):
        self.assertEqual(len(protocol.REQUIRED), 8)
        self.assertEqual([len(v) for v in protocol.REQUIRED.values()], [10, 10, 23, 23, 4, 4, 31, 31])
        for name, expected in protocol.REQUIRED.items():
            for bad in ([], expected[:-1], expected + expected[:1], ["SKIP", *expected[1:]]):
                cases = iter(bad if key == name else values for key, values in protocol.REQUIRED.items())
                with (patch("protocol.on_server", side_effect=cases),
                      patch("protocol.paging", side_effect=cases),
                      redirect_stdout(io.StringIO()) as out, self.assertRaises(AssertionError)):
                    protocol.check_protocol(Path("fixture"))
                self.assertNotIn("PASS " + name, out.getvalue())

    def test_noop_or_fabricated_receipts_cannot_replace_probes(self):
        lines = [f"{state} {key}" for key in protocol.REQUIRED for state in ("RUN", "PASS")]
        for output in ([], lines, lines[:-1], lines + ["SKIP TestOther"], lines + lines[:1]):
            with (patch("receipts.run_required", side_effect=lambda *_: print("\n".join(output))),
                  redirect_stdout(io.StringIO()), self.assertRaises((AssertionError, ValueError))):
                protocol.check_protocol(Path("fixture"))

    def test_migrated_listing_is_authoritative(self):
        upload = dict(Bucket="qualification", Key="pending", UploadId="imported")
        fixture = (None, None, upload, "part-tag")
        reply = dict(ResponseMetadata={"HTTPStatusCode": 200}, IsTruncated=False)
        item = dict(Key="pending", UploadId="imported")
        part = dict(PartNumber=1, Size=4, ETag="part-tag")
        client = Mock()
        page = dict(**reply, Bucket="qualification", Uploads=[item])
        parts = dict(**reply, **upload, Parts=[part])
        client.list_multipart_uploads.return_value = page
        client.list_parts.return_value = parts
        self.assertEqual(listed_parts(client, fixture), (upload, [{"PartNumber": 1, "ETag": "part-tag"}]))
        for wrong in ([], [item, item], [dict(item, Key="other")], [dict(item, UploadId="other")]):
            client.list_multipart_uploads.return_value = dict(page, Uploads=wrong)
            with self.assertRaises(AssertionError):
                listed_parts(client, fixture)
        client.list_parts.assert_called_once_with(**upload)
        client.list_multipart_uploads.return_value = page
        with self.assertRaises(AssertionError):
            listed_parts(client, fixture, completed=True)
        for wrong in ([], [part, part], [dict(part, Size=5)], [dict(part, ETag="other")], [dict(part, PartNumber=2)]):
            client.list_parts.return_value = dict(parts, Parts=wrong)
            with self.assertRaises(AssertionError):
                listed_parts(client, fixture)

    def test_cursor_must_match_both_fields_and_stop(self):
        first = dict(KeyMarker="", UploadIdMarker="", NextKeyMarker="k", NextUploadIdMarker="a",
                     MaxUploads=1, Uploads=[dict(Key="k", UploadId="a")], IsTruncated=True)
        last = dict(KeyMarker="k", UploadIdMarker="a", MaxUploads=1,
                    Uploads=[dict(Key="k", UploadId="b")], IsTruncated=False)
        for wrong in ({"NextKeyMarker": "x"}, {"NextUploadIdMarker": "a"},
                      {"KeyMarker": ""}, {"UploadIdMarker": "b"}, {"IsTruncated": True},
                      {"Uploads": first["Uploads"]}):
            with patch("paging.listing", side_effect=[first, {**last, **wrong}]), self.assertRaises(AssertionError):
                next(pages(None, [("k", "a"), ("k", "b")]))
