# Computer folder commands

## The Go owner (not yet called)

Go has a complete owner of the folder commands that nothing calls yet; the
desktop still runs them as before.

- `domain/folder` holds the refusal codes and their mapping, the lifetime of a
  pick (5 minutes) and of an edit preview (10 minutes), the input rules and the
  admission.
- `app/services/folder` is the one owner from the click to the saved result:
  discard and pick, add, check, verify, the withdrawal of vanished folders, list,
  search, the preview, approval and cancel of one edit, its observation and
  acknowledgement. It answers done, refused (nothing was written or sent) or
  unknown.
- `desktop/folder` composes it with the settings owner, the browsing contract of
  the publication in force at the asked generation and the edit delivery;
  `infra/repos/folder` measures a saved root and reads the desktop's own
  mutation journal.

The desktop keeps the native folder and file pickers, the native consent and the
display, and passes its own admissions as facts: Agent, connector operation
reserved, Quit, another workspace change reserved. A running connector is asked
of a port.

Facts are given once per call. Where the desktop asked them again after an
inspection, it now has to hold its `authority-change` reservation for the whole
call: Agent admission and connector start take the same reservation, so neither
can begin meanwhile. The connector process is still asked again right before the
write.

`tests/integration/folder-cases.test.ts` records every path of these commands
from TypeScript, over the core that writes the settings, with the calls in order
and the digest of the settings file;
`tests/integration/folder` replays the rows against the Go owner.

Kept as the desktop has it:

- An acknowledgement needs the outcome offered in this process.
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
  browsing contract, the edit delivery and the native mutation only require it to
  be well formed.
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
  that cannot be read is acknowledged as before. The desktop still clears such an
  edit whether or not its mark was written (`apps/desktop/configuration/computer.ts`).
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
- A label or an identifier the file cannot carry is refused before the writer is
  asked.
- A refusal after a legacy folder was bound is answered as done with its code,
  because the binding was written.
- Quit is read at the start of the call only. The desktop read it again right
  before the write of a withdrawal. This ends at the switch.

## The switch

It follows the settings document's switch or is part of it
([settings rules](settings.md)): these commands write through the Go owner.

One method per operation; each request carries the other facts, each answer the status,
the code, the evidence and the document. `serve` composes the service over the
attached settings owner.

At the switch `Closed` and `Agent` stop being request facts. They come from the
`Admissions` port of the authority owner (`Closed` and `AgentActive`, over facts
the desktop pushes; it arrives with that owner and is not imported yet), and are
asked again right before a write. The difference "Quit is read at the start only"
ends there.

| Desktop today                                                                                                               | Becomes                                                                                                                                                                               |
| --------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `computer.choose-workspace` (`configuration/computer.ts`)                                                                   | `Discard`, the native picker and measurement (`configuration/workspace.ts`), `Pick`.                                                                                                  |
| `computer.add-workspace`, drained (`configuration/drain.ts`)                                                                | The drain stays in the desktop; `Add` runs inside it.                                                                                                                                 |
| `computer.check-folder`                                                                                                     | `Check`.                                                                                                                                                                              |
| `computer.verify-workspace` from the window, `boot/quit.ts` (startup resume) and `configuration/recheck.ts`                 | `Verify`. The recheck keeps its loop and passes the expected revision and the identity it confirms.                                                                                   |
| `withdrawDriftedWorkspaceChecksAtLaunch` (`boot/startup.ts`)                                                                | `Withdraw`. The desktop resumes a connector only when the answer is settled, and logs the drifts.                                                                                     |
| `computer.list-workspace`, `computer.search-workspace`                                                                      | `List`, `Search`.                                                                                                                                                                     |
| `computer.prepare-workspace-edit`                                                                                           | `Prepare`; without a waiting preview the desktop opens the file picker and calls `Preview`.                                                                                           |
| `computer.apply-workspace-edit`, `computer.cancel-workspace-edit`, `computer.observe-workspace-edit`, `…ack-workspace-edit` | `Apply`, `Cancel`, `Observe`, `Acknowledge`. The desktop keeps its `workspace-mutation` reservation around the call, for the update admission, and does not report it as another one. |

Deleted by the switch: the folder cases of `configuration/computer.ts` with the
pending pick and preview; the launch withdrawal of `configuration/workspace.ts`
(its picker and measurement stay); the refusal tables and edit result mapping of
`configuration/files.ts`; `configuration/drift.ts`; `core/workspace.ts`; the
folder writers of `configuration/product.ts` (`addWorkspace`,
`recordFolderAccessCheck`, `bindWorkspaceRootIdentity`,
`recordComputerVerification`, `withdrawDriftedWorkspaceChecks`,
`clearPendingWorkspaceEdit`, `releaseWorkspaceEditLease`); and, where no other
caller remains, the browsing and edit delivery wire methods.

What the switch composes, all in `desktop/folder` but the last: `Published` for
`Browse.Open` and `Edits.Publication`; `NewEdits` over the mutation owner and
`Slots`, which stores the pending edit through the settings owner; and `Journal`
of `infra/repos/folder` over the desktop's `workspace-mutations` directory. A
mutation owner composes one delivery, so `NewEdits` takes the place of the one
`boot` composes over the desktop's store, not a place beside it.
