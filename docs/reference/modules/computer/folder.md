# Computer folder commands

## The Go owner

Go owns the folder commands; the desktop asks and shows. No TypeScript decides,
records or reads a folder for them, and there is no other path: without a core
each of them answers `SETTINGS_UNAVAILABLE`.

- `domain/folder` holds the refusal codes and their mapping, the lifetime of a
  pick (5 minutes) and of an edit preview (10 minutes) and the input rules.
- `app/services/folder` is the one owner from the click to the saved result:
  discard and pick, add, check, verify, the withdrawal of vanished folders, list,
  search, the preview, approval and cancel of one edit, its observation and
  acknowledgement. It answers done, refused (nothing was written or sent) or
  unknown.
- `inbound/rpc/folder` serves it, one `computer.folder.*` method per operation, under
  the contract `api/proto/computer/v1/folder.proto`.
- The owners answer its other ports, each as `Folders`: `app/services/settings`
  the record, `app/services/browse` the reads and `app/capabilities/delivery` the
  edit, the last two under the publication in force at the asked generation, which
  `app/services/publication` answers. `infra/repos/folder` measures a saved root
  and reads the journal the desktop wrote itself before it delivered edits through
  Go.

The desktop (`apps/desktop/configuration/computer/folder.ts`) keeps the native folder and
file pickers, the native consent and the display. What a command asks of the
Quit and the connector's slot it asks of the
[owners in Go](authority.md#the-desktops-facts), once per call; no request says
it. A running connector is asked of the tunnel owner, again right before a write.

An add, a verification and the launch check hold the one
[reservation](authority.md) of the authority for the call, so no connector start
or other change begins meanwhile; where another holds it they are
refused with `AUTHORITY_CHANGE_IN_PROGRESS`. An edit is
[entered](authority.md#the-desktops-facts) under its own operation while it runs,
the same entry that the desktop makes for it: a quiet drain, a Quit or an update
that came first refuses it with `WORKSPACE_MUTATION_IN_PROGRESS` before anything
is sent, and none of the quiet drains begins beside it.

Each call is made once. A lost answer is told as unknown
(`SETTINGS_WRITE_FAILED` for a saved change, `WORKSPACE_READ_FAILED` for a read,
`WORKSPACE_MUTATION_OUTCOME_UNKNOWN` for an edit) and is never sent again. The
launch check is no call of its own: Go makes it inside the
[launch of the connection](connector.md#what-the-desktop-asks), once for each
engine.

An edit gives Go 14 seconds and is waited for 30: its hold and its record end
after that deadline, and ending the hold waits for no other settings change. The
desktop keeps the marker of a waiting preview, which holds an update back, while
Go may still have the preview. A cancel drops it when Go knows no such preview or
the core that held it is gone.

## A folder on a volume that hangs

A file system call on a dead network volume never returns and cannot be
cancelled. A command reads folders within one bound of 20 seconds
(`app/services/folder/read.go`) and then answers. The read runs on beside it;
what it finds later is dropped, and it writes nothing: no record and no renewal
of the approval, for the read is told to end. Nothing is withdrawn because of a
time-out, and the reservation and the connector's slot are given back with the
answer.

| Command      | Read within the bound                 | Answer at the bound                                                                                   |
| ------------ | ------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| add          | the measurement of the picked folder  | refused, `WORKSPACE_ROOT_CHANGED`, as for any failed measurement there                                |
| check        | the measurement and the inspection    | refused, `WORKSPACE_READ_FAILED`; unknown under that code once the inspection began                   |
| verify       | both measurements and the inspection  | refused, `WORKSPACE_VERIFICATION_FAILED`; unknown, `WORKSPACE_READ_FAILED`, once the inspection began |
| list, search | the listing or the search             | refused, `WORKSPACE_READ_FAILED`                                                                      |
| preview      | the identity of the chosen file       | refused, `WORKSPACE_READ_FAILED`                                                                      |
| launch check | the measurements of all saved folders | a folder not measured by then is unmeasured and keeps its check                                       |
| resume       | its measurement before its own check  | it waits and looks again: no attempt is counted and nothing is withdrawn                              |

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
- The window records delivery for every refusal that is the edit's own outcome,
  among them every code a failed record can be answered with, so a refused edit
  observed after a restart does not stay pending.
  `tests/fixtures/stored-edit-refusals.json` names each stored code and its
  answer; the owner's test and the window's test both read it.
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
`publication.Folders` for the reads and the edit; `delivery.NewFolders` over the
mutation owner and `settings.Deliveries`, which stores the pending edit through
the same writer; `Journal` of
`infra/repos/folder` over the state directory's `workspace-mutations`; and the
roots of this machine. A mutation owner composes one delivery, so this is the
only one: retirement freezes it in process, and no wire method delivers, observes
or acknowledges an edit beside these commands. An edit of unknown outcome holds
the next edit until the folder of that one passed a check, and it holds the
retirement until its own folder passed a check after it or is no longer approved.
The retirement then reads the outcome once more: an edit whose end the journal does
not hold durably still leaves it unconfirmed.
A launch without mutation storage refuses an edit before anything is saved.

| Window command                                         | Owner calls                                                                                                          |
| ------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------- |
| `computer.choose-workspace`                            | `Discard`, the native picker and measurement (`configuration/computer/workspace.ts`), `Pick`.                        |
| `computer.add-workspace`                               | `Add`, inside `computer.authority.change`.                                                                           |
| `computer.check-folder`                                | `Check`.                                                                                                             |
| `computer.verify-workspace`                            | `Verify`, inside `computer.authority.change`. The recheck passes the expected revision and the identity it confirms. |
| launch (`connector/launch.ts`)                         | `Withdraw`, by the launch in Go. A connector resumes only when it settled; the desktop logs the drifts it is told.   |
| `computer.list-workspace`, `computer.search-workspace` | `List`, `Search`.                                                                                                    |
| `computer.prepare-workspace-edit`                      | `Prepare`; without a waiting preview the desktop opens the file picker, then `Preview`.                              |
| apply, cancel, observe and acknowledge of an edit      | `Apply`, `Cancel`, `Observe`, `Acknowledge`.                                                                         |

`Closed` is what the desktop pushed to the owner of its
[facts](authority.md#the-desktops-facts).

The desktop has no other way to add, verify or bind a folder: the settings route
[reads none of these kinds](settings.md#how-the-desktop-asks). Tests that only
stand a state up write through `tests/fixtures/settings-owner`, over the same
owner and while no core holds the file.
