# Task handoff

The `handoff` application service lets the participant of a granted connector see
the owner's coding tasks that no Chat turn started, and start one. It adds no
store and no provider engine: tasks, operations and receipts are those of the
Task journal. Composition builds it only where a launch turns it on, and no
launch can yet: there is no flag and no setting for it.

## Where it is composed

A launch with the selected Codex read carries the two rights of the handoff,
`see` and `control`. Both are off. Without `see` no method is registered and
nothing of the handoff is built; a call answers `capability_unavailable`.

- The methods are registered on a connector slot only, never on the host pipe.
  `see` registers catalogue, list, status, result and operation; `control` adds
  create. Message, continue and stop are not registered.
- Every call takes a lease of its slot and asks that the slot still has a
  publication, before the operation, inside it and again before the answer. A
  change asks the publication before it reads the grant, and takes a write lease
  unless the granted sandbox is known to be `read-only`.
- The grant is read from the live publication on each call. An approval policy
  other than `untrusted` or `on-request` gives no grant.
- The selected read and the handoff share one Task lifetime and one scratch
  directory, so the journal is opened once. It opens on the first call of either.
- At the end of a run and before retirement the selected read takes no more
  reads, then the handoff takes no more calls. It waits up to five seconds for a
  change under way, ends the lifetime, which cuts the reads, and joins every
  call, all within nine seconds. Then the selected read ends and lets go of the
  scratch, and only then the publication is withdrawn and the connector shut
  down.
- What did not end or return in time leaves the end unknown, and so does an
  opening that was not plainly refused. The scratch is then not released. A call
  that meets such an opening answers `TASK_OUTCOME_UNKNOWN`.

The answer to a create follows its receipt: `outcome_unknown` answers `unknown`
and a refused receipt `refused`, both with the data. A caller that lost its lease
or publication during a call gets no data; a change that ran answers
`TASK_OUTCOME_UNKNOWN`, whatever it met, or `TASK_OPERATION_IN_PROGRESS`.

## Words

- **Operation ID:** chosen by the caller for one request. A repeat with the same
  ID is the same request.
- **Task ID:** `t-` and 24 hexadecimal digits, derived from the profile and the
  operation ID of the create.
- **Dispatch ID:** the operation ID of the create or continue that started the
  current turn.
- **Accepted:** the intent is in the journal. **Started:** Codex answered with a
  turn. The two are never the same field.

## Who sees what

A route gives two separate rights, `see` and `control`. A task is shown when it
belongs to the same owner, has no Chat parent, and has the granted binding:
project, folder, model and policy. Every other task answers `TASK_NOT_FOUND`, as
one that never existed.

A folder is bound by its path. Device and inode numbers are diagnostic, and a
reboot may change them. Tasks from before are then still listed, observed and
read, and their operations still answer. They cannot be changed: Codex is written
to only under the binding a task was started with, so they offer no action.

The caller and the live grant are asked before anything is read and again before
the answer is given. For a change they are also asked when the intent is stored
and last before the write to Codex. What the started turn reports later is stored
under the grant alone.

One thing is told across grants. A create is refused with `TASK_PROJECT_BUSY`
while a task writes to the same folder, or may, whoever started it. The journal
checks that in the update that stores the create. The refusal names no task. A
Chat does not ask the same: it can start a task in a folder that is busy.

## What is seen now

Status and result observe a running turn. An answer without `Observed` is what
was stored last: Codex did not answer, or another call was observing or changing
a task at that moment. A list always comes from the journal. When the journal
cannot tell whether its last write arrived, the list is `TASK_OUTCOME_UNKNOWN`.

## Lost answers

An operation is claimed for one call at a time; a second call meanwhile gets
`TASK_OPERATION_IN_PROGRESS`. A stored operation answers with its receipt, in
this engine run or a later one, and is never sent again. The same ID with another
project or message is `TASK_OPERATION_CONFLICT`. A journal that cannot be read answers
`TASK_OUTCOME_UNKNOWN`.

A create whose answer was lost stays pending, and keeps its folder busy. Look in
Codex to see what became of it. Nothing here settles it yet.

A create also names the Git revision the caller saw. Another one is refused with
`TASK_REVISION_CHANGED`. This is a check at one moment, not a lock. The revision
is not stored, so a repeat is answered whatever revision it names.

## Not built yet

Message, continue, stop, and settling a lost answer by reading Codex. The
lifetime already accepts these actions at its write boundary.
