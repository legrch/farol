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
belongs to the same owner, has no Chat parent, and has exactly the granted
binding: project, folder, model and policy. Every other task answers
`TASK_NOT_FOUND`, as one that never existed.

The caller and the live grant are asked before anything is read and again before
the answer is given. For a change they are also asked when the intent is stored
and last before the write to Codex.

One thing is told across grants. A create is refused with `TASK_PROJECT_BUSY`
while any task writes to the same folder, whoever started it. The refusal names
no task.

## Lost answers

An operation is claimed for one call at a time; a second call meanwhile gets
`TASK_OPERATION_IN_PROGRESS`. A stored operation answers with its receipt, in
this engine run or a later one, and is never sent again. The same ID with other
content is `TASK_OPERATION_CONFLICT`. A journal that cannot be read answers
`TASK_OUTCOME_UNKNOWN`.

A create whose answer was lost stays pending, and keeps its folder busy. Look in
Codex to see what became of it. Nothing here settles it yet.

A create also names the Git revision the caller saw. Another one is refused with
`TASK_REVISION_CHANGED`. This is a check at one moment, not a lock.

## Not built yet

Message, continue, stop, and settling a lost answer by reading Codex. The
lifetime already accepts these actions at its write boundary.
