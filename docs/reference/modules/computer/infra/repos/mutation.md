# Computer private mutation repository

Go adapter for the record format of the former TypeScript mutation store.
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
the previous release, which can be installed over this one, inspects the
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
that store later. The retention planner, currently unused, still refuses an unnamed chunk.

Builds that no release carried kept these files in `mutations-leftovers/` inside
the Computer root. Only a Dev profile can hold that directory. The fresh start moves its files to `computer-leftovers/`
and removes it, when it is a private directory that holds only private stage
files of one name each. Otherwise it stays as it is.

No other reader moves anything. The staging baseline and the self-test inventory
still refuse over a stage file. The folder journal reads only `mutations/` and
refuses while the stage file of the record it wants is there. Fresh and staging
admission still evaluate retained process evidence and refuse uncertain writes.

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
