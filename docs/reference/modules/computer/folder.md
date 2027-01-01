# Computer folder commands

## The Go owner

Go owns the folder commands; the desktop asks and shows. No TypeScript decides,
records or reads a folder for them, and there is no other path: without a core
each of them answers `SETTINGS_UNAVAILABLE`.

- `domain/folder` holds the refusal codes and their mapping, the lifetime of a
  pick (5 minutes) and of an edit preview (10 minutes) and the input rules.
- `app/capabilities/folder` owns what is picked, added and measured of a folder:
  discard and pick, add, check, verify, identification and the withdrawal of
  vanished folders, with the bounded reads and the account of the roots that
  hang. The authority's owner, the connection, the guide and the resume have it
  through their ports. It answers done, refused (nothing was written or sent) or
  unknown.
- `app/services/folder` owns list, search, and the preview, approval, cancel,
  observation and acknowledgement of one edit. It reads folders through the port
  `FolderReads`, which the capability answers.
- `inbound/rpc/folder` serves it, one `computer.folder.*` method per operation, under
  the contract `api/proto/computer/v1/folder.proto`.
- The owners answer its other ports: `app/capabilities/settings` as `Folders` the
  record, `app/capabilities/delivery` the edit, and `app/capabilities/browse`
  the reads. The reads and the edit are under the
  publication in force at the asked generation, which `app/capabilities/publication`
  answers. `infra/repos/folder` measures a saved root
  and reads the journal the desktop wrote itself before it delivered edits through
  Go.

The desktop (`apps/desktop/configuration/computer/folder/commands.ts`) keeps the native folder and
file pickers, the native consent and the display. What a command asks of the
Quit and the connector's slot it asks of the
[owners in Go](authority.md#the-desktops-facts), once per call; no request says
it. A running connector is asked of the tunnel owner, again right before a write.

An add, a verification and the launch check hold the one
[reservation](authority.md) of the authority for the call, so no connector start
or other change begins meanwhile; where another holds it they are
refused with `AUTHORITY_CHANGE_IN_PROGRESS`. An edit is
[entered](authority.md#the-desktops-facts) under its own operation while it runs,
the same entry that the desktop makes for it: a quiet drain or a Quit
that came first refuses it with `WORKSPACE_MUTATION_IN_PROGRESS` before anything
is sent, and none of the quiet drains begins beside it.

Each call is made once. A lost answer is told as unknown
(`SETTINGS_WRITE_FAILED` for a saved change, `WORKSPACE_READ_FAILED` for a read,
`WORKSPACE_MUTATION_OUTCOME_UNKNOWN` for an edit) and is never sent again. The
launch check is no call of its own: Go makes it inside the
[launch of the connection](connector.md#what-the-desktop-asks), once for each
engine.

An edit gives Go 14 seconds and is waited for 30: its hold and its record end
after that deadline, and ending the hold waits for no other settings change.

## A change of access

The window sends one command, `computer.guide-folder`, and shows its answer. The
engine follows it in `app/services/guide`; the order of the steps and what a saved
document proves are rules of `domain/access`.

- The request identifies the folders, generations, build and connection the owner
  saw when the controls were drawn. A picker or removal may continue only
  across the acknowledged folder change with the same connection and rights.
  A mismatch ends the run as `changed`. Missing or unsettled settings give
  `unknown`.
- After an acknowledged addition or removal the window sends `continues` with
  `addition` or `removal` and, if present, the runtime generation from before
  that command. The previous runtime can only disprove a fresh start. Only an
  admitted addition can use the folder owner's matching ID and generation once
  to inherit commands from the other folders. A plain check cannot use that pick,
  and a second pick of an approved folder ends it.
- The guide stops a live connection once. It withdraws access, commands and Git
  history before granting access or changing file policy. It then verifies the
  folder, approves Git history with its own verification and checks the other
  folders. It skips steps already satisfied. Each step retains its own admission,
  journal and record.
- Each grant and measurement carries the computer generation the plan read.
  The settings owner checks it inside the write turn. The folder owner checks
  it before measuring and binds the record to that scope. Setup progress alone
  can change the settings revision without invalidating the plan. After a
  refusal the guide reads the settings again to detect a changed scope.
- After an unknown file edit has been delivered, only a plain check can
  settle its saved mark. The window blocks grants and continuations. The
  owner can still withdraw access or disconnect.
- Before submitting a withdrawal, the desktop records the corresponding
  settings change for publication to a replacement engine. A lost answer
  cannot restore the wider saved permission. A second guide during a run
  receives a busy refusal, including a withdrawal. The window reports that
  refusal and never queues the request.
- If consent changed or a step failed or became uncertain, the guide still sends
  each outstanding withdrawal once and preserves the first failure. Command
  withdrawals need no generation. The writer refuses a level above the choice
  it rereads. Invalid input and closing the service admit no further step.
- After every folder passes, a guide may return a ready connection it stopped.
  Only the continuation of a change that itself found a connection can return the
  one that change stopped. An explicit switch to Full continues no change, so
  it also returns a connection that an earlier change left stopped, and one
  that its own stop ended although it was not ready.
  The resume owner spends this permission before starting. A plain check can
  still report that an earlier change left the connection stopped. An owner's
  Disconnect takes precedence over every such start.
- Full first stops a live connection and writes the command level. Only a
  confirmed write without a caveat restores anything: the check of each folder
  that has an identity, without binding another or approving Git history, then
  the connection. A scope that moved right after the write restores nothing and
  the run ends as `done`. The engine sets `saved` when the
  write of Full is confirmed. Later observations carry it so a window opened
  during restoration can report what was saved even if restoration fails.
- A lost answer ends the run as `unknown`. No step is repeated. A new request
  reads the settings owner's current document. Only a lost Stop holds later
  requests until the owner confirms a Disconnect registered after that Stop.
- A run belongs to the engine: closing the window does not end it. It keeps no
  record of its own, and an engine that ends continues nothing after a start.
  At the close it takes no further step, the connection withdraws a start under
  way, and then the step is waited for.

`ObserveGuide` reads the state of one operation and starts nothing. The window asks
it at each refresh for an operation whose answer it lost, and the log records no row
for the question. After three minutes the desktop stops waiting in the
foreground. It retains the operation ID for Refresh status. A settled settings
read and a matching observation restore the result, including the failing
folder and whether the connection stayed stopped. The original lost reply
remains in history. If the engine still holds a lost Stop it names that step
again so the window can offer Disconnect.

## A folder on a volume that hangs

A file system call on a dead network volume never returns and cannot be
cancelled. A command reads folders within one bound of 20 seconds
(`app/capabilities/folder`) and then answers. The read runs on beside it;
what it finds later is dropped, and it writes nothing: no record and no renewal
of the approval, for the read is told to end. Nothing is withdrawn because of a
time-out, and the reservation and the connector's slot are given back with the
answer.

| Command      | Read within the bound                                 | Answer at the bound                                                                                                                                                         |
| ------------ | ----------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| add          | the measurement of the picked folder                  | refused, `WORKSPACE_ROOT_CHANGED`, as for any failed measurement there                                                                                                      |
| check        | both measurements and the inspection share 20 seconds | unknown, `WORKSPACE_READ_FAILED`, if the inspection times out. A failed or timed-out measurement before or after inspection is refused with `WORKSPACE_READ_FAILED`         |
| verify       | both measurements and the inspection share 20 seconds | unknown, `WORKSPACE_READ_FAILED`, if the inspection times out. A failed or timed-out measurement before or after inspection is refused with `WORKSPACE_VERIFICATION_FAILED` |
| list, search | the listing or the search                             | refused, `WORKSPACE_READ_FAILED`                                                                                                                                            |
| preview      | the identity of the chosen file                       | refused, `WORKSPACE_READ_FAILED`                                                                                                                                            |
| launch check | the measurements of all saved folders                 | a folder not measured by then is unmeasured and keeps its check                                                                                                             |
| resume       | its measurement before its own check                  | it waits and looks again: no attempt is counted and nothing is withdrawn                                                                                                    |

The measurement of the resume also ends when the core closes, so that a Quit does
not wait for it.

While a read that was given up still runs, no other read of that root begins:
each command is refused at once with its code above, having read and recorded
nothing, an approved edit is refused as `WORKSPACE_MUTATION_FAILED` before
anything is saved or sent, and the launch check names the folder unmeasured. A later launch check waits for
the look already under way there and starts no second one. Reads of a root that
are within their bound do not refuse each other.

The desktop waits 16 seconds for a list, a search and a preview, so there it
reads a lost answer as `WORKSPACE_READ_FAILED` before Go answers. Only that call
is lost: the core and the connector go on.

The desktop measures the folder itself at a pick
(`apps/desktop/configuration/computer/workspace.ts`): that identity is what the add
compares with, so it stays with the dialog. It is bounded at 10 seconds, after
which the pick is `invalid`, as for any failed measurement there, and the add is
refused. The calls are left to run and what they find is dropped; while they do,
the same folder is refused at once and not measured again. While the calls of two
folders hang, every pick is refused that way.

Not bounded is an edit already under way, which writes, and runs under its
request's deadline only as far as the file system honours it.

The recheck over an unknown file mark is the
[resume owner's](connector.md#the-go-owner-of-the-automatic-resume): after a
verification of its own that may or may not have been recorded it reads the
settings again, and they [settle it](settings.md#unknown-outcome). One that did
not end judged nothing: the resume makes one more and withdraws nothing for it,
whatever bound it met.

`tests/integration/folder` replays the recorded rows of
`tests/fixtures/folder-cases.json` and `folder-refusal-cases.json` against the Go
owner. The fixtures are frozen: they were recorded from the removed TypeScript
and nothing records them again. `tests/integration/go-core-startup.test.ts` and
`settings-switch.test.ts` run the desktop's commands over a real core.

Kept as the desktop has it:

- An acknowledgement needs the outcome offered in this process.
- Apply and Observe name the operation in `offered` when the engine holds a
  receipt for a result with a phase. For the historical journal, Observe offers
  every result except a pending result or a request that ended. The window
  acknowledges a confirmed offer matching both its command and the pending
  edit. This also covers every refusal in `tests/fixtures/stored-edit-refusals.json`.
- An edit of the desktop's own journal is answered from that journal: a completed
  or failed record as it says, no record as never admitted, a prepared or unknown
  record as unknown with the mark on the Computer. A record that cannot be read
  safely (a link, a second name, a file or directory of another user or open to
  one, a write left behind, anything the strict shape does not name) stays
  unknown, and nothing is written or removed.

Decided differences:

- Folders are bound by path: another device or inode at the same path is
  diagnostic only, in a search and in an edit preview too. The desktop compared
  the saved pair in those two, so after a device renumbering it answered
  `WORKSPACE_ROOT_CHANGED`. Nothing below them refuses for the saved pair: the
  browsing service, the edit delivery and the native mutation only require it to
  be well formed.
- A read that the approval does not let through, because none is published, it
  ended or it does not cover the folder, answers `SETTINGS_UNAVAILABLE`: the
  folder was not looked into. The desktop answered `WORKSPACE_READ_FAILED`, which
  sent the owner to a folder with nothing wrong. A check records nothing then and
  keeps the one before it, as a verification does; the desktop recorded a failed
  check. A time-out, a lost answer and a
  helper that failed are still failed reads.
- A path that the owner excluded answers `WORKSPACE_PATH_EXCLUDED`, in a list, a
  search, the preview of an edit and the file of a read-only task. It withdraws
  nothing: the folder stands. Below, both come as `AUTHORITY_PATH_DENIED`, and
  `Failure.Excluded` tells them apart.
- An inspection that may not have reached its end can have renewed the approval.
  A check or a verification that meets one is unknown and records and withdraws
  nothing; the desktop recorded a failed check. List, search and the preview of
  an edit only read and record nothing, so they keep answering as the desktop
  did, with `WORKSPACE_READ_FAILED`.
- The outcome of a historical record that is prepared or unknown is offered only
  once the Computer carries its mark. Where the mark cannot be written the look
  answers `WORKSPACE_MUTATION_RESULT_PENDING`, keeps the pending edit and tries
  again next time, and an acknowledgement is refused the same way while the mark
  does not stand. A write whose answer was lost is settled by reading the
  document. A folder that was removed meanwhile has nothing left to mark. A record
  that cannot be read is acknowledged as before.
- A completed historical record whose receipt names another file than the
  pending edit cannot be read. The desktop did not compare the two.
- Only a proven absence makes a folder gone: nothing at the path, no directory
  there, or a link on the way. The desktop read every failed `lstat` or
  `realpath` as gone. A folder that may not be opened is asked about its links
  by `lstat` alone. After any other failure it is not known: the launch keeps its
  evidence, names it and holds nothing back for it, a check answers
  `WORKSPACE_READ_FAILED`, a verification `WORKSPACE_VERIFICATION_FAILED`, and
  neither records or withdraws anything. An inspection that the system refuses
  still withdraws, as before.
- An edit, an observation and an acknowledgement go under the caller's request.
  Where it has ended and the delivery proves that nothing was sent or written,
  an edit is refused as `WORKSPACE_MUTATION_FAILED`, the two others as
  `WORKSPACE_MUTATION_RESULT_PENDING`; any doubt stays unknown. An edit is
  refused the same way where the delivery owner could not read its record:
  nothing was saved or sent, and the next call reads again. A record write
  is finished whatever becomes of the request, under its own limit of 10
  seconds, so that a saved document is not left unserved. The settings owner's
  turn and the file write itself take no context, so the limit does not reach
  them.
- A pick ends by either clock, monotonic or wall, as a preview does.
- An approval holds 32 folders and 32 excluded paths in all; the document holds
  64 folders and 32 paths per folder. An add to a list of 32 folders or more is
  refused with `WORKSPACE_LIMIT_REACHED`, and a change that would add excluded
  paths past 32 in all with `SETTINGS_INPUT_INVALID`, for which the window has no
  control. A folder that an older profile saved without an identity is held to
  the same limits when a check or a bind would add it to what is served. The
  desktop saved all of these and could then publish nothing. A document that
  already holds more keeps opening and taking changes, the folders page says why,
  and it serves no folder until it is within both limits.
- A label or an identifier the file cannot carry is refused before the writer is
  asked.
- A refusal after a legacy folder was bound is answered as done with its code,
  because the binding was written.
- Quit is read at the start of the call only. The removed launch check read it
  again right before the write of a withdrawal.
- A list and a search carry no settings state in their answer: a frame holds only
  so much, and neither writes anything.
- Without a core there is no launch withdrawal, and nothing resumes.

## What `serve` composes

`startFolders` (`apps/engine/boot/container/settings.go`) composes the commands for a launch
that serves a settings document: `Records` over the settings writer;
the publication of the root for the reads and the edit; the delivery of the
mutation owner over `Slot` of the settings owner, which the Settings step composed just
before and which stores the pending edit through the same writer; `Journal` of
`infra/repos/folder` over the state directory's `workspace-mutations`; and the
roots of this machine. A mutation owner composes one delivery, so this is the
only one: retirement freezes it in process, and no wire method delivers, observes
or acknowledges an edit beside these commands. An edit of unknown outcome holds
the next edit until the folder of that one passed a check, and it holds the
retirement until its own folder passed a check after it or is no longer approved.
The retirement then reads the outcome once more: an edit whose end the journal does
not hold durably still leaves it unconfirmed.
A launch without mutation storage refuses an edit before anything is saved.

| Window command                                         | Owner calls                                                                                                        |
| ------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------ |
| `computer.choose-workspace`                            | `Discard`, the native picker and measurement (`configuration/computer/workspace.ts`), `Pick`.                      |
| `computer.add-workspace`                               | `Add`, inside `computer.authority.change`.                                                                         |
| `computer.guide-folder`                                | `Guide`, then `ObserveGuide` until it ends. `Verify` and `Check` are steps of it.                                  |
| launch (`connector/launch.ts`)                         | `Withdraw`, by the launch in Go. A connector resumes only when it settled; the desktop logs the drifts it is told. |
| `computer.list-workspace`, `computer.search-workspace` | `List`, `Search`.                                                                                                  |
| `computer.prepare-workspace-edit`                      | `Prepare`; without a waiting preview the desktop opens the file picker, then `Preview`.                            |
| apply, cancel, observe and acknowledge of an edit      | `Apply`, `Cancel`, `Observe`, `Acknowledge`.                                                                       |

`Closed` is what the desktop pushed to the owner of its
[facts](authority.md#the-desktops-facts).

The desktop has no other way to add, verify or bind a folder: the settings route
[reads none of these kinds](settings.md#how-the-desktop-asks). Tests that only
stand a state up write through `tests/fixtures/settings-owner`, over the same
owner and while no core holds the file.
