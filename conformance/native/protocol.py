"""Native protocol checks outside the shared object corpus."""

import argparse
from functools import partial
from pathlib import Path

from copy_checks import copy_checks
from encoding import encoding
from identity import digest
from listeners import listener
from multipart import refused
from paging import paging
from receipts import run_verified
from stores import get, ok, require, s3_client


def checksum(client):
    # Independent vectors from the SDK lock's @aws-sdk/checksums 3.1002.7:
    # update Crc64Nvme once per part, then base64-encode digest().
    bucket = "multipart-checksum"
    ok(client.create_bucket(Bucket=bucket))

    def upload(parts):
        uid = ok(client.create_multipart_upload(**target, ChecksumAlgorithm="CRC64NVME",
                                                ChecksumType="FULL_OBJECT"))["UploadId"]
        pending = dict(**target, UploadId=uid)
        completed = []
        for number, data in enumerate(parts, 1):
            tag = ok(client.upload_part(**pending, PartNumber=number, Body=data))["ETag"]
            completed.append(dict(PartNumber=number, ETag=tag))
        return pending, dict(**pending, MultipartUpload={"Parts": completed}, ChecksumType="FULL_OBJECT")

    def verify():
        head = ok(client.head_object(**target))
        body, response = get(client, key, bucket=bucket)
        require(body == b"".join(parts), "CRC64NVME readback differs")
        for meta in (head, response):
            require(meta["ChecksumCRC64NVME"] == expected and meta["ETag"] == result["ETag"],
                    "CRC64NVME or ETag changed")

    for key, parts, expected, wrong in (
        ("original", [b"multipart checksum payload " * 64], "HYHG0E6U/L0=", "AAAAAA=="),
        ("split", [b"a" * (5 << 20), b"tail"], "b4bnuwQ4s4A=", "AAAAAAAAAAA="),
    ):
        target = dict(Bucket=bucket, Key=key)
        _, request = upload(parts)
        result = ok(client.complete_multipart_upload(**request, ChecksumCRC64NVME=expected))
        require(result["ChecksumCRC64NVME"] == expected, "wrong completion checksum")
        verify()
        yield key
        pending, request = upload([b"must not replace the accepted bytes"])
        with refused("BadDigest", 400):
            client.complete_multipart_upload(**request, ChecksumCRC64NVME=wrong)
        verify()
        client.abort_multipart_upload(**pending)
        yield key + "-BadDigest"


COPY = ["conditional", *(f"{k}-{n}" for n in range(10) for k in "ab"), "self", "deleted"]
CRC = ["original", "original-BadDigest", "split", "split-BadDigest"]
PAGES = ["reopened", *([(1, 16), (2, 8), (3, 6), (8, 2)] * 4), "restart",
         (1, 15), (2, 8), (3, 5), (8, 2), "group", "q&<>/b", "q\rb",
         "obj b", "obj!", "obj%20b", "obj&", "obj+z", "objz"]

ENCODED = ["a b.txt", "100%.txt", "a+b.txt", "café.txt", "dir name/with space.txt",
           "already%20encoded.txt", "aliases", "sdk-copy", "copied/destination.txt", "conditional-refusal"]

REQUIRED = {
    "TestKeysNeedingEncodingAreSignable_memory": ENCODED,
    "TestKeysNeedingEncodingAreSignable_filesystem": ENCODED,
    "TestCopyWhileTheSourceIsRewrittenPublishesOneVersion_memory": COPY,
    "TestCopyWhileTheSourceIsRewrittenPublishesOneVersion_filesystem": COPY,
    "TestMultipartCRC64NVMeFullObjectChecksum_memory": CRC,
    "TestMultipartCRC64NVMeFullObjectChecksum_filesystem": CRC,
    "TestMultipartPagedReopen_filesystem": PAGES,
    "TestMultipartPagedReopen_workspace": PAGES,
}


def on_server(binary, probe, memory):
    with listener(binary, "plain", 4, memory=memory) as (ready, _), s3_client(ready) as client:
        yield from probe(client)


def check_protocol(binary):
    probes = {
        "TestKeysNeedingEncodingAreSignable": encoding,
        "TestCopyWhileTheSourceIsRewrittenPublishesOneVersion": copy_checks,
        "TestMultipartCRC64NVMeFullObjectChecksum": checksum,
    }
    completed = set()

    def check(app, name):
        case, profile = name.rsplit("_", 1)
        results = (paging(app, profile == "workspace") if case == "TestMultipartPagedReopen"
                   else on_server(app, probes[case], profile == "memory"))
        actual = list(results)
        require(actual == REQUIRED[name], f"{name}: incomplete or unexpected observations {actual!r}")
        completed.add(name)

    run_verified(binary, REQUIRED, {name: partial(check, name=name) for name in REQUIRED})
    require(completed == set(REQUIRED), "missing protocol results")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    binary = parser.parse_args().binary.resolve(strict=True)
    print(digest(binary.read_bytes()), binary)
    check_protocol(binary)
