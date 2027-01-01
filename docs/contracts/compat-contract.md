# S3 HTTP API

Stow supports the native S3 operations and limits listed below.
Unlisted behavior is unsupported unless marked provider-tolerant, such as SDK headers that Stow ignores.

**Scope:** local S3-compatible storage served by the standalone Blood application, with TypeScript and Python clients.

**Non-goals (v1):** Versioning, Object Lock, ACLs, bucket policies, IAM, KMS/SSE, lifecycle rules, replication, notifications, S3 Select, batch operations.

## 0. SDK compatibility profile

<!-- repo-only:start -->
This section is normative for the 0.2.0 remediation release and is linked by `docs/adr/0002-sdk-compatibility-and-mirror-writes.md`. It amends the original v1 contract where the two differ.
<!-- repo-only:end -->

### 0.1 Compatibility profile

The original profile covered AWS SDK v3 (Node) and AWS SDK for Go v2.
The shared cases retain expectations from both SDKs. The current runner
uses the pinned Node SDK. It cannot establish current Go client parity.
Stow ignores benign unknown headers and rejects unsupported semantic markers
before dispatch. Undocumented Amazon service restrictions remain outside the contract.

<!-- repo-only:start -->
Raw HTTP tests cover authentication, routing, safety, malformed input, and protocol edges. Every shared case must run against both binaries and both storage backends.
<!-- repo-only:end -->

### 0.2 Naming and path decoding

Bucket names use 3–63 characters from `[a-z0-9._-]`. This local extension permits leading/trailing hyphens and underscores but never path separators, control characters, or traversal syntax. S3 reserved-name and IP-address rules remain rejected. Object keys are opaque strings; `.` and `..` are valid content and are encoded reversibly by persistent storage. HTTP paths are decoded exactly once.

### 0.3 Authentication compatibility

Header authentication may use the SDK-compatible `Date` header when `X-Amz-Date` is absent, provided the selected date header is in `SignedHeaders` and the signature validates. Presigned URLs still require `X-Amz-Date`. Presigned methods are GET, PUT, and HEAD; `X-Amz-Expires` must be in `1..604800`.

The canonical query is ordered by the encoded parameter names, with the encoded
values ordered within a name. A name that needs encoding can therefore come
first, and a query signed that way is the one the verifier accepts.

Every supplied `x-amz-*` header must appear in `SignedHeaders`, including copy
source, source conditions, user metadata and checksum headers. Adding an unsigned
copy-source header to a presigned PUT cannot change the authenticated operation.

A signed header may carry more than one value, and the signature covers all of
them. Each value is normalized on its own and the values are joined with a comma,
as the AWS SDK signs them. A request whose signed-header values changed after it
was signed is refused, whether a value was added, changed or removed.

Stow validates authentication material without rewriting it.
Noncanonical `SignedHeaders`, repeated or unknown `Authorization` components, and duplicate or differently spelled authentication query parameters return `403`.
Sections 4.1 and 4.2 define the accepted grammar.

<!-- repo-only:start -->
The shared corpus must cover missing/malformed auth, both date forms, wrong secret, skew, expired presigns, 604800, 604801, unsupported methods, and anonymous requests.
<!-- repo-only:end -->

### 0.4 Policies and propagation

The policies are `readThroughCache` and `mirrorWrites`. `local` is a mode.
Both policies require separate live-write consent for upstream propagation.
`mirrorWrites` emits a startup warning. The legacy `proxy` policy returns a migration error.

Local mutations commit before propagation.
A durable per-key outbox records an immutable local version and upstream baseline.
It retries transient failures with bounded backoff and retains deterministic failures for inspection.
Filesystem workers coordinate through expiring claims.

Before retrying an attempted put, recovery checks its upstream ETag, content type, user metadata and requested checksum.
A match acknowledges the write without another mutation.
An attempted delete is acknowledged when the upstream object is absent.
Recovery may need another conditional attempt if it cannot confirm the result.

Outbox files have schema versions. Newer schemas fail at open; unversioned files migrate.
Retry and discard routes always require the admin token, including on loopback.

<!-- repo-only:start -->
**Post-RC6 native recovery (M38).** On the transition branch this rule
takes precedence over the general retry and concurrent-write descriptions
below. A retry may reconcile an attempted write only against its recorded
destination. Do not send, rebase or acknowledge from a changed target.
An unresolved replacement or deletion protected only by a content ETag
requires review before another mutation. Reconciliation reads may retry;
a create-only retry must retain its original `If-None-Match: *`.
A matching state cannot identify the writer. A content ETag can survive
a competing metadata edit, including before the first send.

A legacy journal with work or upstream observations requires explicit
offline binding to the operator-verified original destination. Normal
open and consent cannot supply the missing identity. See the
[compatibility decision](../development/storage-foundation-plan.md#m38-keep-retries-on-the-original-destination).

**Opt-in native publication (M39).** A signed application request may
select a committed local generation for creation at the same bucket and
key on one configured destination. Replacing an existing upstream object
is unsupported. This extension requires a filesystem store, a trusted
destination mapping and independently authorized access. Use a distinct
signed POST selector. A malformed or mixed selector must fail before
ordinary mutation dispatch. No implicit selection, presigned POST,
workspace or administrative equivalent is part of this profile.

Selection must durably reserve the current generation, contents, metadata,
operation ID, original destination and verified absence condition before
returning success. A later local-only edit cannot change the capture.
Only explicit send may publish it. Recheck scope, destination, authorization,
expiry and live-write consent. Every PUT requires `If-None-Match: *`.
A bare 404 cannot establish an absent key. A failed condition cannot
authorize replacement. Unrelated ordinary outbox work remains independent.

Status and retained-copy reads must never dispatch. Cancellation prevents
future sends; after dispatch, the previous effect may remain unknown.
Report an observed match separately from a successful acknowledgement.
Reuse of a retained operation ID for different input must conflict. Missing
evidence cannot prove the operation had no effect. See the
[limits and migration decision](../development/storage-foundation-plan.md#m39-publish-one-selected-offline-revision).

**Revision status (M40).** A signed application POST with
`stow-revision=status` names the bucket, key and local generation.
The revision alone checks the working store. Supplying both the M39
operation ID and destination digest also checks that publication. Refuse
partial or contradictory identities. Authorize each inquiry before
disclosing evidence. Never contact the origin, start recovery, change
the journal or extend retention to answer it.

- `confirmed` requires a current committed generation or a valid retained
  receipt for the named operation and revision. Otherwise commit is `unknown`.
- `working` and `retained` identify a verified source of the complete
  revision. `unavailable` applies only to the sources requested. Report
  `unknown` when verification exceeds the supported bound.
- Only evidence for that publication can establish `acknowledged`, `matched`
  or `not_attempted`. A lost upstream reply leaves delivery `unknown` until
  resolved. A revision-only check always reports `unknown` for delivery.

See the [status examples](../development/storage-foundation-plan.md#m40-check-one-revision-from-the-application).

**Selective caching (M41).** Applications can request exact keys on a
native filesystem run-through listener without listing the bucket.
The host must keep the data and cache pair tied to the intended
destination, enforce access and disable background fetching for this
workflow. An application signature alone cannot attest to those settings.

Verify each complete offline GET against a trusted record kept outside
the cache. A local edit can take precedence. A miss, denial, malformed
response or mismatch leaves the expected representation unverified.
A match establishes readability at the time of that request. It gives
no guarantee of future availability, upstream freshness, local commit
or delivery. Cache reads can expire entries. See the
[application test](../development/storage-foundation-plan.md#m41-verify-selected-objects-offline).
<!-- repo-only:end -->
### 0.5 Conditional operations and checksums

The SDK profile includes atomic `If-None-Match: *` and `If-Match` conditional PUTs, conditional GET/HEAD validators, Content-MD5, CRC32, CRC32C, CRC64NVME, SHA-1, and SHA-256. Unknown checksum algorithms return an error.

<!-- repo-only:start -->
Header names, encodings, response headers, multipart behavior and error codes are normative in the shared corpus.
<!-- repo-only:end -->

After authentication, DeleteObject, DeleteObjects and CompleteMultipartUpload
refuse `If-Match`, `If-None-Match`, `If-Modified-Since`, `If-Unmodified-Since`,
`x-amz-if-match-size` and `x-amz-if-match-last-modified-time` with
`501 NotImplemented`. A batch containing an object with `ETag`, `Size` or
`LastModifiedTime` is refused as a whole. No local change, cache invalidation,
part consumption or outbox preparation occurs. Authentication errors take
precedence, including a signed empty value rejected as a missing header.

COPY supports source conditions. Destination `If-Match` and `If-None-Match`
conditions return `501 NotImplemented` before mutation; atomic destination
comparison is not exposed by the current copy-store interface. GET/HEAD apply
ETag conditions before their corresponding date conditions, and 304 responses
retain the configured CORS headers without an object body or checksum.

CRC64NVME is supported for single-object PUT and full-object GET/HEAD, including
upstream read/write conversion. The checksum is the base64 encoding of the
big-endian NVMe CRC64 value; known vectors and the installed AWS CLI default-upload
profile cover its variant. A mismatching value fails with `400 BadDigest`.
Partial (`206`) and unchanged (`304`) responses omit whole-object checksum headers.

CRC64NVME multipart is supported for full-object completion. The algorithm is
fixed at initiation; a completion claim is verified against the assembled object
before publication. The complete response reports `x-amz-checksum-crc64nvme`
with `x-amz-checksum-type: FULL_OBJECT`; `HEAD` and `GET` report the value. A mismatching
value fails with `400 BadDigest`. A completion that omits `x-amz-checksum-type` is
treated as full-object and reported as `FULL_OBJECT`. Composite checksums are refused with
`501 NotImplemented` rather than relabelled, and run-through mode does not yet forward a
completion claim, so it refuses one rather than verifying it. Existing multipart ETag behavior
is unchanged.

<!-- repo-only:start -->
The native and workspace servers accept an algorithm declaration at multipart
initiation. Send digest values with the part or at completion. A digest supplied
at initiation is refused before an upload ID is issued. Completion checks any
per-part XML checksum against that part's bytes during assembly. A refused
completion leaves the upload available for correction and retry.

These servers require checksum claims on writes to be sent as headers, not
query parameters. COPY cannot verify an explicit checksum against the bytes
it will publish. Omit checksum declarations, digest headers and Content-MD5
on COPY; otherwise the request is refused before copying. Ordinary COPY and
its source conditions are unchanged.

[ADR 0024](../adr/0024-multipart-checksums-are-object-state.md) records the decision.
<!-- repo-only:end -->

Conditional writes and reads return different statuses:

| Request | Condition | Response |
|---|---|---|
| `PUT` | `If-None-Match: *` and the key exists | `412 PreconditionFailed` |
| `PUT` | `If-None-Match: *` and the key does not exist | `200` (the create proceeds) |
| `PUT` | `If-None-Match: *` and the key's state could not be determined | `500 InternalError` (the write is refused, not admitted) |
| `PUT` | `If-Match: <etag>` and it does not match | `412 PreconditionFailed` |
| `GET` / `HEAD` | `If-None-Match` matches the current validator | `304 Not Modified` |
| `GET` / `HEAD` | `If-None-Match` does not match | `200` with the body |
| `GET` / `HEAD` | `If-Match` does not match | `412 PreconditionFailed` |

A matching `If-None-Match` read returns `304` without a body or S3 error code.
SDKs may report different local error names: Go reports `NotModified`; the TypeScript SDK reports `Unknown`.

An entity tag is opaque. It identifies a representation, so a tag that differs
only in case identifies a different one and does not match. A weak validator is
accepted by `If-None-Match` and not by `If-Match`, and `*` names every
representation rather than one.
<!-- repo-only:start -->
The shared corpus checks status only, because those names are not wire properties.
<!-- repo-only:end -->

### 0.6 Backends and versioning

Filesystem is the default. Memory is temporary storage with the same supported behavior.
The old sidecar format is not migrated; startup warns and uses the atomic format.

<!-- repo-only:start -->
The 0.2.0 pre-1.0 version rule is recorded in ADR 0002.
The npm, binary and status versions use one source.
<!-- repo-only:end -->

---

## 1. Supported Operations

All S3 operations use **AWS Signature Version 4 (SigV4)** unless served via a **presigned URL** (query-string auth). Requests without valid auth receive `403 Forbidden` with an S3-shaped XML error body (see §5).

### 1.1 Bucket Operations

| Operation | HTTP | Path pattern | Required request headers | Success response |
|-----------|------|--------------|--------------------------|------------------|
| **ListBuckets** | `GET` | `/` | `Authorization` (SigV4) | `200 OK`, XML `ListAllMyBucketsResult`: `Owner`, zero or more `Buckets` (`Name`, `CreationDate` ISO8601) |
| **CreateBucket** | `PUT` | `/{bucket}` | `Authorization` | `200 OK` (empty body) for us-east-1-style; bucket created idempotently if it already exists |
| **HeadBucket** | `HEAD` | `/{bucket}` | `Authorization` | `200 OK` (empty body) if bucket exists; `404 Not Found` if missing |
| **DeleteBucket** | `DELETE` | `/{bucket}` | `Authorization` | `204 No Content` if empty bucket deleted; `404` if missing; `409 Conflict` if bucket contains objects |

**Notes:**
- Bucket names MUST satisfy the amended local grammar in §0.2. Invalid names: `400 InvalidBucketName`.
- `CreateBucket` MUST NOT require `LocationConstraint` for v1 (single implicit region).
- `x-amz-acl`, `x-amz-grant-*`, and policy headers are ignored on supported bucket ops (no ACL enforcement).

### 1.2 Object Operations

| Operation | HTTP | Path pattern | Required request headers | Success response |
|-----------|------|--------------|--------------------------|------------------|
| **PutObject** | `PUT` | `/{bucket}/{key}` | `Authorization`, `Content-Length` | `200 OK`, XML body with `ETag` (quoted MD5 of object bytes for single-part PUT) |
| **GetObject** | `GET` | `/{bucket}/{key}` | `Authorization` | `200 OK`, object bytes; `Content-Type`, `Content-Length`, `ETag`, `Last-Modified`; user `x-amz-meta-*` echoed |
| **HeadObject** | `HEAD` | `/{bucket}/{key}` | `Authorization` | `200 OK` (empty body) with same metadata headers as GetObject; `404` if missing |
| **DeleteObject** | `DELETE` | `/{bucket}/{key}` | `Authorization` | `204 No Content` (even if key did not exist — S3 idempotent delete) |
| **DeleteObjects** | `POST` | `/{bucket}?delete` | `Authorization`, `Content-Type: application/xml`, `Content-Length` | `200 OK`, XML `DeleteResult` with per-key `Deleted` and/or `Error` entries. A key that was not there is **confirmed as deleted** and appears in `Deleted` — S3 deletes idempotently and reports a missing key as deleted. Only a key whose delete actually failed appears in `Error` |
| **CopyObject** | `PUT` | `/{bucket}/{key}` | `Authorization`, `x-amz-copy-source: /{srcBucket}/{srcKey}` (URL-encoded key segments) | `200 OK`, XML `CopyObjectResult` with `ETag`, `LastModified` |

**Object metadata (v1):**
- **Content-Type:** Stored and returned on GET/HEAD. Default `application/octet-stream` if omitted on PUT.
- **Content-Length:** Required on PUT; enforced. Mismatch between declared length and body: `400 Bad Request`.
- **ETag:** Strong validator; quoted hex MD5 for single-part objects; multipart ETag format per S3 (`{md5}-{partCount}`).
- **x-amz-meta-*:** Arbitrary user metadata keys (case-insensitive key normalization per S3). Returned on GET/HEAD. Max 2 KB total user metadata per object (enforce `400` if exceeded).
- **Metadata adapters:** HTTP metadata is emitted with lowercase `x-amz-meta-`
  names; SDK maps expose lowercase bare user keys such as `project`. Existing
  persisted/embedded maps using full prefixed header names remain readable through
  the compatibility normalizer. Upstream writes convert these names to SDK keys,
  avoiding accidental double prefixes. Conflicting case/prefix aliases are refused;
  the adapter never chooses a value based on map iteration order. Invalid names and
  CR/LF values are refused. PUT/HEAD/GET, COPY/REPLACE, multipart completion, reopen,
  and upstream-cache-offline paths have real SDK regression coverage.
- **Range requests:** `GET` with `Range: bytes={start}-{end}` returns `206 Partial Content` with `Content-Range` header. An end past the last byte is **clamped to the last byte**, not refused — `416` is for a range that cannot be satisfied at all, which means a start at or past the size, an end before its start, or an unparseable spec. Refusals answer `416 Range Not Satisfiable` with `Content-Range: bytes */{size}`. The distinction matters in both directions: refusing a clamped end breaks resumable clients, and clamping a start turns a `416` into a silently short `206`.

**CopyObject constraints (v1):**
- Same-bucket and cross-bucket copy supported locally.
- `x-amz-metadata-directive` supported: `COPY` (default) or `REPLACE`.
- `x-amz-copy-source-if-match`, `if-none-match`, `if-modified-since`, `if-unmodified-since` supported; failed precondition → `412 Precondition Failed`.
- SSE/KMS copy headers ignored (no encryption at rest in v1).

### 1.3 Listing — ListObjects and ListObjectsV2

| Operation | HTTP | Path pattern | Query params | Required headers | Success response |
|-----------|------|--------------|--------------|------------------|------------------|
| **ListObjects (V1)** | `GET` | `/{bucket}` | no `list-type`; optional `prefix`, `delimiter`, `max-keys`, `marker`, `encoding-type=url` | `Authorization` | `200 OK`, XML `ListBucketResult` with `Marker`, per-object `Owner`, and no `KeyCount` |
| **ListObjectsV2** | `GET` | `/{bucket}` | `list-type=2`, optional `prefix`, `delimiter`, `max-keys`, `continuation-token`, `start-after`, `encoding-type=url` | `Authorization` | `200 OK`, XML `ListBucketResult` |

V1 pages after `marker`. With a delimiter, a truncated page returns `NextMarker`,
which may name a common-prefix row; a marker inside a group skips that group.
Without a delimiter, `NextMarker` is omitted and the client uses the last returned
`Key`. URL encoding applies to keys, prefixes, delimiters and marker fields.
As with the existing V2 implementation, zero, negative or unparseable `max-keys`
selects the default page size of 1,000; this is a deliberate local compatibility
convention, not a claim of exact Amazon-service limit validation.
Unsupported selectors such as `versions`, `cors`, `ownershipControls`,
`publicAccessBlock` and `policyStatus` return S3 XML errors instead of listing.
An explicitly supplied `list-type` other than `2` is refused.

**V2 required response fields:** `Name`, `Prefix`, `KeyCount`, `MaxKeys`, `IsTruncated`, `Contents[]` (when non-empty: `Key`, `LastModified` when known, `ETag`, `Size`, `StorageClass` = `STANDARD`), optional `CommonPrefixes[]` (`Prefix`), `ContinuationToken` (echo if sent), `NextContinuationToken` (if truncated), `Delimiter`, `EncodingType`.

For both LIST versions, retain local object times and known origin times.
The Blood server in this checkout omits `LastModified` when the upstream
omits it. Reopened watch rows preserve supplied dates. A restored cache-only
row has only a local insertion time, so it omits the origin date. An empty
XML date can cause the SDK to reject the entire page.

**V2 pagination contract:**
- Default `max-keys` = 1000; server MAY use a lower internal page size but MUST honor `IsTruncated` + `NextContinuationToken` semantics.
- `continuation-token` is opaque; clients MUST round-trip the token verbatim.
- Listing is **lexicographic UTF-8 byte order** by key.

**Prefix / delimiter:**
- `prefix` filters keys by prefix.
- `delimiter` (typically `/`) groups keys; keys containing delimiter after prefix appear under `CommonPrefixes`, not `Contents`.

**URL encoding (`encoding-type=url`):**
- When `encoding-type=url`, keys and prefixes in XML MUST be URL-encoded; clients decode per AWS SDK behavior.

### 1.4 Multipart Upload Lifecycle

| Operation | HTTP | Path / query | Required headers | Success response |
|-----------|------|--------------|------------------|------------------|
| **CreateMultipartUpload** | `POST` | `/{bucket}/{key}?uploads` | `Authorization` | `200 OK`, XML `InitiateMultipartUploadResult` with `UploadId` |
| **UploadPart** | `PUT` | `/{bucket}/{key}?partNumber={n}&uploadId={id}` | `Authorization`, `Content-Length` | `200 OK`, XML with `ETag` (quoted MD5 of part) |
| **CompleteMultipartUpload** | `POST` | `/{bucket}/{key}?uploadId={id}` | `Authorization`, XML part list (`PartNumber`, `ETag`) | `200 OK`, XML `CompleteMultipartUploadResult` with final `ETag`, `Location` |
| **AbortMultipartUpload** | `DELETE` | `/{bucket}/{key}?uploadId={id}` | `Authorization` | `204 No Content` |
| **ListParts** | `GET` | `/{bucket}/{key}?uploadId={id}` | `Authorization` | `200 OK`, XML `ListPartsResult` |
| **ListMultipartUploads** | `GET` | `/{bucket}?uploads` | `Authorization` | `200 OK`, XML `ListMultipartUploadsResult` |

**Multipart rules:**
- Part numbers: integers `1`–`10000`.
- Minimum part size: 5 MiB for all parts except the last (S3 rule); smaller intermediate parts → `400 EntityTooSmall`.
- `UploadPart` MAY accept `Content-MD5` for validation; mismatch → `400 Bad Request`.
- Incomplete uploads do not appear in `ListObjectsV2` until completed.
- Aborted or expired uploads MUST NOT leave ghost objects.
- List pending uploads by key, initiation time and upload ID. Pass both returned
  markers unchanged to resume after a live upload. A key marker alone skips
  the entire key. A delimiter group counts as one result.
- If the key and upload ID no longer identify a live upload in scope, return
  `400 InvalidArgument`. Discard both markers and restart the listing.
  An upload ID alone cannot establish initiation order. Pause mutations
  for a complete inventory; pagination does not freeze the store.

### 1.5 Presigned URLs

Presigned URLs bypass the `Authorization` header; auth is carried in query parameters (`X-Amz-Algorithm`, `X-Amz-Credential`, `X-Amz-Date`, `X-Amz-Expires`, `X-Amz-SignedHeaders`, `X-Amz-Signature`).

| Capability | Methods | Notes |
|------------|---------|-------|
| **Presigned GET** | `GET` | Must validate signature and expiry; supports `Range` |
| **Presigned PUT** | `PUT` | Must validate signature and expiry; honors `Content-Type` and `Content-Length` signed headers when present |

Expired presigned URL → `403 AccessDenied` (`Request has expired`). Invalid signature → `403 AccessDenied`.

### 1.6 CORS

Stow MUST respond to browser preflight and cross-origin requests for presigned uploads/downloads.

| Request | Behavior |
|---------|----------|
| `OPTIONS` on object/bucket paths | `200 OK` with `Access-Control-Allow-Origin: *` (v1 dev default), `Access-Control-Allow-Methods: GET, PUT, POST, DELETE, HEAD`, `Access-Control-Allow-Headers: *`, `Access-Control-Expose-Headers: ETag, x-amz-meta-*` |
| Actual `PUT`/`GET` with `Origin` header | Include matching `Access-Control-Allow-Origin` on success and error responses |

Bucket-specific CORS XML configuration APIs are **out of scope**; CORS is a fixed permissive dev policy in v1.

---

<!-- repo-only:start -->
## 2. SDK Flows to Test (Conformance Suite)

Each flow below MUST pass with the pinned AWS SDK v3 (`@aws-sdk/client-s3`),
the local endpoint, the declared URL style and Stow-issued credentials.
Require each case on both filesystem and memory stores for both the ordinary
and plain binaries. The historical AWS SDK for Go v2 runner is retired.

### 2.1 PutObject — Basic Write/Read Round-Trip

```
1. CreateBucket
2. PutObject(bucket, key, body, ContentType, Metadata: { "x-amz-meta-origin": "test" })
3. Assert response.ETag is quoted string
4. HeadObject → assert Content-Length, Content-Type, ETag, x-amz-meta-origin
5. GetObject → assert body bytes and metadata
6. DeleteObject
```

**Assertions:** ETag stable across HEAD/GET; metadata round-trip; `404` on missing key.

### 2.2 Multipart Upload — Large Object

```
1. CreateBucket
2. CreateMultipartUpload → capture uploadId
3. UploadPart × N (include one part < 5 MiB only as final part)
4. ListParts → assert part numbers and ETags
5. CompleteMultipartUpload
6. GetObject → assert full byte length and composite ETag format
7. DeleteObject
```

**Negative tests:** abort mid-upload → object not listable; complete with wrong ETag → `400 InvalidPart`; intermediate part < 5 MiB → `400 EntityTooSmall`.

### 2.3 Presigned URL — Browser-Compatible Upload and Download

```
1. PutObject seed object (or use presigned PUT)
2. Generate presigned GET URL (expires 300s) → fetch with undici/fetch → assert 200 + body
3. Generate presigned PUT URL → PUT new bytes with Content-Type → assert 200
4. HeadObject → object exists
5. Expired URL → assert 403
6. OPTIONS preflight on presigned PUT URL from synthetic Origin → assert ACAO + allowed methods
```

**Test both:** Node fetch and SDK `getSignedUrl` helpers.

### 2.4 ListObjectsV2 — Prefix, Delimiter, Pagination

```
1. PutObject keys: "a/1", "a/2", "b/1", "b/2"
2. ListObjectsV2(prefix="a/") → keys a/1, a/2
3. ListObjectsV2(delimiter="/") → CommonPrefixes a/, b/ (and root-level Contents if any)
4. Seed > max-keys objects → loop with continuation-token until IsTruncated=false
5. ListObjectsV2(encoding-type="url") → keys decoded by SDK match originals
```

### 2.5 Range GET — Partial Content

```
1. PutObject 10 KiB known pattern
2. GetObject Range bytes=0-1023 → 206, Content-Range, 1024 bytes
3. GetObject Range bytes=-512 → last 512 bytes
4. GetObject Range bytes=99999- → 416
5. GetObject Range bytes=0-99999 → 206, Content-Range bytes 0-10239/10240, whole
   object. An end past the last byte is clamped, not refused: RFC 9110 requires a
   recipient to treat it as the last byte, and S3 does. Only a range that *begins*
   past the end is unsatisfiable, which is case 4. Clamping the start as well
   would answer 416 where S3 answers 206 for a resumable client that named an
   offset it had guessed, so the two directions are pinned separately.
6. GetObject Range bytes=9999-99999 → 206, Content-Range bytes 9999-10239/10240
```

### 2.6 CopyObject — Same-Bucket and Cross-Bucket

```
1. CreateBucket src, CreateBucket dst
2. PutObject(src, "original", body)
3. CopyObject(dst, "copy", CopySource=src/original) → assert ETag
4. GetObject(dst, "copy") → same bytes
5. CopyObject with MetadataDirective=REPLACE → new metadata, new values
6. CopyObject with CopySourceIfMatch=wrong → 412
```

### 2.7 DeleteObjects — Batch Delete

```
1. PutObject × 3 keys
2. DeleteObjects with 2 keys → response lists 2 Deleted
3. ListObjectsV2 → 1 key remains
4. DeleteObjects with quiet=false → per-key Deleted entries in XML
5. DeleteObjects including a key that was never there → that key is listed in
   Deleted, not in Error. S3's DeleteObjects reference states that a missing key
   is "returned as deleted", so a response that omits it is a divergence a client
   detects only by counting entries.
6. DeleteObjects where a key fails (revoked permission) → that key appears in
   Error and the others still appear in Deleted
```

### 2.8 URL Style Matrix (smoke)

Run PutObject + GetObject with:
- Path-style: `endpoint/bucket/key` (`forcePathStyle: true`)
- Virtual-hosted: `bucket.endpoint/key` (`forcePathStyle: false`, bucket in Host header)

Both MUST succeed on the same bucket/object.

---
<!-- repo-only:end -->
## 3. URL Style Support

| Style | Request form | v1 support |
|-------|--------------|------------|
| **Path-style** | `http://{host}:{port}/{bucket}/{key}` | **Required** |
| **Virtual-hosted-style** | `http://{bucket}.{host}:{port}/{key}` | **Required** |

**Routing rules:**
- Extract bucket from first path segment (path-style) or leftmost Host label before base host (virtual-hosted).
- Keys are the remaining path after bucket, URL-decoded per RFC 3986; preserve `/` in keys.
- `ListBuckets` uses `/` only (no bucket in Host).
- TLS termination is out of scope for local dev; plain HTTP on configurable port (default documented in package README).

**Invalid bucket in Host** (virtual-hosted): `400 Bad Request` with `InvalidBucketName` or `NoSuchBucket` as appropriate.

---

## 4. Authentication Requirements

### 4.1 SigV4 Header Auth (SDK default)

| Requirement | Contract |
|-------------|----------|
| Algorithm | `AWS4-HMAC-SHA256` only |
| Signed headers | Must include `host` and `x-amz-date`; the amended SDK profile permits `date` as a signed fallback when `x-amz-date` is absent (and `x-amz-content-sha256` when present) |
| Credential scope | `{date}/{region}/s3/aws4_request` — region MUST match stow configured region (default `us-east-1`) |
| Access key | Stow-issued **local dev credentials** printed at startup / returned from `Stow.start()` |
| Secret key | Paired with local access key; NEVER upstream credentials for local endpoint auth |
| Canonical URI | The **decoded** request path, percent-encoded exactly once per path segment, with `/` separators left as separators. Encoding an already-encoded path produces `%2520` for a space and rejects the request with `403 SignatureDoesNotMatch` |
| `SignedHeaders` form | Must be the canonical SigV4 form: lowercase, `;`-delimited, no empty entries, no repeats, ascending. Header *names* are matched case-insensitively, so a signed header sent as `X-Amz-Meta-Foo` against a list entry of `x-amz-meta-foo` is accepted |
| `Authorization` components | Exactly `Credential`, `SignedHeaders`, `Signature`, each at most once. Repeated and unrecognized components are rejected |
| Signature comparison | Exact. A signature is lowercase hex and is compared byte for byte; two spellings of the same hex are not interchangeable |

**Failure responses:**
- Missing / malformed auth → `403 Forbidden`, code `AccessDenied` or `SignatureDoesNotMatch`
- Wrong secret → `403 SignatureDoesNotMatch`
- Request time skew > 15 minutes → `403 RequestTimeTooSkewed`

Stow does not trim, lowercase, deduplicate or sort a malformed `SignedHeaders` value before verification.
Doing so would verify a different header list from the one supplied.
Repeated `Authorization` components are also rejected rather than choosing one value.

### 4.2 Presigned URLs

- Same local dev credentials used to sign.
- `X-Amz-Expires` maximum: **604800** seconds (7 days).
- Supported signed operations: `GET`, `PUT`, `HEAD` (HEAD via GET presign with SDK options).
- Unsigned query params not in signature MAY be ignored unless they alter signed headers/body.
- Authentication parameters (`X-Amz-Algorithm`, `X-Amz-Credential`, `X-Amz-Date`, `X-Amz-Expires`, `X-Amz-SignedHeaders`, `X-Amz-Signature`) are read by **exact name**. A parameter appearing twice, or under another spelling such as `x-amz-signature`, is refused rather than resolved: the signed query and the values the verifier consumes are two readings of one string, so a query carrying two spellings could be checked against a value that was not the one signed. Ordinary duplicate query parameters are deliberately unaffected — AWS canonicalizes those by sorting, and they are not authentication material.
- **Far-edge skew.** A presigned URL is refused when its signing time is further than the configured `MaxSkew` (default 15 minutes) in the future, as well as after its expiry. The expiry is derived from the signing time, which is inside the URL and therefore the client's to choose, so without this bound a URL signed for a date next year would never expire. The bound is the verifier's own allowance rather than a constant of the presigned branch, so both kinds of request are limited by the same number. A client whose host clock is more than 15 minutes fast will see `403 RequestTimeTooSkewed`; that is the intended behaviour and matches what an ordinary signed request already did.

### 4.3 Anonymous Access

Not supported. Unsigned requests (except presigned) → `403 AccessDenied`.

### 4.4 Upstream Credentials (Run-Through Only)

Upstream `STOW_*` / `S3_*` / `AWS_*` credentials are used **only** by the run-through adapter to reach live providers. They MUST NOT authenticate requests to the local stow endpoint.

---

## 5. Unsupported Features — Expected SDK Behavior

When a client invokes an unsupported API, stow MUST return S3-compatible XML errors so SDKs surface predictable exceptions.

| Feature / API | Example trigger | HTTP | Error `Code` | SDK expectation (AWS SDK v3) |
|---------------|-----------------|------|--------------|------------------------------|
| **Versioning** | `GetObject` with `versionId`, `PUT ?versioning` | `400` | `InvalidArgument` or `NotImplemented` | Operation fails; not silent no-op |
| **Object Lock** | `PUT` with `x-amz-object-lock-*` | `501` | `NotImplemented` | Clear failure |
| **ACLs** | `PUT` with `x-amz-acl: public-read` | `400` | `NotImplemented` | ACL ignored on supported ops; dedicated ACL APIs fail |
| **GetBucketAcl / PutBucketAcl** | ACL REST paths | `501` | `NotImplemented` | — |
| **Bucket policies** | `PutBucketPolicy` | `501` | `NotImplemented` | — |
| **IAM / STS** | `AssumeRole`, IAM-signing to non-stow principal | N/A | — | Out of stow scope; local creds only |
| **KMS / SSE** | `x-amz-server-side-encryption: aws:kms` | `400` | `InvalidArgument` | Encryption headers rejected on write |
| **Lifecycle** | `PutBucketLifecycleConfiguration` | `501` | `NotImplemented` | — |
| **Replication** | `PutBucketReplication` | `501` | `NotImplemented` | — |
| **Notifications** | `PutBucketNotificationConfiguration` | `501` | `NotImplemented` | — |
| **S3 Select** | `SELECT` object SQL | `501` | `NotImplemented` | — |
| **Batch operations** | `s3:CreateJob` | `501` | `NotImplemented` | — |
| **Tagging APIs** | `GetObjectTagging`, `PutObjectTagging` | `501` | `NotImplemented` | `x-amz-tagging` header on PutObject ignored |
| **Website / logging / accelerate** | Website configuration endpoints | `501` | `NotImplemented` | — |
| **Object cache/display metadata** | `PUT`, `CreateMultipartUpload` or `CopyObject` with `Cache-Control`, `Content-Disposition`, `Content-Encoding`, `Content-Language` or `Expires` | `501` | `NotImplemented` | Refused before mutation; object and upload inventories unchanged. `x-amz-meta-*` and `Content-Type` stay supported |

**Object properties the record cannot carry.** The stored object has a content
type and `x-amz-meta-*` pairs and no field for the five headers above. Accepting
one would return `200` for metadata the next `HEAD` cannot return, so they are
refused at dispatch, before any mutation, on every write that can set them: plain
`PUT`, `CreateMultipartUpload`, and `CopyObject` with `x-amz-metadata-directive:
REPLACE`. A malformed multipart selector that falls through to `PUT` is refused
the same way. `Content-Encoding: aws-chunked` is included: Stow does not decode
that payload framing, so accepting the header would store the framing rather than
the bytes. A `GET` or `HEAD` carrying one of these names is not refused, because
there it is a request parameter rather than an object property.

Run-through mode has the same boundary. The upstream adapter is reached through
the stored object model, which has the same missing fields, so the property would
be dropped before it reached the provider — refusing it is not a reduction in
upstream capability, it is the same silent loss made visible.

**Error XML shape (all errors):**

```xml
<?xml version="1.0" encoding="UTF-8"?>
<Error>
  <Code>{Code}</Code>
  <Message>{human-readable message}</Message>
  <Resource>/{bucket}/{key}</Resource>
  <RequestId>{uuid}</RequestId>
</Error>
```

Every response MUST include `x-amz-request-id` header matching `RequestId` in body when body is XML.

---

## 6. Run-Through Mode Behavior Contract

Enable run-through with `--mode run-through` or `STOW_MODE=run-through` and configured upstream credentials.
Environment precedence is `STOW_*` > `S3_*` > `AWS_*`.
Credentials alone do not change local mode. `STOW_MODE=local` forces local-only storage.
<!-- repo-only:start -->
See [ADR 0011](../adr/0011-local-is-the-default-mode.md), which supersedes ADR 0001.
<!-- repo-only:end -->

### 6.1 Policies

| Policy | Reads | Writes |
|--------|-------|--------|
| **local mode** (the default, always) | Local store only | Local store only |
| **readThroughCache** | Local miss → fetch upstream, cache locally, serve; hit → serve local with optional revalidation | **Local store only** unless `allowLiveWrites: true` |
| **mirrorWrites** | Same read-through behavior | Refused when upstream use is enabled for the object and consent is absent; local when upstream use is unavailable or unauthorized; upstream requires live-write consent and durable outbox; startup warning required |

A `mirrorWrites` policy configures routing; it does not authorize propagation. Within run-through mode, upstream writes additionally require live-write consent (`STOW_ALLOW_LIVE_WRITES=true` or `--allow-live-writes`), and without it the effective policy reports `mirrorWrites-disabled`: a mutation is refused when upstream use is enabled for the object. With no upstream client, offline mode, or a denied upstream-read grant/policy, it stays local. Consent does not replace the applicable authority or durable-outbox requirements.

<!-- repo-only:start -->
See `docs/adr/0005-live-write-requires-explicit-consent.md`.
<!-- repo-only:end -->

### 6.2 Read-Through Cache Semantics

```
GET/HeadObject flow (readThroughCache):
1. If object exists locally → return local bytes/metadata
   - If upstream configured AND revalidation enabled (default): compare ETag/Last-Modified with upstream HEAD
     - If upstream newer → refresh local copy, then serve
     - If upstream 404 → evict only an entry marked as upstream-derived; never evict a local-only write
2. If local miss → HEAD/GET upstream
   - 404 → pass through 404 to client
   - 200 → persist to local backend, then serve
```

**ListObjects and ListObjectsV2 in run-through:**
- A failed or incomplete live scan returns `502 BadGateway`. Retry the same
  page. Explicit offline listings and complete watched scopes remain available.
  Pending deletes suppress remote rows before grouping.
- Returns **union** of local keys and upstream keys (deduplicated by key name).
- For duplicate keys, **local metadata wins** for `ETag`/`Size`/`LastModified` in listing (local is authoritative for dev).
- The merged result is ordered by key, then `max-keys` and `continuation-token` are applied to the merged set. Continuation tokens are opaque; a client resumes by returning a token it received and MUST NOT construct one.
- **Consistency: eventual.** Local and upstream listings occur at different times, without a shared transaction.
  Concurrent writes can make a key appear on two consecutive pages or neither page.
  A key deleted upstream during listing can still appear. Clients MUST tolerate these results.
- **Concurrent writes:** propagation uses the upstream ETag captured during a prior read, or an observation before preparing the mutation.
  Confirmed absence becomes an expected-absence condition.
  If upstream changes, the local mutation remains committed and the outbox reports a terminal conflict.
  A precondition failure MUST NOT be retried as a transport failure.
  A failed delivery after local commit returns `500 InternalError` with
  a local commit warning, including terminal upstream refusals. Inspect
  both versions and the outbox before issuing another mutation.
  If observation fails, the local mutation commits but propagation is refused.
  Existing v2 entries without a baseline also fail rather than writing unconditionally.
  Put, copy, multipart completion and delete use the captured condition.
  Stow does not merge conflicts or choose a winner.
- Under `readThroughCache` and `mirrorWrites`, listing is the merged local/upstream result described above; the legacy `proxy` policy is not supported.

**Object size / buffering (v1, intentional):**
- Single-part Put and multipart Complete buffer object/part bytes in memory to compute MD5 ETags. Stow is a **dev/test** bucket service — not production object storage. Large-object streaming without full buffering is out of scope for v1.

**ListBuckets / HeadBucket / CreateBucket / DeleteBucket:**
- Local bucket namespace is authoritative.
- `CreateBucket` creates locally only; does not create upstream bucket unless `allowLiveWrites` and explicit bucket-mirror option (v1: **no auto-create upstream**).
- `DeleteBucket` deletes locally; upstream bucket untouched.

**CopyObject / Multipart / DeleteObject / DeleteObjects:**
- Execute against the local store first.
- With `readThroughCache + allowLiveWrites` or `mirrorWrites`, supported mutations propagate to upstream through the durable outbox and use the same key path.

**Presigned URLs:**
- Signed against local endpoint; reads/writes hit local policy layer (not direct upstream bypass).

### 6.3 Startup Contract

On every `Stow.start()`, log to stdout (and expose via `/_stow/status`):

- Mode: `local-only` | `run-through`
- Upstream endpoint (host only; no secrets)
- Cache policy: `readThroughCache` | `mirrorWrites` | none
- Write policy: `local-only` | `allowLiveWrites` | `mirrorWrites`
- Override hints: `STOW_MODE=local` forces local; in local mode, how to ask for run-through (`--mode run-through` or `STOW_MODE=run-through`); `allowLiveWrites` flag

<!-- repo-only:start -->
### 6.4 Conformance Tests (Run-Through)

Required manual/CI scenarios (against AWS S3, Cloudflare R2, or custom endpoint):

1. Local miss → upstream hit → local cache populated → second read served locally (mock upstream call count).
2. Local hit + upstream ETag change → revalidation refreshes object.
3. Upstream 404 on cached key → local evicted, client receives 404.
4. Write with default policy → upstream unchanged (verify with upstream SDK).
5. Write with `allowLiveWrites: true` → visible on upstream.
6. Failed upstream propagation → local result is retained, an immutable outbox entry is recorded, and a transient retry/manual retry can propagate the exact version.
7. Merged listing over one prefix returns keys from **both** the local store and upstream, and a key present in both resolves to local `ETag`/`Size`/`LastModified`. Assert set membership within the returned page only. Do **not** assert cross-page ordering or completeness: §6.2 claims eventual consistency, and a case that pins either would fail against a correct implementation.
8. A paged merged listing fetches a bounded window per page rather than the full prefix set from each source. Assert against the upstream mock's call count and requested `max-keys`, so the O(n)-per-page behaviour cannot return. Keys are written across both sources so the assertion cannot pass by accident on a single-source listing.

---
<!-- repo-only:end -->
## 7. Admin Routes

Admin routes use separate authentication from SigV4.
Read-only routes allow loopback requests without a token.
Other addresses require `STOW_ADMIN_TOKEN`, sent as `X-Stow-Admin`.
Outbox mutation routes require the token on every address.
Unauthorized requests return `404`. Without a configured token, outbox mutations are unavailable.

| Route | Method | Auth | Response |
| --- | --- | --- | --- |
| `/_stow/health` | `GET` | Read-only rule | `200` JSON `{ "status": "ok" }` |
| `/_stow/status` | `GET` | Read-only rule | `200` JSON with mode, address, region, counts, policies, redacted upstream, uptime and version |
| `/_stow/inspect` | `GET` | Read-only rule | `200` JSON with buckets, uploads, cache state and outbox entries; `?bucket={name}` selects a bucket |
| `/_stow/metrics` | `GET` | Read-only rule | `200` Prometheus metrics |
| `/_stow/outbox/retry` | `POST` | Admin token | `200` after retrying due entries; reports remaining failures |
| `/_stow/outbox/discard?id={id}` | `POST` | Admin token | `200` after removal; `404` for an unknown entry |

`--allow-public-admin` is deprecated and ignored. It does not grant access.

**Errors:** Unknown `/_stow/*` paths → `404` JSON `{ "error": "not found" }`.

---

## Appendix A — Common HTTP Status Summary

| Status | When |
|--------|------|
| `200` | Successful GET/PUT/POST with XML body |
| `204` | Successful DELETE, DeleteObject |
| `206` | Range GET partial content |
| `400` | Invalid argument, bad multipart, metadata too large |
| `403` | Auth failure, expired presign |
| `404` | NoSuchBucket, NoSuchKey |
| `409` | BucketNotEmpty |
| `412` | Precondition failed (conditional copy/GET) |
| `416` | Invalid range |
| `500` | InternalError, including an object whose state the store could not determine |
| `501` | Unsupported S3 API |
| `502` | BadGateway, including a failed or incomplete live listing |

---

<!-- repo-only:start -->
## Appendix B — Versioning This Contract

- The 0.2.0 pre-1.0 release may contain documented breaking behavior as specified by ADR 0002; the stable `@chester-hill-solutions/stow-s3` 1.x boundary is reserved for the first non-breaking stable contract.
- New operations may be added in minor versions if marked **experimental** in changelog first.
- Conformance test suite in repo MUST reference this file by path and commit SHA in CI logs.
<!-- repo-only:end -->
## Appendix C — Request and upstream transport boundaries (0.3.0)

Native `serve` and `workspace serve` accept `--max-request-bytes`. Omitting the
flag retains the 8 MiB default; an explicit value must be a positive integer.
Zero and negative overrides are rejected before serving. The native readiness
capability `maxRequestBytes`, and workspace readiness field `max_request_bytes`,
report the actual configured limit. TypeScript startup/session/workspace helpers
accept `maxRequestBytes`; Python session/workspace helpers accept
`max_request_bytes`.

The limit applies to bytes read from the HTTP request body, before SigV4 payload
verification, checksum validation and object/multipart handling. HTTP transfer
framing is removed by the HTTP server; an AWS signed-chunked encoding inside the
body counts toward this bound. It is a per-request bound, including each multipart
part, independent of stored-data quotas. Oversized bodies return the S3
`EntityTooLarge` error. One exception applies to the standalone application:
when an oversized chunk declaration arrives after the headers, the Blood
0.0.26 HTTP parser can reject it with a plain `413` before application code
can produce an XML error. The byte limit still applies.

Upstream endpoints must use HTTPS. HTTP is permitted by default only for literal
loopback IP addresses (including IPv6 `::1`). DNS names such as `localhost` require
an explicit opt-in even when they resolve to loopback. Operators can use
`--allow-insecure-upstream`; TypeScript startup exposes `allowInsecureUpstream`.
Opt-in permits HTTP transport for the selected endpoint; it does not grant upstream writes.
URLs containing user information or fragments, relative URLs, and other schemes
are rejected before creating the credential-bearing upstream client.

The upstream HTTP client follows only 307/308 redirects within the original
request origin (scheme, host and port), with a ten-request redirect bound.
Cross-origin redirects, including HTTPS-to-HTTP redirects, are refused before a
request reaches the destination. This preserves signed method/body handling and
prevents a redirect from forwarding authorization or session-token headers to
another origin. Existing write consent, bucket scope and offline rules still
apply independently.

Native `serve` and `workspace serve` admit **16** concurrent HTTP requests by
default. Set a positive `--max-concurrent-requests` to change this process-wide
limit across all shards. Admission precedes body
buffering and authentication; excess requests fail
with S3 `SlowDown`, HTTP 503, and `Retry-After: 1`. Native readiness reports
`maxConcurrentRequests`; workspace facade readiness reports
`max_concurrent_requests`. Clients should retry with backoff. Requests reading
a body and requests waiting for a worker count against the limit. Accepted TCP
connections and total process memory have separate constraints.

For workspace runtime sessions, staged multipart part bytes share `MaxBytes`
accounting with committed objects, including reconciliation on reopen. Upload
initiation also has a separate **1,024 outstanding upload session** default,
counting every upload even for the same or an existing target. Successful abort/completion frees a slot; failed operations retain it.
Opening existing data above the cap returns a quota error and preserves all
uploads. Native readiness (`maxMultipartUploads`) and workspace
facade readiness (`max_multipart_uploads`) report the effective cap. The native
server's unlimited byte/object storage profile remains unlimited unless explicit
storage quotas are configured; its upload count still defaults to 1,024. Neither
request limit replaces storage quotas or bounds operating-system memory.

Native filesystem and workspace multipart recovery distinguish a missing upload
directory from an existing upload whose owner metadata is missing, unreadable or
invalid. Unknown upload state returns an error and preserves acknowledged parts;
enumeration must not omit it from runtime quota reconciliation. Workspace owner
identity must match its upload directory and contain a valid bucket and key.
Repairing the metadata permits reconciliation to resume. Valid uploads for other
buckets remain excluded from each bucket listing. A failed workspace initiation
attempts to remove only its newly created staging directory; if cleanup also
fails, that unknown state still blocks incomplete reconciliation.

Workspace staged parts publish their descriptor and payload in one atomic file
replacement. Listing and quota reconstruction read that file's descriptor and
validate its payload length; completion reads and verifies the payload. The
upload owner document retains initiation options and is not rewritten for each
part. The private staged-part encoding is not backward compatible: old raw part
files are refused, with no migration or automatic deletion. Finish or abort old
uploads before changing builds. Completed objects retain their existing layout.

Workspace file reads and checkpoint input scans/copies pin an `os.OpenRoot`
directory, refuse symbolic-link components and root identity replacement, and
bound captured bytes to the measured file size plus one change-detection byte.
Host writers must still be quiescent for a consistent capture. This read-side
confinement is not an OS sandbox: inherited path-based workspace mutations and
metadata publication require a trusted, cooperative host filesystem.

### Local listing token bounds

Nonempty `continuation-token` values must be valid UTF-8, at most 1024 bytes,
and contain no NUL; invalid values return `400 InvalidArgument`. Current tokens
are lexical key markers, not authenticated query-bound provider tokens. Clients
should replay returned tokens.

<!-- repo-only:start -->
The [acceptance coverage map](../history/assessments/compatibility-coverage-2026-09-29.md) records SDK and raw protocol tests.
<!-- repo-only:end -->

Resource-policy listings paginate permitted objects and prefixes before choosing
their lexical continuation marker. Backend cursors and denied names stay internal;
truncation describes further permitted entries. A page may scan multiple backend
pages, with cancellation checked between calls. Policy-free listings retain their
backend pagination behavior.

### Committed local publication errors

A workspace PUT that successfully publishes content but cannot persist its object
index returns a committed-mutation error, not a refusal. The native SDK exposes
`ErrMutationCommitted`, returns the known object identity with that error and
accounts for the committed bytes. HTTP returns `500 InternalError`, asking the
caller to verify the outcome before retrying. The object file and metadata index
are separate publications: this response does not promise rollback or crash-safe
metadata recovery. Stop writers and preserve both files before repairing an index
obstruction. A live handle retains the intended metadata and can persist it on a
successful close after repair; reopening an invalid index fails closed. If that
handle was lost, current bytes alone cannot reconstruct all original metadata.

Workspace multipart completion likewise returns the known object identity and a
committed-mutation error if index persistence or upload cleanup fails after
content publication. The live result retains the composite multipart ETag.
Accounting includes the published object and retains part bytes and the upload
session until upload absence is confirmed. An unavailable lookup conservatively
retains those reservations. After repair, retry completion or abort the retained
upload; abort preserves the published object. HTTP returns `500 InternalError`,
and the same separate-publication and metadata-recovery limits above apply.

Filesystem multipart completion also returns the known published object metadata
and `ErrMutationCommitted` when staging cleanup fails after object publication.
The original cleanup error remains discoverable. Accounting includes the object
and retains staging reservations until upload absence is confirmed; repairing
permissions and retrying completion or aborting staging preserves recovery.
The object record already contains its metadata, and HTTP still returns
`500 InternalError` for the cleanup failure.

Workspace DELETE that removes the file but cannot persist the object index
returns `ErrMutationCommitted` with the original index error. Batch deletion
includes that key in its confirmed-deleted results and stops at that error,
preserving earlier progress and leaving later keys untouched. Runtime accounting
reflects confirmed deletions immediately. Index repair and successful persistence
are still required; a committed marker does not promise crash-safe recovery.

For custom-store COPY, a published destination returned with
`ErrMutationCommitted` is preserved through the fallback and public runtime, and
usage includes that object. The committed marker takes precedence over a joined
missing-object or precondition failure; its original error chain is retained.
Stores must supply an accurate destination object with the committed marker.
Ordinary refusals retain their empty result and existing sentinel translation.
The base-store fallback continues to use GET and PUT with its existing consistency
and buffering limits; optional COPY capability remains preferred.
