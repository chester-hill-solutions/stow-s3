"""Compare an ordinary native save with independently observed delivery."""

from botocore.exceptions import ClientError

from checkpoints import snapshot
from concurrency import loopback_proxy
from native_process import server
from readback import admin, local_pair, stored_meta
from reconnect import A, B, C, KEY, TARGET, fields, read_version, version
from stores import require, s3_client


def refuse_local(client, validator):
    try:
        client.put_object(**TARGET, **fields(B, "B"), IfMatch=validator)
    except ClientError as error:
        require(error.response["ResponseMetadata"]["HTTPStatusCode"] == 412
                and error.response["Error"]["Code"] == "PreconditionFailed", str(error))
    else:
        raise AssertionError("unmatched local validator accepted")


def check_unpublished(client, root, before):
    view = admin(client)
    require(not view["outbox_prepared"] and not view["outbox_entries"], "unexpected mirror work")
    require(snapshot(root / "data") == before, "remote-only PUT changed the working store")


def check_publication(binary, root):
    """Use only ordinary signed calls; the fixture independently checks both stores."""
    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    calls = []

    def permit(method, path, headers):
        calls.append((method, path, headers.get_all("If-Match"), headers.get_all("If-None-Match")))
        return method in ("GET", "HEAD") or calls[-1] == ("PUT", "/bucket/" + KEY, [e_a], None)

    with server(binary, args) as (origin, _), s3_client(origin) as remote, \
            loopback_proxy(origin["endpoint"], permit) as (endpoint, _, _):
        pair = dict(origin, endpoint=endpoint)
        remote.create_bucket(Bucket="bucket")
        e_a = remote.put_object(**TARGET, **fields(A, "A"))["ETag"]
        with local_pair(binary, pair, root) as client:
            before = snapshot(root / "data")
            _, meta = read_version(client, A, "A")
            cached = meta["ETag"]
            require(cached == e_a, "wrong remote-only read or validator")
        require(calls == [("GET", "/bucket/" + KEY, None, None)], str(calls))
        calls.clear()
        with local_pair(binary, pair, root, mirror=True) as client:
            check_unpublished(client, root, before)
            refuse_local(client, cached)
            check_unpublished(client, root, before)
        version(remote, A, "A")
        with local_pair(binary, pair, root, mirror=True, flags=("--offline",)) as client:
            check_unpublished(client, root, before)
            _, meta = read_version(client, A, "A")
            require(meta["ETag"] == cached, "lost cached bytes or validator on reopen")
            require(not calls, f"remote-only refusal contacted origin: {calls}")
            print(f"PASS remote-only If-Match {cached}=412 working=unchanged outstanding=0 calls=0 cache=reopened")
            saved = client.put_object(**TARGET, **fields(B, "B"))
            require(saved["ResponseMetadata"]["HTTPStatusCode"] == 200, "offline save failed")
            e_b = saved["ETag"]
            require(e_a != e_b, "this control needs different local and origin validators")
        # Private IDs are test evidence; an ordinary caller only has the ETag.
        original = stored_meta(root, KEY)["version_id"]
        for _ in range(2):
            with local_pair(binary, pair, root, mirror=True) as client:
                digest = version(client, B, "B")
        version(remote, A, "A")
        require(not calls, f"offline save or reconnect contacted origin: {calls}")

        with local_pair(binary, pair, root, mirror=True) as client:
            refuse_local(client, e_a)
            require(not calls, "a local precondition failure reached the origin")
            version(client, B, "B")
            reply = client.put_object(**TARGET, **fields(B, "B"), IfMatch=e_b)
            require(reply["ResponseMetadata"]["HTTPStatusCode"] == 200 and reply["ETag"] == e_b,
                    "fresh guarded save failed")
        fresh = stored_meta(root, KEY)["version_id"]
        require(fresh != original, "fresh PUT did not create a new revision")
        require(version(remote, B, "B") == digest, "independent remote read differs")

        # A later local C must survive an attempt to save the earlier B again.
        with local_pair(binary, pair, root, mirror=True, flags=("--offline",)) as client:
            client.put_object(**TARGET, **fields(C, "C"))
        with local_pair(binary, pair, root, mirror=True) as client:
            refuse_local(client, e_b)
            local = version(client, C, "C")
        version(remote, B, "B")
        require(calls == [("PUT", "/bucket/" + KEY, [e_a], None)], str(calls))
        print(f"PASS offline B={original} reopens=2 sends=0; local If-Match {e_a}=412 {e_b}=200 "
              f"fresh={fresh} upstream={calls}; stale B after C=412 local={local} remote={digest}")
