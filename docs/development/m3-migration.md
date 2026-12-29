# M3: migration selector conformance

This note compares the ten `TestBloodMigration*` release selectors in
`conformance/bloodapp` with their native counterparts. The Go files are the
read-only assertion source; `conformance/native/historical.py` maps each
selector to the stated Python driver. The comparison is about asserted
behavior, not a claim that the drivers have identical setup internals.

| Release selector and source | Native mapping | Assertions carried into the native driver |
| --- | --- | --- |
| `TestBloodMigrationCommand` (`blood_migration_records_test.go`) | `migration.command` | `--help` and `-h` expose the usage synopsis; each malformed/missing/repeated/extra argument case exits 2 and includes `usage:`; invalid arguments leave the seeded store snapshot unchanged; reordered relative arguments migrate successfully, report one bucket/object/open upload, and publish a mode-0700 directory. |
| `TestBloodMigrationRefusesInvalidFilenames` (records) | `migration.invalid_name` | Adds a raw non-UTF-8 object filename containing `unknown`; migration refuses with a filename diagnostic and leaves the bytes intact. On Darwin only, fixture creation failing with `EILSEQ`/`EINVAL` is explicitly waived by `FilenameRejected`; other errors fail. |
| `TestBloodMigrationRefusesDuplicateObjectKeys` (records) | `migration.duplicate` | Adds a second legacy-layout record for the same logical key under its SHA-256 digest path; refusal includes `duplicate`, and the source/destination-parent snapshot is unchanged. |
| `TestBloodMigrationPartTimestampAndChecksum` (records) | `publication.part_timestamp` | Sets part 3's mtime to 2024-01-09 12:34:56 UTC; migration retains one part numbered 3 with that timestamp; completing it yields `part` and the SHA-256 checksum header for those bytes. |
| `TestBloodMigrationBodyOwnership` (`blood_migration_faults_test.go`) | `migration.ownership` | Migrates the seeded object, reads back `data`, then separately replaces and deletes it; the destination's deterministic body file is gone afterward and destination writes did not alter the source snapshot. |
| `TestBloodMigrationRefusesAmbiguousState` (faults) | `migration.ambiguous` | Injects the same 15 conflicting state cases: mixed marker, foreign owner, malformed identity, pending save, receipt, capacity/recovery marker, temp file, malformed bucket, sidecar, bad object header, ownerless upload, invalid part number, ambiguous temporary part, and unsupported checksum. It also mutates object bytes and checksum independently. Each case requires its expected diagnostic and an unchanged parent snapshot (therefore no partial destination). |
| `TestBloodMigrationRejectsMixedMarkers` (faults) | `migration.mixed` | First migrates to the new layout, then independently replaces each of `buckets`, `.multipart`, `.save-requests`, `.save-identity.json`, `.capacity-binding.json`, `.recovery-holds.json`, and `.recovery-holds.identity` with a conflicting file. Serving refuses with `mixed`; each changed store remains byte/mode-identical. |
| `TestBloodMigrationRefusesLinksAndLiveSources` (faults) | `publication.links` | Refuses six symlinked source entries, a hard-linked object, a source missing `.stow.lock`, and a source held open by the legacy store; the source-parent snapshot is preserved. The native driver additionally checks the hard-linked file's device/inode/link-count identity on both sides of refusal. Refuses source-as-destination, dangling-link destination, and descendants under source without touching the snapshot. |
| `TestBloodMigrationRefusesAdditionalStageMembers` (faults) | `publication.extra_members` | During private staging injects an unlisted body file, an unknown staging directory member, a colliding `state.json`, and an extra member while the source multipart directory is temporarily absent. Each migration reports the expected refusal, does not publish, preserves the injected bytes, and leaves the source unchanged after restoring the held multipart directory. |
| `TestBloodMigrationInterruptedPublication` (faults) | `publication.interrupted` | Kills after observing staged bytes; reserves destination concurrently; changes source owner bytes; substitutes staged body bytes while preserving the displaced original; and combines substitution with source mutation. Requires refusal/error (or SIGKILL), no publication except the untouched concurrent directory, expected cleanup/preserved staging evidence, unchanged source apart from the deliberate owner mutation, and on kill a retry that does not reuse abandoned staging plus a successful v1-record readback. |

## Residuals and scope

- The invalid-filename case remains filesystem-dependent by design. Darwin's
  narrow creation-time `EILSEQ`/`EINVAL` waiver matches the Go selector; it is
  not a passing migration assertion on that host. Linux exercises
  the migration refusal itself.
- The Go release selectors use `migrationSeed` (the embedding filesystem API)
  for these synthetic refusal/fault fixtures, while the standalone driver seeds
  through the historical executable. The separate released-store rehearsal
  covers real 0.4.4-created data. This setup distinction is intentional and
  does not make the fixtures byte-for-byte identical.
- `TestBloodMigrationInterruptedPublication` has timing-dependent fault
  injection. Both implementations wait for staged bodies before mutation, but
  this source audit does not establish deterministic behavior on every host.
- The [audit summary](m3-audit.md) distinguishes source inspection from execution.
