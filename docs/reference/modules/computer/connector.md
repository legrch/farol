# Bounded external Computer connector owner

This describes current source composition. Disposable Darwin socket and journal
tests qualify their own native adapters; they do not qualify normal application
startup, external ChatGPT, a packaged application or installation. External ChatGPT MCP
Computer execution has no fabricated coding Task, Farol Chat or browser membership.

Trusted root constructs `connector.New(gate, journal, guard, clock, launch)` once for
one exact profile/backend/build/runtime/connector-generation/launch-digest
lifetime. Root alone supplies the original bounded approval/policy and freshly
minted SessionID, work-scope TaskID, owner TaskEpoch, participant/authority IDs and
TurnCorrelation. They are opaque Computer execution correlations in the existing
`authority.Binding`/authority shape, never provider thread/turn identifiers. Existing
Task/Chat consumers keep their original semantics through the one
`peer.CurrentTaskAdmission` port.

Root supplies a distinct `client.ConnectorGate` for this owner; its synchronous
Lock/Unlock must perform no IO and must not share the Store or guard gate. The app
depends on this consumer-owned port, not a native synchronization implementation.

The mandatory `capability.CurrentConnectorGuard` must be selected by root. Its entry and
callback are synchronous. Entry performs no IO; only the callback in
`MutationRequest.WithPublication` may run one absent workspace-parent mkdir or
final native publication/verification/guarded undo inside it. It serializes the exact
authenticated host lifetime and settings fence, without a permissive default. Root must qualify
physical host/settings facts outside these callbacks and publish negative fences
before using changed host/settings resources. Time-only approval renewal under
the same policy seal remains allowed. A negative/unavailable guard permanently
invalidates this owner; resetting a cached guard cannot reopen it.

`Publish` attempts original participant publication once. Pending or publishing
projects no admission. Known original participant, policy and revision readback
are required before positive liveness. The adapter wraps the existing access
`Store.Admit`, `Status`, `RevokeParticipant`, `WithOwnerApproval` and
`WithSnapshot`. The Store remains the sole authority journal. Existing or revoked
participants cannot restore a new owner's liveness. Duplicate/conflicting
publication, error, lost reply or incomplete readback never authorize replay.

`Release` and `Resume` keep one durable participant per connector generation
in one backend lifetime. After a known publication or resume, `Release` makes
liveness negative and writes nothing, leaving the participant live in the Store.
A later owner whose launch carries that same identity calls `Resume` instead of
`Publish`: once, under the same guard, it reads back the exact live, unrevoked
participant and unchanged approval policy through
`repo.ConnectorJournal`, and writes nothing. Admission expiry is time only and
is not compared. A revoked, missing or differently sealed participant leaves
the new owner unavailable; nothing is re-admitted or restored.

What the session service asks of its neighbours over one root, each answers in
its own service, in the type `Session` of the package: `publication` the gate,
the approval and the renewal, `connector` the health, the polling and the owner
of a verification, `execution` the lease of a verification and `workspace` its
inspection, `mutation` the ledger and the edits. `process.Root` is the owner of
the commands; the operations log asks it how one ended. `Connector` in
`boot/container` joins them for one slot, whose parts are `ConnectorParts`
([ADR-0005](../../../decisions/0005-assembly-container.md)). The root's late
parts are read when used: the journal, the clock, the writers of the edits and
of the commands, the shell, the selected Codex read and the handoff.
`execution.Route` takes the one lease of each operation, and
`inbound/rpc/workspace` serves the workspace over it. The writes and commands a
slot serves on its socket are `inbound/rpc/mutation` and `inbound/rpc/process`,
which boot opens for each slot over the contracts `MutationService` and
`ProcessService`. `inbound/rpc/connector` keeps the registration, the mapping of
values, the handshake and listening of the socket and the merge of its method
groups.
`inbound/rpc/connector` serves the session itself over `ConnectorService`: the
health, the polling and the verification of whatever slot is current on the
desktop's own pipe, and the verification of exactly one slot on that slot's
socket.

A started connector's proactive renewal is one refresh per minute, bounded to
five seconds. It shares the effects gate and then the approval projection with
every other refresh, but its wait for them ends with that bound or with the
slot's Close: it tries each gate on a short injected timer instead of queueing,
releases what it took and reports the poll as not attempted, without a failure,
so the next tick runs. The same holds for a started poll that ends at any point
before its claim: nothing has been written, so it is never an unknown outcome. From
the claim on, every failure is reported as before. A gate that is never free
when tried is not taken in that tick, and the poll keeps the effects gate while
it tries the projection, for at most its bound. An owner-requested refresh
still blocks on both gates, and the independent readback of an acknowledged
write keeps its own bound.

`ExecutionCeiling(ctx)` returns an independent deep copy of
`connector.ExecutionCeiling` only after known original publication while the
owner is current. The trusted connector route maps its Participant/Approval to
`execution.Ceiling`, calls `execution.New(journal, owner, clock, ceiling)` once,
and retains that issuer with this exact owner. The connector app neither imports
the execution service nor constructs or retains an issuer. Exported values cannot
mutate the owner's seal and are never persisted positive liveness proof.

`Reconnect(ctx)` operates on the retained owner object, accepts no IDs and returns
an independent `authority.Binding` observation. Root verifies this exact admission and
continues using its same retained issuer. This observation does not authorize an
operation: each operation calls the issuer's `Admit` and reuses its exact returned
lease for all phases, including final disclosure and existing mutation/process
services. Do not reconstruct an owner, issuer or lease from reconnect IDs or
remint a lease after IO. Renewal changes execution time only; the original
participant, policy, restrictions and provenance stay sealed.

Lock order is access snapshot -> connector owner -> root guard. `WithCurrent`
passes an independent value exactly once on a successful inspection; unavailable
owners return a classified failure rather than absence. No owner-held path calls
the Store. Consumer callbacks cannot reenter or mutate owners. Only
`MutationRequest.WithPublication` may run one absent workspace-parent mkdir or
final native file publication/verification/guarded undo under these locks. Trusted root approval
renewal may also publish one prepared Store snapshot there. Staging, durability, readback and
journal IO stay outside.
The guard also releases its gate before requesting owner withdrawal.

`Withdraw` makes liveness negative first, then attempts revocation outside the
owner gate once. A failure or publication that commits after withdrawal cannot
reactivate this owner. The journal may still require Lead's exact reconciliation;
neither reconnect, status nor these APIs replay an unsettled write. This service
does not cancel native processes, settle mutation outcomes or implement drain.

An inherited host Close may additionally identify the explicit `owner_stop`
cause. Only successful original endpoint closure and acknowledged withdrawal of
an owner with a known original publication let root confirm this cause. A
concurrent negative renewal check cannot erase that publication history or
restore admission. Presentation eligibility is separate from acknowledgement of
an already successful Close; refusal to present cannot turn it into a failure. A separate read-only health path
can then observe that retired owner while the same backend, settings consent and
settled operation ledger remain current. It returns only `stopped/owner_stopped`
with a bounded presentation timestamp: no local readiness, historical polling,
upload, retry or execution authority. Ordinary Close, failed/unknown drain,
detached snapshots, a replacement backend and every new Open attempt cannot
produce or preserve this observation. The service's positive `WithCurrent` and
`Reconnect` remain unavailable after withdrawal.

Desktop publishes this Go result only after its complete explicit Stop drain,
stopped-settings publication and verification-receipt cleanup all succeed. It
retains the exact original Close acknowledgement and current owner/core/helper
identities and Computer/connector generations. Pending admission, a running or
uncertain helper, changed settings and Quit/update hide the presentation. An
already stopped profile after cold launch has no such volatile receipt and stays
unobserved. This is current-backend presentation, not persisted stop authority,
automatic reconnection, native closure proof or installed acceptance.

Only Go opens and closes a session: its connector start and stop, in process. No
wire method does. Open consumes the current acknowledged Go Settings publication,
mints the execution correlations above and registers a private socket on that
same backend. A clean ordinary Close releases its participant instead of
revoking it, so the next Open of the same generation resumes it with a fresh
TurnCorrelation rather than admitting a new participant. The same generation
means the exact connector generation and Settings consent receipt, and a
participant seal derived from current approval that equals the retained one;
RuntimeId, launch digest and challenge may change. Any other Open revokes the
retained participant before admitting a new one. An Open whose revocation is not
acknowledged is refused, and the participant is not resumed again. A later Open
reads the journal first: where it no longer reads the participant it goes on,
and where it still does, which proves that nothing was written, it asks one
revocation more. `owner_stop`, an original Stop, a failed
or uncertain slot and shutdown revoke as before. A restart is a new backend
lifetime and admits one new participant. Open attempts are limited to 32 per rolling ten
minutes, a rate limit and not a count cap
([how a start answers it](#the-go-owner-of-a-start)): it keeps a storm of starts
from filling what every Open leaves behind for the backend lifetime. Each Open and each Close claims
one ingress operation ID. The claim set keeps every ID for the whole backend
lifetime in a compact `fence` set with no eviction and no count bound, so a
late or lost reply can never mint replacement work, and connector Close,
read-intent withdrawal and authority Deactivate need no reserved slots (a
durable operation-ID record is deferred; a restart empties the set as before).
The connector mutation, process, Settings and scratch ledgers refuse a reused
operation ID for the whole lifetime. Their other admission refusals are a frozen
ledger, a recovery reservation, a pending scratch admission, a draining process
owner, the scratch stage checks (missing staging baseline, expired lifetime,
closed stage, prior retirement error) and a full ledger (reported as the existing
UNKNOWN outcome). A ledger keeps at most 4,096 records in memory, and a lifetime
runs any number of operations: [settled records leave it](#records-that-left-memory).
A command whose operation ID the journal already holds, from an
earlier lifetime or a file edit, starts nothing and answers UNKNOWN. That
attempt owns no child: it leaves nothing for retirement or recovery to settle,
and a later read still finds the stored result of the original. A file edit that
reuses an ID is the same: it hides no stored result, a command's included. Durable
participants grow by one per backend lifetime or connector generation, within
the access Store bound. Its initial surface is catalogue/bootstrap/list/read/search and connector verification,
with read-only scope. The external attachment cannot issue authority or open another
connector. A failed or uncertain start retains its slot and cannot be upgraded
to clean by a later shutdown. Root withdraws ingress before shutdown IO; shutdown
cancels liveness before waiting for the bounded effect gate.

A command holds its output in memory while it runs and until its publication is
acknowledged. Then, once the audit details are projected from it, both copies go,
the retained result's and the child's. The attempt keeps the facts, the digest of
the stored result and the digest of each 32 KiB chunk of each stream, and a read
under the same read authority takes from the store only the chunks its window
holds: a read after the release answers the bytes that were published. A wrong
handle or an offset past the end is refused before the store is read. A store
that cannot be read, lacks the result or holds other bytes for the window answers
UNKNOWN, never empty output. The kept digests prove the bytes, so this read also
answers while the journal's writer is fenced by an unrelated uncertain write; the
fence stays, and a cold read of a result stays behind it. An unpublished command
keeps its output, and nothing caps what the store holds on disk.

### Records that left memory

When a ledger holds 4,096 records and another operation arrives, the oldest
record the journal can answer for leaves memory: a settled mutation, a settled
command whose result is published and whose output went to the store, a command
refused before it started, or a repeat that owned nothing. What stays is the
operation ID, a mark that it left and, for a mutation refused before its engine,
that refusal. The ID is still claimed and the ledger still knows it, so it is refused
as before and nothing runs twice. Retirement and recovery owe such a record
nothing. A writable command without confirmed descendant cleanup still withholds
the optional self-test.

A later observation or output read asks the journal, as for an operation of an
earlier session: it answers the durable record, and it stays behind a fenced
writer. What only memory held is gone with the record: a command's audit details
are no longer offered, and a Cancel of it answers as for a command the session
does not own.

Never leaving: Settings edits, self-test records, running work and unknown
outcomes. A ledger full of those refuses the next operation.

Memory still grows linearly with the operations of a backend lifetime: about 250
bytes for each one that left, its claimed ID included. The store on disk is not
bounded by this; only the journal's retention can do that, and a fresh start
reads the whole store within its handshake time, 15 s from the desktop. On a
hosted Linux runner with the files cached that reading took about 0.15 ms for
each operation without output and 0.9 ms for a command which left 32 KiB of it:
some 100,000 of the first or 16,000 of the second use the whole time up.

The start owner in Go opens and closes the session; the desktop asks neither and
keeps no reply of them. The socket adapter of the MCP process authenticates the
selected binding and then performs the canonical handshake. It bounds pending
calls, request history, frames and writes, and never reconnects or retries
automatically. Transport loss cannot become a known result.

A call that outlives its budget ends the whole stream, and the adapter process
with it. A call that names no budget of its own, among them the workspace reads,
searches, changes and commands, has 18 s: the 15 s execution lease under which
Go serves it, and room for transport.

The normal desktop now selects `computer-go-launch.json`. The MCP entrypoint
loads that protected launch once, joins the existing adapter drain lifecycle and
connects to this exact backend. It never constructs a workspace helper, shell or
second authority Store. Go failure is terminal; the loader refuses any other
launch file. Ordinary Dev now has external
catalogue/bootstrap/read/search and guarded create/edit/conflict/readback evidence; see
[the current evidence boundary](../../../../docs/computer-parity.md#current-go-dev-evidence).
This does not qualify installed routing, shell or provider tasks.

The Darwin transport uses a new private 0700 directory, same-user peer credentials
and one random per-launch token. It does not chmod or reclaim a socket pathname
after creation. Known Close settles exact handles and keeps the endpoint's two
files: a tunnel client that still lives holds the launch file's path.

The directory is removed where nothing reads it again: the tunnel's owner has
proven its client gone. In a fresh session with no tunnel running, a halt which
is not the ordinary Stop asks the owner nothing and looks at the client's lock:
the look waits for nothing and signals nothing, nothing goes over an unresolved
tunnel, and the halt's own end does not hang on it. The listener removes only the socket and the launch file
it made itself, told by device and inode, inside the directory it made and holds
by descriptor, and the directory only when that leaves it empty; another's file,
a replacement or a directory put in its place stays. A directory also stays after
a halt without that proof, an end of the backend without one, and a close that
fails until the owner's Stop settles it; the operating system clears it with its
temporary files.

Go publishes the launch envelope once with descriptor-relative exclusive creation
in the captured private directory. It checks inode, ownership, mode, link count,
exact length and EOF around write/sync/readback. Substitution cannot redirect the
secret write. Any partial or uncertain publication remains fenced; no retry or
path cleanup restores it. The loader of `farol computer-mcp` only reads and
validates the protected file; it grants no authority.

Verification reserves one attempt in the current Go owner before native directory inspection.
The inspection does not enumerate child entries; ordinary child changes do not
invalidate directory access. A failed or uncertain inspection cannot become a new attempt. A classified workspace
refusal keeps its original code at the desktop boundary. Observing an unfinished
attempt reports `COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED`; it does not claim
that the authority Store is unavailable or clear the attempt. Successful proof retains
the exact execution, challenge digest, workspace, original call digest and bounded
entry count (zero for directory-only inspection). Repeat observations return that
proof without another inspection and still
require current authority. The host reads proof through the inherited pipe and
checks the current Settings binding before saving the attachment. A receipt file
or cached UI attachment cannot establish positive liveness. This proves neither
mutation nor shell capability.

Lead must still complete and qualify:

- The one authenticated backend root/transport, with exact profile/backend
  identity, private endpoint ownership/mode, supported peer checks and protected
  per-launch secret delivery. Request IDs are not authentication.
- Fresh root-minted lifetime correlations, one owner and injected gate per host
  lifetime, bounded scope selection, one retained execution issuer and exact
  admission observation on reconnect. Wire handlers cannot
  construct owners, select policy or reconstruct positive liveness from IDs.
- Actual host startup, settings publication/fencing, connector attachment/loss,
  shutdown and restart reconciliation. A new host cannot restore this owner from
  the persisted participant; establish a new qualified lifetime and new IDs.
- Real MCP -> selected Go execution routing, one lease across admission/effect/
  disclosure, unavailable-backend refusal without TS/Python fallback, and exact
  native process/drain/outcome settlement before replacement.
- Normal Dev identity/build/catalogue evidence, actual external ChatGPT calls,
  native cases and package/installed/update gates against the selected bytes.

## Saved connector settings rules

[`domain/connector`](../../../../apps/engine/modules/computer/domain/connector/state.go) also
states the rules of the connector part of `config.json`: tunnel client, tunnel and
stored-key record, the credential fence, app choice, runtime observation,
challenge and attachment, the pending app check, the stopped publication, the
withdrawal of stale live records, the kept attachment proof and the commit fence
that never erases an unknown outcome. Each rule takes values, the caller's time
included, and returns the changed fields, null for a removed one, or a classified
refusal. It writes nothing itself: the settings owner, the only writer of
`config.json`, applies it ([settings](settings.md)).

The same package states the connector's decisions: the transport verdict, the
close acknowledgement and the refusal of an unsettled recovery, what a start
refuses before and after it has effects, what a failed or finished start step
records, and what may be resumed after a launch or an abandoned update. An
effect that may have happened stays unknown: it is never read or recorded as
unreachable.

### When an unknown start becomes known

A saved runtime of unknown outcome says that nobody can tell whether the tunnel
client of that start still runs. One rule, `Settle`, publishes its stop once that
is known. It is a stop and no proof of readiness: no runtime, challenge or
attachment stays, the readiness is pending with its next step, and nothing is
resumed or started by it. The unknown flag stays only beside a pending app check,
since the end of a process says nothing about a Send. A write of the key whose
end is unknown cannot be beside an unknown runtime, and its flag is settled by
the key's owner alone.

The end of the client is known in two places, and nowhere else is `Settle`
written:

- A [fresh start](../../../../apps/engine/modules/computer/inbound/cli/launch/launch.go) of the
  core, when the settings are loaded and before anything serves them. The new
  core holds the profile's store by then. A core that closes in order ends its
  tunnel before it lets go of that store, and keeps the store until its process
  ends where the client's end is not confirmed. A core that is killed loses the
  store together with the pipe of the client's anchor, which kills its group when
  it reads the end of that pipe. That moment is left: the client may still run
  for as long as the system takes to wake the anchor, milliseconds that Farol
  does not bound. The next core cannot ask about it, for it learns the tunnel's
  folder only later, from the desktop, and no record names the anchor's group. No
  second client starts in that moment: a start first takes the
  [lock of the client](#tunnel-client-process) the lost core left. The desktop
  starts every core fresh; a start in the other mode settles nothing. A write
  that fails leaves the unknown for the next fresh start.
- A confirmed [Stop](#one-owner-of-every-stop) of the owner or of an update, when
  the start owner holds no effect without a known end. Quit records only the
  [owner's Stop that was still owed](#tunnel-client-process), so otherwise the
  next start settles.

It settles more than the client. A configuration of unknown outcome is a profile
that may be partly written, which the next start writes anew; an open of unknown
outcome is a session of the core that asked it. A process that holds either, or a
launch that came to no answer, keeps refusing until it ends, and its Stop settles
nothing, but for an open: the owner's Stop lets go of that session where it can
prove that nothing of it is live ([an open that failed](#an-open-that-failed)). A client that runs and never got ready is ended by the Stop. An unknown
runtime that could not be recorded is held in memory and is none of this.

The writer refuses every other write over an unknown outcome as before: `Settle`
passes on a proof of its own, which admits that exact stop.

The record rules decide every connector change the desktop asks for
([how the desktop asks](settings.md#how-the-desktop-asks)). Go makes every one of
the connector's decisions.

`tests/fixtures/connector-record-cases.json` and
`connector-verdict-cases.json` hold the rows recorded while TypeScript still
decided them. Both are frozen: nothing records them again. Where Go is
deliberately stricter, a row keeps the desktop's answer and names the
difference: do not align Go with the desktop there.

## The key and the app check

`app/services/custody` is the only owner of the control plane key and of the
single Send of an app verification. The desktop keeps the window's input, the
native consent, the ChatGPT page and its admissions; it holds no key file, claim
file or rule of either. While it still follows the answer on the page it asks Go
whether the receipt is there, only to stop following early; what that means is
judged by `Confirm` alone, after the page.

- `Configure` is one key change: the reservation, the checks in their order, for
  a new key the proof that no tunnel client is left (the lock each one holds,
  `client.lock`, is free, so that none goes on with the old key), the fence
  begun in the settings document, the key file replaced, the fence settled or
  released. A key file failure before its rename keeps the old key and releases
  the fence. After one from the rename on, the file is read back once, and its
  digest is compared with that of the old key and of the new one: over the old
  key, or still none, the fence this change began is released (one it took over
  stays) and the key answered as not saved;
  over the new one the folder is synced again, and only then the key counts as
  saved. Anything else is unknown, the fence stays and nothing is repeated. Two
  cases are left to the owner, who enters a key again: a core that was killed
  inside the change, since no digest is kept for the next one, and a file that
  proved neither key: it could not be read before the write or back after it, was
  gone, held a third key, or held the new key while the sync of its folder failed
  after the read. That second sync is taken as proof: a disk that reports a lost
  write only once can still come back with the old key after a power cut. A settlement that failed is retained in memory, and the same key and
  tunnel over the same document repeat only the settlement. A core that dies
  between the first save and the settlement leaves the fence, and after a
  restart nothing is retained. A new key from the owner reopens the connection
  in both cases: it names the generation and revision of the fence it takes
  over, the connect fence must be the only thing unknown (no runtime, challenge
  or attachment record and no pending app check). The document is read once more
  after the wait for that lock, and one that moved is refused as stale. What was
  retained is forgotten once the file may be replaced. The key is stored, the
  file is read back, and the same generation is settled. The file decides which
  key counts: nothing of the lost change can land later, since its calls ended
  with its process. Anything that is not proven keeps the fence, and the owner
  may enter a key again. A key that names no fence stays refused with
  `CONNECTOR_RUNTIME_OUTCOME_UNKNOWN`. A client of an app version older than
  that lock holds none and is not seen.
- `Begin` says whether an app verification may go on: what it is over (the scope
  that `Claim` is then asked for) and the one text it may send
  (`connector.Prompt`), or the first cause that holds, in the order of the table
  below. It reads, takes no slot and grants nothing: only `Claim` permits a Send.
  The desktop asks it before anything is prepared, again after the owner's consent
  to a separate check and again once the page is prepared, each time with the
  scope of the first answer. An answer that is lost or unknown, or that names no
  scope, ends the check with `CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE`.
- `Claim` writes the exclusive claim file and then the pending record. Only a
  done answer grants the Send. A claim of unknown outcome stays consumed and
  never grants a second one. `Clear` withdraws the mark of an attempt that
  stopped before sending.
  The desktop judges the settings of a check at no point: `Begin`, `Claim`,
  `Clear`, `Attach` and `Confirm` each say that they moved. `Clear` with `separate` says it
  and leaves the mark, for an attempt that made none.
- `Attach` records the answered challenge from the connector's own proof and
  looks at the document again after reading it. The settings owner asks once more
  in its own turn, right before the write, whether the scope still stands.
- `Confirm` ends an app check whose one Send was claimed: it waits for the proof
  and then does what `Attach` does, once. It never sends and grants no Send. It
  looks for the proof at once and then every second, for at most 45 seconds, and
  at the settings before each look. The wait ends early with the proof of its
  scope, with settings that moved, with a proof that cannot be read and with a
  caller that is gone. Settings that moved, a caller that left, also while the
  record waits for its turn, and a scope that names no app record nothing.
  A wait that ran out, or whose proof could not be read, is still judged once, so
  a proof that came at the end, or an attachment that already stands, counts. A
  message may have been sent, so nothing is a refusal: what `Attach` refuses is
  unknown here, with `CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN`, and an unknown
  write keeps its own code. The wait holds no slot and no turn: the owner's Stop,
  a change of the settings and a Quit do not wait for it.
- `Reference` names the key file to the tunnel client, never the key. The
  tunnel's configuration asks it (`Keys`), so the desktop names no key
  and learns no path; without a saved key the configuration is refused before the
  tunnel owner hears of it.
- `Settle` records whether a key is saved, where the settings say otherwise, and
  answers it. The desktop asks at a launch, before any start or resume. A key
  file that cannot be read records nothing.
- Before that look, before each start reads the key's name and before each new
  key, Go removes what a store that never ended left beside the file
  (`.control-plane-api-key.<uuid>.tmp`): regular files of this user under exactly
  that name, and no link. One that stays stops none of the three.
- The record these commands write (the tunnel, the credential and its fence, the
  pending check and the attachment) is no change of
  `computer.settings.document.change`, which reads only what the
  [desktop records itself](settings.md#how-the-desktop-asks).
- `infra/repos/custody` holds the key and claim files, under the private and
  state directories the core was started over. A key is saved where its private
  file opens: one that does not open is an error and not a missing key, and no
  byte of it is read to tell.

| `Begin` refuses, first cause first                                        | Code                                           |
| ------------------------------------------------------------------------- | ---------------------------------------------- |
| The settings cannot be read                                               | `SETTINGS_UNAVAILABLE`                         |
| The check began over a scope that no longer stands                        | `CONNECTOR_APP_VERIFICATION_STATE_CHANGED`     |
| No ChatGPT app is chosen                                                  | `CONNECTOR_APP_TARGET_REQUIRED`                |
| No ready, running connector of this build over a prepared challenge       | `CONNECTOR_APP_VERIFICATION_NOT_READY`         |
| The separate check's scope is not the one that stands                     | `CONNECTOR_APP_VERIFICATION_STATE_CHANGED`     |
| An earlier check has no known outcome, and this one is not a separate one | `CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN`   |
| The claims cannot be read                                                 | `CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE` |
| The challenge was claimed                                                 | `CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED` |

The desktop asks each command once (`computer.custody.configure`, `begin`,
`claim`, `clear`, `attach`, `confirm`, `settle`; `bridge/computer/settings.ts`) as it asks the
[settings owner](settings.md#how-the-desktop-asks): `begin` is a read, every
effect goes under its own operation ID, a repeated one and a lost answer are unknown, and an answer
carries the settings as they then stand. It waits 75 seconds for `confirm` and
asks it outside the turn of its settings commands, so that a change goes through
meanwhile; a lost answer is an unknown outcome of the check. The key crosses the private pipe once,
in the body of `configure`; no answer, record, log or receipt carries it.
`inbound/rpc/custody` serves the calls over `api/proto/computer/v1/custody.proto`;
`app/services/settings` answers the record port as `Credentials`, and the
package comment of the service states the lock order.

`configure` holds the one [reservation](authority.md) of the authority in Go and
the connector's slot until its answer; where another holds either it is refused.
Whether a connector runs or is unresolved is what the tunnel owner and the start
owner hold; no request says it. The desktop sends a key change only after Go took
its [facts](authority.md#the-desktops-facts). Save-and-connect is not among these
calls: it is one command of [the connector's owner](#what-the-desktop-asks). The
window keeps the last `configure` answer's recovery only to show it and to name it
back; Go judges the name.

`tests/integration/custody` replays
`tests/fixtures/connector-credential-cases.json`: each path of the removed
desktop code with its answer, the order of its calls, the digests of the settings
and the key, the claim bytes and the retained recovery. The rows are frozen:
nothing records them again.

Farol has no command that removes the key: the owner replaces it here or revokes
it at OpenAI. Where a copy may be once it is replaced:

| Place                                                      | Holds the key                                                                                                                                                                  |
| ---------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| The key file                                               | the new one; the rename leaves no old one                                                                                                                                      |
| `.control-plane-api-key.<uuid>.tmp` beside it              | only after an engine died in a store, until the next look or the next key; one that cannot be removed stays, is tried again each time, and no answer calls the key removed     |
| The tunnel client's profile and arguments                  | never: they name the file                                                                                                                                                      |
| Settings, claims, journals, logs, the support file         | never                                                                                                                                                                          |
| An installed update, its predecessor and its records       | never: they hold the app and not the profile                                                                                                                                   |
| The [preserved pair](../../../installed-update-runtime.md) | on purpose: the maintainer's update from outside the app copies the whole profile, with the key of that day. A key replaced later is still in it, so revoke that one at OpenAI |
| A backup of the Mac that the owner makes                   | as of its day; not Farol's                                                                                                                                                     |

The block that an earlier version wrote into the owner's Codex `config.toml`
carries the token of its model endpoint: a backup Farol makes
of that file has the token withheld, and a rollback removes what an earlier write
or version left there, or fails. Two Farol apps can share that `config.toml`, so
the look leaves a temporary younger than a minute, which another app may be
writing. A rollback that met one has removed the block and still fails: asking
again a minute later removes the rest.

Where Go differs from what the desktop did, on purpose:

- `Claim` itself refuses a first claim over an unsettled check, which the desktop
  refused only before its route, and compares the scope's build.
- `Claim` grants only over a prepared, unanswered challenge of a ready runtime.
  The desktop asked that before its route; at the dispatch intent it also let an
  attached proof stand for the challenge.
- `Begin` replaces the desktop's own look at the settings before a claim. A scope
  that moved while the page was prepared is said once the page is ready, as
  `CONNECTOR_APP_VERIFICATION_STATE_CHANGED`; the desktop gave the preparation up
  at once with `CONNECTOR_APP_VERIFICATION_NOT_READY`. A consumed challenge is
  said before the owner is asked for a separate check, not after. The text of the
  message is the one of the explicit check: it says ONCE, quotes the app's name
  and also forbids commands where a folder is checked.
- The pending record is written only if the settings owner, in its own turn,
  still sees the claimed scope and the separate check's conditions. The desktop
  compared the runtime generation alone there. A refusal is answered as unknown
  and keeps the claim.
- `Attach` records a proof only for the folder that is still selected, asked
  after the proof was read and again in the settings owner's turn. The desktop
  did not look again when the check named no scope.
- A claim or pending record of unknown outcome is answered as unknown, although
  its code, `CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE`, reads as a refusal
  in the window: the desktop reads the status, not the code.
- A recovery change is not announced by Go: each `configure` answer carries it.
- A claim of a recovery that Go does not hold is refused at the save step of
  save-and-connect, not at its admission.

## The Go owner of a start

`app/services/start` owns the start of the connector, its repair, the recovery of
a lost transport, the supervision that decides one and
[every stop](#one-owner-of-every-stop). Its ports are in
`app/ports/capability/start.go`; `app/services/settings` answers the record port
as `Starts`. `app/services/start` itself answers what the key's owner and the
resume ask of it (`Process`, `Resumes`). `app/services/authority` answers the
reservation port as `Reservation`, and `app/services/custody` the key port as
`Keys`, which the tunnel's configuration already asks.
`app/services/session` answers the session port as `Starts`, which stands where
the desktop's host bridge stands: every open and close of the backend goes
through it, and what the session says
[published nothing](#an-open-that-failed) is refused. The composer gives it the
publication of a Computer generation, the launch folder, its two locks and the
digester of a close's receipt. The same package answers the original stop's
owner as `Stops` and the connection check's owner as `Checks`. Each
call has its own bound, the publication and the closing included, and what is
composed returns when its context ends. The one exception is the publication
effects gate, whose wait no context ends.
`app/services/tunnel` holds the one tunnel owner and answers the tunnel and sample
ports with `Client`: it reaches the owner that the desktop calls reach, and its
`Sample` judges one probe as the health check does, taking none for a caller that
stopped waiting. `app/services/lifecycle` answers
the lifecycle port with `Launch`. The launch root's
one [receipt store](#launch-root-owners) is the receipt port. The
original Stop owner of `app/services/stop` is the record of stops, and
`Slot` of `infra/admission` is the [task
slot](#the-task-slot-in-checks-and-verifications).

The start owner takes a `connector.StartIntent`. The two ports translate their
requests before the first admission. Only a key change already holds the
reservation and slot. When the start owner checks for an earlier client, an
unknown host counts as held without probing a directory.

| Caller        | Start              | Repair              |
| ------------- | ------------------ | ------------------- |
| Owner         | `StartByOwner`     | `RepairByOwner`     |
| Key change    | `StartWithKey`     | `RepairWithKey`     |
| Folder change | `StartAfterChange` | `RepairAfterChange` |
| Launch        | `ResumeAtLaunch`   | `RepairAtLaunch`    |

`RecoverAfterLoss` is internal. Only supervision can use it after confirming
the stop of the lost session. The folder command currently asks only to start.

- `Start` runs the desktop's sequence in its order: the refusals, the stop of a
  repair, the withdrawal of the live proof, the shipped client, the executable,
  the key reference, the receipt, the open, the preparation, configure, doctor,
  start, the runtime record, the challenge and the restarted app choice. It asks
  whether it may go on right before each effect. It takes the lifecycle's
  revision before its first one, or from the Stop it asked itself, so a Stop
  asked later refuses the preparation. One runs at a time, under the
  authority reservation and the connector's slot, which a key change passes in
  (`Held`); a second is refused at once. `Withdraw` finds a key change only once
  it calls `Start`, so that caller passes a context which its own withdrawal
  cancels.
- `Withdraw` ends the waiting of what is under way and keeps the ownership: what
  was dispatched is waited for, save for the client's probe and doctor, which only
  read and are ended. What it came to is recorded, save for a withdrawn
  start that did not end ready, and for a step that the withdrawal refused or that
  failed beside it without an effect. Whoever withdraws stops the connector afterwards:
  a tunnel still running refuses the next plain start until then.
- `Recover` proves the old session closed, records it stopped at the expected
  revision and starts from the old binding. Sleep may pause it only between that
  record and the open. What the supervision saw decides up to the launch: once
  the client is started, an expiry ends nothing, and the successor is recorded
  and challenged as any start is. At most three recoveries within ten minutes
  start a connector. A later one still records the lost one stopped, then answers
  `CONNECTOR_RECOVERY_UNAVAILABLE` and starts nothing; the owner's start tries
  again. Until a start or a Stop is asked, `observe` says `keepsStopping`, and
  Home and Setup tell the owner why nothing is started. The limit is one for all
  engines of an app run: `observe` tells the times of the starts that count
  (`restarts`), the desktop hands them to the engine that takes the place of a lost
  one, and the start by which that engine gives the connection back counts too.
  Where none is left it is refused with the same code, and the runtime saved as
  running is saved as stopped.
- `Observe` and `Signal` are the supervision: the samples and their delays are a
  rule of `domain/connector`, the timer and the power events are the caller's.

An answer is done, refused (nothing was sent or written) or unknown, which also
covers a start that failed after it had an effect. Nothing is retried. The package
comment states the lock order.

One refusal writes. An automatic start, a resume or a recovery, which is refused
with `CONNECTOR_STOP_UNCONFIRMED` over a released stop may first have saved the
stop of the runtime that an earlier run left saved as ready: it does not run, and
the window then offers Connect. Nothing is sent, and the answer stays `refused`.

A start asks the session before it stops or writes anything whether the
[limit of Opens](#bounded-external-computer-connector-owner) is reached. It waits
a second at most for the answer, and not past a Stop: without one it goes on, and
the Open decides. Where the limit is reached it answers refused with
`CONNECTOR_START_LIMIT`: nothing runs differently, no runtime is
recorded unknown, and the next start after the window moved is a start like any
other. The answer names the time from which one is admitted (`retryAtMillis`),
and the window says it. An automatic resume refused this way is owed and asked
again. A recovery is refused too, but only after it has stopped and recorded what
it lost.

Go refuses a start whose client is proven gone with `unreachable` recorded: the
doctor failed, the configuration was refused before the client was launched, or
the client ended or never published its health. The refusal keeps its cause, so the
owner knows why and may connect again. The session such a start opened is
ended by the next start, before it opens its own. A client that ran `init` and failed, one
that published its health and never became ready, and an end that is not proven
say nothing of it.

### An open that failed

Every failure of an Open before the first possible participant publication is
`Unpublished` (`app/services/session`): the settings are not current, the
approval was not refreshed, the limit is reached, a slot is already there, the
participant owner was not made. The session's `Starts` answers each as never sent,
with the failure's own code or `connector_open_refused_before_publication`, and holds
nothing back: the next open is asked like any other.

Any other failure may have published: the publication itself or a step after it,
an answer without its launch contract, a close that was not acknowledged.
The session's `Starts` then asks no further open or close of this backend, since
neither is asked twice. The owner's Stop is the way out. It asks the session to settle
the slot, and a slot whose close was never asked is closed, once. After a close
that did not come to its end, the endpoint's handlers and the lease renewal are
only awaited: a slot where either still lives is kept. The endpoint of a failed
start has no listener and nothing to await. Once that is done, a participant the
authority journal still reads is revoked, for a close that ran out of time never
wrote that, and the journal is read back; the three have 3 s of their own, which
the wait cannot use up. The slot is let go where the journal reads back no live
participant, its guard being closed already. A live participant, a journal that
cannot be read or a pending original stop keeps the slot, and the Stop stays
`CONNECTOR_STOP_UNCONFIRMED`; the next one reads again, and revokes where it
reads the participant live. No recovery starts from a settled slot.

`tests/integration/start` replays `tests/fixtures/connector-start-cases.json`:
each path of the removed desktop code with its answer, its calls in order and the
digest of the settings, a crash after each step of a repair included. The rows are
frozen: nothing records them again.

Where Go differs, on purpose:

- A start that was sent and then withdrawn answers
  `CONNECTOR_RUNTIME_OUTCOME_UNKNOWN`. The desktop answers
  `CONNECTOR_START_FAILED`, which reads as a start that may be repeated.
- A Quit during a configuration records no runtime and answers
  `CONNECTOR_START_FAILED`. The desktop records it unreachable.
- A withdrawal holds back every later write, a cancellation included: the
  profile, the doctor, and the record of a client selection, of a resume's
  unfit client and of a missing key. The desktop writes those without asking, or
  asks about a Quit alone.
- A withdrawn start that did not end ready records nothing. The desktop records
  what the doctor's failure or the tunnel's answer says.
- A recovery whose observation expired after the launch still publishes the
  challenge and keeps the app choice. The desktop publishes neither then.
- A plain start is refused while a Stop of the lifecycle is unconfirmed, or
  cannot be read; a repair stops and confirms again, and a fresh session then
  stops the whole way. The desktop asks before a recovery only.
- The owner's Stop runs over a saved runtime of unknown outcome: it ends what
  runs and settles the Stops that nobody confirmed. Where it is confirmed and no
  effect is left without a known end, it then
  [settles the saved unknown](#when-an-unknown-start-becomes-known) and answers
  done; an update's Stop does the same and gets its drain. The desktop refuses
  the Stop, leaves running what runs and never clears the unknown.
- A fresh start of the core settles a saved unknown runtime. The desktop kept it
  over every restart.
- An unknown runtime that could not be recorded restricts every later start of
  the process, whatever refused the record. The desktop keeps it only where the
  settings were unavailable.

### One owner of every stop

A repair, a recovery, a failed challenge, the resume's drain, an authority
change's original stop, the owner's Stop and Quit run one ordered halt, one at a
time (`app/services/start/stop.go`): begin the lifecycle's Stop, wait for the
members, stop the tunnel, close the session, and confirm under
the revision of that Stop. A step that fails ends the confirmation, not the halt:
the tunnel is stopped and the session closed whatever the lifecycle said.

- `Stop` is the ordinary Stop, the owner's or Quit's. It is refused, with
  nothing withdrawn or sent, while the journal reads that an original stop
  restricts. The owner's is answered `AUTHORITY_STOP_UNFINISHED` where no holder
  has the reservation: only a restart of Farol gets past it. Quit's and an
  update's and a Stop beside a change under way are answered
  `CONNECTOR_STOP_UNCONFIRMED`. A journal that cannot be read holds no Stop
  back, also where it last knew of such a stop: nobody can finish what is pending
  in it, and stopping only takes away. The halt runs, the tunnel is stopped and
  the session closed; what the dead store does not record leaves the Stop
  unconfirmed. Otherwise it withdraws the start under way, waits for its end
  inside the halt until the caller's deadline, and admits no start until it ends.
  A second `Stop` joins the one under way. A fresh session with no start under
  way, no tunnel running and no Stop left unconfirmed asks the tunnel's owner
  about a client that was left and closes only its own session. Where only the end
  of such a client is not confirmed, the answer is unknown and the process is not
  bound by it: a plain start takes the client's lock itself, and the owner's Stop
  still takes back the runtime an earlier run saved. A `Stop` whose
  deadline passed before the confirmation still stops and closes, and answers
  unknown. It records nothing of the runtime and clears no receipt: the command
  that asks it does. Where only a left client's
  [lock](#tunnel-client-process) is not confirmed, it answers
  `CONNECTOR_EARLIER_CLIENT_ENDING`, and the owner's `Stop` saves a runtime that
  still reads as running as unknown; a recovery's halt does the same.
- `Drain` is the halt a resume asks under its own holds.
- `Halt` is the halt under an original stop. The journal records that stop under
  the turn of the halt, so that no other stop runs between the record and the
  close. An admitted one always takes the whole halt.
- `StopIdle` is the lifecycle's Stop of a change of the authority that finds no
  tunnel running, begun and confirmed under the same turn.
- Any other halt that was not confirmed is remembered by the process until one is: a
  Stop that could not be marked leaves nothing for the lifecycle to tell.
- A halt which waits for another gives up once its start is withdrawn.

The start owner writes the connector's rows of the operations log through
`ConnectorLog`: of a start or a repair that is its own command (not of one inside
a change that holds already), of the owner's Stop, a drain's, Quit's and a
recovery's halt, and of each change of the running connector's health. A stop's
row is opened past every look that may refuse, right before the halt, so a
refused one leaves none.

A row is waited for half a second at most: a disk that does not answer holds back
no start and no stop. The write goes on, a row that has no turn meanwhile is
counted as lost, and none is written twice.

A start or a repair that was withdrawn after its client was sent leaves the end
of its row to the halt that closes what it sent: `CONNECTOR_START_FAILED` where
that halt is confirmed, unknown where it is not. The start never waits for the
halt. Without one the row ends unknown when the start owner is closed; the first
close of a quitting desktop leaves it to Quit's Stop, which closes the
supervision before it halts. A Stop that arrives while the lifecycle prepares
withdraws the start like any other.

The session's `Starts` sends the close of each, with the owner's reason or the
original stop's parent, and answers the operation and the digest of the reply. Where no
session is open it refuses a parent with nothing sent. A close of unknown outcome
is never sent again.

Where Go differs from the desktop, on purpose:

- A second Stop joins the first. The desktop runs both, and only the close is
  joined. The owner's Stop that joins one of Farol's makes its row the owner's,
  and has a row beside it where that one is open already.
- After Quit's deadline the tunnel is still stopped and the session closed. The
  desktop leaves both to the retirement of the core.
- A repair, a withdrawn challenge and an original stop write no
  `connection.stop` row: their own command has a row. The desktop writes one.
- The rows of Quit's Stop and of a recovery's halt are Farol's own (`Setup`).
  The desktop says `You`.

### A Stop without its answer

Open: the saved runtime is rewritten only once a Stop is confirmed, and nothing
else on disk says that the owner asked. Where the core dies during a Stop that
was not yet answered, or the Stop answered unknown, the saved runtime still reads
as running, and a later launch may connect again. The owner stops it once more.
It is not so where only an earlier client kept the owner's Stop from being
confirmed: that answer saves the runtime as unknown. For every other such Stop,
only the desktop holds it back from
[the successor of a lost core](#the-go-owner-of-the-automatic-resume), and only
while that run of the app lasts.

### What the desktop asks

`app/services/connection` is what the desktop calls of this owner and of the
[resume owner](#the-go-owner-of-the-automatic-resume):
`computer.connector.start`, `stop`, `connect`, `observe` and `signal`, and
`computer.resume.signal`. `inbound/rpc/connection` serves them over
`api/proto/computer/v1/connection.proto`. `bridge/computer/connection.ts` asks each once, under its own
operation ID; a lost answer is unknown, the state is read again and nothing is
sent twice. A read that expires ends alone and does not end the core's pipe. It
follows `observe`, whose answers carry the newest state and the recoveries not
yet told, and keeps what Go last showed once the core is gone.

- `connector/command.ts` asks the owner's start, repair, stop and
  save-and-connect, and builds the window's receipt from the one step the answer
  names. It keeps the window's one connector command at a time.
- `connector/launch.ts` tells Go that the launch is done and that a command was
  answered. It first makes sure that Go holds the desktop's facts. Where it does
  not, or the owner took the connector over before that, it still tells the
  launch, as one that may not start (`may_start`): Go then looks after the
  folders and a file mark, which it does only from the launch on, and makes no
  plain start. After Quit or an installed update began it tells no launch. A
  launch that provably never reached Go is told again, up to five times. It logs
  what the answer says of the folders.
- In Go the launch first [withdraws the check](folder.md) of each approved folder
  that is gone, whether or not a start is allowed, and only then resumes; where
  that is not settled it starts nothing. An owner's Stop or start, a Quit or an
  installed update that comes meanwhile keeps it from starting. One engine makes
  one launch: a second one looks at nothing and starts nothing.
- A host without a window asks for its first start as `start` of kind `launch`:
  the same withdrawal, then the owner's plain start. Where it is not settled the
  answer carries the withdrawal's own status and code. A Stop ends that start
  also while the folders are looked at.
- `connector/supervisor.ts` passes sleep and wake on, from the moment it follows
  the connection, so also during the launch resume, and projects what Go shows.
  It follows one connection: that of a core started in place of a lost one
  instead of the old one. `check-health` records nothing: Go
  [judges it](#the-desktop-calls) and follows a failed one up itself.
- `connector/remote.ts` reads the tunnel Go owns. It configures and starts none.
  `reset` forgets what an ended core showed; nothing composed calls it yet.
- `host/quit/collect.ts` asks `stop` of kind `quit` once, whenever a core runs, with the
  deadline of the Quit; over a start under way it is eight seconds at most, so that
  the core can close behind it. Only `done` confirms it.
- `update/host.ts` asks `stop` of kind `update` once, under its hold and the
  execution fence, and goes on only over `done` with a `drain`. An update that is
  called off releases everything first and then sends `calledoff` with that `drain`
  once. A Quit sends none.

`observe` also names the connector's `session`: its binding, whether it is `open`
and, once closed, why it `ended`. It is the session of the running or starting
connector, or the last one of this run; before the first open there is none. It is
read in the same look as the tunnel, so a binding is never paired with another
connector, and its change raises the sequence. No endpoint, socket path, launch
file or secret is told. `earlierClient` says what became of a
[left client](#tunnel-client-process) an answer waited for. `open` ends with an acknowledged close: one of unknown
outcome leaves it `true` while `running` is already `false`.

| `ended`  | Closed by                                                                       |
| -------- | ------------------------------------------------------------------------------- |
| `owner`  | The owner's Stop                                                                |
| `quit`   | Quit                                                                            |
| `update` | An installed update                                                             |
| `change` | A change of the authority, the folder flow, a drain of Farol's own, or a repair |
| `lost`   | A recovery of a lost transport, or a start whose record was not kept            |

The desktop holds no binding of its own for a session Go opened. It reads the
one in the newest observation each time: of an `open` session only while
`running` is also true, never once the core is gone, and only of this core and
build (`bridge/computer/connection.ts`, `bridge/computer/connector.ts`). The health view,
`check-health`'s polling evidence, the connection check, the app verification and
the self test use it, and refuse without it. The owner-stopped view is drawn from
a closed session whose `ended` is `owner`, over Go's stopped health answer for
that binding, which Go gives only while the session's recovery is settled.

Of such a session the desktop knows the binding alone. It compares the binding
of a verification receipt, and leaves the execution and the challenge the receipt
names to Go, which holds both.

Go registers a window Stop against each active start under the connection
lock. After releasing the reservation, a withdrawn start waits for the newest
such Stop within its waiting budget. Only a confirmed Stop settles an unknown
`CONNECTOR_EARLIER_CLIENT_ENDING`, `CONNECTOR_RUNTIME_OUTCOME_UNKNOWN` or
`CONNECTOR_START_FAILED` as refused with `CONNECTOR_START_FAILED`. A successful
Stop record alone cannot settle an unresolved start held in memory.
A window Stop registered during the start suppresses runtime evidence.
If the Stop arrives during desktop readback, only a confirmed Stop removes
evidence or settles an unknown start. Go grants that settlement with
`stopSettles` only for the three codes above, and never for a runtime which
nothing could record: no Stop settles that one.

The setup answer encodes progress as `step` and `status`. At credential admission
neither step ran. At `credentials` the status describes the save. At connection
admission the key is saved. At `connection` the key is saved and the status
describes the start. Only `complete` carries `done`, proving both steps.
After a lost reply, `credentials` is the first uncertain step and both steps
are unknown. The client may already be running. A snapshot cannot identify who
wrote a key. A request proven unsent leaves both steps unstarted. An engine
answer ending at credentials leaves the connection unstarted. Nothing is sent again.

### When the desktop's pipe ends

The core then tells every method that keeps a `PeerGone`, ends the contexts of the
requests, waits for their handlers and closes its owners. No answer of the desktop
can come any more, and no wait for one is kept. `computer.connector.start` carries
the word for every start of the process, the launch's own included: nothing more
is sent and a client that is not ready is waited for no longer. A start that had
sent its client answers as one that a Quit overtook does.

| Waiting                                                                                     | Ends by                     | Longest wait after the pipe's end       |
| ------------------------------------------------------------------------------------------- | --------------------------- | --------------------------------------- |
| `chat.browser.next` and the turns that wait for the page                                    | `PeerGone` of the exchange  | none                                    |
| `release.update.next` and an effect the desktop has not answered                            | the channel's context       | none                                    |
| `computer.connector.observe`, `settings.document.next`, `tunnel.observe`, `member.observe`  | the request                 | none                                    |
| `task.context.recover` and `task.context.delete` waiting for the execution fence            | the request                 | none                                    |
| A check whose message is authorized, a question about a file                                | no request is held open     | none                                    |
| A start: the client's readiness                                                             | `PeerGone`                  | none                                    |
| A start: the client's probe and doctor                                                      | any withdrawal              | TERM at once, a kill after 1 s          |
| A start: the publication and the open of the session                                        | their own bounds, kept      | 5 s each; the publication gate has none |
| A start: the lifecycle's preparation                                                        | its own bound, kept         | 5 s                                     |
| A start: the write of the client's profile                                                  | its own bound, kept         | 15 s, then the stop is unknown          |
| A stop of the tunnel client                                                                 | the client's end, kept      | 500 ms of grace, then a kill            |
| A stop with a member of the connector that has not left                                     | the member leaving, kept    | 5 s, then the stop is unconfirmed       |
| `computer.folder.list`, `search`, `preview` and `check` reading a root on a disk that hangs | the read's own bound        | 20 s                                    |
| A write of the updater under way                                                            | its channel's close         | 5 s, then the close fails               |
| The connector's session and what its socket runs                                            | `Shutdown` of the connector | 5 s                                     |

A change of the authority, of the key or of a folder's record runs to its end
whatever becomes of the request. All of this holds for a pipe that closed with a
Quit before it or without one.
`tests/engine/waits_test.go` and `tests/engine/closing_test.go` drive these over
the real core, save for the open and the preparation of a start, the folder
reads, the updater's write and the connector's session: those are read from the
code and driven by neither.

### The task slot in checks and verifications

`Slot` of `infra/admission` has two claims. A start, a resume's drain and a change
of the authority or the key claim it alone (`Claim`). A change over an idle
connector claims it too, from the connector's Stop to the end of the change; the
verification of a folder does not, because it claims the slot itself. `Busy` says
that anybody holds the slot and `Claimed` that one claim holds it alone: a caller
that must hold it proves that with `Claimed`. A check or a verification
claims it as a check (`Check`): checks do not refuse each other, because one runs
inside another (the connection check records the attachment before it
ends), and the desktop's admissions keep two of the owner's apart. Each kind
refuses the other at once; neither waits.

A start never runs a check inside itself. It asks the tunnel client's doctor and
publishes a challenge, and no check's owner. The resume gives its two holds back
before it checks a folder, so that check claims the slot as any other.

| Claimed by                        | Held                          | Refused with                |
| --------------------------------- | ----------------------------- | --------------------------- |
| The connection check's claim      | From a first claim to its end | `CHATGPT_TASK_IN_PROGRESS`  |
| Its preparation and its arming    | Inside that hold              | `CHATGPT_TASK_IN_PROGRESS`  |
| `custody.Claim`, of the app check | For the command               | `CHATGPT_TASK_IN_PROGRESS`  |
| `custody.Attach`, of the proof    | For the command               | `CONNECTOR_ALREADY_RUNNING` |
| `custody.Confirm`, of the proof   | For the record, not the wait  | Unknown, as each refusal    |
| `folder.Verify`                   | For the command               | `CONNECTOR_STOP_REQUIRED`   |

While a check holds the slot, a start answers `CONNECTOR_ALREADY_RUNNING`, the
resume waits, the supervision neither records nor recovers, a change of the key
answers `CONNECTOR_ALREADY_RUNNING`, a change of the authority answers
`CONNECTOR_STOP_REQUIRED` and one that drains
`AUTHORITY_CHANGE_IN_PROGRESS`.

From the beginning of a Stop until its record is written no check begins that
could send (`Slot.Stop`): the connection check's claim and hold, the hold of kind
`check` and `custody.Claim` are refused, so no challenge is spent for a connector
that is being stopped. What a check already sent is still recorded. A start and a
repair of the owner are refused meanwhile too, as saving and connecting is, with
`CONNECTOR_ALREADY_RUNNING`, and a Stop withdraws the one it finds.

Before a connection check is armed, its hold ends with its refusal and with any
preparation or arming that fails or loses its caller. A repeated step of a check
that already got further leaves the hold, because its Send may be under way. The
desktop can give a check up without a further call, so a check asked nothing for
five minutes loses its hold. From the arming on the hold is
[the settlement's](#how-a-connection-check-ends) and ends with it, or with a Send
that the slot could not record. A record of a Send is never refused for the slot.

No Go owner covers the whole of an app check or of a deep test: the Send is the
desktop's, and Go sees no end of it. The wait for the receipt of an app check is
`custody.Confirm`, which itself holds nothing. `computer.authority.hold` of kind
`check` covers both. It claims as a check, so the checks which it covers go on
under it.

A check that lasts between its calls, the connection check and that hold, never
locks the owner out. `EndChecks` takes the slot back from each:

- the owner's Stop, a Quit's and an installed update's, unless an unfinished
  original stop refuses it;
- the removal of a folder, and a change of a folder's access to `read`, unless
  another holder of the authority refuses it.

The ended connection check is settled at once as a superseded one is: `refused
before send` where it was never armed, `unknown` after that. No later step of it is
taken, the record of its Send answers unknown, its settlement publishes nothing,
and it is never sent again. A command of a check under way ends by itself. Every other change, the
key's included, a start and a repair are refused while a check holds the slot. A
resume refused for the slot, or for a change of the authority that holds it, sent nothing and is asked again after each command and every 30 seconds,
until it is made or an owner's Stop, a write of the settings or a Quit ends it.

One `Slot` is composed in `serve` for all of them: the start owner, the
connection check, custody and the folder owner.

### How a connection check ends

`app/services/check` owns the Ping from claim through shutdown. Boot gives it
the shared slot, timers and readiness sources together, before binding the RPC
and Chat routes. A launch without settings uses `check.Disabled()` and refuses
checks. The socket publication stays in `app/services/connector`.

`domain/connector/check` defines the scope, prompt and status acknowledgement.
`domain/connector/journal.go` keeps the attempt transitions.
`domain/connector/wire` defines the publication and verification values.

The engine ends an armed check by itself, whether anybody asks or not. The arming
starts one settlement for the attempt, which every 500 ms asks the native owner
for the receipt, for 90 s from the arming; no call extends that window.

- A receipt publishes `verified` with its digest, retires the armed check and
  records the attachment.
- Where the window closes, one last look decides: a receipt that is there wins,
  else the attempt is `unknown`.
- Each publication is tried once; one that fails ends the settlement.
- A look that the native owner does not answer is cancelled when the window closes
  or the check ends; the last look has 5 s.
- A Stop, a removal of a folder, a newer claim or an unrecorded Send ends the
  settlement without a publication, as closing the owner does (`Close`). A
  settlement that already published `verified` still records the attachment.

`computer.check.observe` says `settling` until the settlement has ended, the
record of the attachment included, and then gives what became of that record for
the attempt that was armed last. An arming that fails after its intent was
recorded settles the attempt at once, because no Send was authorized. An owner
that holds no slot arms nothing.

## Why a connection check may not begin

`computer.check.claim` judges a new operation ID before it stores an attempt. A
refusal carries its cause as the code of the outcome and leaves no attempt and no
hold, so the same ID may be claimed later. A known ID is
answered from the journal and is not judged again. The approval of the running
connector is renewed first, as for every other admission, and only while the
saved access still stands; a failed renewal refuses the check. The first cause
that holds is named (`domain/connector/begin.go`):

| Cause                                                                                                     | Code                                    |
| --------------------------------------------------------------------------------------------------------- | --------------------------------------- |
| The settings or the claims cannot be read, or the connector cannot say what it holds                      | `CONNECTION_CHECK_HOST_NOT_READY`       |
| A setup step, an app check or the end of the connector's process is unconfirmed                           | `CONNECTION_CHECK_SETUP_UNRESOLVED`     |
| No tunnel is saved                                                                                        | `CONNECTION_CHECK_CONNECTOR_NOT_SET_UP` |
| The saved runtime is not of this build and these settings, or no client is running: one that ended is not | `CONNECTION_CHECK_RUNTIME_NOT_RUNNING`  |
| No app is chosen                                                                                          | `CONNECTOR_APP_TARGET_REQUIRED`         |
| The retained proof is over another folder than the check                                                  | `CONNECTION_CHECK_OWNER_CHANGED`        |
| There is no proof, and the challenge of the running start is used or not the saved one                    | `CONNECTION_CHECK_ALREADY_ATTEMPTED`    |

A Full check in ChatGPT asks the same through `inbound/peers/connection`, and Chat
stores no attempt when it is refused
([one-shot operations](../chat/oneshot.md#deep-test-and-connection-test)). The
first five causes are judged once for both. The last two, and claims that cannot be
read, refuse a Ping alone: the message of a Full check carries no challenge and needs
no proof, so it may be sent after a Ping that nobody answered. A Full check also
waits for a Setup step of the Computer or of ChatGPT and for a folder edit of
unknown outcome. Its answer names the app, the runtime and the generations.

The folder of a check is the verified one, else the one verified last while it is
still approved, else the first approved one. The preparation takes it from the
settings and not from the request, and its answer names it.

The connector answers the challenge of its own start and no other, so a challenge
is never made for a check. It is used once its claim is written, which is before a
message is sent, or once a call of the tool ended without a proof. Only a new start
makes another: `Disconnect`, then `Connect` in Setup under `Connect this Mac`.
`Prepare new test` is not offered while the settings hold a challenge. The saved
attachment stays as it is.

## A redelivered connector call

The tunnel service may deliver a call again to the connection that takes the
place of a lost one. The new core starts with empty memory, and no call with an
effect runs a second time:

| Call                                           | What stops a second run                                                                       |
| ---------------------------------------------- | --------------------------------------------------------------------------------------------- |
| `computer.workspace.write`, `edit`, `remove`   | The durable mutation record of the operation ID, written before the file is touched           |
| `computer.process.start`                       | The durable reservation of the operation ID, in the same journal, written before the dispatch |
| `computer.process.cancel`                      | It needs the attempt in the memory of the core that started the command                       |
| `computer.connector.verify`, `catalogueverify` | The challenge is minted anew for every start                                                  |
| `computer.connector.verification`              | Only the check armed in this core is acknowledged, by its new ID                              |

A status call without an ID can acknowledge a check that the owner armed and
sent in the new core. The record key is the operation ID with the owner, profile
and Computer, none of which changes with a restart, and no record is removed.
The `task.handoff` methods are declared on the wire and served by nothing; a
handoff effect needs its own durable record before it is served here.

## The Go owner of the automatic resume

`app/services/resume` owns what Farol does by itself with the saved connection:
at launch, after a command, after a delay over an unknown file mark and after an
update that was called off.

- One run at a time, on one goroutine that `Close` ends and joins. `Suspend`
  holds runs and the delay until `Wake`.
- `Launch` resumes once. It starts nothing without the settled folder check,
  after Quit, after an unclean end or once the owner took the connector over.
  Without the settled check no later look at a file mark gives the connection of
  an earlier run back either. `Answered` looks again after a command.
- The desktop can say that a core is the successor of one that was lost in the
  same run of the app and whose end it saw. That launch resumes although the run
  did not end cleanly; consent, the running record and every other rule still
  apply. A new core cannot see a Stop that the lost one never recorded. While
  such a Stop, or a change that stops the connector, has no answer, the desktop
  asks the new core for an owner's Stop of its own (kind `renewed`, a row of
  Farol's in the operations log) before it tells the launch,
  and after an unclean end always (`apps/desktop/connector/stops.ts`). Nothing
  has to run for it: done, it leaves no runtime saved that a launch or a later
  look could resume. Where it is not done, the launch is told as one after an
  unclean end that may not start
  ([why nothing runs twice](#a-redelivered-connector-call)).
- `Stop` takes the owner's Stop at once: it cancels the start under way and waits
  only for a drain or a start. No run that had begun starts anything afterwards.
  The caller runs the ordinary Stop and then says `Stopped`, with whether the
  settings took it where it was the owner's.
- An owner's Stop that the settings did not take holds every start of this owner:
  they may still name a connection to give back. The hold ends once a start of
  the owner's own was answered other than refused (`Started`), or a Stop of his is
  saved. A Connect that ends before its start, or whose start is refused, leaves
  it. A Connect that an update's Stop ended once it had sent something ends the
  hold all the same, and one withdrawn before that is refused and leaves it: a
  later Stop of the owner leaves it always. It is in memory alone, so the next engine
  decides by what is saved. A folder check goes on under it.
- The folder flow of the window gives a connection back only through this owner.
  Its Stop and its start carry `resume`; the owner's buttons never do. `Ended` is
  told where that Stop, or a stop for a change of the authority, was confirmed,
  and whether it ended a live connector: one that ran, one whose client had died
  with its session still open, or one that a recovery or the resume was giving
  back. The saved runtime does not count. Then `GivesBack` admits one start for it. Any Stop of the
  owner takes that away until he connects, whatever the settings took of it, and
  so do Quit and the end of the engine. Without it the start is refused before
  anything is written: with `CONNECTOR_STOPPED_BY_OWNER` after a Stop of his, and
  otherwise, as in an engine that took the place of another, with
  `CONNECTOR_START_FAILED`. Such a start never ends the hold (`Started`), and
  such a Stop is no Disconnect: it is saved as stopped, its session ends for a
  change, and it lets go of no session whose open or close ended unknown.
- After each folder check before a plain resume the settings must be exactly
  that check's one write (`settings.OwnRefresh`); any other write wins over the
  resume. A check of unknown outcome is settled by reading the file: it goes on
  where the file shows that one write, and is not sent again elsewhere.
- No connector is started while an approval that a write
  [left unpublished](settings.md#the-owner-of-the-document) is not published: the
  start is kept and made once it is.
- After the check of an unknown file mark the saved drained runtime decides
  instead: the connection comes back only while the document still says that
  Farol drained it, under the present connector and Computer generations. A
  changed preference leaves that standing; a changed folder, connector or key, or
  an owner's Stop, does not.
- A quiet drain needs both holds, nothing running or pending as read under them,
  the document its checks were made over and a confirmed stop. Only then is the
  drained record written.
- A failed measurement or check decides only over the document it was made over:
  once another write has moved it, nothing is spent, stopped or withdrawn, and a
  write among the withdrawals ends them. Farol looks again.
- `CalledOff` gives the connection back for exactly the record the update's drain
  published, once. It is refused, and the drain kept, while Go still takes the
  desktop as closed: the desktop then tells its facts again and asks once more.
- `View` also says whether Farol is restoring the saved connection: a run is
  about to start it, a refused start is owed, or the check of a file mark keeps
  one back that Farol gives back after it. An owner's Stop ends it at once.
  [What the window says](#connected-means-observed-running) rests on it.
- The ports are in `app/ports/capability/resume.go`; `app/services/settings`
  answers the record port as `Resumes`. Its folder check is the owner's ordinary
  `computer.verify-workspace`: admitted by the
  [authority's owner](authority.md) as every change that rebinds the authority,
  then made by `app/services/folder`; the authority's owner answers it as
  `Resumes`. `app/services/settings` records the withdrawal of a check as
  `Folders`, `infra/repos/folder` measures the root and `pkg/clock` is the timer.
  Its two holds are the start's reservation and slot: the authority's
  `Reservation` answers the first, `infra/admission` the second. Its connector is
  `app/services/start`, which answers it as `Resumes`: `State` from memory, a
  `Start` under its own admissions, and `Drain`, the confirmed stop under the
  holds the resume has. It is refused where it asked nothing, without them or
  over an original stop, and records nothing of the runtime.

`tests/integration/resume` replays `tests/fixtures/connector-resume-cases.json`:
each path of the removed desktop code with the order of its calls. The rows are
frozen: nothing records them again.

Where Go differs, on purpose:

- A drained record or a withdrawal of unknown outcome is not sent again while
  the file mark stands: the window shows the failed check with its ordinary
  action. The desktop counts it as a failed attempt and sends it again.
- A check of unknown outcome is settled by
  [reading the file again](settings.md#unknown-outcome). It is counted as an
  attempt only where the file is as before the check and withdraws nothing,
  also as the second one. It is not sent again where the file does not settle
  it.
- A connector that is gone with an effect still open is not recorded as drained.
  The desktop records it when the effect turns open during the run.
- A drain that sent nothing, as over a pending original stop, is an ordinary wait
  and a later look goes on. The desktop takes it for an unconfirmed stop, which
  it never tries again.
- A Stop that had nothing to write still keeps the run under way from starting.
- An owner's Stop also refuses a called-off update's start, and each such record
  is answered once.
- Looks after several commands coalesce into one.

### Connected means observed running

A runtime saved as `ready` is what Farol wants to restore, no more: it stays
saved across a force quit, a skipped or held resume and a restart. The window,
the sidebar, the setup pages and the menu bar say "Connected" only of a runtime
that this core observes running. The observation carries `running`, `starting`
and `restoring`, and the desktop reads them as one of four. `running` is true from
the moment the client is this core's process, before it has reported, so it says a
connection only once `starting` is over. `restoring` is true
from before the resume starts anything until it ends, and while a lost connector
is recovered; a Stop of the owner ends it.

| The desktop reads | When                                                      | The window                                                                                                |
| ----------------- | --------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| `running`         | the client runs and no start is under way                 | "Connected", as the transport observation allows                                                          |
| `resuming`        | otherwise, Go says `restoring`                            | "Connecting again…" with Disconnect, and nothing is asked of the owner, whatever is saved                 |
| `restoring`       | the launch has not yet asked for the resume, or Go starts | the same over a saved runtime, which is about to be given back; over none, the start's own command speaks |
| `stopped`         | anything else, a core that is gone included               | over a saved runtime "Not connected", with Connect as the one step: a repair of the saved                 |

One function reads these with the transport observation
(`apps/desktop/ipc/computer/tone.ts`). Home, the rail light, Connect, the setup
overview, the menu bar icon and the tray say what it says, so a connection in
doubt is never calm in one of them and in attention in another. The main process
and the window hand it what each knows and it alone says what counts: a limited
session holds and checks nothing, and a check does not bring a stopped saved
connection back.

The saved runtime cannot tell this by itself: the start that the resume or a
recovery makes clears it first, and it is saved again only once the connector
runs. A core that ends tells the window to read again.

After a crash of the whole app the launch does not resume, so it writes nothing:
the saved runtime reads `stopped`. Nothing new is stored for any of this.

## Launch root owners

Go alone decides the three states under the launch root that say whether work may
start and whether a Stop is proven. Names, bytes, modes, lock protocol and
archive layout are the ones TypeScript wrote, so a root left by an older version,
or by its crash, is read as before, and an older process that still holds a lock
is respected. A core without a state directory admits no member and serves no
launch or receipt method.

| State                                                   | Owner (`app/services`) | Files (`infra/repos`) |
| ------------------------------------------------------- | ---------------------- | --------------------- |
| `mcp-lifecycle/`                                        | `lifecycle`            | `lifecycle`           |
| `execution-fence/` and `execution-fence-mutation.lock/` | `fence`                | `fence`               |
| `connector-verification-receipt.json`                   | none                   | `receipt`             |

The receipt has one port, `repo.VerificationReceipt`, and one store with one
lock, which boot composes once for the launch root and its askers use directly.
A start clears it. A drain of the [authority](authority.md) removes it under one
certificate with one digest. A failure is refused before the unlink and unknown
from it on.

The execution fence covers a member's call for as long as the core runs it: a
summary phase and such a call never overlap. It does not cover a command that
runs on after the call that started it has returned. The service can reserve a
shell marker for one, and no product code does, so a chat may be compacted while
such a command still runs. TypeScript had the same gap.

A Stop and a preparation or a confirmation are ordered by a revision, the
owner's lifetime and the number of its newest Stop. A Stop answers it, a read of
the state answers the current one, and a preparation and a confirmation carry
the one their asker saw last. One that is not current is refused and writes
nothing, however late it runs, so a Stop is taken while a preparation waits for
a member to leave.

- An unreadable, foreign or half-written file refuses new work and is left
  where it is, the cut markers below apart. The fence reconciliation drops what
  the context store no longer holds as running. A launch runs it when the
  [context owner starts](../chat/README.md): only
  where a record stands.
- A `stopping`, `revoked-` or `active-` marker that holds only a beginning of its
  content, the empty one included, was cut short, as by a full disk, and stands
  as a whole one does. A Stop or a revocation only closes admission: after a cut
  Stop it stays closed until the ordinary confirmation under the exclusive
  `lifetime.lock`, and the owner's next start of the connector removes the
  marker. A cut `active-` marker, which only an earlier release published, is
  history like any other: a member holds the shared `lifetime.lock` before it
  writes its marker and for as long as it lives, and member markers are read only
  under the exclusive one. A cut `prepared-` marker, which only an earlier
  release published, admits nobody and no member joins over it. A revocation,
  which runs under the exclusive lock, takes it as it takes a whole one, so that
  it does not close the start. Any other content is refused.
- A lifetime marker is written under a name of its own and takes the marker's
  name by an exclusive rename, so a reader beside the writer finds no marker or
  what its writer left. Where the write failed, a `prepared-` or `active-` marker
  is taken back and never gets its name; a Stop's or a revocation's gets it. No
  rule reads a file that a crash left under the other name.
- 0.5.34 reads every marker only whole. Over a cut `active-` or `revoked-` marker
  it refuses its own start; over a cut `stopping` marker it refuses a Stop, its
  confirmation, a preparation and a join. It writes its markers at their own
  names, so it can leave a cut one itself.
- A change that may have reached the disk fails with an unknown outcome. A
  raise that answers unknown counts as raised.
- No process identifier is recorded or consulted. Only the exclusive
  `lifetime.lock` proves that no member is left; a marker that stays behind is
  history. A shell marker and the mutation lock outlive their process and are
  never taken by age.
- One removal is new: a fresh start that holds the lifetime and the admission
  alone removes the mutation directory if it is empty, because every holder is
  then proven gone. TypeScript left the fence shut for good.

### Members are connections

The MCP process runs no effect of its own: each one goes over its connector
connection to the core. That connection is the member.
[`app/services/lifecycle`](../../../../apps/engine/modules/computer/app/services/lifecycle/connection.go)
decides what it may call, and
[`inbound/rpc/lifecycle`](../../../../apps/engine/modules/computer/inbound/rpc/lifecycle/guard.go)
says which rule each method falls under:

Of the methods that all connections share, the core serves on this socket only
those that a module publishes for it. `Published` of `inbound/rpc/connector`, of
`inbound/rpc/audit` and of the Task delegation names them, `boot` joins the lists, and a shared method on none of them opens no
socket. Each connection also serves three methods of its own, which the lists do
not check: `computer.member.join`, `computer.member.leave` and
`computer.member.observe`. The names of the socket's folder
and files, its greeting and its refusals belong to the connector package.

The five workspace reads (`computer.workspace.{catalogue,bootstrap,read,list,search}`)
of one connection run beside each other, eight at a time. A ninth waits its turn,
and nothing sent after it but the member's waiting read starts before. Each still
takes its own authority check, lease and record, and answers come in the order
the reads end, told apart by the request ID.

Verification, the selected Codex read, join and leave run alone. They and each
effect start once the five shared reads sent before them have ended. An effect
waits for no other read: the retained mutation read
(`computer.workspace.mutation.read`) and the process read
(`computer.process.read`) are as before, and so are effects among themselves and
the member's log calls. The host pipe serves the five reads one at a time.

The member's waiting read waits for none of these. The core reads the connection
beside its calls, up to 32 that wait for their turn, which is as many as the
process leaves unanswered, and starts that read as soon as it arrives
(`Method.Ahead` in `pkg/envelope/envelope.go`). What waits keeps its order.

A search holds one file of at most 8 MiB at a time and scans it where it was
read, so the searches of the whole engine, the owner's folder search included,
share eight places: one that finds none waits for its turn inside its lease. The
wait counts against the lease: the scan ends at its five seconds or with the
lease, whichever comes first, and no place is taken for less than a second.

A call that expires on the MCP side ends the whole connection, and with it every
tool. A call that names no deadline therefore waits out the core: 18 seconds
without an answer, the 15-second execution lease under which the core answers it
and a margin (`leaseAnswerMillis` in `apps/desktop/bridge/lane.ts`). A lease
starts when the core reaches the call, so an answer to a call sent before it
starts that wait anew, up to 30 seconds in all. A core that answers nothing is
still noticed after 18 seconds, and a deadline a caller names is kept as named.

- `computer.member.join`, with the digest of the launch file, is its first call.
  Until it is answered every other call of the connection is refused, and a
  second join is refused. The core then holds the shared lifetime lock for it.
- Every call runs inside the execution fence, asked once by the service that
  raises it. A standing Stop refuses the call; a Stop that arrives while it runs
  leaves its outcome unknown. While an update holds the authority a change and the
  start of a command are refused before that, with `AUTHORITY_CHANGE_IN_PROGRESS`:
  nothing of them was claimed. A search is the exception: it reads only and may
  wait for its place, so a Stop ends it at once and refuses it. So does whoever
  takes the fence alone, an update's drain (`COMPUTER_UPDATE_DRAIN_ACTIVE`) or a
  summary phase (`COMPUTER_SUMMARY_PHASE_ACTIVE`): it ends the searches under
  way and holds new ones back until it has the fence, two seconds at the most.
  A Task handoff call is told of the Stop and ends its own wait for Codex
  (`Method.Settles`): a change among them answers what became of it, and what a
  read found is not given out.
  Only `operation.log.{append,labels,flush}`, which record what the member did,
  need the join alone. A refused lookup in that log reaches the tool answer with
  its class and code.
- `computer.member.observe` is the one waiting read by which a Stop reaches the
  process. It is bounded and asked again; when it fails the process closes. A Stop
  is heard at once whatever the process has under way, also a call that runs alone
  or an effect that waits for reads. The Stop is confirmed where that work ends
  and the process leaves within the five seconds the Stop waits; a longer call
  leaves it unconfirmed (`tests/engine/hears_test.go`).
- `computer.member.leave` ends the membership and is refused while calls are
  under way; the process asks again for two seconds, and only one that left says
  on its stderr that it drained. A connection that ends without it is a member
  that crashed: its
  marker stays and its lock goes, after the core has ended or classified every
  call that connection started. A departure that could not be recorded answers
  its failure and keeps the lock only until the connection ends; the marker stays
  as history.

A process that outlives its core is harmless. It can start nothing: it has no
path to the workspace or a shell except its connection, which is gone with the
core, and it closes itself. The next core finds its marker and no lock.

### The desktop calls

`computer.launch.{observe,drain,release}` are all the desktop asks, and
`inbound/rpc/launch` serves them one after another. `Kept` of `app/services/fence` holds the
one drain it took. The launch is
prepared, stopped and confirmed inside the core, by a start and by the drains;
a second preparation revokes the first. `drain` holds the execution fence for an installed update
until `release`, or until the desktop connection ends. Under the fence it reads the
mutation records an earlier release left in `mutations` of the launch root, which
nothing writes any more: over one that is prepared or of an unknown outcome, over a
foreign name or over more than 4,096 entries it is refused with
`UPDATE_WORK_PENDING`, and over what it cannot read or trust it answers
`COMPUTER_MUTATION_STORE_UNAVAILABLE`. Neither keeps the fence. Raising, lowering,
releasing and reconciling the fence happen inside the context owner and cross no
pipe. A fresh start is part of the core's own start and passes an inherited Stop.
So does the successor of a run whose drain it has proven, after it excluded every
member and found no shell command unproven: the end of that Stop is known. It
acknowledges nothing. Any other inherited Stop stays unconfirmed, and only the
owner's Stop or a repair settles it.
A fresh start revokes the contracts of the run before only once the core holds the profile,
so a core started beside a living one is refused having written nothing. A fresh
start alone releases an
[original stop left unfinished](authority.md#a-stop-left-unfinished) by an
earlier run.

Without a core the desktop drains nothing. A Stop asked of a core that is gone,
or whose answer was lost, stays unconfirmed for the run.

The closed reconciliation of the TypeScript owner was removed with it; its
callers had been removed before. Go reads a pending `reconciling-` claim and
refuses.

[`tests/integration/computer`](../../../../tests/integration/computer) holds Go
to the trees and answers the TypeScript owners recorded before they were
deleted. Nothing records those rows again.

The app/root/TypeScript adapter tests use offline value or stream fixtures and
synchronization. Four native Store suites cover journal publication, withdrawal
and refusal. Darwin socket suites exercise private endpoint identity, same-user
authentication, canonical handshake, route restriction, bounded close/cancel and
path substitution. The appended-byte publication regression is authored; its
execution must be recorded separately against the final bytes. The
protected-file loader, process composition, normal Dev, external client, package
and installed journeys remain distinct qualification gates.

## Tunnel-client process

`apps/engine/modules/computer/infra/tunnel` implements the consumer-owned `client.Tunnel` port
for the tunnel-client: executable check and probe, `init` and `doctor`, the running
tunnel, readiness, stop, the passive health and poll reads and the content-free
lifecycle reports. It is the only code that runs the client. `boot` builds one per
backend once the desktop names its private root, HOME and TMPDIR.

One supervisor runs one tunnel at most. The client is started by an anchor, this
binary in a hidden mode (`tunnel.Anchor`), which leads a new process group. The
anchor ignores TERM and INT, reports the client's end and kills its group when the
pipe from its owner closes. The owner signals the group only while the anchor is
not yet reaped, and calls it gone only when a probe answers ESRCH.

The MCP server the client is configured with is this binary too, under its
`computer-mcp` command: the client gives a shell the one line
`'<engine>' 'computer-mcp' '--launch-contract' '<file>'`. The line takes nothing
from the desktop, but a start still goes on only while the execution resources the
desktop told are confirmed, and still in place after its wait.

A configuration and a start never run beside each other: the second is refused. An
unknown outcome of either forbids another of both in that supervisor, and a
configuration is refused while a tunnel is owned. A `Stop` that ended unknown is
final in that supervisor: later Stop, configuration and start do nothing. Only the
owner's own close (`Shutdown`, when the backend ends) tries again, and its failure
joins the result of `serve`. A start that waits for readiness when a Stop is asked
is answered by that Stop: proven, it is `unreachable`, the client having exited
before it was ready; unproven, it is unknown. The anchor's close report tells the
exit code or signal that was seen, or unknown; `forced` says that a KILL was
sent. `Stop` does not wait for a preparation: a start that has spawned nothing is withdrawn and never spawns; one
that is spawning is waited for a bounded time, else the stop is unconfirmed.
A start that fails after the spawn ends the group first: proven gone is
`unreachable`, otherwise `outcome_unknown`. Each readiness request has only the
readiness time that is left. The key reaches the client only as a
`file:` reference. The executable is verified by digest before each use and then
run by path, so a file replaced between the check and the launch is not detected.

A core that is killed gives up its own locks before its anchor has ended the
group. So each client inherits the lock of `client.lock` in the private root,
through the anchor, and the core closes its own copy after the spawn: the lock is
taken while the client, or anything it started that inherited the descriptor,
lives. A start takes it first and only then checks again the app's resources at
their configured places and the client's digest, so that the check is right
before the spawn. Where the app runs from a private copy of the installed image,
that check reads the whole copy and requires that the engine, whose own command
the client runs, lies in it; a `Stop` that withdraws a preparation
lets its lock go at once. It waits up to five seconds for an earlier client to
end; a Stop or a Quit ends the wait. After the five seconds nothing is spawned
and the start is of unknown outcome, because whether that client ever ends is not
known. A later start asks the lock only after a Stop or a fresh core has settled
the saved unknown. The file is never removed, and no process number is read or
kept.

A `Stop` is confirmed only while no client holds that lock: after it has ended
what its core owns it asks the lock, also in a core that has started nothing yet.
A free lock, or none that any start ever made, answers at once. A held one is
waited for the same five seconds, and then the Stop is unknown: nothing is
signalled for a client the core does not own, and the next `Stop` asks again.

Where only that held lock keeps an answer from being known, the answer is
`CONNECTOR_EARLIER_CLIENT_ENDING`, and `app/services/connection` owes one
ordinary Stop, also for a start or a recovery of Farol's own. Every supervision
period (30 seconds) it asks only whether the lock is held, at most 20 times.
Once it is free it runs that Stop, with Farol's resume held back until the
record. It starts nothing. The Stop is recorded as the owner's where the owner's
is owed, also with an update's in between or beside it, and otherwise settles the
unknown runtime alone. An owner's Stop which joins one under way saves the
unknown runtime as his own does. A command of the owner or Quit cancels the
debt, and so does a start begun after the answer that sent or wrote something;
one still under way is asked about again. Quit first records the owner's Stop that was owed where
its own halt is confirmed, and waits for nothing more; where it is not, the next
launch finds the saved unknown and does not give the connection back. `observe`
says `earlierClient`: `closing` while it asks, `open` after the last question,
`closed` once the client ended and what was owed is recorded.

A Stop that Farol itself asks at an app start is the owner's to this rule: over
a left client it answers `CONNECTOR_EARLIER_CLIENT_ENDING`, not
`CONNECTOR_STOP_UNCONFIRMED`, and is owed and recorded as the owner's, so that
the owner is never locked out. No start may send or write anything between it
and the owed Stop.

`tests/fixtures/tunnel-command.json`, `tunnel-endpoint.json` and
`tunnel-health.json` were recorded from the TypeScript functions this package
replaced, and nothing records them again. The Go package replays them. Only the
`configure` and `refusedCommand` rows of `tunnel-command.json` are not that
recording: they state the engine's own MCP command, which TypeScript never
configured.

### Causes Farol cannot tell

Of a failed server poll the client's health report gives a category and at most
an HTTP status, no error text. 401, 403 and 404 ask the owner for the tunnel and
the key; 429, 5xx, a timeout and a network error are retried. Any other 4xx reads
as unavailable, of an unknown cause, never as connected.

Open points, none guessed at meanwhile:

- **Name resolution** is one `network_error` among the others. Telling it apart
  takes a lookup of Farol's own, which is network behaviour it does not have
  today. Recommended if the owner wants it: after a `network_error` only, one
  lookup of the server's name by the system resolver, with no request to the
  server.
- **A clock that is far off** is not told. Go gets no answer from a remote server
  while it connects, so it has no `Date` header to compare with, and a clock so
  far off that certificates fail ends the handshake before any answer. Recommended:
  leave it open.
- **A proxy** does not reach the client. It gets a closed environment (`PATH`,
  `HOME`, `TMPDIR`, its state directory, terminal and locale words), so no
  `HTTP_PROXY`, `HTTPS_PROXY` or `NO_PROXY` of the owner's, and Farol passes no
  proxy argument. The client of the pinned version would honour those variables,
  `TUNNEL_CLIENT_HTTP_PROXY` and the per-target `CONTROL_PLANE_`, `MCP_` and
  `HARPOON_HTTP_PROXY`, and the flags `--http-proxy`,
  `--control-plane.http-proxy`, `--mcp.http-proxy` and `--harpoon.http-proxy`
  (a URL or `env:NAME`); nothing was found that reads the macOS system proxy.
  Behind a mandatory proxy the connection therefore fails as a network error.
  Recommended: an owner setting of one proxy URL, refused when it carries a user
  or a password, given to the client as `--control-plane.http-proxy`.

### The desktop calls

`apps/engine/modules/computer/inbound/rpc/tunnel` serves `computer.tunnel.{observe,probe}`
over `app/services/tunnel`; the
configuration, the check, the start and the stop of the client are Go's own, in
process, and no wire method asks for them. A probe answers with a job; `observe` with `next`
takes its result, or a lifecycle report, from a queue, and every answer carries the
owner's state. A refused answer says that the call changed nothing and may be asked
again. An unknown one says that it may have. Each Stop is counted.

Go decides whether the process may be configured, started or stopped, how it ended
and what a sample says of the transport; a sample of another generation than the
running one is unknown.

`observe` with `ready` and `polling` together is the owner's health check of the
runtime the window shows. The connection's owner (`app/services/connection`) admits
it by the saved settings before anything is sampled: only the ready runtime of this
build and of the present folders and connector. The tunnel is then asked once, its
poll counters only where it is ready, and `JudgeHealth` of `domain/connector` reads
the sample against the settings as they stand after it. A healthy one is answered
with its counters. `unavailable` names what the sample found: an unknown end, an
exit or a client that is not ready; a check of the supervision is then owed. It
begins when the slot is free and no command is served, so with the `answered` that
follows the owner's command, or at the next tick where that word is lost.
`refused` says that there is no evidence about the runtime. When the counters are
recent, stale or say nothing is `JudgePolling`, behind `computer.connector.polling`.

A `probe` that does not only verify is the choice of another client. `AdmitClient`
refuses it over a key change or a start of unknown outcome, before the file is run,
and after it where a client runs. A pending app check alone refuses nothing: it is
marked over no other unknown outcome and no other begins under it, `SelectClient`
keeps its mark, and a start asks the tunnel and the client's lock, not the record.
Without readable settings both are refused.

A `computer.tunnel.observe` that outlasts its deadline ends alone: at most sixteen
such reads are awaited, and a late answer is still taken, because it may carry the
end of a job. Each state carries a rising revision, and the desktop keeps only a
newer one of the same core. A sample that was never taken, for want of room or
because its answer is late, is no evidence.

`apps/desktop/connector/remote.ts` is the desktop's side. It keeps Go's last state
for the callers that must answer at once, and what Go cannot know: that an answer
was lost. A Stop whose answer was lost is not sent again: what became of it is
read. A core that is gone leaves a tunnel it owned
unconfirmed, although the anchor has ended its group.

Whether a launch resumes, and which folders it checks first, is `Plan` of
`domain/connector`; after the check of an unknown file mark's folder it names only
the other folders still checked by another build. Before Farol stops a running
connector for that check, `Resumable` says whether the saved connection could be
given back. Go asks both itself.
