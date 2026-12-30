# Persistent coding tasks

## Reference documents

- [Task handoff](handoff.md)
- [Control contract](inbound/peers/control.md)
- [Observation contract](inbound/peers/observation.md)
- [Selected thread contract](inbound/peers/selectedthread.md)
- [Configured model policy](inbound/peers/modelpolicy.md)
- [Current Task settings comparison](inbound/peers/currentsettings.md)
- [Saved current Task source](inbound/peers/currentsource.md)
- [Claude client](infra/clients/claude.md)
- [Codex client](infra/clients/codex.md)
- [Parent Chat peer](infra/peers/parent.md)
- [Process peer](infra/peers/process.md)
- [Workflow runtime](infra/workflow.md)

The desktop supplies `codexRead: { hostId: "codex", trustedTemp }` through
`--codex-read-host` and `--codex-read-temp`. Go validates the pair together.
The ordinary native launch enables [handoff](handoff.md) reads and starts
for authorized connector participants. Starts require Full command access,
no exclusions, a qualified live project and the message proof. Separate
provider history and connector controls remain off. Saved work remains
readable after command withdrawal while the folder and binding still qualify.

Home lists agents and offers Stop and Release folder over the owner pipe.
Release frees the folder of an exact unresolved start without settling it,
sending a stop or allowing a second dispatch. A late observation of a
running turn restores occupancy. The reader rotates across unfinished
tasks, including released starts. It wakes on opening, dispatch,
publication, amendment and restoration. It checks a fresh grant after each
10-second pause, with 8 seconds per read and up to 12 hours per window.
Source tests leave packaged, installed and live qualification to the host.

The pure configured-model decision is selected through Go on the desktop's
Task setup path; see the model-policy contract above. It opens no Task or
provider lifecycle. The lifecycle foundation below remains separate.

This is a root-compatible application-policy foundation based on accepted
K0/K1 `acb131d9e7d483296d4edac262cf881cddfb91bb`. The selected lifecycle owner
was prepared on source-only dependency `94c2beb1e81a08f7f36656d88fb4a59885ea5992`,
which is not an accepted main/runtime checkpoint. This Task lifecycle is not wired into the shipping
backend or MCP catalogue by the model-policy capability. No production filesystem journal, native provider
transport, authority issuer or parent messenger is implemented by this slice.

`domain` owns coding-task identity and lifecycle. `app/services/task` owns
resolve, create, observation/result retention, supported control and parent
delivery. Every `Service` method takes one `...Command` or `...Query` and
returns `*...Result` (ADR-0002); the `inbound/peers/control` and
`inbound/peers/observation` wire types keep `Request`/`Response` and map explicitly.
Consumer-owned ports are in `app/ports` by kind: `repo` (the journal and its
owners), `store` (read scratch), `peer` (Computer and Chat), `client`
(providers, codecs, digesters) and `capability` (mechanisms of Task itself).
`infra/clients/provider` owns one
serialization gate per dispatch; `infra/intent` supplies the unchanged SHA-256
intention fingerprint. Trusted composition must inject both. `app` names no
encoding (ADR-0004): `infra/repos/task` owns the journal records, `infra/intent`
and `infra/policy` encode what they hash, `infra/settings` owns the canonical
form that saved settings are compared by, and `infra/workflow` checks the JSON
syntax of a child's output. These adapters
perform no provider calls and own no cross-operation singleton state. Chat
model turns and browser slots remain outside this module. No nested Go module or private transport is
introduced.

`app/services/profile` owns one backend's Task lifetime: the one journal, one
owner per Task ID, the original lazy clients, the recheck before a dispatch
writes, the slot of the one selected read, turn selection with completed
follow-up, and close. It reaches the journal, the client and the Chat parent
through passive `app/ports` values; composition only constructs it. It also owns
the [workflow](infra/workflow.md) captured over turns it already selected. A
selection that opens a client and then does not register it closes that client
once; a failed close is reported by the lifetime's close.

## Live task file and promotion lease

Go is the one owner of the live tasks (the ChatGPT tabs, `domain/registry`), of
`live-tasks.json` and of the rules over them. The desktop launches its core with
`--state-directory` and calls
`task.registry.*`; it neither reads nor writes the file. `host/startup/lease.ts`
does the desktop's share of the promotion lease.

`apps/desktop/bridge/task/registry.ts` is the client of those methods. It sends each
command once and answers done, refused, unavailable or unknown; after an unknown
it reads once and offers what it saw, without calling that durable. It holds the
state in the product's shape and the registry's order, never takes an older
revision, and reads again when the revision moved by anything but what the
answered task shows. `tests/contract/task-registry.test.ts` holds the client, and
the desktop tests' fake of the registry, to the real service through
`tests/fixtures/task-registry`, on macOS and Linux.

Every change of a task in the desktop goes through one interface, `TaskOwner`
(`apps/desktop/task/owner.ts`), and `apps/desktop/task/remote.ts` implements the
desktop's owner of it over that client. A caller names a task by the `taskId`
and `turnId` it took before its first await and handles all four answers. The remote owner keeps no rule of its own:

- One command is sent at a time, in call order; a display read does not wait.
  A command asked for after the client is lost, or after Quit took the last one,
  is answered `unavailable` and never sent.
- What it shows is what Go last answered, published after the answer, never
  before.
- A Cancel's result, or an observed window, activity or
  conversation that certainly was not stored (refused with
  `TASK_STATE_UNAVAILABLE`, or never sent) is owed to Go. It is sent again, in
  order and in the same queue, before the next command of that task and before
  Quit's drain, until Go stores it or refuses it as no
  longer of the task. A later conversation report replaces the owed one. A
  later activity or window report replaces owed ones only after the last owed
  Cancel result: `running`, `outcome_unknown` and a failed window
  every one of its kind, an idle or opened one only one like it. So a task owes
  few reports. While it owes any, a new report joins behind them. While a Cancel's result is owed, no other Cancel of the task is
  asked for: it is answered `TASK_STATE_UNAVAILABLE` and nothing is clicked.
- A task that owes a report, or whose report was answered unknown, is shown `outcome_unknown`; an unknown one is never sent again. This
  is for display only and makes no command legal. The revision it publishes is
  Go's plus one for every such change. Closing the task forgets both.
- `open` builds the routes of the stored tasks, all or none. With no Go core, or
  where open is refused, there are no tasks and every command is
  `unavailable` with `TASK_STATE_UNAVAILABLE`. An open that certainly gave none
  is asked for again by a later read, judgement or command, one at a time and no
  sooner than 5 s after the last; an unknown one is not repeated. Only the open
  of the start selects the first task. The command
  that asks may itself still be refused, and what else a start does with the
  tasks, the context reconcile among it, is not repeated.
- When a new Go core takes over, the desktop includes any unsent cancellation
  result in `open`, with the task's `taskId` and `turnId`. A refused or unavailable
  open leaves the result for a later open. After success or an unknown answer
  the desktop never sends that result again. Even after success, the old page
  shows `outcome_unknown` until the desktop restores the routes and adopts the
  new state. If route creation fails, a later open can rebuild the missing routes
  without repeating the cancellation.
- Each retained task keeps its page. The desktop removes routes for tasks that
  disappeared and moves a lost selection to the first remaining task, if any.
  At takeover it clears earlier doubts and sends any owed conversation address
  and activity after the cancellation, skipping activity for a task whose
  outcome is unknown. A command for the previous core gets `unavailable`.
- A task's route reports the conversation its page shows and clears it on the
  home page only. A window closed on another page that is no conversation, such
  as a sign-in page, leaves the stored one.

Whether a task command goes on is Go's (`domain/registry/command.go`,
`task.registry.steps`). The desktop sends what only it knows: whether it takes
work, shows fixtures, holds its one task mutation or can write tasks; for a
create whether a page can be made and the ready settings show ChatGPT as
configured, reachable and verified with a known outcome
(`apps/desktop/chat/startup/outcome.ts`). For a close it reports
whether the task's page is in use or already closing; for a Cancel whether the
task has a page. Go judges them with the
tasks it holds, in the order frozen in `tests/fixtures/task-command-order.txt`,
and answers the refusal or the steps in order; it changes nothing. No answer is
`TASK_STATE_UNAVAILABLE`, and no step is taken, except that an open desktop
whose core is gone still shows a held task's page on `task.activate`, which
stores nothing; a live core's unreadable answer shows none. The desktop takes an
answer only where it is one of that command's whole plans
(`tests/fixtures/task-command-plans.json`, held by both sides) that the facts it
sent and the tasks it holds allow. It removes nothing private before the task's
removal is done, and clears nothing of a task it holds. A close is named whole, so a
core lost after the removal leaves the context reported as kept while the
route still goes; a removal that is not proven stops it there. The desktop
keeps the mutation gate.

Quit waits, within one deadline, for the queued commands, sends
`task.registry.drain` as the last one, waits for a recovery under way, and only
then closes the core. A save that
did not end, a lost answer and a report still owed are recorded as unconfirmed,
`live-task-saves`. A Cancel of a page's work takes a ticket; the
route is asked for the page-turn epoch the Cancel saw and clicks nothing at
another one, nor, where no turn names the
conversation, on a page that replaced the one it was asked on. While the ticket is out, the route
holds that turn's Send if it has not left yet: a ticket stops the turn unsent,
and a refused or unanswered one lets it go on.

`app/ports/repo.Registry` is implemented by `infra/repos/registry` over an
explicit absolute directory. It reads and writes `live-tasks.json` with the modes,
schema 1 and bytes of the desktop's earlier TypeScript writer, with no version
change and no second file, so a build from before the switch reads it.

`Own` creates the directory, opens it and takes an exclusive kernel lock on that
open directory, with no lock file: one owner at a time. Another owner, in this
process or another, is the value `busy` after 21 attempts 5 ms apart, because a
lock that was just released can look taken for a moment. The owner loads, saves and confirms, and holds the lock until `Close` or the end of
the process. A save is refused once the path no longer names the held directory.
A build from before the switch takes no such lock: only one of the two may run
over a profile at a time.
The file is held to `tests/fixtures/live-task-registry-corpus.json`. A file of more
than 128 KiB is refused on read; the domain's limits keep the largest legal
state at 101,853 bytes, so a save has no size to refuse. A refused file is
neither repaired nor replaced by the load.

One difference remains: the domain's address rule is looser than the URL parser
TypeScript uses. Go takes what IDNA refuses in a non-ASCII or `xn--` host, a
non-ASCII host that ends in a number and is no IPv4 address, and whatever follows
a scheme other than `http`, `https`, `ws`, `wss` and `ftp`, `file` included. The
rule therefore does not stand in for that parser: the caller of
`task.registry.observe` must pass only addresses that the browser parser
accepted, as the schema says, or the TypeScript readers may be unable to read the
file.

A save checks the target, writes and syncs `.live-tasks.json.<uuid>.tmp`,
verifies the caller's lease hold if one was given, renames and syncs the
directory. It has three answers:

| Answer                    | Meaning                                                          |
| ------------------------- | ---------------------------------------------------------------- |
| no error                  | renamed, and the directory is synced                             |
| `repo.ErrRegistryUnsaved` | the old state is certainly still stored                          |
| `repo.ErrRegistryUnknown` | the new state may be stored; a caller must never call it refused |

After a failed rename or directory sync it reads the target again. A temporary
file left by a killed process stays: no reader looks at it
and nothing sweeps it.

`Confirm` settles an unknown save. It reads the target on the held directory and,
only where it is the new state, syncs the directory. No error means stored and
durable, `ErrRegistryUnsaved` that the old state is still there, and
`ErrRegistryUnknown` that neither is proven. A state that can be read and not
synced is unknown: a crash may still lose it.

`app/ports/client.Lease` is implemented by `infra/lease` in the `admission` role
over `pkg/lease`: `<state directory>/promotion.lease`, the file, record and
kernel lock of `host/startup/lease.ts`. Another holder, in this process or another, is
the value `busy` after 21 attempts 5 ms apart. `Verify` compares the named file
with the locked one,
`Release` empties the record and closes without removing the file, and a holder
that dies loses the lock. `tests/integration/lease` holds it against the
TypeScript lease run from source; it needs macOS and Node 24 and skips
otherwise. The hosted `native` job runs it through `task test:core:native`; on
Linux the `portable_core_rest` job skips it. Both packages build for macOS and
Linux and answer unavailable elsewhere.

## Live task service and its desktop methods

`app/services/registry` is the one owner of the live tasks of a run, and of the
stored file from `open` to the end of the run. It holds the
committed state in memory and takes one change at a time: the domain gives the
next state, the repository saves it, and only then is it what the service holds
and answers. A change that leaves the file as it is saves nothing. The adapter is
`inbound/rpc/registry`, under the contract `api/proto/task/v1/registry.proto`; no
`task.registry.*` method is concurrent, so their answers leave in the order of
their revisions.

`task.context.recover` and `task.context.delete` are the two that are concurrent:
both may wait 30 seconds for the execution fence, and a recovery that could not
have it 30 more for the sentinel, so the desktop gives them 75 and loses one that
is late alone. It asks again, as a new call, for one that Go had no room to run. A
late recovery is unknown until its answer comes: the desktop then reads the tasks
again, and until then counts them as unsaved, so that Quit
waits for it within its deadline. `recover` asks Chat through `infra/peers` for
what an earlier version kept of the tasks' conversations
([Chat](../chat/README.md)), writes each task's context that changed and answers
the state; a context that cannot be read is shown blocked. A save of unknown
outcome ends it as unknown. A refusal gives no tasks and says nothing of the
contexts: with a registry that is not open the recovery runs all the same, and the
engine keeps what it concluded. The contexts of closed tasks are swept only where
the file held tasks when it was opened: what this run added to a file that was
never written does not make it name the tasks of earlier runs. `delete` removes that
of one task, and only of one that is no longer in the registry. The registry's
seal lets neither start, cancels and joins one under way, and nothing is written
after it.

Go reads one request after the other, so any request waits behind a running
save. A `read`, `steps` or `task.model.resolve` that is not
answered in 15 seconds is lost alone. A command has 8 seconds and those 15 for what
runs before it. Then the desktop asks whether Go still answers, and an answer of the
command that comes before that one still counts, unless Quit or an
owner's Stop is waiting. A command without any is unknown, is never sent again and
ends the desktop's client. The
[client's rule](../../../desktop-core.md#wire-and-generation) decides both.

The host names the state directory with the launch flag
`--state-directory <absolute clean path>`, the one directory that holds
`live-tasks/` and `promotion.lease`. It is given once or not at all, and only
with a profile root. Constructing the service touches nothing. Only
`task.registry.open` may create a directory: it takes the ownership of the live
task file and reads it. Before recovering running tasks, Go applies a cancellation
result only when both `taskId` and `turnId` match the stored admission. The result
can settle even a completed task as `cancelled` or `outcome_unknown`. A stored
`cancelled` or `outcome_unknown` is final. Any remaining `running` task becomes
`outcome_unknown`, as does the summary of [an earlier version's Agent](#a-task-an-earlier-version-gave-a-native-agent)
that owes a result. Go saves the changes before answering or confirms the file
if nothing changed. Open is
unavailable without the flag, while another owner has the file, and over a file
that cannot be read, holds an identity that no frame can carry or cannot be made
durable. A refused open keeps no ownership and writes nothing, except where its
own save was unknown, and may then be tried again unless it fenced the service. A
second open answers the current state, and every other method is refused until an
open succeeded.

The runtime teardown closes the service once everything that works in the run is
joined, Chat's admissions last, and before the stores, the profile claim and the
profile are given up, so that the next owner of the profile finds the tasks free.
`Close` waits for a running change and its save, and may be called again.

Every command about a task names it by `taskId` and `turnId`, the value
its admission answered with and keeps for as long as the task lives.

| Method      | Lease | After drain | Answer                             |
| ----------- | ----- | ----------- | ---------------------------------- |
| `open`      | no    | yes         | the whole state                    |
| `steps`     | no    | yes         | the steps of a command             |
| `read`      | no    | yes         | the whole state                    |
| `admit`     | yes   | refused     | revision and the new task          |
| `cancel`    | no    | yes         | revision and a ticket, no write    |
| `cancelled` | no    | yes         | revision and the task              |
| `observe`   | no    | yes         | revision and the task              |
| `edit`      | no    | refused     | revision and the task              |
| `close`     | no    | refused     | revision                           |
| `drain`     | no    | yes         | revision and what is still running |

A change answer carries only the changed task. A pin can reorder the list, which
`read` shows. `close` removes the task; ending the service is not on the wire.
A ticket
names one `cancel`, is bound to the task and its admission, is replaced
by the next one, is used up by the result it wrote and dies with the process.
`drain` is not reversible in the process; it answers once the running save has
ended.

A save that was not made changes nothing and may be repeated. When its outcome is
unknown the repository confirms once: a durable new state is a save, the old one
is not, and anything else, a visible state that cannot be synced among it, fences
the service, which then refuses every change until a restart and still answers
`read`. A lease release that fails after a save is only logged.

| Code                         | Meaning                                                    |
| ---------------------------- | ---------------------------------------------------------- |
| `TASK_STATE_UNAVAILABLE`     | not open, fenced, not saved, or (as `unavailable`) no open |
| `TASK_STATE_UNCONFIRMED`     | status `unknown`: the change may be stored; now fenced     |
| `TASK_ROUTE_UNAVAILABLE`     | another holds the lease; `admit`: the identity is taken    |
| `TASK_OPERATION_IN_PROGRESS` | the service is drained                                     |
| `TASK_CAPACITY_REACHED`      | five tasks are live                                        |
| `TASK_IDENTITY_INVALID`      | an identity cannot be a task's, or no frame can carry it   |
| `TASK_TURN_STALE`            | the admission or ticket was replaced or has ended          |
| `TASK_NOT_FOUND`             | no such task                                               |
| `TASK_NOT_RUNNING`           | nothing to cancel                                          |
| `TASK_COMMAND_INVALID`       | a value the domain does not take                           |

The file allows a string with half of a surrogate pair and no frame does. In an
identity or the conversation address it is refused: a replacement could make two
of them meet. A frame that carries one is `invalid_ingress_request`. In text that
is only shown, the label, models, modes and context code, it is answered with
U+FFFD in its place.

### A task an earlier version gave a native Agent

No version runs a native Agent and nothing can take its result. A stored `agent`
summary is still read and shown. Where one owes a result, `running` or
`completed` with a result that was not acknowledged, `task.registry.open` records
it `outcome_unknown` with the running turns: one revision step, saved before the
open is answered. Its binding and workspace are kept. The assignment and input
files that version stored are never read. The input file of a task goes once its
removal is proven, unless it is a link or has more than one; the assignment files
stay.

## Identity and effects

A task binds the selected provider host/profile, saved project and physical
canonical/writer roots, configured model alias, actual model/effort and settings
digest. Those values come from the authority/catalogue adapter. The request
cannot fabricate them. Later settings changes do not reinterpret a dispatch.
Claude's project identity must be supplied honestly by that adapter; it is not
claimed to be a Codex saved-project registry.

An operation binds its task, action, parent thread/turn, expected provider
reference and message fingerprint before one effect call. The journal must
atomically serialize task revisions and global operation IDs. Prompt content is
not stored in the intention. Unknown admission/effect/publication keeps a fence;
reconnect reads the existing operation through a separate `Operation` query. A new key cannot create the same task or
bypass an unresolved control/delivery. Partial lineage is retained independently
of a final effect acknowledgement and is readable through the operation query;
it never means completion. A refused receipt after recorded progress is
contradictory and keeps the operation fenced as unknown.

Codex continuation requires the same thread and a distinct turn. Active steering
requires the exact issued turn. Cancellation acknowledgement means requested;
only observation may confirm a terminal provider state. Claude resume requires
the exact session and a distinct Farol-owned process invocation, and cannot act on a running or
approval-blocked session. Capability flags are selected-host evidence, never
inferred from provider names. This service neither changes permission policy nor
implements approvals. A provider refusal cannot switch the selected executor.

A terminal result is retained by dispatch before the latest task view advances.
Sending it to the initiating parent is a separate durable operation. Parent
thread/turn IDs require trusted initiating-chat authority before creation and
again before delivery; an arbitrary caller-selected chat ID grants no access. A lost
parent acknowledgement keeps uncertainty without resending. A successful or
refused parent delivery cannot be repeated under a different operation ID for
the same dispatch.

## Selected current-task admission

`infra/repos/task.Owner` is the concrete lifecycle/persistence publisher for one
selected coding task. It wraps the existing Task journal port and adds atomic
admission revoke through `repo.AdmissionJournal.Invalidate`. The same selected
`Route` is injected into `app/services/task.NewOwned` and the published
`inbound/peers/admission` controller. There is one owner per TaskID and backend/profile
lifetime; all writes for that task must pass through it. This is an owner of Task
state, with no Computer grant issuer or provider/process engine.

The trusted route binds owner/session/task/epoch/participant/Farol turn before
the create or follow-up intention. `SessionID` here is the Farol authority
session; Codex thread/turn and Claude session/invocation lineage are separate
facts. IDs in a caller request, backend generations and call IDs never issue
this selection. A follow-up requires a distinct trusted Farol turn and strictly
newer existing admission epoch in the same owner/session/participant scope.
This module validates that upstream identity; it does not generate an epoch or
grant. Cross-session migration is not implemented.

The owning service prepares `Task.Admission` in the existing aggregate. Journal
Admit atomically persists it with the complete intention and global operation
binding. A positive projection is published only after that new launch intention
has a known successful persistence acknowledgement. The provider effect has not
necessarily settled at this point: native execution during the provider turn
uses this admission, while the pending operation independently fences task
redispatch. Reads, replay, lookup, status and provider progress never issue a
positive projection. Old result identity remains retained during follow-up.
Terminal/needs-input/refused state closes admission; a cancellation request
revokes it without claiming provider termination. Unknown effect or persistence
acknowledgement closes the owner before returning uncertainty.

The parent recheck before a provider effect may wait, so the owned route is asked
once more after the parent wait (`SelectedJournal.Sendable`), from memory and
without waiting for a lock, immediately before the provider call and again at the
Codex write boundary. The check refuses once the journal can no longer publish or
another turn took the binding and, for every action but a delivery or an admitted
cancellation, once the route was fenced or admission was withdrawn. A
cancellation withheld for those would stay pending while the provider runs. The
intention is already durable at that point, so the outcome stays unknown, except
at the Codex write boundary for a task without a Chat parent: its effect that is
kept back there is settled as refused with `TASK_NOT_SENT`, for the client knows
that no byte was written. Damage
that no operation has met yet is not detected: this check does no IO.

For the same reason a cancellation whose route was fenced or revoked while its
own intention was being written is still claimed and sent. Every other action
whose route closed during that write ends unknown and is not sent.

Claude waits again after this check (lease and preparation) and is covered there
by its native reservation on the route. Delivery to the parent
(`app/services/task/deliver.go`) asks the route the same way after its own parent
wait: the admission of a finished turn is already closed, which does not withhold
its result. A caller that left before the delivery started gets the same unknown
outcome: nothing is sent and the recorded intention is not settled.

A journal that failed a read also refuses every further profile selection of a
turn (`app/services/profile` `Select`, and a `Selector` follow-up) with
`TASK_RUNTIME_UNAVAILABLE`; earlier routes keep their retained reads.

One journal serves several tasks. Once any of them leaves it uncertain, or it is
closed, an admitted route of every other task answers `WithCurrent` with
unavailable, by the journal's flag and without a read. An inspection that had
already passed this check completes; the next one refuses. A fence never waits
for the inspections of other tasks.

All journal writes fence inspection before IO. The state gate is released during
persistence; an unsettled write exposes unavailable. Completion and revoke
invalidate the publication token, so a later successful callback cannot restore
the previous positive binding. Revoke fences before waiting for an in-flight
writer and then atomically changes only the admission field, preserving pending
operation and provider/result evidence. A late Finish retains already durable
revoke. Old routes cannot revoke or publish a newer turn. A failed revoke
acknowledgement stays fenced and is not retried by this owner.

Construction/restart begins with no positive admission even when durable state
says active. Reconnect may read retained receipts/results but cannot restore
native authority or active steering. A known terminal observation can close
that retained state; a later properly selected follow-up can acquire admission
through a fresh settled intention. Active-task restart reconciliation requires
an accepted upstream authority/lifecycle decision and is not implemented here.
The existing unowned `New` constructor remains policy/retained-observation only
and cannot produce admission through the concrete selected journal. Zero
admission fields remain omitted from legacy intention fingerprints.

The callback path performs no journal/provider reads, native IO, polling or
Computer calls. Its value is copied under the owner gate and inspected once
synchronously. Missing/closed/revoked (`nil`) and unavailable (error) differ.
The contract copies DTOs and sanitizes owner failures; callback refusals are
preserved. Computer maps this published DTO in its consumer-owned `infra/peers`.
Ordinary Chat turns use the separate Chat owner contract. Lock order remains
Computer's qualified `AccessRepository.WithSnapshot` then Task `WithCurrent`.
Neither callback may reenter/mutate an owner. Task releases its gate before a
caller performs any separate Computer update; no Task-held path acquires
Computer.

`ExampleNewOwned` in `app/services/task/admission_test.go` is an executable composition
path: selected owner route -> Task service plus admission controller -> published
contract, false before launch / true during running / false after result. The
memory journal/provider in that example prove source policy only. Production
composition requires these explicit inputs from Core/Lead:

1. One exclusive qualified durable `AdmissionJournal` for the approved profile
   state. It must parse partial/corrupt data, enforce global operation binding and
   revision/reference CAS, preserve terminal results by dispatch, and atomically
   persist admission with intentions/receipts or revoke. Publication errors may
   follow durable writes and must remain unknown. Memory fixtures prove none of
   the filesystem ownership, mode, fsync, locking or crash-window obligations.
2. One owner per TaskID with trusted selections from the existing authority
   lifecycle; the same selected route for `NewOwned` and the admission contract.
   No alternate/raw journal writers, cache, latest-task lookup or request owner
   selection. Unknown/restart state needs explicit reconciliation before native
   authority is accepted. `Authority.Recheck` must qualify the same saved
   project/writer, physical roots, host/model binding and current upstream grant.
3. Computer's published-contract peer mapping and exact route/lease composition,
   with Computer calls only after Task gates are released. No production boot,
   shared schema or catalogue registration is added by this Task slice.

Provider progress uses a separate gate where lineage persistence is expected.
Record callbacks are serialized, their first failure is sticky, and completion
joins the gate and seals it before app policy reads lineage. Late callbacks cannot
write lineage. Providers still must join every callback before Dispatch returns;
the gate is not evidence that a provider/process has terminated. A persistence
acknowledgement loss or a refused receipt after lineage keeps the durable unknown
fence, even when a provider ignores its callback error.

## Provider adapter ownership

The Codex App Server client and the Claude native-process host both implement
`app/ports/client.Provider`; each dispatch records its execution events. The Claude host
fixes exact-session Resume and supported Cancel through the accepted owning
native-process seam. Both receive the retained provider/project/writer/model/
effort/config binding and stable operation ID in the existing Task dispatch DTO.
Partial lineage and exact known/refused/unknown receipts use existing types.
All progress callbacks must join before return; callbacks are not process exit
or cleanup evidence. Supports reports qualified selected-host capabilities,
including false for unsupported controls; versions/help are insufficient.

Bounded adapter writers may own `infra/clients/codex/**` and
`infra/clients/claude/**` separately after this shared port checkpoint is accepted.
They implement `client.Provider` against their injected client/host and do not
modify the common service, journal, intent, admission owner or shared schema.
The Codex seam requires the selected already-running server, saved-project/model
catalogue, approval handling and exact thread/turn correlation. The Claude seam
requires accepted exact-session/invocation process ownership, startup/init/final
and terminal exit/cleanup evidence; resume remains distinct from steering.
Providing these ports does not qualify either host or authorize a second daemon,
live inference, background session copy, alternate auth/HOME/model or retry.

## Existing source and catalogue inventory

At base `1eb30bd23df22c9581d277280f8e0699612786b5`:

| Existing owner / operation                           | Source behavior                                                                                        | Production qualification / export                                                                 |
| ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------- |
| `PersistentCodexHandoff`                             | Deleted with its journal and catalogue reader on 2026-12-25; the new route is in [handoff](handoff.md) | Stored journals are left on disk; an update reads their age alone                                 |
| `PersistentClaudeHandoff.create/status`              | Exact session, startup/init/final parsing, process exit and cleanup, recorded terminal, needs-input    | Fixture-only grant; desktop issues no Claude grant; no separate result/resume/active control tool |
| `RunAgentAssignment` / `recordSpawnLineage` / rejoin | Deleted with the switched-off native Agent                                                             | Stored assignment and input files are left on disk and never read                                 |
| Codex project ensure                                 | No implementation; the unwired TypeScript foundation was deleted                                       | No production consumer/registration; not an exported capability                                   |

Retain the existing physical-authority, catalogue completeness, deadline/revoke,
full bounded Codex final-item scan, read-only adoption, journal crash-window and
Claude startup/init/final plus exit/cleanup cases when adapters migrate. The
current tests do not qualify these adapter behaviors.
Do not discard old unresolved journals or invoke the old executor as fallback.
The old narrowly proven no-effect refusal/CAS behavior is inventoried above;
this conservative slice does not automatically retry it.

## Installed capability inspection

Read-only inspection on 2026-10-02 found Codex CLI `0.160.0` and Claude Code
`2.1.287`. Only version/help and Codex's offline schema generator ran. No second
App Server, provider inference, auth/session database read or background session
operation ran.

The generated Codex schema requires `expectedTurnId` for `turn/steer`,
`threadId`/`turnId` for `turn/interrupt`, and offers `thread/start`,
`thread/resume`, `thread/read` and `turn/start`. Effort is a nonempty string
validated against the serving model catalogue, not a fixed UI effort enum.
Schema availability does not qualify the selected running server, saved-project
binding, owner approval handling or production grants. See the official
[App Server contract](https://developers.openai.com/codex/app-server/).

Installed Claude help offers `--session-id`, exact `--resume`, persistent print
JSON/stream output and effort values `low`, `medium`, `high`, `xhigh`, `max`.
Background resume can create a copy when a session is already running; this
slice does not select that route. Print resume is not active steering. The
installed permission-mode choices also differ from the old fixture invocation;
retain that incompatibility as a qualification item. No `--bare`, alternate
HOME, credential copying, fallback model or latest-session lookup is selected.
See the official [headless contract](https://code.claude.com/docs/en/headless)
and [CLI reference](https://code.claude.com/docs/en/cli-reference).

## Codex discovery

`task.codex.discover` offers the local Codex executables so that the owner does
not have to use the file picker. Go owns the whole read: `domain/codex` the
rules, `app/services/discover` the order, `infra/clients/filesystem` the places
and file identity, `infra/clients/signature` the signature port,
`inbound/rpc/codex` the wire. The request carries nothing; the answer names
candidates and grants nothing. Nothing is executed: the check below stays the
only authority on whether a chosen binary runs, and the desktop's owner
confirmation (`apps/desktop/configuration/computer/reverify.ts`) stays.

One check of an executable has one owner here: `app/services/probe` owns the call
and `infra/clients/probe` runs the program twice, in folders below
`codex-host-probe` of the state directory, and reads what that proves. No method of
the wire asks for it and Task saves nothing. It is published in process as
`inbound/peers/probe`, by a launch with a state directory, and the settings owner
of `computer` asks for it: for
[the Codex that the owner chooses](../computer/settings.md#how-a-codex-is-chosen),
with the path and digest a search read where one did, and for the
[check the engine makes by itself](handoff.md#what-the-grant-offers).

- Places: `ChatGPT.app` and `Codex.app` resources, the two Homebrew `bin` paths,
  and one level of `~/.nvm/versions/node` with the vendored binary of this
  architecture. The limit is 32 searched names, the listed directory included:
  what the window's evidence schema accepts. Above it the whole search is
  refused.
- A path is the one the platform stores (`F_GETPATH` on macOS), so a link that
  spells its target in another case gives what the probe compares with. A file
  is refused when it is not a regular file, is owned by another account than the
  effective one or root, is group or world writable, is empty or above 512 MiB,
  cannot be resolved, opened or read, or changes during the search. Identity is
  device, inode, size, modification and status time, and SHA-256; it must be the
  same before and after the signature check, and each name must still lead to it.
- `offer` needs both an intact signature and a match of the OpenAI team
  requirement by `/usr/bin/codesign`. Everything else that was read is
  `needs-owner-choice`. Outside macOS the port answers "not supported", so
  nothing is offered without the owner.
- One file behind several names is read once and shown once, with the strongest
  proof of any of its names.
- The search is bounded at 25 seconds. Within that, each listed directory, each
  look at a name and each read of a file has 10 of its own, not what another left
  over; each signature run has 5. After a first run that timed out the
  other questions are not asked. A directory or file that was not finished in
  time, and every place not reached, is left out, and the answer says
  `incomplete`: it names no program it did not judge. A choice of a candidate
  that was not reached again is refused as stale.
- A file system call on a volume that hangs cannot be cancelled. Each read is
  made beside the search (`app/services/discover/read.go`): at its bound it is
  left to run and what it finds is dropped, and the search goes on with the other
  places. While it still runs, no search begins another read of that path. Two
  searches that overlap before the first gave up can each have one.
- A missing or restarting core offers nothing
  (`CODEX_HOST_DISCOVERY_FAILED`); there is no desktop fallback.

`app/services/discover/testdata/decisions.json` holds the decisions of the
removed TypeScript discovery and is frozen. Go replays it; the one difference is
that a matched requirement without an intact signature is no longer offered.
The tunnel client is not searched for: it is the one bundled with the app.

## Codex route approval

`app/services/route` approves the one saved route by which coding tasks reach the
owner's Codex, and forgets it. `inbound/rpc/route` serves it to the engine's callers as
`task.codex.route.approve` and `task.codex.route.revoke`. Both are effects: a
repeated operation ID answers `unknown` and runs nothing. No window calls them yet.

`Approve` takes a folder, a project or a thread (with an optional turn) and a
sandbox. It reads the settings, runs the saved Codex again through
`infra/clients/probe`, which runs nothing unless the file at the saved path has
the saved bytes, asks the running Codex for its projects and that thread
through a proxy of the same file, and measures both folders before and after. It
starts no task and sends no other method. A proof that differs from the saved one
is `CODEX_HOST_RECHECK_REQUIRED`. Everything before the save has 25 seconds.

The settings stay with the Computer: `inbound/peers/route` there is the one writer of
a route, admits the change and saves it over exactly the revision that was read. A lost answer is `Unknown` with
`SETTINGS_WRITE_FAILED` and is never repeated by itself; the same approval may be
given again. A route lasts twelve hours and is not renewed. `Revoke` forgets it,
and is done where there is none. It does not wait for an approval under way. That
approval is refused and saves nothing, as it also is after a clear that the owner
asks of the Computer (`host.clear-codex-tasks`): an approval reads the settings
before it is under way, and a clear always moves their revision. A second approval
meanwhile is refused with `AUTHORITY_CHANGE_IN_PROGRESS`.

The turn is saved as the owner gives it: Codex is asked for the thread, not for its
turns, so a turn that is not there shows only when it is read.

The Codex home is `.codex` in the home folder that the engine was launched with. `CODEX_TASK_ROUTE_REFUSED` carries the
check that refused in its detail.

## Verification and integration

The pre-K0 disposable module scaffold is retired; Task packages are verified by
the accepted root module without another module. Root checks are:

```sh
go test -race ./apps/engine/modules/task/...
go test -race ./...
go vet ./...
node tooling/check-go-architecture.mjs
```

`task test:core` and the full CI lane remain integration gates. Run the nested
`resources/native/go` suite separately if that transitional module exists in the
accepted integration tree; it is absent at this checkpoint's base. Full CI/native
GUI/package runs require the canonical Lead slot. Targeted Go checks do not
qualify provider CLI/process behavior or replace full CI.

| Evidence                                  | Cases / limit                                                                                                                                                                                                  |
| ----------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Pure domain                               | Provider distinction, exact lineage extension, terminal/approval-blocked/unknown control policy                                                                                                                |
| Fake provider + atomic memory journal     | Bound create/replay, settings drift, concurrent claim, admission/provider/finish ACK loss, exact follow-up, unsupported control, cancellation requested vs terminal, revocation, result persistence loss       |
| Progress infra + admission owner/contract | Callback serialization/sealing, settled launch publication, no-IO gate, blocked write/revoke, stale finish, exact follow-up selection, authority/ACK loss, restart/reconnect nonactivation; memory-only policy |
| Parent delivery                           | Completion alone does not send; exact parent, lost ACK, reconnect, different-key duplicate refusal                                                                                                             |
| Real journal/native provider              | Not run; memory fixtures do not prove fsync, private file constraints, process cleanup, native session persistence or host capabilities                                                                        |
| Packaged/installed workflow               | Not run; no catalogue restoration or live acceptance is claimed                                                                                                                                                |

Remaining Lead seams: production durable backing/boot for the concrete Task
lifecycle owner and Computer peer/route composition; Computer authority/recheck
and process ownership contracts; one durable task
journal adapter with typed partial/corrupt state and result retention; supported
Codex connection to the selected existing server; exact persistent Claude
process adapter; Task-only generated/MCP DTO mapping and production registration;
exact initiating-parent delivery route. Shared root/boot/schema/registration
files remain with their named owners.

Final acceptance is one bounded Codex task and one bounded Claude task, each
with a real Farol follow-up, plus independent parent delivery and lost-ACK
reconnect checks. Those are pending an integrated accepted backend and its
production owner; fake PASS cannot replace them.

### Review coverage

The two preparation commits are carried without other historical release work:
`53a5c1b` -> `e383837`, `e0addf2` -> `6b700b4`. The original P2 correction retains
uncertainty after recorded lineage. Its prior R3 delta review returned
`INSUFFICIENT_EVIDENCE`; the original finding was assessed resolved, but durable
Journal/downstream coverage remained insufficient. This checkpoint changes
constructor/serialization and publishes a new contract; the subsequent owner
checkpoint changes admission persistence and revocation; that old result does not
approve these bytes. New independent provider/Critic runs are fenced pending
the Lead's accepted review/resource decision. Self-review is not panel acceptance.
