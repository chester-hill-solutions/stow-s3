"""Signed key paths and COPY headers from conformance/encoding_test.go."""

from multipart import refused
from stores import get, ok, require


def encoding(client):
    bucket = "encoding-check"
    ok(client.create_bucket(Bucket=bucket))

    def absent(key):
        with refused("NoSuchKey", 404):
            get(client, key, bucket=bucket)

    keys = ("a b.txt", "100%.txt", "a+b.txt", "café.txt", "dir name/with space.txt", "already%20encoded.txt")
    for key in keys:
        body = ("body for " + key).encode()
        tag = ok(client.put_object(Bucket=bucket, Key=key, Body=body))["ETag"]
        actual, response = get(client, key, bucket=bucket)
        head = ok(client.head_object(Bucket=bucket, Key=key))
        require(actual == body and tag and head["ETag"] == response["ETag"] == tag, f"changed {key!r}")
        yield key

    require(get(client, keys[0], bucket=bucket)[0] == b"body for a b.txt", "plus overwrote space")
    for alias in ("already encoded.txt", "a%2Bb.txt", "100%25.txt"):
        absent(alias)
    yield "aliases"

    source = "copy me/café + 100%.txt"
    body = b"copy me body"
    tag = ok(client.put_object(Bucket=bucket, Key=source, Body=body))["ETag"]
    # Botocore escapes the key itself. Go PathEscape leaves a literal plus in
    # this header; exercise that spelling as well, before the SDK signs it.
    sent = []

    def literal_plus(request, **kwargs):
        header = "x-amz-copy-source"
        require(request.headers[header] == bucket + "/copy%20me/caf%C3%A9%20%2B%20100%25.txt",
                "unexpected SDK COPY encoding")
        request.headers.replace_header(header, request.headers[header].replace("%2B", "+"))

    def observe(request, **kwargs):
        require(b"x-amz-copy-source" in request.headers["Authorization"], "unsigned COPY source")
        sent.append(request.headers["x-amz-copy-source"])

    client.meta.events.register("before-send.s3.CopyObject", observe)

    def copy(key, match):
        return ok(client.copy_object(Bucket=bucket, Key=key, CopySource=dict(Bucket=bucket, Key=source),
                                     CopySourceIfMatch=match))["CopyObjectResult"]["ETag"]

    for key in ("sdk-copy", "copied/destination.txt"):
        if key == "copied/destination.txt":
            client.meta.events.register("before-sign.s3.CopyObject", literal_plus)
        copied = copy(key, tag)
        data, reply = get(client, key, bucket=bucket)
        require(data == body and copied == reply["ETag"] == tag, "encoded COPY changed object")
        yield key
    with refused("PreconditionFailed", 412):
        copy("refused", '"not-the-source"')
    absent("refused")
    absent(source.replace("+", " "))
    literal = (bucket + "/copy%20me/caf%C3%A9%20+%20100%25.txt").encode()
    require(sent == [literal.replace(b"+", b"%2B"), literal, literal], "missing or altered signed COPY")
    yield "conditional-refusal"
