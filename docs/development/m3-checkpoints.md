# M3 native checkpoint selector audit

This is a selector-to-assertion audit of the post-RC6 native replacements for
the checkpoint-related Go release selectors. The Go tests are reference source
only; the standalone checks invoke the supplied Blood executables. They do not
run or modify Go code. Keep the Go release gates until the release owner clears
the replacement.

## Selector mapping

| Original selector | Replacement | Concrete evidence emitted / checked | Remaining difference |
| --- | --- | --- | --- |
| `TestBloodMCPWorkspacePortableCheckpointObjectsAndDiff` | `historical.cases` → `mcp_checkpoint.check_mcp` | Two fresh MCP checkpoint IDs; first checkpoint passes `check_modes` and restores with 0.4.4; inspect includes file/object/bucket kinds; save commits; diff reports the changed `docs/note.txt` as both a file and object change. | Go's fixture and assertions use the Go MCP client; the replacement exercises JSON-RPC stdio and checks the corresponding response maps. It does not prove SDK-client behavior or assert complete ordering/all fields of every MCP response. |
| `TestBloodWorkspaceCheckpointPreservesExistingDestination` | `checks.py` → `checkpoints.capture_collision` | Deterministic request-key-derived checkpoint path is pre-seeded with `files/preserve.txt`; capture must refuse and the complete pre-existing tree snapshot must match afterward. | The fixture is a small regular-file tree. It does not inject concurrent mutation during the refusal. |
| `TestBloodWorkspaceImportPreservesExistingDestination` | `checks.py` → `checkpoints.import_collision` | Import is refused against both an incomplete checkpoint containing a marker and a complete imported checkpoint whose payload is replaced by a symlink; each destination tree is compared before/after. | It proves non-change for these two collision states, not every malformed archive or every filesystem object type. |
| `TestBloodWorkspaceCheckpointPermissionsAcross044` | `historical.cases` → `portable.permissions` | 0.4.4 restores the Blood-created portable checkpoint; checkpoint tree types/modes, receipt existence, file mode, `.env` exclusion, portable payload mode, restored content and restored mode are checked. | The original also inspects the Go-loaded manifest. The replacement parses the on-disk JSON and uses the old executable as the compatibility reader; this does not establish Go API behavior. |
| `TestBloodWorkspaceCheckpointReadsRC4` | `historical.cases` → `historical.read_rc4` | RC4 captures a checkpoint; candidate restores it; content and `0640` mode match and excluded `.env` is absent. | The replacement checks the nonempty RC4 checkpoint ID here; `historical.main` checks the supplied historical reader versions before running cases. Provenance is external to this runner. |
| `TestBloodWorkspacePortableCheckpointRoundTrip` | `historical.cases` → `portable.round_trip` | Six objects, three buckets, portable manifest and exclusion; object metadata; export SHA-256/size; preview; repeated idempotent import; 0.4.4 mode/restore compatibility; candidate restore, working directory checked again through resume, object bodies/metadata, exact bucket names and file mode. | Go's test additionally validates through Go library APIs (`LoadCheckpoint`, archive preview, resume/head/list). The replacement checks CLI output plus S3-compatible workspace behavior, not those Go API calls. |
| `TestBloodWorkspaceCheckpointDeltaIntegrity` | `historical.cases` → `portable.delta_integrity` | Exact added/deleted/changed delta records and totals; apply to base and third point; old-reader restore; symlink tampering refusals; failed delta leaves no output; failed apply preserves the whole checkpoint tree. | The replacement compares manifest JSON and restored files rather than Go's `DecodeDelta`/`CompareCheckpoints` API results. |
| `TestBloodReleasedWorkspaceRecovery` | `historical.cases` → `historical.recovery` | Previous/RC4 checkpoint IDs; 0.4.4 refuses direct restore without publishing destination; candidate restores and checks payload/mode/exclusion; RC4 and candidate handoffs are rejected with wrong digest without publishing a workspace and adopted by 0.4.4 with correct digest; RC4 checkpoint snapshot stays unchanged. | This standalone path checks the stated CLI recovery contract but not the original Go test's in-process helper behavior. Historical binary authenticity must be established by the archive verification workflow, not by this test. |

The six `TestBloodWorkspace*` selectors are the two destination-preservation
checks plus the four portable/compatibility/delta checks. They are accounted
for in two independent ways: the two refusal selectors are in
`checks.DESTINATIONS`, and the four historical selectors are in
`historical.cases` and `receipts._HISTORICAL`. The MCP and released-recovery
selectors are in both the historical runner and its independent receipt
minimum. `receipts.required` also reads the live release workflow selectors;
do not remove these guards or infer a pass from discovery.

Source files in `conformance/bloodapp`: `blood_workspace_legacy_test.go`
(capture collision, permissions, RC4 read), `blood_workspace_portable_test.go`
(round trip, import collision, delta), `blood_mcp_workspace_files_test.go`
(MCP capture and diff) and `blood_release_workspace_test.go` (recovery).

## Safety review

`checkpoints.snapshot` compares each relative path, `lstat` mode, symlink
target, and regular-file content digest. It now streams file bytes in bounded
chunks instead of retaining the entire pre-existing tree in memory. The
release refusal checks remain explicit and fail if the command succeeds or
changes any captured member. This snapshot is evidence of tree contents and
entry modes/types, not inode identity, timestamps, ownership, ACLs, or xattrs;
the original Go helper likewise compares mode and content digest rather than
those metadata.

No selector was waived in the mapping above. Broader residuals remain as
listed: native parity does not imply parity for Go-only library callers, MCP
SDK clients, or binary provenance. The release's Go selectors remain the
authoritative gates until separately approved for replacement.
