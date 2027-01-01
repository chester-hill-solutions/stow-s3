# Release corpus and CLI assertions

| Selector | Original → replacement | Required observations |
| --- | --- | --- |
| `TestTheRegistryFlagTableMatchesTheBinary` | `workspace_contract_resolve_test.go` → `registry.check_registry` | Parse the binary's advertised verbs; run each verb's help. Check both unexpected acceptance and missing support. RC6 advertises 17 verbs; 15 take the registry flag, prepare and preview do not. Empty, duplicated or unrelated help, crashes and timeouts fail. |
| `TestWorkspaceContractHoldsInTheCLI` | `workspace_contract_{test,run_test,judge_test}.go` → `workspace.py` and the Python contract judge | One stateful 31-step scenario: 21 successful CLI operations, five required refusals, two filesystem reads and three fixture mutations. Check 95 declared field expectations, nine string captures, document fields and channel ownership. |
| `TestSharedCorpus` | `corpus_test.go` and `corpus/{run,operations,...}.go` → `native-archive.ts` and `shared-corpus*.ts` | Resolver must identify the supplied executable via the environment. Each case starts a fresh filesystem server. Run 55 unique IDs across 13 operations, including 20 expected HTTP errors. No capability filter. Emit the operation histogram before the exact PASS receipt. |

## Workspace

`conformance/workspace/cases.json` drives preparation, a persistent authenticated
server, captured roots and IDs, exact file trees, two registries, parent and
sibling checkpoints, diff, handoff, adoption, resume, delta, apply, collection,
destroy, team listing and pruning. The 95 field checks comprise 78 equalities,
three inequalities, eight patterns, two lengths, one minimum length, one
numeric bound, one absence and one registry containment check. The native
driver resolves the registry path before accepting it; a symlink escape
fails. Both handoffs must write a JSON document with silent stdout. Delta
must emit a separate stdout result and a parseable file.

`workspace.result` requires positive failure status and the declared stderr
substring. The five cases require “crosses workspaces”, “not both”,
“diverged”, “disagrees with” and “does not match the digest”. The substitution
fixture also requires success when the receiver does not supply the digest.
Signals, setup exceptions, accidental success and stdout-only errors fail.

## S3 operation map

The first column names the exact operation in `conformance/corpus/cases.json`.
Counts include refusals. Except for signed wire requests, refusals compare the
SDK HTTP status and declared error code. A conditional 304 is a separate
outcome from the 20 status codes of 400 or higher.

| Operation | Cases / ≥400 | Source helper → TypeScript observation |
| --- | ---: | --- |
| putGetRoundTrip | 5 / 0 | `operations.go` → PUT status and nonempty validator; HEAD matches PUT, type and metadata; GET exact bytes and declared metadata |
| conditionalPut | 2 / 1 | `operations.go` → create guard, refusal or PUT validator and GET of accepted body |
| conditionalGet | 1 / 0 | `operations.go` → matching validator gives 304 |
| checksumPut | 7 / 2 | `operations.go` → compare named checksum response and downloaded body, or require rejection |
| copyObject | 7 / 3 | `list_copy.go` → source conditions, destination validator, content and metadata after copy |
| listObjectsV1 | 4 / 0 | `list_v1.go` → per-page status, ordered keys and prefixes, truncation, exact next marker and usable continuation |
| listObjectsV2 | 4 / 2 | `list_copy.go` → ordered keys/prefixes, key count, truncation and next token; invalid tokens must fail |
| multipartUpload | 1 / 0 | `multipart.go` → upload ID, active listing, part validators and numbers, completion ETag, concatenated bytes and length, HEAD content type and metadata |
| multipartFailure | 7 / 7 | `multipart_negative.go` → malformed or missing upload/part and completion operations must return their declared errors |
| rangeGet | 7 / 2 | `range.go` → 206, bytes and entire Content-Range; 416 with error code, literal response Content-Range and HEAD 200 length matching the declared total |
| bucketLifecycle | 2 / 1 | `bucket_batch.go` → list membership, HEAD, delete outcome, absence then recreation or nonempty refusal |
| deleteObjects | 2 / 0 | `bucket_batch.go` → status, no per-key errors, deleted keys and HEAD absence |
| signedRequest | 6 / 2 | `signed.go` → presigned wire status, XML code on refusal, exact GET bytes, GET 200 and readback after PUT |

The range refusal total is checked against the fixture and independent HEAD.
The TypeScript driver also reads the 416 Content-Range directly from the
SDK error response. The new driver uses the JavaScript SDK, so
client-specific Go error types and the Go fixture loader itself remain outside
the comparison.
