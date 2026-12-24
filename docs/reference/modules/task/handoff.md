# Task handoff

The `handoff` application service lets the participant of a granted connector see
the owner's coding tasks that no Chat turn started, and start one. It adds no
store and no provider engine: tasks, operations and receipts are those of the
Task journal. No composition builds it yet, so no released method reaches it.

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

The desktop window has a switch for each approved folder and a list of started
tasks behind a typed port, `apps/desktop/window/handoff.ts`. No build lends that
port, so the window shows none of it.
