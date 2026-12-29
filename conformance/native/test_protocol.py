"""Protocol groups need completed operations as well as exact RUN/PASS lines."""

import io
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import patch

import protocol
from paging import pages


class ProtocolTests(unittest.TestCase):
    def test_empty_partial_or_substituted_observations_never_pass(self):
        self.assertEqual(len(protocol.REQUIRED), 6)
        self.assertEqual([len(v) for v in protocol.REQUIRED.values()], [23, 23, 4, 4, 31, 31])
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
