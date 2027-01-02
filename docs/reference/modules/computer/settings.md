# Computer settings rules

Pure Go rules over the owner's saved Computer settings. They are values in and
values out: no file, clock, wire or port. They decide every Computer and
connector record change of the desktop; no settings format changed.

- `domain/snapshot` holds the saved values the rules read.
- `domain/approval.Derive` projects them into the approval the owner publishes.
  A folder without a verified identity is left out. A restricted
  shell requires `workspace`, the root-scoped file policy, a reachable Computer
  with no unknown outcome and a folder check of the same generation, build and
  folder object. With `full`, absent or entirely unbound folders yield a
  shell-only approval. Otherwise an entirely unbound selection stays unpublished.
- `domain/approval.Consent` and `Digest` give the canonical document and digest
  of the owner's choices. The digest is stored in the stop journal, so its bytes
  are frozen.
- `domain/settings` changes folders, machine choices and verification. A rule
  answers with a `Delta` of the changed fields, the zero `Delta` when nothing
  changes, or a `Refusal`. Fresh evidence moves the approval generation only
  when the derived approval changes. Every change withdraws a verification of a
  folder without identity. A folder that is a credential store of the owner's
  home, or inside one, cannot be approved, and neither can a root or restriction
  that is not a canonical path. Drift withdrawal refuses rather than
  drop a connector state that is still unknown.
- `domain/reduction` holds what the owner took away, `domain/proof` what was
  proven of a Codex and `domain/sighting` what the connector's page showed. Each
  reads `domain/settings`, which imports none of them.

The approval rows in `tests/fixtures/computer-approval-cases.json` and the
settings rows in `tests/fixtures/computer-settings-cases.json` were recorded while
TypeScript still decided and are frozen; only the
guidance text of an unknown outcome has changed since. The
domain tests replay both, and `domain/policy` replays the settings and connector
rows of every kind it knows through its own decoding and spelling. `load`, `apply`,
`retain` and `invalidate` are steps of those rules: no command names them.

## Commands

The saved choices in increasing order are `none`, `verification`, `workspace`
and `full`. A missing choice defaults to `none`. Only explicit consent to
`full` grants a shell with network access independent of folder selection
and verification. Folder tools still require their own approved paths and
access. A child grant can only keep or reduce the command level. The
desktop offers Off, Workspace only and Full access in one Commands selector.
It offers grants when a workspace is listed and the guide has settled state.
Off remains available while a grant is unconfirmed. Every saved Off advances
`computer.commandGeneration`, even when the level was already Off. A missing
number in older settings means zero. A same-level withdrawal preserves folder
checks and unresolved file evidence. Within one backend lifetime, an identical
Off request with the same operation ID returns its first answer.

The window sends the displayed level and command generation. The guide keeps
both in the original request, including in its journal. It checks consent as it
advances. The serialized settings writer refuses a grant when the number differs.
An older unfinished grant without a number cannot run. A new choice requires
the updated snapshot.

Full access requires confirmation and one conditional settings
write after any required stop. The confirmed write settles the choice. The
guide then restores what it withdrew: it checks the folders that have an
identity, approves no Git history and returns a connection that may be given
back, under the [folder rule](folder.md). A failed, changed or uncertain
restoration leaves Full saved and is reported as such: the window says that
Full access is saved and names the folder check or the connection that was not
restored. None of it is repeated without the owner. Workspace only retains its
guided checks. These source choices do not establish installed qualification.

A reduction blocks new starts before saving. When a save is uncertain, the
lower choice continues to limit the saved grant until the decision is resolved.

## How the desktop asks

`config.json` has one writer, in Go. `serve` opens the document in the launch's
state directory, migrates it before the first command and attaches the authority
of the approval it publishes.
The desktop writes nothing and judges nothing about the file.

`inbound/rpc/settings` serves the calls over `api/proto/computer/v1/settings.proto`:
`computer.settings.document.` +

| Method    | What it asks                                                                                                                                                                           |
| --------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `change`  | One change: its kind, the measured input, the time and, where it matters, the revision.                                                                                                |
| `publish` | Serve the approval of the saved document anew.                                                                                                                                         |
| `next`    | The next state newer than the named one, for the writes Go makes itself (edit delivery). It also starts the publication of an approval [left unpublished](#the-owner-of-the-document). |

Acknowledging an older delivery's pending edit and giving up a guarded edit have
no method: the [folder commands](folder.md) do both in Go. The
stopped document of an original stop has no method: the [drain](authority.md)
publishes it in Go.

`change` reads only what the desktop records itself: the general settings, the
setup's progress, the ChatGPT observation and the choice of the client and the
app. Every other kind is refused with
`SETTINGS_INPUT_INVALID` and reaches the rule through its owner in Go: a change
of the authority through `computer.authority.change`, the key through [custody](connector.md),
the runtime through the connection service and the confirmation through
`Prepare` of `app/capabilities/settings` after a successful status call on the
connector socket. A new kind is refused until this list admits it.

The Computer reads a Task route from saved settings. The desktop can remove it
with `clearCodexRoute` through `computer.authority.change`.

`publish` withdraws and publishes under the [reservation](authority.md) that a
start of the connector takes. The core of a connector serves only the publication
it began with, so while one runs or starts it is refused with
`CONNECTOR_STOP_REQUIRED`, and beside another holder with
`AUTHORITY_CHANGE_IN_PROGRESS`, having withdrawn nothing. The desktop asks it when
its core starts and for the preview of a picked file.

Every method but `next` consumes the request's operation ID before the effect,
for the backend's lifetime. A repeated one reaches nothing and is answered
`settings_document_repeated`, which the desktop reads as unknown.

Each command answers done, refused (nothing was written) or unknown, with the
state to show: its sequence, the document or why it cannot be read, and what the
approval serves. All of it is one snapshot, taken when the sequence last moved. A
publication with another fence means the one held before was withdrawn, also
where no state saying so was read. The document travels as its own bytes in
base64, so that the wire judges none of its numbers or its depth, and a document
of the file's size fits one frame; only the desktop's schema reads it. The desktop (`engine/bridge/computer/settings.ts`) applies a
state only when it
is newer than the one shown, so a late answer never replaces a later write, and
`settings/product.ts` keeps the last one as the value `snapshot()` returns.
It asks one change at a time and never a second time. A request that never left
is refused with `SETTINGS_UNAVAILABLE`; any other missing answer is unknown and
reads as `SETTINGS_WRITE_FAILED`, or the connector's unknown-outcome code, never
as a refusal. The next answer or start shows what the file holds. A call that
outlives its time is lost alone: the core goes on, the state its late answer
brings is shown and the window told, and a `next` not answered in time is
followed by another. A stop that meets such a wait ends as unknown, never as
stopped. A core that then leaves the client's own question unanswered too is
[ended](../../../desktop-core.md#wire-and-generation). Without a core
every change is refused and the last shown document stays readable. A retiring
core ends the wait with `settings_document_quiet`.

The window's snapshot may predate a write whose answer was lost, so a read
answers such a write only where it is settled: `next` with `settled` answers the
state once no change of the authority is under way, the writer's turn has been
taken and a write never read back was read from the file. Otherwise it says
`settings_document_unsettled` and the write stays held until a later Refresh.

`replaceDocuments` takes the link of a core started in place of a lost one. It
waits for the configuration's turn, so that a change under way ends, unknown, on
the link it was asked of; from then the old link shows nothing. Nothing composed
starts a second core yet.

When a run marker remains, the desktop asks Go to check the profile and
`config.json` before it archives the marker. The probe (`serve --check-settings`)
reads only. It refuses a newer profile, an unsafe or unreadable document and a
document that names a different Computer from the profile. A check that passes
answers one handshake, offers no method beyond the status and ends when the
desktop closes its pipe. It builds no tunnel client, Codex search or model
policy.

The native launch checks again. Go takes the Computer from the profile or the
saved document. If neither names one, Go makes an identity. The handshake's
`savedSettings` says whether the document existed before launch. A build without
a core skips the probe, shows `SETTINGS_NOT_FOUND` and offers no edits.
`ProductSettingsStore` in `tests/support/settings.ts` serves test fixtures only.

Go saves a first document only where the access store never held an approval.
Where one was held, or the store cannot be asked, a missing file is a lost one:
nothing is written or published, and the settings read as
`SETTINGS_READ_FAILED` until the file is back.

Admission stays with the desktop. Quit and an authority
change hold theirs for the whole call, and it is checked right before the request
leaves; Go does not call back during a write. A change already sent is not taken
back by a Quit that claims after it: a withdrawal of drifted folder checks sent
just before may still be written. A guarded edit takes the kernel lock of
`promotion.lease` in the state directory, which a start of the app and every
other admission also take.

The approval derivation and consent digest are not on this wire: they change no
record.

## What the caller still owns

- Measuring: folder identity and Git metadata, the digest of the tunnel client,
  the command to clear a saved Codex route, and the dialogs that choose a host.
  The desktop only names a Codex: the engine [checks it](#how-a-codex-is-chosen).
- Admission, and the sign-in that only a first Setup Finish needs. The change
  `journey` carries `signIn`: the ChatGPT page as it is at that moment and the
  check the owner made in setup, or null where the page moved on or other work is
  under way. Go judges the Finish over its own document and its own build
  (`domain/settings.Complete`): the sign-in, every folder, the connection and the
  app's answer over it. It refuses an incomplete one with `SETUP_INCOMPLETE` and
  writes nothing. A finished setup stays finished and is not judged again. The
  window shows the same steps from
  `apps/desktop/renderer/checkpoint/completion.ts`, which decides nothing.
- The desktop's zod schema of the document, which checks what it shows.

Go parses every input at the boundary, applies the rule and the invalidations of
`domain/settings`, refuses a write that would clear an unknown connector outcome,
and writes. The one exception is the stop of a connector runtime whose unknown
outcome [became known](connector.md#when-an-unknown-start-becomes-known), which
`app/capabilities/settings` alone writes.

## How a Codex is chosen

The desktop names a file and the engine does the rest, in the effect `codex` of
`computer.authority.change`. `host.select-codex` sends the path of the picker,
`host.select-discovered-codex` the path that the command names with the file and
digest its search read, and `host.verify-codex` nothing: the engine takes the
saved path, and answers `CODEX_HOST_NOT_CONFIGURED` where none is saved. Any other
combination is refused before anything runs.

`app/capabilities/authority` keeps the order and `Check` of `app/capabilities/settings`
makes the check, over the check that Task publishes:

1. A desktop that quits refuses, and so does a running connector,
   before a program runs.
2. The program runs with no reservation, no lock and no turn of the settings held.
   The check, files included, is bounded at 30 seconds. It ends with the call and
   the program with it, and then nothing is saved.
3. The change is admitted as every other one, so a Quit or a connector
   that began during the check refuses it. What was found is saved only while the
   saved Codex is the one with which the check began. Where the owner chose,
   checked or removed one meanwhile it is refused with
   `AUTHORITY_CHANGE_IN_PROGRESS`, and a pick that failed changes nothing.

Where the last write was never read back the file is read once more before the
program runs. If that fails nothing runs (`SETTINGS_READ_FAILED`).

What was found is a typed rule on the document, with no kind on the wire. The
answer carries it as `codex`: the evidence, or the closed code of a failed check.
What became of the settings is said before it. A candidate that is no longer what
the search read saves nothing.

The desktop waits 75 seconds for such a change and 30 for every other. A check
whose answer was lost, or says neither what was proven nor why nothing was, is told
to the next engine as a clear of the Task route, the one thing it may have taken
away. The route then waits for the owner's next choice or check, also where the same
Codex was saved. The command is never repeated for it; the one check that an engine
makes by itself of the saved file, described below, is made as after any start.

## A Codex version that is not proven

A failed check is recorded only against the file that is saved: a check of
another file, picked in its place and refused, answers with its refusal and
changes nothing. So does another file whose handoff schema is not proven, where
the saved one is proven and still there; where nothing proven is saved, or the
saved file is gone, it takes its place.

`domain/settings` decides both. A Codex that may not take the place of the saved
one is refused with `CODEX_HOST_INCOMPATIBLE`, and a failed check of another file
writes nothing and answers why it failed. Whether the saved file is gone is looked
at only where the handoff is not proven, behind the port `CodexFiles` and for two
seconds at most. Only a path with no file counts: a saved file that could not be
looked at is not gone, so it stays.

The saved Codex is judged as the file has it: a host change that was not saved
hides its Task source in memory only, and the file still has it as proven. Where
the file could not be read, no Codex is saved over it (`SETTINGS_READ_FAILED`).

The Task route is the owner's choice and is used only while it is of the current
host generation. A check whose handoff schema is refused, or that could not run,
moves the generation and leaves the saved route where it is: nothing reads it as
a grant, it holds back no connector resume, and the next check that proves a host
of the same saved file takes it back as it was saved, within the time it was
approved for. A check of another file drops it, so that the owner chooses the
route again; so does a proven host that replaces a proven one in use, as do
removing the host and clearing the route.

A clear of the route always moves the revision, also where there is no route:
an approval is saved over the revision it read, so one that was under way saves
nothing after the clear.

A check that is saved is the owner's command, also where the Codex binary changed.
The General page of Settings then names the version. By itself the engine checks only
the very file that is saved, once in its life and for the proofs that no settings
keep: see [what the grant offers](../task/handoff.md#what-the-grant-offers). After
either check, saved or not, the support log holds one row where a schema proof refused, with the
check that refused: `host.codex-base-schema`, `host.codex-handoff-schema`,
`host.codex-followup-schema`, `host.codex-message-schema` or
`host.codex-interrupt-schema`.

## Unknown outcome

`MarkUnknown` records that a write in a folder may have happened. It withdraws
the verification, and Shell stays unavailable while the mark stands; where that
changes the approval, the approval generation moves with it. A successful
verification of a folder and the folder and machine choices clear it, so the
owner is never asked to inspect or compare files. A folder access check, drift
withdrawal, a binding and a reload keep it. The saved mark is one flag that names
neither a folder nor an operation, so one such change clears it for all of them.
No rule runs or repeats the write, and its journal record keeps its phase.

Go runs that verification itself, as the first step of the
[connector resume](connector.md#the-go-owner-of-the-automatic-resume): at launch
and after the desktop says that the command which recorded the mark was answered.
It is the ordinary `computer.verify-workspace` command, naming the document
revision it looked at, so a write recorded during the check leaves it
unrecorded. It confirms and never grants: another directory at the path than the one just measured, or other Git
metadata than saved (changed or gone, with or without history approval), records
nothing and is a failed check for the owner.

- While something is busy (a connector task, a file write, another
  authority change, a delivered edit not yet taken up, a lost Go core, and with a
  running connector a ChatGPT or Codex host task) it looks again every 30 seconds.
  Waiting costs no attempt.
- A running connector is stopped through the confirmed drain first, and the
  drained runtime is saved as owed. A passed check goes on to the ordinary resume,
  which starts it. The debt is the saved runtime, so it outlives a cleared mark, a
  refused start and a restart of the app. No connector is started while an
  approval is owed or held back: the start is kept and asked again after 30
  seconds or a command.
- The owner's Stop is taken at once: it cancels an automatic start and then ends
  what was started. An unconfirmed stop is not tried again.
- A failed check is tried once more after 30 seconds. After the second failure,
  or when the folder's path holds another directory or cannot be measured, the
  folders lose their access checks, so the window shows the ordinary access
  problem with its ordinary check action. The mark stays.
- A measurement that did not end within the
  [bound](folder.md#a-folder-on-a-volume-that-hangs), Farol's own look before the
  check too, or an inspection that was not begun, judged nothing: it costs no
  attempt, nothing is withdrawn and Farol looks again.
- A check of unknown outcome, such as one whose inspection timed out or whose
  record was not read back, is settled by reading the file again. Without the
  mark it was recorded and passed. Where the document is as before the check,
  nothing was recorded or judged: it counts as one of the two tries above, so
  that Farol checks once more by itself, and it withdraws nothing. Where the
  second try ends so, no third is sent and the window shows the check failed
  with its ordinary action; a second try that is answered as failed keeps the
  rule above, being a judgement of the folder. Where the file cannot be read, or
  holds another document that still has the mark, the check is not sent again
  either.
- A check that lost only to another write of the settings costs no attempt, three
  times. It binds no folder, and a device number that alone moved at a reboot is
  the same folder.
- The window shows what this check says (`folderCheck` of the configuration
  snapshot: checking, waiting, failed or stop-unconfirmed). It is never saved.
- An edit whose outcome is unknown stays unknown and is not offered again. Once
  the window has seen its result delivery recorded, its receipt fences nothing:
  what is left is the mark, which holds everything but the folder check and Stop.
  A receipt without a recorded delivery, or of another unknown outcome, fences as
  before. The owner of the edits (`app/capabilities/delivery`) admits the next edit
  after that, under an ID of its own, into the folder which has passed the last
  check. It lets Quit be a clean one where that is the folder of the unknown edit:
  the check of another folder clears the mark, but says nothing about this one.
  A check that began before the mark ends no fence and no mark: it is refused as
  failed, and the owner checks again.
  The engine that sent the edit itself keeps its record in the ledger unsettled
  all the same, and its Quit is not confirmed.

## The owner of the document

- `domain/document` reads and writes the file: key order, defaults, refusals and
  bytes are those of the desktop's former writer, so an older profile opens and
  an earlier build reads what this one wrote.
- `domain/settings` holds every invalidation a write runs
  (`Publication`), the load migrations, the host, progress, delivery and stop
  transforms. `domain/sighting` has the observation transform.
- `infra/repos/settings` is the file: private, at most 256 KiB, replaced through
  a synced sibling.
- `app/capabilities/settings` owns one change: rule, invalidations, refusal,
  withdrawal, write, readback, publication. Edit delivery and the drain call it
  in process.
- `app/capabilities/claude` publishes what a [local Claude](claude.md) may do
  with the adopted document. The writer alone drives it, inside its turn: it
  pauses the projection before a save or an adoption, refreshes it before the
  turn ends and retires it when it is lost or its runtime retires.

The writer's withdrawal does not cross an admission under way: an admission
starts from a withdrawn fence, so nothing is served while it runs. While the
fence is not active the withdrawal waits up to 2 s for the effects gate and holds
it, then withdraws whatever happened. An active fence, the original stop and a
shutdown are never waited for. An admission that finds the fence withdrawn at its
claim is refused before Chat is asked.

`tests/fixtures/settings-document-cases.json` holds calls of the former
TypeScript writer with their answers, the order of the serving calls and the
digest of the file. It is frozen; `tests/integration/settings` replays it. Where
Go differs on purpose, in a Task route set aside, the sentence for an
unsupported version and the time of a ChatGPT observation, `settings-document-differs.json` beside it lists each such
row with a digest of what Go does there; such a row must still be the recorded
one once those three differences are undone. The recorded checks of a native Agent
(`codexAgent`, `codexAgentFailure`) are retired: the product reads what they wrote
and has no such change, and the replay makes them itself.
The rows after a failed withdrawal no longer hold: the desktop then showed no
settings, where Go shows them and saves what only takes access away. The replay
checks that and goes on at the next recorded start.

Chat saves the shared journal's page observation here on recovery and before
acknowledging delivery. The settings writer compares the retained update time
with `setup.chatgpt.observedAt` and the saved verification time. An equal or
later observation already covers the result. Live checks also date signed-out
and unreachable pages. Older files can date only a verified page. A failed
save leaves the result available. A lost answer blocks delivery until recovery
can check the saved file.

A write that was submitted and never read back leaves the document from before
it shown, and nothing more. Nothing is judged, served or saved over that
document: the next publication, change, stop, clear or delivery reads the file
once more first and is refused while it cannot. The change itself is never sent
again.

A write that withdrew the approval and published none, whether it was not read
back, the file refused it, a check stopped it before it was sent or a pending
original Stop refused the withdrawal or the publication, leaves the approval
owed. It is published again from the first reading of the file that
succeeds and says what that file says, unless the file would give back a right
that a refused write was to take away: what each such write asked for must give
at least as much as the file (`domain/settings.Covers`). A folder removed or
changed, read in place of write, a new excluded path, lost Shell evidence, Git
history turned off or commands reduced and another file mode keep the approval
withdrawn. So does a Task route turned off or replaced, and, while the file holds
a route, a folder verification or read that the write was to withdraw. Held back,
the approval stays withdrawn over later refused writes, over the writes Farol
makes itself and over `publish`, which the desktop also asks on its own. The state
says it (`withheld`). Each refused reduction ends on its own, once the saved
settings no longer grant what it was to take away, whoever saved them. All end
when the owner says that the saved settings stand. Another change of the owner,
such as a rename, another folder or the same right given again, is saved and ends
none: what is held is held over the document it saved.

### The mark beside the settings

What the owner takes away outlives the core and a relaunch of the app: the file
`resume-held` beside `config.json` holds it (`ports/repo.HeldMark`,
`infra/repos/settings/held.go`). It is private, written to a sibling, synced and
renamed, and its folder is synced, as the settings are. Its text is
`{"version":1,"unknown":false,"reductions":[{"before":{},"lowered":{}}]}`: each
entry is one change of the owner, as the settings document it was asked over and
that document as he lowered it, and `unknown` says that something is held and
nobody can say what. Only the difference counts (`domain/reduction.Reduction`):
what the saved settings gained since stands. The chosen Codex is the one at that
path, whatever a check finds there, and a Task route is the one he approved,
whatever host generation a check wrote into it. Compared is what the file has: a
route or Task source that the core only withdrew in memory is still in it.

- The mark is raised before anything else of a change that takes access away:
  before the connector is stopped for it (`Announce`), before the withdrawal and
  before the write. It is removed once the change is known as saved, and
  `Retract` takes it back where the change was refused before it was made. Where
  the answer is unknown instead, as after a Stop that could not be recorded, the
  change stays marked and is held as one that was not saved. So a kill at any step
  from there on leaves the mark or the saved change. One before
  the mark is in place leaves everything as it was: nothing was stopped or
  withdrawn yet.
- A start reads the mark before the settings and compares: an entry that takes
  nothing away from them was saved, goes, and nothing is said of it. Any other is
  held as if this core had refused it, over any number of relaunches. The window
  shows the card for it, and no connector starts.
- A mark that is damaged, cut, newer, not private or not readable counts as
  `unknown`: everything is held until the owner says that the saved settings
  stand. It never gives access and never keeps the core from starting.
- A change that is refused because the file cannot be read after a write is
  compared with the last document known: what it was to take away is withdrawn,
  held and marked. One that only gives access holds nothing.
- Only what the owner took away himself is marked. A record that Farol makes, and
  a check that no longer stands after a rename or a wider approval, are held in
  the core's memory alone.
- A mark that cannot be written does not stop the change. Saved, it is an ordinary
  success. Not saved, it is no success and says so in its own words: refused with
  `SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART`, or unknown with
  `SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART` where the save is not known. This core
  serves nothing of it, a restart of Farol may give the access back, and the
  owner is asked to make the change again. A change that was not made because the
  Stop before it ended unknown answers the second code too, in place of the Stop's
  own: `Retract` says that the mark does not stand after it was tried once more.
  Where the access may still be served, the Stop's own code stays.
  `Retract` ends the publication also while that Stop restricts: the core then
  refuses every read by its own fence, not only by the unfinished Stop.
- The disk may hang under the mark, and a withdrawal does not wait for it. Each
  call to the mark runs beside the change, which waits for it at most 2 seconds;
  then the mark counts as not written, with the answers above. One call is under
  way at a time. A change that finds an earlier one still under way neither waits
  nor writes, and the next try after its end writes what is held then, so a late
  end never puts an older mark over a newer one and never removes a newer one.
  So a write that hangs through a whole change, a Stop of unknown end included,
  costs it that limit once. One that fails just after the limit is tried again and
  may cost it once more. The reads and writes of `config.json` have no such limit.
- A start waits for the reading of the mark as long. Without an answer everything
  is held, in the core's memory alone, and the core starts. The mark is left as it
  is: what the late reading finds is added to what is held, the next start reads
  it again, and "Use these settings" is refused until the reading has ended.
- "Use these settings" ends the mark before anything else. A mark that cannot be
  removed is replaced by one that holds nothing, which reads as none. Where that
  fails too, the word is refused as a change that was not saved and the hold
  stays: it would come back after a restart. A removal that the disk has not
  answered in time may still take the mark away: the word is then refused with
  `SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART`, until the next try has written the mark.
- A mark beside a `config.json` that was deleted stays where an approval was ever
  published: the core starts without settings and serves nothing. Otherwise the
  first settings are written, which hold no folder, no commands and no Codex. A
  mark that names what was taken finds nothing left there and goes; an `unknown`
  one holds until the owner uses those settings.
- A mark that cannot be removed or written is tried again with the next change,
  with the restore of an owed approval, and beside the window's `next` after 30
  seconds. That is no failure of the
  change: a start compares what is left of it with the saved settings.
- An earlier release reads `config.json` by its name and leaves the mark where it
  is: it serves the saved settings.
- A core that dies before the rename leaves the sibling of the mark or of
  `config.json`. The next start removes both under the lock of the access store,
  before any write: only private files of this user under exactly those names.
  Where `config.json` is missing or cannot be read they stay, because one may be
  the only copy of the settings. Nothing reads them.

When the engine dies, the window sends its replacement a log in `publish`.
The `operations` list holds up to 32 requests. Each entry names the engine and
the order of dispatch. A receipt records when the window learned the result.
A guide keeps its first final answer from the original engine, including an
unknown admission with no step. An observation that found no operation
leaves that evidence alone. A refresh can still update the screen. The window
submits each guide ID only once.

When the count or byte limit is reached, the window drops answered entries
that leave nothing on hold first. It keeps unresolved requests individually
while they fit. For those it must discard, it sends `withheld` and one
`barrier` with their latest engine and highest observed order. An unreadable
log leaves the whole approval on hold. Older windows can still send `unanswered`.

Go checks that each command agrees with its effect. It reads the requests in
send order. A successful choice replaces an earlier one only if the earlier
operation had ended before the new request. The new choice must cover the same right
on the same folder. Each saved exclusion list replaces the whole list for
that folder. The command level applies to the whole Computer. A successful
`keep` that lifted the hold settles all earlier choices that have ended. It
clears a barrier only when sent after its recorded order to a later engine.

Go compares each remaining withdrawal with the saved settings. It writes
nothing during this comparison. A limit already saved needs no hold. If the
saved settings still allow more, Go withholds access. It also withholds access
when the evidence conflicts or cannot be read.

After publication succeeds, Go returns the IDs it settled. The window removes
an entry only if it still matches the version it sent. It clears an acknowledged
overflow only if that overflow and the submitted entries still match.

To end a hold, repeat the withdrawal or choose **Use these settings**.
The second choice sends `computer.keep-settings`. Go saves the document as it
stands and publishes it. Only this choice can end a hold with an unknown cause.

If the write fails, the window says "This change was not saved. Make it again."
If the change stopped the connection, the message says so. If Go could not save
the mark either, the window explains that restarting Farol could restore access.

No timer is added. The window's `next`, which it asks without pause, starts one
restore beside itself and answers in its own time; what comes of it is a later
state. The resume restores before it starts a connector and when it reads the
file again. A restore reads the file and writes a test file as large as the
publication's state before it takes the authority, as a key change does, so that
no command of the owner is refused over a slow or full disk; nothing is published
beside a change, a start, an unfinished original stop or Quit, and
while an original stop is pending nothing is read or written for it either. A
volume that took no test write is asked again after 30 seconds, because a
publication that cannot be stored ends publishing until a restart. Retirement and
close stop the restores and join the one under way before the publication is
closed.

An approval stays withdrawn where the writer is lost or fenced, until a restart,
and where a withdrawal or publication itself failed, which is not made again; one
that a pending original Stop refused, which its refusal names, is no such
failure.

A writer that was lost while a Stop was recorded has withdrawn nothing yet. The
owner's next change, or the one that the Stop was for, withdraws the approval,
once.

Whatever ended a change that takes something away, the state says `withheld` from
then on where the change is not known as saved and published and the approval is
no longer served: also over a withdrawal that failed, where the change was mixed
and so not saved, and over a lost writer, where nothing is left to compare the
change with. A command that is refused in its drain over a lost writer, before it
reaches the settings, counts as well. Only a change of the owner does over a lost
writer: a record that Farol makes itself takes nothing away there. To forget the
chosen Codex takes something away, although no comparison of approvals shows it.

Where the withdrawal itself fails, the engine stops serving by itself: it
withdraws the root's fence in memory, with nothing read or written
(`DocumentAuthority.Hold`). A write that only takes away is then saved all the
same: the computer keeps its name, the chosen Codex stays or is forgotten, and
either the document shows what was taken (`domain/settings.Narrows`) or the one
before it `Covers` it and not the other way, a forgotten Codex included. It is
saved unpublished, and held back until the owner writes. It answers done with
`SETTINGS_SAVED_ACCESS_HELD`: the earlier access is no longer served, but Farol
could not record that. Where not even the engine can say so, it answers unknown
`SETTINGS_SAVED_ACCESS_UNPROVEN`. From that write on the settings state carries
the same code (`held`) until the core ends, and the window says it on Home and
on every setup step, whatever a later press answers. A write that gives access,
or takes nothing away, is refused and writes nothing. The writer is not fenced
by a failed withdrawal: it saves every later write that only takes away or moves
nothing that a publication holds, asks the authority for nothing more in this
core's life and refuses each other write that would have asked it. A failed
publication still fences it, since it may serve. A Task source that a host check
saw move stays out of what is published.

Kept as the desktop had it, though a reader of this page would not expect it:

- An ordinary change has no durable fence. Only a credential settlement and the
  delivery and stop writes compare with the file first.
- A delivery replacement runs only the generation and runtime rules, carrying a current confirmation forward,
  not the other invalidations or the unknown-outcome refusal.
- The published approval leaves an unstated Git history choice out, so stating
  "no" is a change of the approval although it grants nothing.
