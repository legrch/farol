# Computer private mutation repository

Go adapter for the record format of the former TypeScript mutation store.
No boot registration, schema/TS changes, legacy-state inspection, migration,
repair, runtime activation, filesystem qualification or execution is included.
`Retired` stands apart: it only reads what an earlier release left under the launch
root, for [an update's drain](../../connector.md#the-desktop-calls).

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
Only this attempt's checked temp may be removed by the writer. The one later
cleanup of another attempt's temp is [the fresh start's](#stage-files-a-killed-writer-left).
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
selected child. Separate native tests in `disk_test.go` exercise real
disposable repository roots: durable reservation, duplicate observation after a
known Close, changed-host refusal, and the shared process/write operation fence
in both orders. They independently inspect the original record key, bytes and
permissions. Host, consent and execution identities remain fixtures; these tests
do not qualify crash recovery or a process launch. Root production registration,
shell/process execution, Task/provider activation and packaging remain unactivated.

## Stage files a killed writer left

A writer killed inside a publication leaves its stage file,
`.<key>.tmp-<16 lowercase hex digits>`. Every inspection refuses a name that is
not a record key, so such a file would stop every later start. `FreshHistory`
therefore sets the stage files aside before it inspects the history, and only
then: the repository holds the exclusive writer lock, so no write is under way.

The published record stays the only truth. A stage file is never read as a
record, published, merged or used to settle an outcome. An operation whose
result was not published stays as published (`prepared`, or no record at all)
and is never applied again.

Nothing is moved unless the whole directory is recognized: each name is a record
key or a stage name of that exact form; each record is a private regular file of
this user, 1 to 64 KiB; each stage file is a private regular file (mode 0600) of
this user, at most 64 KiB, opened without following links, with one name, or two
when the second is the record of its own key. Anything else refuses the start as
before, with every entry where it was.

- **One name** (a replacement not yet renamed, or a first publication not yet
  linked): the file moves, under its own name and without replacing anything, to
  `computer-leftovers/`, a private (0700) directory in the desktop's state
  directory, created for the first file that moves into it. Both directories are
  synced. Its bytes are kept.
- **Two names** (linked, the stage name not yet removed): only the stage name is
  removed. Moving it would leave the record with two links, which no reader
  accepts; the bytes stay in the published record.

A move that is refused or not confirmed refuses the start with
`FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED` and
`COMPUTER_MUTATION_STORE_NOT_SETTLED`. A kill between any two steps leaves a
store the next fresh start settles. Nothing reads or removes
`computer-leftovers/`.

A stage file is kept because it can be the only copy of something: the result of
a command or an edit that ran and was never published, or a piece of a command's
output. It never holds the owner's files. It is kept outside the profile because
the previous release, to which an update can be rolled back, inspects the
Computer root, the journal and the profile by their exact names and lists nothing
beside them. The state directory is two above a Computer root the product laid
out (`go-core/computer`). A root anywhere else has none: nothing is written above
it and the start refuses with the stage file where it is.

A kill while a command's output is saved also leaves published chunks that no
terminal result names. The history qualifier admits such a chunk only under its
own key and only while the record of its process is still the v4 reservation:
the command stays unknown, a write keeps the earlier-write warning, and no read
returns the chunk as a result. A chunk with no parent, or below a terminal that
does not name it, still refuses. The fresh start, the staging baseline and the
self-test inventory read through this one qualifier, so none of them refuses
that store later; the preserved inspections and the retention planner (which
nothing calls yet) are unchanged and refuse an unnamed chunk.

Builds that no release carried kept these files in `mutations-leftovers/` inside
the Computer root, where the recovery inspections refuse them. Only a Dev profile
can hold that directory. The fresh start moves its files to `computer-leftovers/`
and removes it, when it is a private directory that holds only private stage
files of one name each. Otherwise it stays as it is.

No other reader moves anything. The staging baseline, the closed-store and
preserved inspections and the self-test inventory still refuse over a stage file.
The folder journal reads only `mutations/` and refuses while the stage file of
the record it wants is there. What Chat's closed-host recovery admits in the
Computer root is in
[access](../../access.md#closed-profile-recovery).

## Preselected owner Completed observation

Known limitation: the separately selected preserved-record inspection and its
IPC contract remain limited to 128 records. Fresh-start history inspection does
not change that recovery limit or grant permission to replay an unknown effect.
The fresh inspection streams the namespace and reads each record once, and once
more only one that had changed just before (below). Three limits are separate:

- **Aggregate.** There is no limit on the number of retained files or on their
  total size. What stays in memory is, per record, its key and the stamp of its
  file; a decoded record stays only while a later check asks for it (an
  unfinished process, a scratch folder and its cleanups, a self-test, an output
  chunk that has not met its terminal). An ordinary settled write leaves nothing
  else. A store of 24 MiB of output records keeps under 1/32 of that live after a
  full collection.
- **Per record.** Each record is still capped at 64 KiB (`maxRecordBytes`),
  must be a private (mode 0600, owner, one link) regular file of at least one
  byte, and is read under a stable stat. A larger or malformed record refuses.
- **Readers.** At most a batch of 256 records is in memory, read and decoded by
  no more than eight readers, so no more than eight record descriptors are open
  at once and the inspection runs within a descriptor limit of 128.

It lists the directory in batches. The names are checked first, so a name that is
not a record key (a leftover stage file, for example) refuses before any record
is opened; the listing that looks for stage files does that under the same hold
of the writer lock. A second listing reads each record, decodes it once, keeps no
record bytes and closes it. A record says its schema version and kind at the
start of its canonical line, which chooses its decoder; every decoder requires
the whole canonical line. Records are counted one at a time in the order of the
listing, and every group check (a cleanup child with its scratch parent, an
output chunk with the terminal that names it) holds in any order. A record that
cannot be observed outranks one that fails qualification. The write that the
cleanup of a scratch file undoes is the one record read a second time.

A last listing requires the same names, each still the same unchanged file:
device, inode, size, modification and change times. A file system stamps those by
its clock tick, so a record that had changed within 100 ms before it was read, or
is stamped ahead, is read once more and compared by its digest; for every other a
writer that ignores the lock is seen by what it does to the file's stat.
The state root and the journal directory must be unchanged, which is checked
before and after each listing of the names and at the end. Every refusal other than the two former
aggregate limits is unchanged: a malformed record, a record that is not private
or not a regular file, a foreign identity, an orphan or incomplete output
publication and cancellation. Native qualification covers a store past 4,096
files and 64 MiB at a descriptor limit of 128, agreement with the earlier
hold-everything inspection, one read per record, and the refusal order under
several faults.

A start grows linearly with the store. `TestFreshStartAtScale` in
`inventory_test.go` times it over synthetic records when `-fresh-scale` names the
counts. The size of the store does not bound a start: the inspection counts what
it has listed and read, and the desktop waits for as long as the count grows (see
[a start that still reads](../../../../../startup-recovery.md#a-start-that-still-reads)).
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
cancellation, including when the original context's timer lags. The native path
reuses `inspectBoundedNative` and `observeSettledRecords`, opening only existing
state under the original exclusive mutation lock with retained pins. It never
opens a mutable repository, creates a lock, writes, repairs, syncs, deletes or
poisons a store. Darwin is the product platform and Linux a
[test target](../../mutation.md#native-publication-and-ownership-limits); other
platforms return unavailable.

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
Explicit flag `-owner-inspection-native` enables disposable
actual filesystem fixtures for 1..128 bounds, lock retention through final checks,
record replacement, extra inventory, relocation, metadata and cancellation
refusal, and preservation without writes/fences/repair. Every owner-inspection
fixture lives in the test's temporary directory and is removed with it, also
after a failure. These synthetic records are neither successful app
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
