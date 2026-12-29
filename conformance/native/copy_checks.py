"""Race two COPYs with replacement, and check conditional publication."""

from concurrent.futures import ThreadPoolExecutor
from threading import Barrier

from multipart import refused
from stores import get, ok, require


def copy_checks(client):
    bucket = "copy-check"
    ok(client.create_bucket(Bucket=bucket))
    versions = {"one": (b"a" * 4096, "text/plain"), "two": (b"b" * 8192, "application/json")}
    tags = {}

    def put(name):
        body, kind = versions[name]
        tag = ok(client.put_object(Bucket=bucket, Key="source", Body=body, ContentType=kind,
                                   Metadata={"generation": name}))["ETag"]
        require(tag and tags.setdefault(name, tag) == tag, "unstable source ETag")

    def copy(key, **conditions):
        reply = ok(client.copy_object(Bucket=bucket, Key=key, CopySource=f"{bucket}/source", **conditions))
        return reply["CopyObjectResult"]["ETag"]

    def verify(key, tag):
        head = ok(client.head_object(Bucket=bucket, Key=key))
        data, fetched = get(client, key, bucket=bucket)
        name = head["Metadata"]["generation"]
        body, kind = versions[name]
        require(data == body and tag == tags[name], f"{key}: bytes or COPY ETag differ from {name}")
        for meta in (head, fetched):
            require(meta["Metadata"] == {"generation": name} and meta["ContentType"] == kind
                    and meta["ContentLength"] == len(body) and meta["ETag"] == tag, f"{key}: mixed version")

    def reject(key, code, status, **conditions):
        with refused(code, status):
            copy(key, **conditions)
        with refused("NoSuchKey", 404):
            get(client, key, bucket=bucket)

    put("one")
    put("two")
    require(tags["one"] != tags["two"], "indistinguishable versions")
    reject("stale", "PreconditionFailed", 412, CopySourceIfMatch=tags["one"])
    reject("matched", "PreconditionFailed", 412, CopySourceIfNoneMatch=tags["two"])
    current = copy("current", CopySourceIfMatch=tags["two"])
    require(current == tags["two"], "wrong conditional copy")
    verify("current", current)
    yield "conditional"

    with ThreadPoolExecutor(3) as pool:
        for attempt in range(10):
            put("one")
            start = Barrier(3, timeout=10)

            def race(fn, arg):
                start.wait()
                return fn(arg)

            # Fresh destinations prevent stale bytes from passing a later round.
            copies = {key: pool.submit(race, copy, key) for key in (f"a-{attempt}", f"b-{attempt}")}
            pool.submit(race, put, "two").result()
            verify("source", tags["two"])
            for key, result in copies.items():
                verify(key, result.result())
                yield key

    verify("source", copy("source"))
    yield "self"
    client.delete_object(Bucket=bucket, Key="source")
    reject("deleted", "NoSuchKey", 404)
    yield "deleted"
