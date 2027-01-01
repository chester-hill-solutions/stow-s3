"""Executable signed selective-cache recipe and disposable negative controls."""
import tempfile
from hashlib import sha256
from pathlib import Path

from botocore.exceptions import BotoCoreError, ClientError

from concurrency import loopback_proxy
from native_process import server
from offline import BODIES, masked
from readback import local_pair, pair_server
from selected_publication import BUCKET, destination
from stores import checksum, get, require, s3_client


def verify(client, key, expected):
    """Read the whole representation. A local save takes precedence over the cache."""
    try:
        body, reply = get(client, key, bucket=BUCKET, ChecksumMode="ENABLED")
    except ClientError as error:
        return f"HTTP {error.response['ResponseMetadata']['HTTPStatusCode']}"
    except BotoCoreError:
        return "unverified"
    if "x-stow-revision" in reply["ResponseMetadata"]["HTTPHeaders"]:
        return "local save"
    if (body != expected or len(body) != reply["ContentLength"]
            or sha256(body).digest() != sha256(expected).digest()
            or reply["ContentType"] != "application/octet-stream"
            or reply["Metadata"] != {"fixture": key}
            or reply.get("ChecksumSHA256") != checksum(expected)):
        return "mismatch"
    return "verified"


def binding(pair, root):
    return destination(pair), (root / "data").resolve(), (root / "cache").resolve()


def reopen(binary, pair, root, trusted, capacity, *flags):
    # The application controls the launch. GET alone cannot check this binding.
    if binding(pair, root) != trusted:
        return {key: "wrong destination or store" for key in BODIES}
    options = ("--offline", f"--cache-max-objects={capacity}", *flags)
    with pair_server(binary, pair, root, flags=options) as (ready, _), s3_client(ready) as client:
        return {key: verify(client, key, body) for key, body in BODIES.items()}


def controls(binary, pair, root, trusted, capacity, calls):
    offline = ("--offline", f"--cache-max-objects={capacity}")
    changed = dict(pair, access_key="other-account")
    refused = {key: "wrong destination or store" for key in BODIES}
    require(reopen(binary, changed, root, trusted, capacity) == refused, "changed route accepted")
    require(reopen(binary, pair, root / "other", trusted, capacity) == refused, "wrong store accepted")
    with pair_server(binary, pair, root, flags=offline) as (ready, _):
        with s3_client(dict(ready, secret_key="invalid")) as denied:
            get(denied, "legend.bin", bucket=BUCKET, status=403)
        with s3_client(ready) as client:
            get(client, "legend.bin", bucket="other", status=404)
            require(verify(client, "legend.bin", b"wrong!") == "mismatch", "trusted bytes ignored")
    if capacity == 1:
        # Deliberately refused write, outside the preparation and verification phases.
        require(not calls, "offline grant check contacted origin")
        with pair_server(binary, pair, root, flags=("--allow-live-writes",)) as (ready, _), \
                s3_client(ready) as client:
            try:
                client.delete_object(Bucket=BUCKET, Key="legend.bin")
            except ClientError as error:
                require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 500, "wrong delete failure")
            else:
                raise AssertionError("origin accepted the delete")
        require(calls == [("DELETE", "/bucket/legend.bin")], "unexpected delete traffic")
        calls.clear()
        journal = root / "cache/outbox.json"
        before = journal.read_bytes()
        require(reopen(binary, pair, root, trusted, 1)["legend.bin"] == "HTTP 404", "delete resurrected")
        with pair_server(binary, pair, root, flags=offline) as (ready, _), s3_client(ready) as client:
            masked(client, "legend.bin")
        require(journal.read_bytes() == before, "verification changed pending delivery")
        return

    with pair_server(binary, pair, root, flags=offline) as (ready, _), s3_client(ready) as client:
        path = root / "cache/bodies" / sha256(b"bucket|map.bin").hexdigest()
        original = path.rename(root / "original")
        try:
            path.write_bytes(b"x" * len(BODIES["map.bin"]))
            require(verify(client, "map.bin", BODIES["map.bin"]) == "HTTP 500", "damage accepted")
        finally:
            original.replace(path)
    expired = reopen(binary, pair, root, trusted, 2, "--cache-ttl=1ns")
    require(expired == {key: "HTTP 404" for key in BODIES}, f"expired: {expired}")
    print("PASS expired", expired)


def override(binary, pair, root, calls):
    root.mkdir()
    trusted = binding(pair, root)
    flags = ("--cache-max-objects=1",)
    with local_pair(binary, pair, root, flags=flags) as client:
        require(verify(client, "map.bin", BODIES["map.bin"]) == "verified", "initial map")
    with pair_server(binary, pair, root, flags=(*flags, "--offline")) as (ready, _), s3_client(ready) as client:
        saved = client.put_object(Bucket=BUCKET, Key="map.bin", Body=b"private edit")
        revision = saved["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"]
    with pair_server(binary, pair, root, flags=flags) as (ready, _), s3_client(ready) as client:
        require(verify(client, "map.bin", BODIES["map.bin"]) == "local save", "edit hidden")
        require(verify(client, "legend.bin", BODIES["legend.bin"]) == "verified", "pressure fill")
    require(calls == [("GET", "/bucket/map.bin"), ("GET", "/bucket/legend.bin")], "edit reached origin")
    calls.clear()
    result = reopen(binary, pair, root, trusted, 1)
    require(result == {"map.bin": "local save", "legend.bin": "verified"}, "local save lost")
    with pair_server(binary, pair, root, flags=(*flags, "--offline")) as (ready, _), s3_client(ready) as client:
        body, meta = get(client, "map.bin", bucket=BUCKET)
        require(body == b"private edit" and meta["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"] == revision,
                "changed local revision")
    require(not calls, "offline edit check contacted origin")
    print("PASS local override", result)


def check_selective_cache(binary, root, *, faults=True):
    calls = []
    expected = [("GET", f"/{BUCKET}/{key}") for key in BODIES]

    def permit(method, path, headers):
        calls.append((method, path))
        return (method, path) in expected and headers.get("Authorization", "").startswith("AWS4-HMAC-SHA256 ")

    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as upstream, \
            loopback_proxy(origin["endpoint"], permit, refusal=503) as (url, _, _):
        upstream.create_bucket(Bucket=BUCKET)
        for key, body in {**BODIES, "notes.bin": b"never fetch"}.items():
            upstream.put_object(Bucket=BUCKET, Key=key, Body=body,
                                ContentType="application/octet-stream", Metadata={"fixture": key},
                                ChecksumSHA256=checksum(body))
        pair = dict(origin, endpoint=url)
        for capacity in (2, 1):
            folder = root / str(capacity)
            folder.mkdir()
            trusted = binding(pair, folder)
            flags = (f"--cache-max-objects={capacity}",)
            with local_pair(binary, pair, folder, flags=flags) as client:
                if faults:
                    client.create_bucket(Bucket="other")
                for key, body in BODIES.items():
                    require(verify(client, key, body) == "verified", f"prepare {key}")
            require(calls == expected, f"unexpected preparation traffic: {calls}")
            print("PASS prepare", capacity, calls)
            calls.clear()
            result = reopen(binary, pair, folder, trusted, capacity)
            require(result == {"map.bin": "verified" if capacity == 2 else "HTTP 404",
                               "legend.bin": "verified"}, f"offline: {result}")
            require(not calls, "offline verification contacted origin")
            print("PASS offline", capacity, result)
            if faults:
                controls(binary, pair, folder, trusted, capacity, calls)
            require(not calls, "offline controls contacted origin")
        if faults:
            override(binary, pair, root / "override", calls)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        check_selective_cache(Path("bin/stow-s3").resolve(), Path(directory), faults=False)
