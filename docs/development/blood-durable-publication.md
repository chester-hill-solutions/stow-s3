# Durable filesystem publication in Blood

**Decision:** keep individual commits and every durability fence. Investigate
repeated metadata work first, subject to a memory bound on refused writes.
The evidence does not identify a bottleneck or qualify a rate.

[Workload](#workload) · [Evidence](#evidence) · [Options](#options) · [Experiment](#experiment)

## Workload

At `5e37d71a`, [Store PUT](../../blood/core/api.blood) (32–35, 56–59)
waits for persistence. Under the publication lock, [snapshot](../../blood/core/snapshot.blood)
(64–98, 210–250) reserves intent, stages bodies, fences the stage directory,
replaces metadata, installs bodies and finalizes memory. A rename can commit
before a sync error reaches the caller. [Reopen](../../blood/core/filesystem.blood)
(303–332) fences the directory; [recovery](../../blood/core/body_recovery.blood)
(99–118, 194–197) checks ordered names, sizes, digests and ownership before
finishing a committed journal. Preserve this distinction between commit and reply.

The owner's RC6 `quarantine-diagnosis.md` and `@blob:m30-quarantine-path`
describe 16 retained keys plus four workers with two keys each. Two nonempty
PUTs, one verified GET and two DELETEs entail six explicit file syncs,
18 directory syncs and four `write_durable` replacements. These are source
counts; the replacement primitive may do additional work.

The owner's offline reconciliation (`@blob:quarantine-budgets-derive-py`,
`@blob:quarantine-budgets-report`, primary board; `results.tgz` SHA-256
`ed3ab7587cbff8c9c4b88dcfffff069e91169316c4e13fc31eb42963e87e0a93`)
found drops for 1,797 consecutive seconds of the 1,800-second 100/s soak.
Four workers allow 40 ms of worker occupancy per workflow on average at
that rate; one serial mutex would allow 10 ms of exclusive occupancy summed
over the workflow. The admitted mean of 65.390 ms includes waits inside
operations and cannot isolate lock hold time. Sustained pressure and
variability both matter: three of five 60/s windows averaged under the
66.667 ms worker budget yet dropped 1,016 arrivals together. Necessary
long-run bounds cannot guarantee an available worker at each arrival.

## Evidence

### A. Academic systems

- Pillai et al., [OSDI ’14 §2.2](https://www.usenix.org/system/files/conference/osdi14/osdi14-paper-pillai.pdf),
  explored six Linux filesystems across 16 configurations. Reordering can
  expose counterexamples; passing sampled cuts cannot establish APFS safety.
- Chang, Chen and Ko, [§4.2](https://arxiv.org/pdf/2110.01465), form a
  group by withholding notifications until the next persist. Returning
  success first would permit loss of acknowledged work. Their transaction
  model supplies no recovery rule for separately installed Stow bodies.
- Lu, Shu and Zheng, [FAST ’13 §§4.1–4.3](https://www.usenix.org/system/files/conference/fast13/fast13-final110.pdf),
  reconstruct indexes using flash-page backpointers and scans of an update
  window. Ordinary v3 files lack this inverse index. Deferring metadata
  without equivalent evidence would leave recovery guessing ownership.

### B. Production engines

[SQLite WAL §§4.1–4.5](https://sqlite.org/fileformat.html#the_write_ahead_log) pins a reader's
last visible frame (`mxFrame`); checkpointing respects old readers and syncs
the log before copying pages and syncing the database.
[Recovery §3](https://sqlite.org/walformat.html#recovery) verifies frame
checksums up to the first invalid frame or EOF and selects the last valid
commit. Pinning a metadata revision alone would still let a later PUT
replace the bytes behind a reader's pathname.

RocksDB v10.10.1 [group formation](https://github.com/facebook/rocksdb/blob/v10.10.1/db/write_thread.cc#L440-L551)
excludes synchronous followers behind an asynchronous leader and incompatible
WAL settings. In the ordinary write path the leader
[forms the group](https://github.com/facebook/rocksdb/blob/v10.10.1/db/db_impl/db_impl_write.cc#L649),
[handles WAL writes and required synchronization](https://github.com/facebook/rocksdb/blob/v10.10.1/db/db_impl/db_impl_write.cc#L767-L818)
and [passes status to group completion](https://github.com/facebook/rocksdb/blob/v10.10.1/db/db_impl/db_impl_write.cc#L944-L964).
Sharing one success result across a cancelled writer and an admitted one
would violate Stow's request semantics.

### C. Platform guarantees

Linux [rename, DESCRIPTION](https://man7.org/linux/man-pages/man2/rename.2.html#DESCRIPTION)
provides atomic replacement and leaves open descriptors intact.
[fsync, DESCRIPTION and ERRORS](https://man7.org/linux/man-pages/man2/fsync.2.html)
requires a separate directory sync for the name and documents EINTR, EIO
and ENOSPC. POSIX [link](https://pubs.opengroup.org/onlinepubs/9799919799/functions/link.html)
and [unlink](https://pubs.opengroup.org/onlinepubs/9799919799/functions/unlink.html)
(DESCRIPTION) explain why a second name changes link count and an open
descriptor can outlive the last name. Reading an old descriptor successfully
cannot prove the new name is durable.

Apple's archived [fsync, DESCRIPTION](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man2/fsync.2.html)
and [fcntl, F_FULLFSYNC](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man2/fcntl.2.html)
distinguish host flush from requesting a drive-cache flush. They do not
establish current APFS directory ordering or what Blood `.Stable` issues.
Keep both platforms as separate verification targets.

## Options

| Rank | Candidate | Evidence and compatibility | Risk / verification cost |
|---|---|---|---|
| 1 | Combine discovery and metadata preparation within one publication | Two traversals visible in `body_plan` and `snapshot_bucket`; v3 possible | Moderate / differential bytes, refusal space and fault sweeps |
| 2 | Reuse immutable request preparation outside the lock | Plausible only for content-bound work; revalidate current state under lock | Moderate / races, quota and cancellation tests; first identify work still duplicated |
| 3 | Share directory fences | No demonstrated redundant ordering edge | High / require a persistence proof per namespace and platform |
| 4 | Group commits or add a WAL | Prior art depends on transaction records, reader lifetimes and replay | Protocol redesign / highest; separate migration and compatibility decision |

## Experiment

1. On the pinned revision and candidate, use fixed identities and the same
   mixed object/part mutations. Count row visits and allocated metadata on
   refusal. Compare exact intent and v3 bytes. Reject a second mutable store,
   pre-admission payload writes, extra unbounded allocation on refusal, or
   changed limits, error precedence or output.
2. Inject failure before and after each reservation, link, sync, replacement,
   installation and cleanup. Reopen twice. Require the acknowledged generation
   or its authorized successor, intact receipts, ownership and quotas.
   An ambiguous reply must resolve from durable evidence. Reject mixed
   generations, silent loss or retirement of a foreign file.
3. Interleave two writers with one slot, an unauthorized request, cancellation
   and a reader held across replacement. Verify a coherent reader version,
   individual outcomes and no stale admission. Repeat on Darwin and Linux.
   Process death alone cannot simulate device power loss.
4. If later authorized, correlate request phases with Linux
   [strace, `-e trace`](https://man7.org/linux/man-pages/man1/strace.1.html#OPTIONS)
   or Apple's [File Activity template](https://developer.apple.com/documentation/xcode/reducing-disk-writes#Identify-the-code-causing-significant-disk-writes).
   Separate queue wait, lock occupancy and publication operations. Stop if
   reduced work cannot be demonstrated. Any rate claim needs independent
   qualification including drops, variability and drain accounting.

## Local interrupted-write and restart checks

From a clean native checkout on macOS arm64 or Linux x86-64, use Blood
0.0.26, its locked packages, the native build tools, `uv`, Python 3.12
and the cached, hash-pinned parity requirements. With `blood` on PATH:

```sh
export BLOOD="$(command -v blood)"
(cd blood && "$BLOOD" pkg fetch)
BLOOD_OFFLINE=1 UV_OFFLINE=1 make test-restart
```

The target builds the ordinary executable and runs [Pantry](../../examples/cookbook/pantry/check.sh),
[Fieldbook](../../examples/fieldbook/check.sh), native loopback checks,
[editor interruption](../../conformance/native/editor_kill.py) and
[M49 startup](../../conformance/native/startup.py). It uses the existing
isolated Python environment setup. Run `make build`, `make lint`, `make test`
and `make test-conformance` independently. No live origin is needed.

### What the observations establish

- **During a guarded PUT on disk.** The [Pantry driver](../../examples/cookbook/pantry/interruption.py)
  compiles a disposable writer. Inside `persist_files` it reports the
  attempted generation through a FIFO and waits on a parent-held gate.
  The parent confirms contention and kills the child with `SIGKILL`.
  Before snapshot replacement, the journal and staged body exist but the
  old snapshot still owns the decision. The original generation survives;
  the missing edit receipt yields `unknown`. After successful snapshot
  replacement and before body installation, the snapshot names the journal.
  Reopening completes installation and resolves the exact edit as committed.
  Both cases use changed and identical bytes. Two rounds with the ordinary
  executable check prior receipts, versions, bodies and the ordered list.
  A separate same-byte inode substitution must block recovery twice and
  preserve the foreign file and pending evidence.
- **After commitment.** Pantry also stops a writer after PUT returns,
  before its reply. An unmodified executable gets an unwritable stdout
  in a separate case. Resolve the original request with its original bytes
  and guard. A missing response alone says nothing about commitment.
- **Simulated storage faults.** [SimDisk tests](../../blood/core/publication_fault_tests.blood)
  cut around modeled filesystem operations. A public keyed edit also runs
  with 64 settings each for space, short writes and I/O errors, with and
  without a simulated crash before recovery. Some settings miss the write;
  each fault family must produce both failures and successes. Recovery
  checks the acknowledged receipt and accepts only the exact old version
  without an edit receipt or the exact new version with its receipt. An
  acknowledged edit must survive. A further simulated crash separates the
  two verification opens in the fault runs.
- **Other processes.** The editor harness limits file size in its child
  only, kills the process and checks prepared, ambiguous and committed
  saves. This exercises file-size errors, not volume exhaustion. Fieldbook
  restarts between commands after a lost upstream reply. It checks current
  C and retained B offline, refuses stale or missing consent and counts
  origin calls. Only an explicit later decision permits reconciliation.
  Native publication and outbox probes use disposable loopback origins.

Process termination leaves the kernel running. These checks establish
recovery on the tested filesystems and in the simulator. They do not
establish physical power-loss behaviour or device cache guarantees.
