# blood-s3

A conventional Blood S3 client library candidate, shaped like an AWS SDK /
boto3 / MinIO client, intended to be lifted into Blood as `pkg/s3`, a sibling
of `pkg/http`.

**Status: staged candidate, not wired into Stow yet.** `blood/app` still uses
its existing `sigv4.blood`, `upstream_signing.blood`, `s3_route.blood`,
`s3_request.blood`, `s3_xml.blood` and `s3_response.blood` files, and
`blood/core` still owns `checksum.blood`/`conditions.blood`. This package
extracts the protocol/auth logic behind a client surface, with no Stow storage
engine, workspace, run-through/outbox, admin, publication, policy or product
state. The duplication is deliberate until the follow-up wiring below is done;
do not silently diverge the two copies. It depends only on Blood `std` and
`pkg/http` (tag `v0.0.26`).

## Client API

```blood
let config = s3.Config.new("http://127.0.0.1:9000", s3.Credentials.new("key", "secret"))
config.r#region = "us-east-1"          // `r#region` is Blood's raw identifier for the keyword
config.addressing = .Path              // or .VirtualHost
let client = s3.Client.new(config)

client.create_bucket("bucket")?
let put = s3.PutObjectOptions {
    content_type: "text/plain",
    metadata: [s3.MetadataEntry { key: "owner", value: "ada" }],
    checksum_algorithm: "CRC32",
}
client.put_object("bucket", "dir/report.txt", std.bytes.of_str("hello"), put)?
let got = client.get_object("bucket", "dir/report.txt")?
let url = client.presign_get("bucket", "dir/report.txt", 300u64)?
```

Operations are receiver methods on `s3.Client` (for example
`client.put_object(...)`, matching `http.Client.get(...)` and AWS SDK/boto3 style),
return `Result<T, s3.S3Error>` and need `http.Client` and `std.sys.Clock`; presign
helpers need only `std.sys.Clock`. Provide
`http.Client.Host` (or `http.ClientFetch`/`http.Client.Stub` in tests) and a
Clock in the calling program.

### Configuration and errors

| Type | Fields / meaning |
|---|---|
| `Credentials` | `access_key`, `secret_key`, `session_token` (optional). |
| `Config` | `endpoint`, `r#region` (default `us-east-1`), `credentials`, `addressing` (`.Path` default, `.VirtualHost`), `max_response_bytes` (default 8 MiB). |
| `Client` | Created with `Client.new(config)`; `Client.config(client)` returns the config. |
| `ObjectPath` | `bucket`, `key` for `copy_object` source/destination. |
| `S3Error` | `status: u16`, `code: str`, `message: str`, `resource: str`. Non-2xx responses parse S3 XML `<Error>`; transport failures use `status: 0`, `code: "ClientError"`; client-side validation uses `status: 0`, `code: "InvalidConfig"` or `"InvalidArgument"`. Headerless HEAD 404s map to `NoSuchBucket`/`NoSuchKey`. |

`S3Error.is_not_found(error)` checks status 404.

### Operations and result types

| Operation | Options / result |
|---|---|
| `client.list_buckets()` | `ListBucketsResult` (`buckets: Vec<Bucket>`, owner). |
| `client.create_bucket`, `client.head_bucket`, `client.delete_bucket` | `Result<(), S3Error>`; `head_bucket` maps 404 to `NoSuchBucket`. |
| `client.list_objects_v2(bucket, options)` | `ListObjectsV2Options` (`prefix`, `delimiter`, `continuation_token`, `start_after`, `max_keys: Option<u64>`); `max_keys: .Some(0)` sends explicit `max-keys=0`. Returns `ListObjectsV2Result` with `contents: Vec<ListedObject>`, `common_prefixes`, tokens, `is_truncated`, `key_count`. |
| `client.put_object(bucket, key, body, options)` | `PutObjectOptions` (`content_type`, `metadata`, `if_match`, `if_none_match`, `checksum_algorithm`, `checksum_value`, `content_md5`). Returns `PutObjectResult { etag, checksum_algorithm, checksum_value }`. A declared algorithm with no value is computed locally. |
| `client.get_object(bucket, key, options)` | `GetObjectOptions` (`range`, conditions, `checksum_mode`). Returns `GetObjectResult` with body bytes, headers, metadata and response checksum. |
| `client.head_object(bucket, key, options)` | `HeadObjectOptions` (range, conditions, checksum mode); returns `HeadObjectResult`; maps 404 to `NoSuchKey`. |
| `client.delete_object(bucket, key)` | `Result<(), S3Error>`. |
| `client.delete_objects(bucket, keys, options)` | `DeleteObjectsOptions` (`quiet`, `content_md5`); serializes the Delete XML and sends `?delete=`. Returns `DeleteObjectsResult`. |
| `client.copy_object(source: ObjectPath, destination: ObjectPath, options)` | `CopyObjectOptions` (`replace_metadata`, `content_type`, `metadata`, source conditions); encodes `x-amz-copy-source` and returns `CopyObjectResult`. Metadata fields imply `REPLACE`. |
| `client.create_multipart_upload(bucket, key, options)` | `CreateMultipartUploadOptions` (content type, metadata, checksum declaration); returns `CreateMultipartUploadResult { bucket, key, upload_id }`. Sends `?uploads=`. |
| `client.upload_part(bucket, key, upload_id, part_number, body, options)` | `UploadPartOptions` (checksum, content MD5); part number 1..10000; returns `UploadPartResult`. |
| `client.complete_multipart_upload(bucket, key, upload_id, parts, options)` | `parts: Vec<CompletedPart>` and `CompleteMultipartUploadOptions` (checksum headers); serializes CompleteMultipartUpload XML; returns `CompleteMultipartUploadResult`. |
| `client.abort_multipart_upload(bucket, key, upload_id)` | `Result<(), S3Error>`. |
| `client.list_parts(bucket, key, upload_id, options)` | `ListPartsOptions` (`part_number_marker`, `max_parts`); returns `ListPartsResult`. |
| `client.list_multipart_uploads(bucket, options)` | `ListMultipartUploadsOptions` (prefix, delimiter, markers, `max_uploads`); returns `ListMultipartUploadsResult`. Sends `?uploads=`. |
| `client.presign_get`, `client.presign_put`, `client.presign_head` | `(bucket, key, expires_seconds = 900)`; returns `Result<str, S3Error>`, validating config, bucket/key and 1..604800 seconds. |

## Internal implementation

The following stay internal (private to the package, exercised by focused
tests) behind the client API:

- SigV4 header verification, canonicalization and presigning parsing/refusal
  (streaming payload refusal, unsigned `x-amz-*` refusal, skew/expiry/scope
  checks).
- Client SigV4 signing (canonical path/query/headers, session token, empty
  subresource markers such as `delete=`/`uploads=`) and presigned URL
  generation (host + optional headers + `UNSIGNED-PAYLOAD`).
- S3 routing/selector validation, copy/metadata/checksum/condition parsing,
  Content-MD5 handling, range parsing, mutation XML parsing, and strict
  response XML parsing/building.
- Checksum algorithms (CRC32, CRC32C, CRC64NVME, SHA1, SHA256), ETag/date
  conditions and error/status mapping.

Preserved limits/behaviour: no storage engine or server framework; no public
`Store` trait; response bodies are buffered up to `Config.max_response_bytes`;
request bodies are caller-owned `Vec<u8>`; no automatic retries, redirects,
streaming, AWS temporary-credential validation beyond sending the session
token, or multipart auto-abort; no object versioning, tagging, ACLs, lifecycle,
replication, notifications, object lock/retention, S3 Select or KMS. These can
be added by callers or future work without changing the client surface.

## Tests

```sh
BLOOD="$HOME/.blood/toolchains/v0.0.26/blood"
cd packages/blood-s3
BLOOD_OFFLINE=1 "$BLOOD" check
BLOOD_OFFLINE=1 "$BLOOD" lint # 0 findings
BLOOD_OFFLINE=1 "$BLOOD" test
BLOOD_OFFLINE=1 "$BLOOD" pkg fetch --offline
```

40 focused Blood tests cover the client operations against an in-process HTTP
stub fixture (signed request headers/URLs, XML parsing, typed errors, explicit
zero limits, empty subresource markers, checksum/copy/multipart encoding) and
portable signed protocol conformance vectors (fixed HMAC signing/presign
vectors, presigned path/virtual-host/time-skew cases, strict selectors,
unsupported markers/headers, conditional rules, range rules, XML edges,
versioned batch refusal, checksum errors). The package lock pins the same
Blood 0.0.26 HTTP graph as Stow's workspace.

Real client/server interop against a built Stow binary (run `make blood-pkg-fetch`
before `make build`):

```sh
packages/blood-s3/interop_stow.sh
```

The script starts `bin/stow-s3 --memory --port 0`, reads the ready line and
runs a temporary client program covering buckets, object CRUD, metadata,
checksum, listing, copy, multipart, delete_objects, presigned GET and typed
404s. It leaves no server or temporary workspace behind.

## What stays Stow-specific

`blood/app` keeps publication/revision request handling, `PutPayload`
retained-digest ownership, `ObjectMeta`/`StoreState`, run-through/outbox/cache,
admin/CORS, quota/limits, filesystem persistence, workspace commands, Stow's
`StoreError` code mapping and server routing/layers. None of these are part of
the client package.

## Upstream packaging: lift into Blood `pkg/s3`

1. Copy the `.blood` files and this README into Blood's `pkg/s3/` (keep
   `*_tests.blood` siblings). Do not copy Stow's `package.lock`,
   `interop_stow.sh`, or `interop_stow.blood.in`.
2. In the upstream `pkg/s3/package.blood`, remove `toolchain` and the
   `.Git` `source` on `http`; declare
   `Dep { name: "http", caps: [.Clock, .Fs, .Net, .Process, .Random, .Scheduler] }`
   matching Blood's internal package manifests and place required grants in
   Blood's workspace or package manifest per Blood's packaging rules. The
   package's own caps mirror `pkg/http`'s declared caps because Blood requires
   a package ceiling to cover its dependency graph; the library itself uses
   `std.sys.Clock` and the caller-provided `http.Client` only.
3. Add `s3` to Blood's `pkg/README.md` Networking list and run Blood's own
   formatting, `blood check`, `blood lint`, `blood test` and package lock
   checks for the target toolchain.

## Follow-up wiring plan for Stow (not done)

Blocked deliberately: Stow's app code shares namespace `stow_blood` and core
types (`StoreError`, `CopyOptions`, `MetaPair`, `ObjectMeta`, `PutPayload`,
`S3Request` publish fields) across files. Switching it now touches most
request/response paths and the pinned staging helper; staging this package
avoids a risky partially-migrated server.

Recommended follow-up:

1. Move/copy this package to a local member (for example `blood/s3`) and add
   it to `blood/workspace.blood` and `blood/app/package.blood`; update the
   exact `workspace`/`app`/`lock` pins in `scripts/http507.py` and
   `docs/development/blood-http507.md` in the same change.
2. Replace `blood/app/sigv4.blood` with `s3.verify_request` (internal) and map
   `s3.Error`/`VerifyCredentials` to Stow's existing shapes; replace
   `blood/app/upstream_signing.blood` with internal signing helpers or map
   `UpstreamConfig` to `SigningConfig`. Delete the old files after tests pass.
3. Replace protocol parts of `blood/app/s3_route.blood` and
   `blood/app/s3_request.blood` with internal `route`/`selectors`/
   `decode_authenticated` plus Stow's `decode_publish_request` extension.
   Keep a thin `S3Request` adapter for `PutPayload` and publication fields.
4. Replace `blood/app/s3_xml.blood` with internal mutation XML parsing and
   response/error helpers with `error_to_response`; map Stow's
   `ObjectMeta`/`ListResult`/`UploadEntry` to the generic response builders.
5. Decide the checksum/conditions ownership: `stow_core` must stay HTTP-free
   for `cabi`/`wasm` builds, so `stow_core` cannot depend on this package while
   it depends on `pkg/http`. Either keep the pure functions in `stow_core` with
   explicit parity tests against `s3`, or split a std-only `pkg/s3` core
   subpackage (requires a Blood packaging decision) that both `stow_core` and
   `pkg/s3` depend on. Do not leave two unguarded copies.
6. Optionally let Stow's upstream/outbox client call the public `s3.Client`
   directly instead of Stow's private `upstream_*` wrappers where product
   policy and error mapping allow.
