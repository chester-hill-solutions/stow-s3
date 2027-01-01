# M3 native admission conformance

This is an assertion-level audit of the six release admission selectors listed
in `conformance/native/checks.py::ADMISSION`. It compares the native probes to
the original source at `conformance/bloodapp/` (the Go selectors and helper
functions); it does not claim that running a replacement selector proves every
internal implementation detail of its Go counterpart.

## Selector map

| Release selector / replacement | Original Go source and cases | Replacement observable and count | Residual |
| --- | --- | --- | --- |
| `TestBloodServeGlobalConcurrencyLimitAcrossShards` / `check_concurrency` | `blood_concurrency_test.go::TestBloodServeGlobalConcurrencyLimitAcrossShards` calls `bloodCheckGlobalConcurrency` for `shards-1`, `shards-2`, `single-signal-drain`, `signal-drain`, and `drop-client`. Each holds an upstream GET and checks another object GET, health GET, and PUT. The signal cases also call `bloodObserveDrain`; the drop case cancels the client while its upstream is held. | Five cases: shard settings 1, 2, 1, 2, 2. Three `SlowDown` assertions per case (15 total). Both signal cases establish a keep-alive, send SIGTERM, require EOF on that idle connection, then require new work to be refused until listener closure; after releasing the held GET, they require its exact body and successful process exit. The drop case closes the admitted wire client and confirms the slot is still occupied before releasing upstream. Normal cases verify the held request's bytes and a subsequent HTTP 200 read with the same bytes. | The proxy is a local Python fixture rather than Go's `httptest` reverse proxy. These observations establish wire-level admission and shutdown behavior, not scheduler fairness or every timing interleaving. |
| `TestBloodServeAdmissionWhileReadingBody` / `check_upload` | `blood_concurrency_test.go::TestBloodServeAdmissionWhileReadingBody` → `bloodCheckListeners` → `bloodCheckAbandonedUpload`. Modes are plain, TLS, and workspace; `bloodCheckAbandonedUpload` performs two rounds. Each round sees `100 Continue`, sends only `partial`, requires PUT and health to receive `SlowDown`, closes the first connection, then waits for health to be admitted. | Three modes × two rounds. Each round asserts the first response is 100, makes exactly two saturation probes, then waits for a 200 health response. A refusal on the initial PUT is not retried: the guarded unit test also requires one `wire` call for that path. | It proves the slot remains held across an incomplete body and is eventually released after disconnect. It does not assert internal request-body reader state. |
| `TestBloodServeRequestSizeBeforeAuth` / `check_size` | `blood_concurrency_test.go::TestBloodServeRequestSizeBeforeAuth` uses fresh plain/TLS/workspace listeners for `declared`, `expect`, `chunked`, `chunk-declaration`, `split-chunk`, and `exact`; `bloodCheckSizeError`, `bloodRequestWire`, and `bloodAwaitAdmission` provide the assertions. | Six cases × three modes (18 fresh listeners). Four oversized complete/declared cases require HTTP 400 plus `EntityTooLarge`; split chunk requires visible 100 then HTTP 413 with connection close; exact-limit PUT must reach auth and return 403. Admission is observed after the oversized cases. `read_response` preserves interim 100 as a distinct response rather than skipping to the final response. | No claim is made about every malformed chunk framing or every possible body transport. The six named release wire cases and their first-response distinction are covered. |
| `TestBloodServeAdmissionUntilResponseDrain` / `check_drain` | `blood_response_admission_test.go::TestBloodServeAdmissionUntilResponseDrain` → `bloodPauseDownload`, cases `keep`, `pipeline`, `abandon`, and `close`; `assertBloodSlowDown` and `bloodAwaitAdmission` check occupancy and release. | Three modes × four follow-up patterns (12 holds). While each 8 MiB response is paused, GET health and PUT must each return valid `SlowDown` (24 refusal assertions). Non-abandoned responses must drain to the exact body; the pipelined case must then return 200 for the next health request. Each case waits for admission after the response is drained or abandoned. | This selector checks response-lifetime request slots. Signal-triggered listener draining is separately asserted in the concurrency selector above. |
| `TestBloodServeSharedDownloadBudget` / `check_budget` | `blood_response_admission_test.go::TestBloodServeSharedDownloadBudget` seeds a held 12 MiB response, then checks `over`, `large`, `exact`, and the exclusive large read after release. | Three modes. With one of two request slots occupied, `over` and `large` each require valid `SlowDown`; `exact` must still return all 4 MiB after each refusal. After release, the 16 MiB + 1 byte object must return completely. | Confirms the externally visible shared byte budget and that a refusal does not consume the remaining request slot. It does not measure internal reservation counters. |
| `TestBloodServeDownloadSelectionUnderPressure` / `check_selection` | `blood_response_admission_test.go::TestBloodServeDownloadSelectionUnderPressure` holds a 12 MiB response and tests range + matching validator, range one byte over, matching `If-None-Match`, stale `If-Match`, and unsatisfiable range. `bloodCheckSlowDown` checks refused responses. | Five cases × three modes (15). Plain/TLS require 206 with exact 4 MiB bytes and `Content-Range`, 503 `SlowDown` for the over-budget selection, 304 with empty body and matching ETag, 412 for stale match, and 416 `InvalidRange` with one `Content-Range: bytes */12582912` for unsatisfiable range. Workspace requires 503 `SlowDown` for all five because selection requires a full-file digest. | This is the original selector's stated local/retained-versus-workspace distinction. It does not establish all range-parser edge cases or full-file digest implementation details. |

## Guards and limits of the evidence

`conformance/native/test_admission.py` guards three easy-to-lose properties:

* `read_response` exposes the first 100 response and leaves the final response
  for the next read;
* an initial PUT refusal is not retried into a pass (exactly one wire call);
* admission polling accepts only a correctly shaped `SlowDown` while waiting,
  rather than treating an arbitrary 503 as a normal occupied slot.

The signal-drain assertion is intentionally two-part. `_assert_drain_started`
first requires EOF on a previously established idle keep-alive, then probes new
connections and accepts only a valid `SlowDown` while the held worker remains
active or a connection-level refusal once the listener has closed. The caller
then releases the held upstream GET and requires the request to finish with
`b"value"` and the process to exit successfully. This preserves the original
`bloodObserveDrain` ordering: idle connection closure is not confused with
listener closure while an admitted worker is draining.

These six selectors do not cover every admission-related test in the original
Go tree. In particular, `TestBloodServePipelineReturnsDownloadCredit` and
`TestBloodServeTLSOverlappingDownloads` are separate original selectors and
are not in the six-name release admission group. Do not infer their exact
pipeline-credit or overlapping-TLS reservation assertions from this matrix.
No Go test or executable was run for this audit.
