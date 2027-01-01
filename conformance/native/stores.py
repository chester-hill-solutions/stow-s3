"""Stopped-copy migration, downgrade refusal and rollback against historical readers."""

import base64
import hashlib
import os
import re
import shutil
import signal
from contextlib import closing, contextmanager
from unittest.mock import patch

from checkpoints import snapshot
from native_process import run, server


def require(ok, message):
    if not ok:
        raise AssertionError(message)


@contextmanager
def s3_client(ready):
    import boto3
    from botocore.config import Config

    require(re.fullmatch(r"http://127\.0\.0\.1:[0-9]+/?", ready["endpoint"]), "expected local store")
    # Do not let profile settings, config files or endpoint overrides enter a fixture.
    with patch.dict(os.environ, {"AWS_CONFIG_FILE": os.devnull, "AWS_SHARED_CREDENTIALS_FILE": os.devnull,
                                 "AWS_EC2_METADATA_DISABLED": "true", "HOME": os.devnull}, clear=True):
        client = boto3.Session().client(
            "s3", endpoint_url=ready["endpoint"], region_name="us-east-1",
            aws_access_key_id=ready.get("access_key") or ready["access_key_id"], aws_secret_access_key=ready.get("secret_key") or ready["secret_access_key"],
            config=Config(s3={"addressing_style": "path"}, retries={"total_max_attempts": 1},
                          proxies={}, connect_timeout=3, read_timeout=15),
        )
    with closing(client):
        yield client


@contextmanager
def store(binary, directory, *extra):
    args = ["serve", "--host", "127.0.0.1", "--port", "0", "--data-dir", directory,
            "--access-key", "migration-test", "--secret-key", "synthetic-only", *extra]
    with server(binary, args) as (ready, process):
        with s3_client(ready) as client:
            yield client
        process.send_signal(signal.SIGTERM)
        require(process.wait(timeout=10) == 0, "store failed to drain")


def get(client, key, *, bucket="qualification", status=200, **options):
    from botocore.exceptions import ClientError

    try:
        result = client.get_object(Bucket=bucket, Key=key, **options)
    except ClientError as error:
        if status < 400 and status != 304 or error.response["ResponseMetadata"]["HTTPStatusCode"] != status:
            raise
        return None, None
    with result["Body"] as body:
        require(result["ResponseMetadata"]["HTTPStatusCode"] == status, f"unexpected GET status for {key}")
        return body.read(), result


def checksum(data):
    return base64.b64encode(hashlib.sha256(data).digest()).decode()


BUCKET = "qualification"
KEY = "nested/payload.bin"
DATA = b"\x00\xffrelease-044\n" * 610
SIZES = {"empty": 0, "k" * 129: 129, "k" * 1024: 1024}


def ok(response):
    require(response["ResponseMetadata"]["HTTPStatusCode"] == 200, "expected HTTP 200")
    return response


def write_fixture(client):
    for name in (BUCKET, "empty-bucket"):
        ok(client.create_bucket(Bucket=name))
    put = ok(client.put_object(Bucket=BUCKET, Key=KEY, Body=DATA, ContentType="application/x-stow",
                            Metadata={"provenance": "release-044"}, ChecksumSHA256=checksum(DATA)))
    modified = ok(client.head_object(Bucket=BUCKET, Key=KEY))["ResponseMetadata"]["HTTPHeaders"]["last-modified"]
    for name, size in SIZES.items():
        ok(client.put_object(Bucket=BUCKET, Key=name, Body=b"z" * size))
    upload = client.create_multipart_upload(Bucket=BUCKET, Key="pending", ContentType="text/plain",
                                             Metadata={"stage": "before"})
    pending = dict(Bucket=BUCKET, Key="pending", UploadId=upload["UploadId"])
    part = client.upload_part(**pending, PartNumber=1, Body=b"part")
    return put["ETag"], modified, pending, part["ETag"]


def verify(client, fixture, *, pending=True):
    tag, modified, upload, part_tag = fixture
    head = ok(client.head_object(Bucket=BUCKET, Key=KEY, ChecksumMode="ENABLED"))
    require(modified and head["ResponseMetadata"]["HTTPHeaders"]["last-modified"] == modified,
            "changed Last-Modified header")
    for field, expected in {"ETag": tag, "ContentType": "application/x-stow",
                            "Metadata": {"provenance": "release-044"}, "ChecksumSHA256": checksum(DATA)}.items():
        require(expected and head[field] == expected, f"changed {field}: {head.get(field)}")
    require(get(client, KEY, IfMatch=tag)[0] == DATA, "changed payload")
    get(client, KEY, IfNoneMatch=tag, status=304)
    get(client, KEY, IfMatch='"unrelated"', status=412)
    data, reply = get(client, KEY, Range="bytes=17-58", status=206)
    require(data == DATA[17:59] and reply["ContentRange"] == f"bytes 17-58/{len(DATA)}", "bad range")
    ok(client.head_bucket(Bucket="empty-bucket"))
    listing = ok(client.list_objects_v2(Bucket=BUCKET, Prefix="nested/"))
    require(listing["KeyCount"] == 1 and [item["Key"] for item in listing["Contents"]] == [KEY], "wrong listing")
    for name, size in SIZES.items():
        require(get(client, name)[0] == b"z" * size, f"changed key length {size}")
    if pending:
        parts = client.list_parts(**upload)["Parts"]
        require(len(parts) == 1 and parts[0]["ETag"] == part_tag and parts[0]["Size"] == 4,
                "reserved part changed")


def listed_parts(client, fixture, *, completed=False):
    _, _, upload, part_tag = fixture
    page = ok(client.list_multipart_uploads(Bucket=BUCKET))
    entries = [dict(Bucket=page["Bucket"], Key=item["Key"], UploadId=item["UploadId"])
               for item in page.get("Uploads", [])]
    require(not page["IsTruncated"] and entries == ([] if completed else [upload]),
            "wrong active uploads after migration")
    if completed:
        return
    # Continue using only values rediscovered on the wire.
    pending, = entries
    parts = ok(client.list_parts(**pending))
    require(all(parts[k] == v for k, v in pending.items()) and not parts["IsTruncated"]
            and [(p["PartNumber"], p["Size"], p["ETag"]) for p in parts["Parts"]] == [(1, 4, part_tag)],
            "changed migrated upload or parts")
    return pending, [{"PartNumber": p["PartNumber"], "ETag": p["ETag"]} for p in parts["Parts"]]


def resume_migrated(candidate, target, fixture):
    with store(candidate, target) as client:
        verify(client, fixture)
        first = listed_parts(client, fixture)
        get(client, "pending", status=404)
    with store(candidate, target) as client:
        upload, parts = listed_parts(client, fixture)
        require((upload, parts) == first, "reopen changed upload")
        tag = ok(client.complete_multipart_upload(**upload, MultipartUpload={"Parts": parts}))["ETag"]
        listed_parts(client, fixture, completed=True)
        ok(client.put_object(Bucket=BUCKET, Key="after", Body=b"new write"))
    with store(candidate, target) as client:
        verify(client, fixture, pending=False)
        listed_parts(client, fixture, completed=True)
        body, response = get(client, "pending", IfMatch=tag)
        require(body == b"part" and response["Metadata"]["stage"] == "before"
                and response["ETag"] == tag and response["ContentType"] == "text/plain", "completion lost data")
        require(get(client, "after")[0] == b"new write", "post-migration write missing")
        return upload["UploadId"], parts[0]["ETag"], body


def refuse_serve(binary, directory, reason):
    run(binary, "serve", "--port", "0", "--data-dir", directory, refusal=reason, home=directory.parent)


def migrate(binary, source, target, refusal=None):
    output = run(binary, "migrate", "--from", source, "--to", target, refusal=refusal, home=source.parent)
    if refusal is None:
        require("Migrated" in output, "missing migration report")
    return output


def released_store(candidate, previous, rc4, base):
    original = base / "original"
    with store(previous, original) as client:
        fixture = write_fixture(client)
        verify(client, fixture)
    saved = snapshot(original)
    source = shutil.copytree(original, base / "copy")
    target = base / "destination"
    before = snapshot(source)
    refuse_serve(rc4, source, "missing state.json")
    refuse_serve(candidate, source, "migrate")
    migrate(candidate, source, target)
    require(snapshot(source) == before, "migration changed source")
    published = snapshot(target)
    migrate(candidate, source, target, "destination")
    refuse_serve(previous, target, "buckets")
    require(snapshot(target) == published, "retry or downgrade altered destination")
    require(resume_migrated(candidate, target, fixture) == (fixture[2]["UploadId"], fixture[3], b"part"),
            "missing migrated upload receipt")
    with store(previous, shutil.copytree(original, base / "rollback")) as client:
        verify(client, fixture)
        for key in ("after", "pending"):
            get(client, key, status=404)
    require(snapshot(original) == saved, "original store changed")


def downgrade(candidate, previous, rc4, base):
    original = base / "rc4"
    with store(rc4, original) as client:
        ok(client.create_bucket(Bucket=BUCKET))
        ok(client.put_object(Bucket=BUCKET, Key=KEY, Body=b"rc4"))
    mixed = shutil.copytree(original, base / "mixed")
    with store(previous, mixed) as client:
        get(client, KEY, status=404)
    before = snapshot(mixed)
    refuse_serve(candidate, mixed, "mixed")
    migrate(candidate, mixed, base / "bad", "mixed")
    require(snapshot(mixed) == before, "mixed store changed")
    with store(candidate, original) as client:
        require(get(client, KEY)[0] == b"rc4", "RC4 data changed")
    before = snapshot(original)
    refuse_serve(previous, original, "buckets")
    require(snapshot(original) == before, "downgrade refusal changed upgraded store")


def composite(candidate, previous, base):
    original = base / "original"
    chunks = (b"abcde" * (1 << 20), b"last")
    body = b"".join(chunks)

    def verify_tag(client, tag):
        data, reply = get(client, "composite", bucket="bucket", IfMatch=tag, ChecksumMode="ENABLED")
        require(data == body and reply["ETag"] == tag and reply["ChecksumSHA256"] == checksum(body),
                "completed multipart data or validators changed")

    with store(previous, original) as client:
        client.create_bucket(Bucket="bucket")
        upload = dict(Bucket="bucket", Key="composite")
        upload["UploadId"] = client.create_multipart_upload(**upload, ChecksumAlgorithm="SHA256")["UploadId"]
        parts = []
        for number, chunk in enumerate(chunks, 1):
            part = client.upload_part(**upload, PartNumber=number, Body=chunk)
            parts.append({"PartNumber": number, "ETag": part["ETag"]})
        tag = client.complete_multipart_upload(**upload, MultipartUpload={"Parts": parts})["ETag"]
        require(tag.endswith('-2"'), "expected a two-part validator")
        verify_tag(client, tag)
    before = snapshot(original)
    for name, expected in (("original-tag", tag), ("unverifiable", '"' + "0" * 32 + '-2"')):
        source = shutil.copytree(original, base / name)
        record = source / "buckets/bucket/objects" / b"composite".hex()
        if expected != tag:
            raw = record.read_bytes()
            require(tag.encode() in raw, "missing composite validator fixture")
            record.write_bytes(raw.replace(tag.encode(), expected.encode(), 1))
        target = base / (name + "-new")
        output = migrate(candidate, source, target)
        require("Preserved 1 composite ETag" in output and "verify these objects" in output,
                "missing unverifiable ETag notice")
        with store(candidate, target) as client:
            verify_tag(client, expected)
        damaged = bytearray(record.read_bytes())
        damaged[-1] ^= 1
        record.write_bytes(damaged)
        migrate(candidate, source, base / (name + "-corrupt"), "checksum")
    require(snapshot(original) == before, "composite fixture changed")


def seed(previous, source):
    with store(previous, source) as client:
        client.create_bucket(Bucket="bucket")
        client.put_object(Bucket="bucket", Key="key", Body=b"data", ChecksumSHA256=checksum(b"data"))
        upload = client.create_multipart_upload(Bucket="bucket", Key="pending", ContentType="text/plain",
                                                 ChecksumAlgorithm="SHA256")
        client.upload_part(Bucket="bucket", Key="pending", UploadId=upload["UploadId"],
                           PartNumber=3, Body=b"part")
        return upload["UploadId"]
