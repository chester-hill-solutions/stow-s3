import hashlib
import unittest
from unittest.mock import Mock, patch

from botocore.exceptions import ClientError
from safety import contend, verify
from stores import ok


class CompetitorTests(unittest.TestCase):
    def test_rejects_wrong_winner_count_validator_or_refusal(self):
        def respond(*, Bucket, Key, Body, IfNoneMatch):
            self.assertEqual((Bucket, Key, IfNoneMatch), ("bucket", "contended", "*"))
            if (fault == "two" and Body.startswith(b"B")) or (fault != "zero" and Body.startswith(b"A")):
                tag = '"' + hashlib.md5(Body, usedforsecurity=False).hexdigest() + '"'
                return {"ResponseMetadata": {"HTTPStatusCode": 200}, "ETag": "wrong" if fault == "tag" else tag}
            raise ClientError({"ResponseMetadata": {"HTTPStatusCode": 412},
                               "Error": {"Code": "AccessDenied" if fault == "code" else "PreconditionFailed"}},
                              "PutObject")

        with patch("safety.SIZE", 16):
            for fault, message in (("two", "got 2"), ("zero", "got 0"), ("tag", "ETag"), ("code", "AccessDenied")):
                client = Mock()
                client.put_object.side_effect = respond
                with self.subTest(fault=fault), self.assertRaisesRegex(AssertionError, message):
                    contend(client, False)

    def test_partial_list_or_replaced_bytes_fail(self):
        client = Mock()
        item = dict(Key="key", ETag="tag", Size=4)
        winner = ("key", "tag", b"good")
        with patch("safety.SIZE", 4), patch("safety.get", return_value=(b"evil", item)):
            for truncated in (True, False):
                client.list_objects_v2.return_value = dict(Contents=[item], KeyCount=1, IsTruncated=truncated)
                with self.assertRaisesRegex(AssertionError, "count" if truncated else "GET"):
                    verify(client, winner)

    def test_success_class_is_not_enough(self):
        with self.assertRaises(AssertionError):
            ok({"ResponseMetadata": {"HTTPStatusCode": 202}})
