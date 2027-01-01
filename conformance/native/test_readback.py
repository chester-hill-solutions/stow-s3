import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock

from botocore.exceptions import ClientError

from readback import absent, prove_absence


class AbsenceTests(unittest.TestCase):
    def test_only_explicit_no_such_key(self):
        for status, code in ((404, "NoSuchBucket"), (403, "AccessDenied"), (500, "NoSuchKey"),
                             (404, "NotFound"), (404, "NoSuchKey")):
            client = Mock()
            client.get_object.side_effect = ClientError(
                {"Error": {"Code": code}, "ResponseMetadata": {"HTTPStatusCode": status}}, "GetObject")
            if (status, code) == (404, "NoSuchKey"):
                self.assertTrue(absent(client, "key"))
            else:
                with self.assertRaises(ClientError):
                    absent(client, "key")
            client.put_object.assert_not_called()

    def test_proof_is_exact_and_scoped(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            file = root / "cache/outbox.json"
            file.parent.mkdir()
            local = {"endpoint": "test", "access_key": "id"}
            digest = b"700b7adef3f81aba947bcd896f8903facf86508a3b605f629791bd40a5100c39"
            data = b"STOWOUT5\x54\0\0\0\x08\x05\x3a\x40" + digest + b"\x12\x0e\x0a\x0abucket\0key\x18\x01"
            file.write_bytes(data)
            prove_absence(root, "key", local)
            with self.assertRaises(AssertionError):
                prove_absence(root, "new", local)
            for bad in (b"", data[:-1], data + b"\x20\x01", data[:-1] + b"\0",
                        data.replace(b"bucket", b"second"), data.replace(b"\x18", b"\x20")):
                file.write_bytes(bad)
                with self.assertRaises(AssertionError):
                    prove_absence(root, "key", local)
