# Computer private mutation repository

Source-only Go adapter for the existing `PrivateWorkspaceMutationStore` contract.
No boot registration, schema/TS changes, legacy-state inspection, migration,
repair, runtime activation, filesystem qualification or execution is included.

`New(ctx, Root)` takes an explicit, independently qualified existing private root
and physical identity. Both that root and its `mutations` child must already
exist and have owner-only permissions. Construction retains native descriptors
and one nonblocking writer flock in the root. There is no mkdir/chmod, PID probe,
lock stealing, path fallback or automatic successor. Other executors do not
honor this new adapter's lock; Lead must qualify an exclusive handoff before
activation. The lock is adapter ownership metadata, not another task journal.

Records retain schemaVersion 1, kind `workspace_mutation`, the same filename
SHA256 over JSON.stringify identity array, the content-free record/receipt/error
shape, UTF-16 identity limits, safe integer epoch, 64 KiB bound, canonical field
order/escaping and trailing newline. Canonical valid UTF-8 v1 bytes only are
accepted. This does not promise all input accepted by TS's JSON.parse/Zod: old
noncanonical bytes, unsafe integers, unpaired UTF-16, alternate versions and
Go-only COMPUTER_* / authority-store failures are refused without conversion.
Those newer failures remain known in the app as memory_only when Save refuses.
No schema enum is widened here. This is a compatibility limit, not a migration.

Admit serializes exact-key lookup and create-only durable publication. Existing
Prepared/terminal is observation, never another execution permit. Save permits
only an exact no-op or Prepared-to-terminal with immutable binding. One failed
publication or lost/cancelled acknowledgement fences the retained writer,
including Load, so visible unconfirmed bytes are not labelled durable. A later
owner requires independent Root qualification; disk history never admits work.
Load only reads: it creates/repairs/syncs/removes nothing. Close releases owned
descriptors once and retains records, lock and uncertain staging. No result ACK,
deletion, task admission, lease or effect execution is owned by this package.

Native publication follows the existing private sibling staging algorithm:
exclusive 0600 temp, bounded write, file fsync/close, create Linkat or terminal
Renameat, exact owned temp cleanup, directory fsync, exact final readback.
Only this attempt's checked temp may be removed. There is no orphan sweep.
Descriptor/name and previous-byte observations detect substitution; they do not
provide adversarial same-user isolation or atomic CAS against writers ignoring
the exclusive ownership contract. Parent replacement, open-FD same-user writes
and check-to-syscall races remain native qualification concerns.

Tests use a private injected byte store, without New/native adapter calls, real
filesystem/profile/process operations, Electron or live state. Targeted CPU/race,
codec and publication-fault evidence does not prove Darwin persistence/crash
windows, host cleanup, restart qualification, installation or product acceptance.

`ConnectorProcessReservation(scope)` supplies a source-only `process.Reservation`
port from this SAME Repository, with no constructor IO and an exact scalar scope
copy. It uses the existing external-connector-v3 stable operation key shared by
write/edit, and a separate strict schemaVersion 4 `workspace_connector_process`
record. Legacy mutation APIs refuse v4; process reservation refuses v1-v3.
The reservation retains the full host, call, generations, original task binding,
launch seal, physical root identity, root/cwd, and original deadline. All uint64
counters are lossless canonical decimal strings, consistent with the access
owner's full-width counters; this format does not apply v1-v3 safe-integer limits
or relax the process app's own admission guards. Deadline is a positive signed
int64 UnixNano decimal string with an exact time roundtrip. There is no ambient
clock, expiry renewal, command/argv/stdin/output or credential persistence.

Only a new durable create with exact readback returns Reserved. Exact retained
bytes return Existing, including an independently injected repository lifetime;
changed scope/intent and a different record kind refuse without replacement.
Lost publication ACK, readback substitution and post-create cancellation/check
failure fence the same repository, including ordinary mutation APIs. An EEXIST
race supplies Existing or refusal/unknown, never a fresh permit. No retry,
repair, deletion, result, terminal record or retirement acceptance is provided.
Pure tests use memory storage and the existing process Service with a fake
selected child. Separate Darwin tests in `processnative_test.go` exercise real
disposable repository roots: durable reservation, duplicate observation after a
known Close, changed-host refusal, and the shared process/write operation fence
in both orders. They independently inspect the original record key, bytes and
permissions. Host, consent and execution identities remain fixtures; these tests
do not qualify crash recovery or a process launch. Root production registration,
shell/process execution, Task/provider activation and packaging remain unactivated.

## Preselected owner Completed observation

Known limitation: the separately selected preserved-record inspection and its
IPC contract remain limited to 128 records. Fresh-start history inspection does
not change that recovery limit or grant permission to replay an unknown effect.
The fresh inspection streams the namespace. Three limits are separate:

- **Aggregate.** There is no limit on the number of retained files or on their
  total size. Memory follows the count of records (a witness and a decoded
  parent or child per record), never their bytes: a store of 24 MiB of output
  records keeps under 1/32 of that live after a full collection.
- **Per record.** Each record is still capped at 64 KiB (`maxRecordBytes`),
  must be a private (mode 0600, owner, one link) regular file of at least one
  byte, and is read once per pass under a stable stat. A larger or malformed
  record refuses.
- **Descriptors.** One record descriptor is open at a time, plus the directory
  being listed, so it runs within a descriptor limit of 128. The earlier
  inspection held one descriptor per record.

It lists the directory in batches. A first listing only validates names, so a
name that is not a record key (a leftover stage file, for example) refuses
before any record is opened. A second listing opens one record at a time,
decodes it, keeps no record bytes and closes it. Each record keeps a witness (its
stat and the digest of its bytes), and every group check (a cleanup child with its
scratch parent, an output chunk with the terminal that names it) runs after the
last record, so the verdict does not depend on listing order. A record that
cannot be observed outranks one that fails qualification, as before. A third
listing reads every record again and requires the same names, stat and bytes,
and a final stat of every name catches a record that changed after its own second
read. Every refusal other than the two former aggregate limits is unchanged: a
malformed record, a record that is not private or not a regular file, a foreign
identity, an orphan or incomplete output publication and cancellation. Native
qualification covers a store past 4,096 files and 64 MiB at a descriptor limit
of 128, agreement with the earlier hold-everything inspection under those walls,
and the refusal order under several faults. Cold-start time grows linearly:
3,332 files took about 0.3 s, 33,332 files about 3.3 s on one Mac. The 15 s
startup handshake still bounds how large a store can be inspected synchronously;
a later retention executor and time budget address that.
The separate staging baseline still inspects at most 128 records; beyond that,
the optional Deep test is unavailable. Historical writable processes without
confirmed descendant cleanup can independently withhold that test. Supporting
such profiles remains future work and must not infer settlement or replay.

`InspectOwnerCompleted(ctx, root, OwnerSelection, []ExpectedOwnerRecord, visit)`
is a separately selected read-only observation of an existing private store.
`OwnerSelection` binds owner, profile and computer. Composition independently
selects exactly 1..128 canonical keys, complete stored-byte SHA256 digests and
full immutable owner-settings bindings before IO. Selection is copied and
validated with the original key and domain Prepared validator; directory contents
never discover or expand it.

Only canonical schemaVersion 2 `workspace_owner_mutation` owner-settings
Completed records qualify, using the existing codec and record qualifier plus
valid Write/Edit receipt shapes. Other schemas/scopes, process records,
Prepared/Failed/OutcomeUnknown, mixed sets, crossed identities, altered bindings
or bytes, missing/duplicate/extra records and staging refuse. The existing
exact-empty, exact-two v3 settled, exact-five interrupted and preserved policies
remain independent and unchanged.

The caller's original absolute deadline is required and captured once before
native observation. A fixed context checks that deadline directly as well as
cancellation, including when the original context's timer lags. The Darwin path
reuses `inspectBoundedNative` and `observeSettledRecords`, opening only existing
state under the original exclusive mutation lock with retained pins. It never
opens a mutable repository, creates a lock, writes, repairs, syncs, deletes or
poisons a store. Other platforms return unavailable.

The trusted visitor is synchronous, read-only and non-reentrant; it must honor
the original context/deadline, return normally and launch/defer no work. The lock
and pins remain held through the full final namespace, bytes and metadata
recheck even after visitor error or cancellation. Expiry/cancellation or a
recheck/close failure takes precedence; otherwise the original visitor error is
preserved. All failure paths return no partial result. Visitor and result slices
are independent of each other and the copied input. A stuck callback cannot be
forcibly interrupted; cooperating locks and repeated observations do not provide
atomic isolation from same-user writers ignoring the lock.

`OwnerInspection` reports root, mutation-directory/lock device and inode, and
sorted retained key/digest/identity values. These are recorded historical
observations only: no mutable State or receipt body, ACK, current authority,
original process closure or successor proof. Root composition still owns
maintenance/process exclusion and every other profile journal. This supplies no
recovery, admission, retirement, replay, relocation, cold-boot, cleanup or
promotion authority and selects no normal/installed route.

Pure tests cover canonical selection, bounds, identity/digest/binding/scope/phase
refusal, slice ownership and visitor/cancellation/absolute-expiry precedence.
Explicit Darwin flag `-owner-inspection-native` enables retained disposable
actual filesystem fixtures for 1..128 bounds, lock retention through final checks,
record replacement, extra inventory, relocation, metadata and cancellation
refusal, and preservation without writes/fences/repair. Every owner-inspection
fixture is retained under `/private/tmp/farol-owner-inspection-*`, including
failed/unknown cases. These synthetic records are neither successful app
publications nor process, ACK, recovery or installed-route evidence.

## Retention planner (pure)

`policy.go`, `plan.go` and `clock.go` decide which retained groups a cleanup
pass would prune or expire. They read metadata and a trusted clock and have no
filesystem, process or ambient-clock effect; nothing here deletes a record and
nothing calls them yet.

- A group is a connected set of records (a terminal and its output chunks, a
  scratch parent with its cleanup child and file mutation, a self-test parent
  and its marker). It is deleted whole or not at all. Group age is trusted now
  minus the newest clamped mtime among its members.
- Settled groups are prunable when older than 7 days, which is also the Shell
  replay floor. A group with any protected member (a v4 intent, an unconfirmed
  write terminal, a prepared or `outcome_unknown` record) is prunable only at 30
  days and is then marked `expire`, so its bytes go to the audit log first. The
  caller decides which members are protected and which records link; the planner
  trusts that metadata and refuses an undecodable record, a stage file, an orphan
  chunk, a link to a missing key or a repeated key (`errRetentionStore`).
- A pass starts when 256 groups or 4 MiB are prunable, or any prunable group is
  older than 14 days. It selects at most 512 groups (a larger supplied batch is
  clamped), oldest first. The size walls of the old builds (4,096 names, 64 MiB)
  never delete anything; a store still above them after the selected groups are
  gone (none when no pass starts) is reported as `unknown`. Policy floors (7 and
  30 days) are enforced by `bounded()`.
- `retention/clock.json` (`retentionClock`) is a new format in this release: no
  earlier build wrote it, and a file in any earlier or non-canonical format is
  treated as absent, which restarts the two-start rule. It keeps the highest wall clock any start
  has seen and credits only wall time above it, at most 24 hours of trusted time
  per start, so a forward jump of J days moves it by one day and a clock that
  alternates between two times credits nothing twice. Trusted time never exceeds
  the wall clock of the start that wrote it. A wall clock below the mark credits
  nothing, keeps the mark, closes the gate, pulls trusted time down to the wall
  clock when it is below it and resets the first-start anchor, so records
  written under a clock that is behind never look older than the trusted time
  that has passed since; the gate stays closed until a start whose wall is strictly above
  the mark (equality never reopens it; the state carries an `open` flag, and a
  state written without it restarts the rule), which can be a long delay after a
  large forward jump. Every rollback also restarts the two-start wait. An unreadable or
  missing file, or an unknown profile creation time, closes the gate; no prune or
  expiry runs until trusted time is 24 hours past the first recorded start. An
  mtime in the future by more than five minutes or older than the profile's
  creation counts as trusted now.
- The property test builds random stores of every group kind from real encoded
  records and requires the unchanged fresh qualifier to accept what remains after
  every plan.

## Retention executor (asynchronous)

`Repository.Retain(ctx, RetainOptions)` starts one goroutine per repository
lifetime and returns at once; composition calls it once after the fresh start's
inspection (`boot/nativeruntime.go`), with the lifetime context. The goroutine
borrows the repository's pinned descriptors and owns only
`<stateRoot>/retention/` (`farol-state/retention`, beside `go-core/`, private
0700, same device). `Close` cancels and joins it before any descriptor is
released. Any failure leaves the store as it was or as a fully verified smaller
store and never fails the start; the next pass or start retries. Off Darwin
`Retain` reports `unsupported`. No on-disk record format changes; the new files
are only under `retention/`.

- **Clock.** `retention/clock.json` is advanced once per `Retain` call with the
  planner's clock and written temp file, fsync, rename, directory fsync before
  anything uses it. The profile birth time is the birth time of `go-core/`;
  when it cannot be read the gate stays closed.
- **Pass.** Up to eight passes per lifetime (the first after a 5 s delay, then
  at least a minute apart), each at most 512 groups, oldest first. A pass lists
  names and stats them under the writer mutex, decodes every record outside it
  (every record, not only the old ones, because a young file-cleanup child binds
  an old file mutation and only decoding shows the link), plans with the pure
  planner and picks a path. Every record also goes through the unchanged fresh
  qualifier while it is read, before any plan is made: a chunk whose payload
  digest is wrong, a chunk its terminal does not claim or any other record the
  builds refuse aborts the pass (`RETENTION_STORE_NOT_QUALIFIED`), so nothing
  unqualified is ever a deletion candidate. A listing that is not a closed set of
  records (a stage file, an undecodable record, another owner) writes nothing.
  One pass lists at most 524,288 names; a larger store is reported
  (`RETENTION_STORE_TOO_LARGE`) and not trimmed, because a partial listing cannot
  prove a group closed. That is a known limit, not a design goal.
- **Clock.** Trusted time is fixed for the lifetime. Before every pass the wall
  clock is read again: below the start's high-water mark the pass is skipped
  (`RETENTION_CLOCK_BEHIND`). The repository also remembers every record it
  publishes after `Retain` starts and judges those as age zero, whatever their
  mtime says, so a clock rolled back mid-lifetime cannot make fresh replay
  evidence look old. The lifetime keeps sampling the clock after its passes, and
  the lowest wall time seen while behind is written to `clock.json` as a rollback
  window (`floor`, `mark`, closed gate; the floor is lowered by a two-minute
  margin for the sampling gap). After the clock is restored, a record whose mtime
  lies in the window counts as written when the gate reopened (`reopen`), so it
  ages normally from there; the window is forgotten once that is more than 31
  days behind. The `clock.json` format carries the three fields strictly; an
  older file without them is treated as absent.
- **Swap path** (retained names at or below 16,384, volume clones): S1 publishes
  `plan.json` (original and stage inode, deleted and expired keys) in
  `retention/mutations/run-<id>/`; S2 clones every retained record
  (`clonefileat`, mtime kept and checked); S3 qualifies the stage with the
  unchanged fresh qualifier outside the mutex, then inside the mutex re-lists,
  clones only names new or changed since the first listing (at most 64, else the
  pass aborts), re-validates the link graph in memory, flushes once
  (`F_FULLFSYNC`) and `RENAME_SWAP`s the stage over `mutations`; the repository
  re-pins the new directory (the writer lock lives in the computer root and does
  not move). A second flush follows outside the mutex, then S5 unlinks the old
  tree and the run directory. Every surviving record must be byte-identical to
  what S0 read (SHA-256), not merely qualify, in the stage and again for any
  delta clone. Before the rename returns, any error, cancellation
  or overflow deletes the run directory; after it returns nothing but S5 may.
  A rename that returns an error is not taken at its word: the inode named
  `mutations` is read back, five times if need be. The stage means the exchange
  happened and the pass goes on; the original means it did not (an unsupported
  exchange falls back to the unlink path, any other error aborts and deletes only
  the stage); if it cannot be read, both trees and the plan stay, the writer is
  fenced as outcome unknown, the lifetime's passes stop (`RETENTION_SWAP_UNKNOWN`)
  and the next start resolves it read-only from the inodes. A flush or retirement
  that fails after the swap is reported (`RETENTION_RETIRE_PENDING`).
- **Windows are bounded by time.** The first listing runs outside the writer
  mutex (a stage file that appears is retried a few times). Inside it the listing,
  the delta, the flush and each unlink batch check a 500 ms budget and abort the
  pass past it (`RETENTION_PASS_ABORTED`); an unlink batch re-reads names only and
  stats just its own members and the new names. The reported window is the time
  the mutex was held.
- **Unlink path** (more retained names than capacity, or the volume does not
  clone): groups leave one record at a time, children before parents, 64 files
  per mutex hold, so every intermediate state is a store every build accepts.
  Output groups (a terminal with chunks) are held back whole and wait for the
  swap path; the pass was already triggered by the full plan, so the smaller plan
  does not ask for the trigger again, and `Held` reports how many groups wait.
- **Recovery** runs first at every start, without decoding a record, by the
  table in doc 39: no run directory or no `plan.json` deletes the run; a plan
  whose original inode is `mutations` deletes the run; the stage inode finishes
  the flush and S5; an unreadable plan or an inode matching neither goes to the
  one quarantine slot (30 days); an occupied, unexpired slot skips retention for
  this start.
- **Audit** (`retention/audit/audit.jsonl`, 0600): the full bytes of every
  expiring protected group are appended, one group at a time, before the swap or
  the first unlink and are durable at the flush; the id is the digest of keys and
  bytes. A retried pass skips an entry only when it verified: every segment is
  fsynced and every line checked (the id reproduced from the bytes, each member's
  digest) before its id counts. The id is the digest of each member's key, size,
  mtime and SHA-256, so a digest-only entry is verified exactly like a full one;
  an unverifiable line is evidence of nothing, a damaged whole line is ignored and never
  rewritten, and a torn final line is cut at the last whole line; a failed append
  is cut back to its start. The current segment may pass 4 MiB by 1 MiB of
  digest-only entries once eight segments exist; past that an expiry is refused
  (`RETENTION_AUDIT_FULL`) rather than deleted unrecorded. Only a group that
  expires needs the log: a pass with none never opens it, and when the log cannot
  take an expiry (unreadable, full, failing) just those groups wait
  (`RETENTION_AUDIT_UNAVAILABLE` or `RETENTION_AUDIT_FULL`) while the settled
  groups go. Segments close at 4 MiB, at most 8; with 8 segments
  and none expired, or an entry above 4 MiB, the entry is digest-only and the
  group is still deleted; a segment is deleted only when its newest entry is
  older than 180 days.
- **Backup** (`retention/backup/mutations/`): written once, in the first
  destructive pass, before the swap or the first unlink: clones of the deleted
  groups in plan order up to 256 MiB, and `manifest.json`. The cap bounds the
  backup, never the prune, and neither does a backup error (reported as
  `Backup: "failed"`): a plan above it is backed up as a prefix
  (`RETENTION_BACKUP_PARTIAL`), and below 1 GiB free it is skipped
  (`RETENTION_BACKUP_SKIPPED`); the manifest and the audit log record the reason.
  The manifest lists its keys and is written unverified; it is marked verified
  only after the swap or the first unlink batch. A retry finds an unverified
  manifest whose keys are all still live (an aborted pass) and replaces it; one
  with a key gone (a deletion began) is marked verified and kept.
  The backup's files are released once it is more than 30 days old and three
  later starts found it.
- **Reports** separate planned from actual work: `PlannedGroups` and
  `PlannedRecords` are what the plan selected, `Groups`, `Records` and `Expired`
  what actually left the store (an unlink that fails part way counts the files it
  did remove; an aborted swap counts nothing, and a swap that falls back to unlink
  counts the unlink only), `Retained` the store after the pass. Composition passes
  its diagnostics writer, and every report is one line there (counts and
  classified codes, no path or content); the user-visible notice is row M.
- **Quarantine** custody starts when a run directory enters the slot: its mtime
  is set to the retention clock, so a second unresolved run cannot expire the
  first in the same recovery.
- Stage files and orphan chunks are never touched; they abort the plan.

Measured on this Mac's APFS volume (`TestRetainTimingAtTwoAndFiveThousandRetainedRecordsWithLiveWrites`,
with `RETAIN_TIMING_LARGE=1` for the two larger rows; one live reservation every
150 ms during the pass, none lost or duplicated). The fixture has 1.48 files and
about 7.6 KiB per record. The cost is linear, about 0.55 ms per retained file;
the writer window stays far below 500 ms, so the capacity is set by the pass
length and the 64-record delta, at 16,384 files.

| retained records | files  | MiB   | path   | pass   | writer window |
| ---------------- | ------ | ----- | ------ | ------ | ------------- |
| 2,000            | 3,200  | 22.2  | swap   | 2.35 s | 25 ms         |
| 5,000            | 7,400  | 55.2  | swap   | 5.34 s | 64 ms         |
| 8,000            | 11,600 | 88.2  | swap   | 7.52 s | 63 ms         |
| 12,000           | 17,200 | 132.2 | swap   | 9.94 s | 82 ms         |
| 5,000 (forced)   | 7,400  | 55.2  | unlink | 0.92 s | 34 ms         |

The timing rows 8,000 and 12,000 were measured with the capacity raised; at the
default cutoff of 16,384 files the 12,000-record case (16,800 files) takes the
unlink path, and the test expects exactly that.

The fault-injection tests kill a child process (SIGKILL) at every step and clone
of a swap pass, at the backup and audit, between the swap and its flush, and in
the unlink path; after each kill the store is the original or the verified set,
accepted by the unchanged qualifier under the old 4,096-file and 64 MiB walls,
and the next start finishes. The "old build" check is that frozen qualifier run
in this process; the 0.5.29 and 0.5.30 binaries themselves are covered by the
upgrade matrix (row X), not here.
