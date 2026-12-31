# Change of the Computer's authority

## The Go owner

`app/capabilities/authority` answers whether a change may run now, stops the
connector where the change needs it, records each durable step, writes the
stopped settings and applies the change. `app/capabilities/reservation` has the
one reservation of the authority, and `app/services/authority` the holds that the
desktop keeps by name. The desktop asks them over
`computer.authority.change`, `hold` and `release` and does none of this itself:
see [what the desktop does](#what-the-desktop-does). `inbound/rpc/authority` serves the
calls over `api/proto/computer/v1/authority.proto`.

- `Change` takes the parsed command and the function that applies it. It answers
  done, refused (the change is not applied and nothing of the change itself was
  written or sent) or unknown. Unknown is never retried and no step is repeated.
  A change that answers none of the three is an unknown `SETTINGS_WRITE_FAILED`.
- The answer also says whether the connector was confirmed stopped and, of a
  drain, whether the stopped settings were written. Both can be true where the
  change was then refused or lost: the window then says the connection was
  stopped.
- `domain/admission` is the table of command kinds: what refuses each one, which
  change the authority and which stop a running connector themselves.
- One reservation has one holder: an authority change, or a connector
  start. A second is refused at once, never queued. `Hold` serves the
  starts; `ReserveKeyChange` serves the connector key change.
- A drain keeps one order: admit the original stop, stop and confirm the
  connector, `stop_ack`, `settings_intent`, the stopped settings (the settings
  owner's `Stop` turn), `settings_ack`, `cleanup_intent`, `cleanup_ack` with
  the digest of the named cleanup (no file is removed),
  `prerequisite_complete`, then the change. Whether the drain is still current is
  asked at the desktop's places.
- The settings and continuity services answer their ports themselves, and the
  package comments of the three owners state the lock order.

`tests/fixtures/authority-change-cases.json` holds each path of the desktop's
former route with its answer, the order of its calls, what the stop journal was
handed and the digest of the settings; `tests/integration/authority` replays
them, and kills a drain after every step over the real stop journal. They and the
receipt rows of `authority-change-digests.json`, which now pin the cleanup
digest alone, are not recorded again: the code they were recorded from is
deleted. Six rows were since edited by hand for a stop left unfinished: three
have a new answer, three gained a read of the stop journal. The removal of the
verification receipt was since taken out of the others by hand.

Where Go differs, on purpose:

- A change which only takes access away is no drain: a running connector is
  stopped by the ordinary halt, and the `halt:` rows hold its calls. See
  [taking access away](#taking-access-away).
- A drain of a connector opened under another generation than the saved settings
  name is refused with nothing stopped. The journal could never take the
  settings of that stop, and the original-stop owner refuses the generation
  where it used to replace it.
- A change that fails outside a drain is an unknown `SETTINGS_WRITE_FAILED`. The
  desktop let the failure reach its caller as an exception.
- The answer carries a status besides the code. It is refused only while the
  journal was asked to hold nothing: a drain that stops being current after the
  admission of its stop is unknown, under the desktop's code.
- A drain over settings, or over a continuity record, that cannot be read is
  refused `SETTINGS_UNAVAILABLE`, not as a change under way. A write whose end is
  unknown leaves the Access Store, which keeps that record, unread until the next
  start, so room on the disk alone does not end it.
- A drain that returns `CONNECTOR_STOP_UNCONFIRMED` has an unknown outcome.
- An admitted change runs to its end whatever becomes of the caller.

## Where an agent may work

`AgentWork` of `domain/authority` answers for one approved folder and one root.
Under **Full access**, meaning Full commands on both the approval and the grant,
a full shell, no exclusion anywhere and mutation ownership, the root is the
approved folder or a folder inside it, and neither Git metadata nor Git history
approval is needed: Full access is the owner's consent for agents and for the
history of a repository inside the folder. In every other case the root is the
approved folder itself, it has Git metadata, and its history is approved unless
both command levels are Off. Containment is by name; whoever asks proves the
folder physically.

The answer names the Git common directory only for the approved folder itself.
Without one, a Task route is refused: publication, the project catalogue and
create stay closed for a repository below the approved folder.

Beside that it answers whether the participant may be told what is `Stored` of
work in the root: it executes nothing, so it asks for no command mode, history,
shell, network, write access or mutation ownership. It holds for the approved
folder or a folder inside it, where the approval and the participant's scope of
the whole of it, both current, of one owner, computer, generation and file policy,
give read access and the Read capability, and nothing is excluded there.

## Taking access away

Removing a folder, making one read only, withdrawing Git history, reducing the
command level and removing the chosen Codex only take access away. The settings
owner withdraws the approval before writing. An unconfirmed Stop, an unreadable
Stop marker or journal, or an effect with unknown outcome blocks grants but
allows withdrawals. The writer compares a command withdrawal with the current
saved level and refuses any increase, even if the display still shows a higher
level after a lost reply.

A connector that runs is stopped by the ordinary halt, as a Stop stops it, and
not by a drain: no original stop is journaled, so nothing is left to finish
where the halt is not confirmed, and the next such change is not held by this
one. A confirmed halt settles what was not confirmed before it. Where nothing
confirmed the stop, the success carries `CONNECTOR_STOP_UNCONFIRMED` and the
window says that the change is saved and the stop is not confirmed; a code the
settings owner gives its own success stays in its place, unless a connector that
ran was not confirmed stopped. The write is told the same and keeps the
connector on record as of unknown outcome, under the new generation, so that
Disconnect stays offered and a confirmed Stop settles it; a change that gives
access is refused over it.

A [stop left unfinished](#a-stop-left-unfinished) does not hold it either. The
authority store then refuses every read, so nothing is served: the narrower
settings are saved and nothing is published, and a restore makes no publication
while the stop restricts.

## A stop left unfinished

A drain that a death or a member that never left cut short stays in the stop
journal as it was: it is history, never completed, repeated or acknowledged
afterwards. Whom it binds:

- While the core that wrote it lives, the authority store refuses every read,
  stop, start and change. The settings stay readable: a publication is refused
  with `AUTHORITY_CHANGE_IN_PROGRESS`, nothing is served and a change that
  would move the approval writes nothing, unless it only
  [takes access away](#taking-access-away). The desktop starts over such a
  refusal. Any other change of the authority's own, the key change among them,
  and the owner's Disconnect, Connect and repair are answered
  `AUTHORITY_STOP_UNFINISHED`, and the window asks for a restart of Farol.
- A later core is not bound once its
  [fresh start](connector.md#the-desktop-calls) holds the lifetime alone and
  finds no shell command unproven. The release is held in memory only: a fresh
  start writes nothing of the journal. It gives the owner his saved settings and
  his Stop back, and says nothing about commands.
- A released stop still binds every start that is not the owner's own: the
  launch's resume, a resume after sleep, and a recovery are refused with `CONNECTOR_STOP_UNCONFIRMED`. The owner's Start connects over
  what the stop left, and then drops the entry, so that the launches after it
  resume as before. An automatic start refused for it first takes back the
  runtime an earlier run saved as running, unless it is drained: nothing runs,
  so the window offers Connect, and a later launch has nothing to resume. After
  a crash the desktop's Stop [comes before it](#after-a-crash).
- The store of the run before is free once its tunnel client's end is confirmed,
  where that core closed in order. After a kill the anchor ends the client
  shortly afterwards, and a client that survives can join nothing, for its
  contract is revoked.
- While a shell command is unproven the later core stays bound too. Such a
  command left a `shell-*` marker, which a fresh start renames to
  `unresolved-shell-*`; either counts. Versions up to 0.5.34 wrote them, this one
  writes none. There is no way out in the app: quit Farol, restart the Mac, which
  ends whatever the command left, and delete those files from the
  `execution-fence` folder under the profile's
  `secure-mcp-connector/computer-authority`.

### After a crash

Two rules take back a runtime that a dead run saved as running, in this order:

1. The desktop's. After an app that did not end cleanly, and after an engine that
   was lost while the owner's Stop or a change that stops the connector had no
   answer, it asks the new core for an owner's Stop of its own, before it tells
   the launch ([how](connector.md#the-go-owner-of-the-automatic-resume)). It asks
   without looking at the stop journal. That Stop runs over a released entry and
   leaves it: it says nothing about the change that was cut short. Over an entry
   that still binds, for a shell command that is not proven over, it is refused
   as everything else is.
2. The refusal above, for each automatic start that comes later over an entry
   that is still released: a launch after a clean run, a resume after sleep, a
   recovery. After the first rule it usually finds nothing
   saved.

What the owner sees after the app crashed, once it runs again:

| The tunnel client of the dead run | The desktop's Stop                | The window                                                                                        | Connect                                                                                                                              |
| --------------------------------- | --------------------------------- | ------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| has ended                         | done                              | not connected, offers Connect                                                                     | starts, and drops the entry                                                                                                          |
| still holds its lock              | unknown, after up to five seconds | the same: nothing of this core runs, so the saved runtime is taken back though the end is unknown | waits up to five seconds for the lock and starts; else its outcome is unknown, and Disconnect settles that once the client has ended |

Neither row needs another start of the app: a client that was left binds no start by
anything but its lock. Farol itself finishes the Stop of the second row
[once that client has ended](connector.md#tunnel-client-process), but does not
tell the desktop: until the owner connects or disconnects, a Quit is not
confirmed, and the next start of the app asks for the Stop again. A saved runtime of unknown outcome is not taken back over an end that is
unknown, so in the second row the window then offers Disconnect and not Connect.

The saved settings say what holds then. The interrupted change is not applied
for the owner; the publication of the saved settings restores the approval.

| Left at                                        | The settings file holds                      | The next fresh core                                  |
| ---------------------------------------------- | -------------------------------------------- | ---------------------------------------------------- |
| `admission_intent`, `stop_intent`, `stop_ack`  | what it held before the change               | releases it                                          |
| `settings_intent`                              | that, or the stopped settings: one whole one | releases it                                          |
| `settings_ack`                                 | the stopped settings                         | releases it                                          |
| `cleanup_intent`, `cleanup_ack`                | the stopped settings                         | releases it; the cleanup may be unrecorded           |
| `unresolved`                                   | as at the phase it was left at               | releases it                                          |
| `prerequisite_complete`, `refused_before_stop` | the stop is finished; the change may not be  | was never bound: a finished entry restricts no start |

The stopped settings record the connector as stopped and keep the folders and
their consent, so both documents are read as any other. A released entry is no
certificate.

The journal is bounded, to 32 entries and 128 KiB, and each change of the
folders under a running connector adds one. A new stop that does not fit takes
the place of the oldest entry that restricts nothing. One a recorded transition
names as its parent stays; where none can go, the new stop is refused. At most
one entry is unfinished: a released one goes in the write that admits a new
stop.

## A pending folder transition

A drain refuses while a folder continuity transition is recorded or restricts.
A change with the connector stopped does not ask. Only an earlier release wrote
such a transition, and nothing advances or qualifies it now: an unresolved or
committed one restricts for ever. Were the stopped route to refuse as well, the
owner would have no way left to change the folders.

## What the desktop does

`Apply` is a change of the Go settings owner, which is the only writer of the
document ([how the desktop asks](settings.md#how-the-desktop-asks)).

| In the desktop                                                                              | What it asks                                                               |
| ------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------- |
| A settings or folder command that changes authority (`configuration/computer/authority.ts`) | One `computer.authority.change`                                            |
| The key change, also inside save-and-connect                                                | `computer.custody.configure`, under the reservation of the custody service |
| Health check and app choice                                                                 | `computer.authority.hold`, kind `check`                                    |
| Quit and a settings command under way                                                       | `computer.desktop.facts`, pushed when they change                          |
| ChatGPT tasks, Codex host tasks and page edits (`host/admission.ts`)                        | `computer.desktop.enter` and `leave`                                       |

`configuration/request.ts` runs one command of the window: it is refused after
Quit began, counted while it runs, and its answer is
published once. `host/computer/authority.ts` pushes the facts first and asks only where Go
has them. A refusal shows its own code, `busy` and a held reservation read as
`AUTHORITY_CHANGE_IN_PROGRESS`, and an answer that is lost is unknown: the window
reads the settings again and nothing is sent twice. Without a core all of it is
refused. A hold granted after the desktop stopped waiting for it is ended at
once, as any other hold is, for nobody else would end it.

Go refuses it too: while the pushed facts say that the desktop quits, `Change`,
`Reserve` and a choice of a folder answer `AUTHORITY_CHANGE_IN_PROGRESS` and end
nothing. What was admitted before goes on to its end.

The desktop keeps no reservation of its own. What stays there admits its own work
only: Quit closes it, and the window sends one connector command at a time.

No step of a drain may call back into the desktop, so the facts are pushed.

- `computer.authority.change`, `hold` and `release` are `Concurrent` methods of
  the transport. A change lasts as long as a stop, and neither of the other two
  may wait behind it.
- Quit is pushed, and answered, before it goes on.
- `Closed` and the connector's `Unresolved` answer from memory,
  without a lock: a drain asks them inside the settings turn.

Two owners of the composition are there. `app/capabilities/lifecycle`
answers `ExecutionLifecycle`: a proof counts only where it is
of the revision the asker's own Stop answered. `app/capabilities/start`, the
start owner, answers `AuthorityStarts`: its state, and the
[one halt](connector.md#one-owner-of-every-stop) which stops the connector under
the original stop. `AuthoritySlot` is answered by the connector's one slot,
`AuthoritySession` by the session, and `Admissions` by the
[desktop's facts](#the-desktops-facts).

The key change has one owner of its reservation: `Configure` of the custody
service asks `ReserveKeyChange` before its gate, for the settings command and for
save-and-connect alike, and releases it after the settlement
(`app/capabilities/reservation` answers that port). `Change` only applies the command. The
folder commands that change what is approved run under the same reservation: an
approval and a verification are a `computer.authority.change` with `add` or
`verify`. The withdrawal of the folders that are gone holds it from before its
first look to its last write, inside the launch of the connection: `app/capabilities/folder`
takes it itself, over the port `ChangeReservation`, and gives it back before
anything starts. No host asks for that withdrawal by itself.

The desktop cannot admit, advance or refuse an original stop: the drain does, in
Go, and a restart reads the stop from the same journal.

## The desktop's facts

`app/capabilities/host` holds, in memory, what only the desktop knows, with its values and pure
rules in `domain/host`. `inbound/rpc/host` calls it, and it answers `Admissions`, `StartDesktop`
and `ResumeDesktop` itself. `serve` composes it. `host/computer/facts.ts` of the desktop is the
one place that measures and pushes: before the first owner's command, on each
change, and at Quit, where it waits for the answer. Quit waits at most two seconds and then stops the connector all the
same.

- `computer.desktop.facts` pushes the whole snapshot with a counter: Quit,
  configuration request, fresh session and the paths of the running app. An older
  or equal counter changes nothing and is answered `applied: false`. Quit alone
  closes the desktop's admission for good: it never opens again. Until the first
  push every answer is the careful one, so the desktop pushes before it opens
  admission.
- `computer.desktop.enter` and `leave` begin and end a ChatGPT task, a Codex
  host task or a workspace edit under the desktop's operation ID. The same ID
  asked again is the same entry, and leaving an unknown one is no error. The
  answer is `entered`, `busy` or `closed`; only `entered` entered anything.
- A quiet drain takes `Quiet` under the same lock as the entries: only where
  nothing is entered and no configuration request is under way, and
  until the stop and its record end every new entry is `busy`.
- The three methods are not `Concurrent`: they are served in the order they were
  sent and never refused for backpressure. Their handlers never block, but each is
  served after every earlier request that is not `Concurrent`, so a long call must
  stay `Concurrent`.

## The application bundle

The app, the engine and Computer run from the application bundle and attest it.
The facts carry `executable` and `directory`, and before each start of the tunnel
client `serve` confirms them with `Bundle` of `infra/clients/tunnel`. It remembers, when
it is composed, the bundle's directory, the Electron runtime and every path below
the engine's own directory, which the desktop verified before it started the
engine. Each recheck walks that directory again. It refuses another directory or
executable, a changed engine digest, an added or missing file or folder, a link,
a replaced file or a change of mode, size or modification time of a file:
`CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED`. For a folder it checks only the
device, inode, mode, owner and group, because macOS marks the folder of an app
that is opened. An engine outside an application bundle has no such check.

A task that begins during a quiet drain is refused with
`AUTHORITY_CHANGE_IN_PROGRESS`, and so is one that Go cannot be asked about. The
desktop admits it on its own side first and leaves both when it ends.
