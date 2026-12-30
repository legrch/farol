# Chat source foundation

The pre-K0 Turn/stream/browser-port preparation now builds under Core's accepted
root Go module. The post-K0 admission seam publishes current-owner policy for
ordinary Chat. `app/services/lifecycle.Service` now owns the live queue, fresh
journal claim, private admitted handles and one-shot browser intent/settlement.
See [admission](admission.md) for the published guard and
[lifecycle](lifecycle.md) for actual owner semantics and constructor requirements.
Normal core-enabled Desktop now composes the native journal, browser exchange,
bounded durable results and React conversation facade. The
[controlled normal desktop witness](../../../desktop-core.md#controlled-normal-desktop-chat)
proves two deliberate turns, ordinary clean Quit, same-build/profile restart and
current-authorized React reads of both original answers at `e31c636`. The
controlled provider ledger remains at two accepted Sends across both lifetimes.
Native Go tests also cover exact stored answers across two successor boots,
including an intervening empty retirement; browser/host terminal facts are
fixtures at that lower layer. Installation, cross-build recovery and live-provider
qualification remain open. Production
control/output profiles remain open. Existing
TypeScript routes outside this accepted slice retain their separate consumers.

## Reference documents

- [Admission ownership](admission.md)
- [Lifecycle owner](lifecycle.md)
- [One-shot ChatGPT operations, step by step](oneshot.md)
- [Conversation conformance](inbound/peers/conversation/conformance.md)
- [Browser exchange attachment](infra/browser.md)
- [Browser model runtime correlation](infra/modelruntime.md)
- [Lifetime result retention](infra/results.md)
- [Durable result storage adapter](infra/results/durable.md)

## Live task file and promotion lease

Chat owns the live ChatGPT tabs (`domain/conversation`), their rules and
`live-tasks/live-tasks.json`. A cancellation names the exact admission in
`domain/turn/cancel.go`. The desktop calls `task.registry.*` to read and update the tabs. `host/startup/lease.ts`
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

Whether a task command goes on is Go's (`domain/conversation/command.go`,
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
`inbound/rpc/registry`, under the contract `api/proto/chat/v1/registry.proto`; no
`task.registry.*` method is concurrent, so their answers leave in the order of
their revisions.

`task.context.recover` and `task.context.delete` are the two that are concurrent:
both may wait 30 seconds for the execution fence, and a recovery that could not
have it 30 more for the sentinel, so the desktop gives them 75 and loses one that
is late alone. It asks again, as a new call, for one that Go had no room to run. A
late recovery is unknown until its answer comes: the desktop then reads the tasks
again, and until then counts them as unsaved, so that Quit
waits for it within its deadline. `recover` asks `app/services/continuity` for the saved contexts,
writes each task's context that changed and answers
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

## Context sessions

`domain/session` is the Go port of the TypeScript context model
(`src/modules/chat/domain/{context-continuity,checkpoint}.ts`): the binding of a
task conversation, the phases of one compaction, the refusals of each transition
and the validation and reconciliation of a checkpoint. It is pure; identities and
times are passed in. A transition returns a new session, and none takes an
`outcome_unknown` operation back to a phase a summary could be sent from.

Budgets and stored text are JavaScript's, so the package reads and spells JSON as
`JSON.parse` and `JSON.stringify` do, a lone surrogate included. The session's own
rules bound an identity by 160 UTF-16 units; the record schemas bound the same
fields by code points, as the TypeScript schemas do.
`tests/fixtures/context-{session,checkpoint,value}-rows.json` hold the verdicts
recorded from the replaced TypeScript; the files are frozen and the Go tests
replay them.

`infra/repos/session` is the store of those records under
`context-continuity/tasks/<binding key>/`, byte for byte as the TypeScript store
it replaced wrote them, with the same operations in the same order of writes:
session, admission lease, checkpoints and their retention, original sources,
summaries and summary attempts, publication, retirement, deletion and the sweep
of closed tasks. `app/ports/repo.ContextStore` is what the end of a compaction needs of it.
Only the core opens that root: the desktop holds no reader or writer of it.

Every change is done, refused with nothing changed (`failure.Refused`), or
unproven; after the first write of an operation a failure is never a refusal. A
new directory is synced into its parent before anything in it is answered done.
A sweep deletes only when the caller states that the task registry was loaded.

The admission lease covers one compaction. The other writers, deletion and
retention among them, are serialized inside one process only, so one process may
own a state root. The store also takes, repairs and releases a lease under a
kernel lock on that root, so a slow reclaimer cannot remove the lease of its
successor. `tests/fixtures/context-{record,file,tree}-rows.json` hold the
verdicts, the bytes and one whole tree recorded from the replaced TypeScript
store; the files are frozen, and Go rewrites that tree unchanged and writes it
again from the same calls.

Earlier versions compacted these conversations for a Codex host. Nothing starts
a compaction, asks for a summary or reads a page of one any more. What they left
is met by `app/services/continuity` at two events only: a start (`Continuity.Restore`)
and the close of the task (`Continuity.Delete`). Each step of the session is
durable before the next, and the calls about one task run one at a time.

Before either event reads a stored compaction it settles it: one of which
nothing was asked is taken back, and a kept summary is stored as its checkpoint.
What it cannot read or prove it leaves. A send that may have left stays unknown,
with its fence raised, and is never repeated.

| left as                                                            | the task closed             | a start                  |
| ------------------------------------------------------------------ | --------------------------- | ------------------------ |
| no session stored                                                  | deleted                     | the fence is reconciled  |
| quiescing, or requested with nothing sent                          | taken back, deleted         | taken back               |
| requested with a kept summary                                      | stored, given up, deleted   | stored                   |
| validated, durably stored, or offered                              | given up, deleted           | kept                     |
| confirmed, retired, or a retirement that failed                    | counted as retired, deleted | kept                     |
| requested with a send that may have left; blocked; outcome unknown | refused, context kept       | kept, its attempt fenced |

A compaction is given up with its summary and its checkpoint before its session
lets it go, so a run that ends between the two gives it up again. A closed task's
confirmed compaction counts as retired: its stored conversation went with the
task. A start meets the compaction of a closed task as its close does, and then
sweeps the context. `tests/integration/continuity/table_test.go` lays each of
these states and ends a process at each step of both events.

`SummaryTurns`, in the same package, reads what became of a summary and holds the
connector's execution fence through `ContextFence`, which boot serves with
[computer's fence owner](../computer/connector.md). The fence comes down only
when the turn is known to be over: a summary is kept, or nothing was sent. A kept summary
was judged against its original history when it was stored. A
record that cannot be read concludes nothing: the attempt and the fence stay.

`reconcile` is what a start makes of the store for the fence: every summary past
`prepared` is fenced, a store that cannot be read keeps every fence, and a
fence that cannot be reconciled is held by a sentinel record. A context with no
session record and no summary request is no unreadable store: its first
compaction ended before the session was stored. An attempt whose
session is stored blocked by its completed turn is removed instead of fenced,
and only once every task, attempt and session was read. After the fence follows
the store, the start, unless the close cut it off, writes what it concluded to `summary-fence-recovery.json`
in the state directory, for diagnostics only; a write that fails decides
nothing. `shown` is what a restored task shows. The orphan sweep removes only contexts whose every
operation is over.

The engine runs this itself; a host only asks for it, without arguments.
`inbound/rpc/registry` serves `task.context.recover` and `task.context.delete`.
The tab registry applies the recovered summaries directly. `app/services/continuity` asks the launch root once per
engine whether a record stands in the fence, one it cannot list counting as
standing. Where none does, the store is not opened, read or changed. Where one
does, `Continuity.Restore` runs as above with the registry's task IDs, saying
whether the registry was read, so only a summary that may have left stays fenced.

The owner, profile and model that the stored contexts are keyed by are constants
of that package: a changed value loses them.

A fence record is also what makes the next launch look into the store, so none
comes down before the recovery concluded: neither what is found over, nor the
sweep, nor a deletion lowers one before that. The reconciliation first raises
every missing record and then takes down those that are over. A start that could
not read everything, or whose recovery failed, raised nothing, so in it no record
comes down at all, not even with its task: Computer calls stay refused until a
later launch reads the store. Where the reconciliation failed and the sentinel
stands, records come down again, since the sentinel sends the next launch into
the store. Where not even the sentinel could be raised, none does.

The engine keeps the conclusion, which the connector's start gate reads
through `inbound/peers/continuity`. A recovery that failed or
was cut off concludes nothing, and the connector is refused. A second call
answers the state and runs nothing again. A deletion is refused for a task that
is still in the registry; a store that the recovery left alone is opened for it.
The close lets no recovery or deletion start, cancels one under way at its waits
and joins it before the store and the claim go. Tests that drive the desktop's
client against it on any platform use `tests/fixtures/context-session`: `farol
serve` takes a state directory only with a macOS profile.

## Saved conversation record

Go alone reads, decides and writes the one saved ChatGPT conversation of a
profile. `domain/conversation` (`retained.go`, `canonical.go`,
`session.go`) holds the record and the policy over it. Chat and the offline
Task reader use `apps/engine/kernel/domain/host` to check URL hosts and ports.
Both conservatively reject web hosts that need IDNA processing.
`app/services/conversation` owns the record for a run, and
`infra/repos/conversation` implements `SavedConversationStore`
(`app/ports/repo/conversation.go`) over
`<state>/chatgpt-conversation/chatgpt-conversation.json`: the names, bytes, mode
0600 and 16 KiB bound of the TypeScript store it replaced, so an old profile
opens and a revert reads what this wrote. The state directory is the launch's;
no request names it. That directory and everything above is trusted; nothing
below it is reached through a link.

The record is `retained` with an address, or `unresolved` when the page gave
none. A task that never reached the account changes nothing; every other
outcome, an unknown one included, is saved. An address the next start would not
open is refused, held to the same fixture origin the start named, and the
earlier file stays.

A start reads once. A file that no run could use as the record, because it is
damaged, cut short, of another schema or too large, is not a private file of
this user, or cannot be opened by this user, and a record whose retained address
is not canonical, is set aside: the entry is renamed to
`chatgpt-conversation.set-aside-<n>.untold.json` beside it, under a free number,
never over another, never read, followed or removed. The start then goes on
without a record, the answer says `setAside`, and the window says that the file
was kept aside. Once the window has read that notice, or the owner dismissed it,
the desktop asks to recover again, and that repeat renames the file to
`chatgpt-conversation.set-aside-<n>.json`. An app that ends before that leaves
the untold name, and the next start says it again. Told means that the window
had the notice, not that the owner looked. A start that fails after it set the
file aside is answered `refused` though the file has moved; that is logged, and
a later start says it. What was set aside settles nothing: a missed task below
is still kept for review. A failure that may pass, as of the disk, an unsafe
record directory and a rename that was refused leave the conversation
`unavailable` and the file as it is; an unproven rename is answered `unknown`.
The page then opens at its home and the window says that the saved conversation
could not be restored and is tried again at the next start.
`Save` and `Clear` answer `written`, `refused` (nothing changed) or `unproven`
(the record may have changed). Only `written` is success, and after any other
answer to a `Save`, or an unproven `Clear`, the profile knows nothing of the
record until the next start, so the write is not repeated.

The desktop asks `chat.conversation.recover` once at start, after the core is
attached, and once more after the window had the notice of a file set aside, and
`chat.conversation.remove` for the owner's reset; what a finished task leaves
goes with that task (`chat.task.finish`). Each is answered `ok`, `refused`
(nothing written, but for the start above) or `unknown`.
`apps/desktop/chat/history/retained.ts` keeps the last answer and shows it without
asking again: the view, what a task reports and why a new task is not admitted.
A task's own continuity is returned to that task and not kept: what lasts
follows the view. Without a Go core, before an answer and after an unanswered
change it shows `unavailable`, so nothing is sent over a record that is not
proven. An unanswered change is final for the run: no further change leaves, no
later answer replaces what is shown, and Quit stays unconfirmed.
Quit closes it only after every admitted command has ended, and waits for the
calls under way; a finished task that still came too late leaves Quit
unconfirmed. A running conversation is still the desktop's own reason to
refuse a new task.

Reset, preparation and submit take the one `chatgpt-task` lane
(`host/admission.ts`): a reset until the page is reset, a submit until its task
has its record. An open file picker holds nothing, so the owner may reset under
it; the preview is then not published. Nor is one published where a
conversation was started under the picker, and an earlier preview is not sent
while there is one: its pinned client admits no second task. A preview keeps the
record's mark from where it was begun. Just before the dispatch intent is asked for, and again at
the last look before the click, a Send is refused if the record refuses a task
or has changed since.

A task's conversation is recorded before its result reaches the ledger. Where
the app or the core ends between the task and its record, the ledger still has
the operation. `recover`, asked after the ledger recovered, reads the shared
journal through the `SharedOperation` port that boot wires over the ledger's
owner. The operation is unsettled when its intent is stored, it is not
acknowledged and its result is absent, `completed` or `outcome_unknown`. An
unsettled operation that the record does not name, whether the record names
another or there is none, is saved `unresolved`: that start and every later one
asks for a review instead of opening the older chat. A ledger that cannot be
read leaves the conversation `unavailable`.

A reset made after such an operation stays made. Nothing in the removed record
could say which operation it followed, so `remove` first has the ledger's owner
dismiss the unsettled operation: acknowledged and undelivered, kept as
interrupted where it had no result. The dismissal is the owner's act, so it is
written also on the journal that a fresh start keeps closed to changes. The
removal is refused only where neither file changed: a refused or unwritten
dismissal keeps both, while a record that stays after a written one, like an
unknown answer, leaves the profile knowing nothing of its conversation until the
next start. The answer to a proven removal names the
operation it dismissed, and the desktop drops the result it holds of that one,
and of no other, before it resets the page. A profile whose earlier reset left an
operation unacknowledged is asked for one review.

Golden rows recorded from the TypeScript owners before they were deleted are
frozen: the
[file](../../../../tests/fixtures/retained-conversation-records.json) and the
[decisions](../../../../tests/fixtures/retained-conversation-policy.json). An
address needs a scheme, and a host and port that TypeScript's schema accepted on
load; `host.go` restates the cases where a browser's parser refuses them. It is
stricter for a web host with non-ASCII characters or an `xn--` label: such a
record was read by the TypeScript store and never opened, and Go reports it as
corrupt, with the same result: unavailable, and the file stays.

## ChatGPT operation ledger

`app/services/operation` owns the ledger of one-shot ChatGPT operations: the
shared `<state>/chatgpt-task-journal/chatgpt-task-journal.json` of the chat
window's preview or attachment. It alone writes that file. The
`<state>/deep-test-<id>.json` files that earlier builds wrote are left unread and
are never deleted. The rules are in
`domain/operation`, the files in `infra/repos/operation`, and `infra/lease`
publishes `pkg/lease` as `app/ports/client.Lease`.
`tests/fixtures/chatgpt-task-journal.json` states the steps, the refusals and the
bytes that earlier builds wrote; the Go tests read all of it.

A change is done (stored and durable), refused (`failure.Refused`, nothing
written) or unproven (`failure.Unknown`, may be written). Done over a record that
needed no write syncs it first; `Read` and a recovery with nothing to write do
not, and permit no Send.

A done `Intent` permits a Send only when its result is `Granted`: only for the
call that itself stored the intent. A repeat, after a lost answer or by a second
caller, is done and not granted. An intent that was unproven once is never
answered as done in that process; a restart retains it as an unknown outcome.
`Recover` runs once and opens the journal for changes; a core that was not asked
to recover takes none.

Every start with a Go core is a fresh start: it delivers nothing of an earlier
process, and opens the shared journal only where the stored operation is settled
(`domain/operation.Reopen`):

| stored at the start                                       | the start                | shared journal |
| --------------------------------------------------------- | ------------------------ | -------------- |
| nothing, or `delivery_acknowledged`                       | writes nothing           | open           |
| `prepared`: its message never left                        | acknowledges the preview | open           |
| `dispatch_intent`, or `result_retained` with any result   | changes nothing          | closed         |
| unreadable, foreign or newer, or the write above not done | fails                    | closed         |

The run marker is no part of this rule. An open journal sends nothing again: the
next operation has its own id and the stored one takes no second intent. A closed
journal stays closed at every later start until the record is acknowledged, which
only the owner's conversation reset does there (`Dismiss`, for a result that is
`completed`, `outcome_unknown` or missing); the start after it opens the journal.

`Prepare` and `Intent` take the admission lease. `Retain`, `Discard` and
`Acknowledge` take none. The recovery, fresh or not, takes it only for a stored
preview: it reads the record again under the lease and applies its rule to that
one, so no intent is stored between the read and the discard. A lease that is held or cannot
be used fails that recovery, which writes nothing and leaves the journal closed.

Where it differs from the TypeScript journal it replaced: a pipe in a file's
place is refused instead of waited for, the lease is verified again directly
before the rename, a directory that its path no longer names is refused, or
unproven when it moved during a commit, durability is proven for a repeated
answer as above, and a save syncs the state directory and its parent, not only
the journal's own directory. The lease excludes other processes only for the
steps that take it, so one owner writes the ledger at a time.

### The desktop side

`inbound/rpc/operation` serves `chat.operation.*`, which recover, read and
acknowledge; a launch without a state directory has none of them. What is
prepared, sent and retained is written in process, in the shared journal by the
prepared task's owner.
`apps/desktop/chat/task/ledger.ts` is the one caller of it in the app:

- a Send follows only a granted answer to the call that stored its intent; any
  other answer that is not a plain refusal drops the preview and is reported as
  unconfirmed;
- a done answer whose record is not in the phase its command ends in is unknown;
  a cancelled preview keeps refused and unknown apart up to the window;
- recovery is asked once, at the start of the app, before anything can send;
- from the Quit claim no command that writes is admitted, no preview is kept and
  no Send is permitted or clicked. A command already admitted (a submit, cancel,
  acknowledgement or conversation reset) still writes its result, and
  Quit waits for it, the task saves and the calls under way within its one
  deadline, in one order (`boot/quit.ts`): the commands and task saves, then
  the saved conversation closes, then the ledger, then the core. A command that
  has not ended, an unproven write and a result the ledger refused leave the
  quit unconfirmed. The preview's own preparation is
  not waited for: it holds a file picker open and sends nothing.

## Prepared ChatGPT task

`app/services/task` holds the one task the owner is looking at, read-only or
attachment, and `inbound/rpc/task` serves it as `chat.task.*`. The rules are in
`domain/task`. The task is in memory only: a restart forgets it, and nothing was
sent. It lives ten minutes and is expired at that moment, not after it, by Go's
monotonic clock or by the wall clock, whichever gets there first: the monotonic
one stands still while the Mac sleeps, and a wall clock set back lengthens
nothing. The desktop's `expiresAt` is what the preview shows.

The desktop sends the facts only it knows with every question: its build and
what the saved settings say now (review required, the digest of the verified
ChatGPT record and its build, the computer generation, the last workspace check
and which workspaces have an identity). No facts are stored. `current` answers,
and writes nothing:

- `refusal`: why a new preview may not be made, in the order the owner is told;
- of a held task: the `code` that stops it, whether the preview is to be dropped,
  whether it still `stands` to be shown again and whether the account may be
  asked about (`confirmable`).

A read-only task has no record and no copy: its one Send is the Go read intent
(see [admission](admission.md)). `app/services/read` takes its steps in order,
from the admission to the Send, and `inbound/rpc/read` serves them as
`chat.readonly.*`. `app/services/dispatch` takes the one progress step of a turn
(`chat.conversation.observe`): it sends a queued one once and looks at the page of a
sent one. [One-shot operations](oneshot.md) has the steps.
An attachment task has both. `chat.task.prepare`, `submit`, `finish` and `cancel`
serve it, and nothing in the desktop calls them: the app asks only `recover` and
`current`.

- `prepare` copies the picked files, then records the operation; a record that
  was not stored keeps no copy. Of two preparations one is held. `current` and
  `prepare` name the preview the desktop still shows: a held one that was not
  sent and is named no more, its cancel having never arrived, holds nothing back,
  and the next preparation gives it up, its copies and record included;
- the files are copied with no other command waiting: `chat.task.prepare` alone
  is served concurrently. Meanwhile `prepare` and `current` refuse as pending,
  and a `cancel` of that operation is answered at once: nothing of it is held or
  recorded. A copy that takes more than 4 seconds is refused; what it brings is
  removed when the read returns, and no other file is taken in until then. A
  core that is shut down does not wait for it;
- `submit` judges the task again, reads its copies again and records the intent;
  only then it answers the message, written from the copies, and the copies. The
  permit is of the moment it was asked. A preview that is over, or that was made
  beside another saved conversation, is given up in the same command, and the
  answer says what of it stayed. A refused intent leaves the preview;
  an intent that may be stored is answered unknown, its copies are removed and no
  later call of this process grants it;
- `finish` ends a permitted Send, once: it removes the copies, keeps the
  conversation and then the result, which counts the files Go staged. One of the
  three that fails does not stop the next, and each has its own answer. Without a
  page the saved conversation is left as it is. The ten minutes are those of the
  preview: a page that runs longer keeps its task until `finish` or `cancel`;
- `cancel` removes the copies and discards a record that was never sent, or
  leaves the record to the next start (`keepRecord`). It answers whether the
  copies are gone and, beside that, a discard that was refused or unproven. No
  desktop code calls it at present;
- `recover` removes what an earlier run left, once, before anything is taken in.

`infra/repos/staging` keeps the copies under
`<state>/attachment-staging/<operation id>/`, directories 0700 and files 0600:
one to four distinct plain files of this user with one name each, at most 10 MiB
a file and 20 MiB together. A copy that cannot be removed is reported, and no
further file is taken in until the next start. It supports macOS and Linux;
elsewhere nothing is staged. No failure names a file, and neither a prompt nor a
file name reaches a log or a code. The path the picker answered crosses the wire
once.

`apps/desktop/chat/task/prepared.ts` is the desktop's side. It asks `recover` once for
each engine, and Quit waits for that removal of copies (`attachment-staging`), so
that a late failure is in the drain receipt; the core is closed all the same. It
asks `current` for a read-only task: before the file picker opens, and when the
account of a pending preview is asked about. Of a held preview it names the
one on screen.

## Turn and five-slot scheduling

`domain/turn` is pure state. Its application owner must serialize access and
persist each accepted change before the corresponding native effect. `Dispatch`
records one Send intent; it does not itself send, persist or prove acceptance.
`Accept` is separate evidence. A lost native reply, cancellation after Send, or
unresolved lifecycle never permits another dispatch. Unknown results are sticky.
Generic `Finish(cancelled)` is refused; only the conservative `Cancel` path may
classify local cancellation. A confirmed post-Send cancellation needs a separately
correlated evidence API after Desktop/Core agreement.
Only an independently designed reconciliation path could settle them; ordinary
late callbacks cannot rewrite them.

A command may have reached a browser from the moment a `chat.browser.next` poll
is given it, and is unknown without an answer from then on. A command that no
poll was given had no effect: it is taken back under the lock that delivers, its
turn ends durably (`NOT_DISPATCHED`, or `SEND_NOT_SENT` once its page was prepared)
and the progress step that asked for it is done. In the journal the
turn's `cancel` takes the place of the pending `reserve`, so an earlier release
reads a turn that was cancelled in the queue. An observation that no poll was given
read nothing: it answers like one that found no news, and the turn goes on. Until
the first poll of an engine's lifetime a command waits at most two seconds for one;
after it, until its own deadline. Retirement also ends the turns that are still queued without a page.

One limit remains. A turn whose page was prepared and then vanished ends as
`SEND_NOT_SENT`, but it keeps its reservation: only the page can confirm that it
let go of the prepared view, and nobody asks it about a turn that was not sent.
Such a turn holds one of the five pages, and a retirement of the engine that has
one stays unconfirmed. An exit that ends with the pipe is not held up. The queue's
proof must not replace that confirmation, because the desktop may still hold the
view. A disposal that the engine asks for has to come first, before an engine
without a desktop is offered.

`FreezeAdmissions` also applies at final Send authorization after browser
verification and after the consumer guard returns. A freeze observed there
retains `SEND_NOT_SENT` through the original result/settlement path, without a
physical Send or retry. Already-issued effects can still settle. The pure
`TestFreezeBeforePhysicalSendRetainsKnownNotSent` regression in
`app/services/lifecycle/retirement_test.go` covers both verification paths and
both sides of the final guard; the existing retirement test covers an issued
Send settling after freeze. This is source evidence. The unlocked adapter handoff
does not make native dispatch atomic with a later freeze.

The retained-continuation API is source-only and dormant: no Desktop, Responses,
boot or wire route activates it. Its opaque predecessor supplies read provenance,
not Send authority. A new turn requires fresh authorization and preserves the
original selection and exact configured resolution; absent resolution evidence
stays unknown. Retained continuation also rechecks its original history lease
after the consumer authorizer returns. A withdrawal observed there settles the
known-not-sent operation. The final synchronous capability selects immutable
request bytes; no browser IO runs under history/Chat locks. This does not promise
atomic native dispatch against a withdrawal after final authorization. Source
tests do not qualify packaged, installed or live-provider continuation.

A request has admitted, pending, running, awaiting-owner, result-ready, delivered,
cancelled or unknown state. Known refusal/failure remains a distinct result
outcome. The pure `result-ready` state describes known result metadata. The
application owner publishes it only after an exact known receipt from the accepted
result retention port. That port's injected source fixture does not prove durable
answer storage or client delivery. Acknowledgement
of the exact result and lifecycle settlement are separate requirements for reuse.
`Settle` requires affirmative `QuiescenceEvidence` for the exact binding and retained
result, with an observation sequence after the latest delta. `SettlePrepared`
requires affirmative `DisposalEvidence` for the exact reservation and cancellation
result when no document was bound. Local Cancel, a generic terminal result, absent
confirmation, stale generations or delivery ACK alone cannot release a reservation.
Acknowledging an unknown result leaves the slot occupied, even with cleanup evidence.

Computer call IDs are unique within a turn. Resolved IDs remain in a fixed,
content-free deduplication array; they cannot be requested again. A late resolution
for an earlier call cannot unblock the current call, output or completion. The
preparation cap is 128 unique Computer calls per turn, refusing further requests
instead of evicting old correlation evidence. Turn value copies share no mutable
call history. Post-K0 application budget policy must agree this conservative cap.

Ordinal 1 through 5 is presentation only. Owner/session/task/turn/operation and
turn generation are durable identity. Backend incarnation and slot generation
are leases. Desktop view ID, view generation, document generation and expected
conversation are a separate exact browser binding. Every browser transition checks
the entire binding. The sixth eligible request waits. FIFO skips a later turn
whose task still owns a slot, so it cannot occupy a second view. Reuse advances the
slot generation; historical snapshots retain their old identity and binding.
`ActiveBinding` additionally checks current ownership before opening a live chat.

The scheduler has bounded pending (256) and retained request metadata (1024)
capacity. It refuses admission when saturated instead of evicting deduplication
or unknown tombstones. These are conservative preparation bounds, not a history
retention policy; durable compaction must be agreed with the result/journal owner.

Snapshots and retained result descriptors contain metadata only: no prompt,
answer, raw exception, cookie or browser storage. They do not serialize the intent
digest. Reading a snapshot, hiding a view or rendering Activity is not delivery
acknowledgement or lifecycle settlement.

## Browser capability proposal

`app/ports/client/browser.go` is a consumer-owned application interface for
Desktop/Core agreement. It is not a second wire schema. Application/domain/contract/wire values
must be explicitly mapped. Only Core owns the canonical generated Desktop bridge;
React components consume Desktop's narrower window facade.

Capabilities are Prepare, Send, bounded Observe, exact Cancel and prepared Dispose.
They bind the exact lease/document/conversation and carry the same absolute deadline
budget. Send has transient prompt input and a digest, no arbitrary script or URL.
Observe exposes selected semantic events, no cookie or storage dump. A page has at
most 128 events, 64 KiB UTF-8 text per event, and 256 KiB combined text/code bytes.
An optional smaller request limit caps cardinality. Optional classification codes
must use `[A-Z][A-Z0-9_]*` and at most 120 ASCII bytes; raw exceptions, control
characters and malformed UTF-8 are refused. `ValidateObserveResponse` in
`domain/browser`
rejects oversized pages, invalid UTF-8/kinds, wrong binding, non-contiguous sequence
and gaps before application; Core independently bounds the encoded wire frame. Cancellation
requested, confirmed terminal, already terminal and unknown are distinct.

An observation only reads. While another journal write is pending, or when the
turn moved under the read, the owner answers `CHAT_LIFECYCLE_BUSY` and keeps its
browser cursor, so the next observation asks for the same event; the desktop
adapter answers such an observation like one with no news. An event whose write is
already confirmed is published even then, and a quiescent event whose release
found the journal held is read again without a second settlement. A write that was
started and not confirmed stays unknown.

The reads that follow an observation meet the same pending write and change
nothing. `inbound/rpc/turn` answers a busy state, event or result read as a
refusal with `CHAT_LIFECYCLE_BUSY`, never as an empty batch, which would read as
a finished turn without its frames. A desktop poll asks such a read again at its
own pace, at the same cursor and within its step deadline. Sends, cancellations
and acknowledgements are never asked again.

After K0, the application owner must freeze mappings with Desktop, validate every
unknown boundary response, reject stale/gap events, require durable intent before
Send and retained result before delivery, and classify IO errors without retry.
It must explicitly map a validated Quiescent event to `QuiescenceEvidence`, or a
confirmed prepared Dispose response to `DisposalEvidence`; the domain imports no
browser DTOs. Tests supply synthetic positive and negative confirmations only.
No hidden-window, transport disconnect or missing reply is quiescence evidence.

## SSE delivery preparation

`domain/stream` holds only bounded transient payload needed for client delivery:
128 frames, 64 KiB per frame and 256 KiB per scoped buffer at most. It writes no
journal or Activity text. Every ingress/egress payload is copied. Per-turn scope
includes profile, verified backend incarnation, owner, session, task, turn and
turn generation. Sequence counters never wrap. Core's wire mapping must encode
64-bit counters losslessly; these types do not redefine the Desktop envelope.

Retention preserves full replay of retained frames, including acknowledged frames.
Only acknowledged frames may be evicted; saturation is sticky and preserves
unacknowledged content. An explicit `After` gap requires the future authoritative
observation/snapshot path. Neither replay nor reconnect dispatches a provider.
Terminal is the last append, while its retained frame remains available for
redelivery. Reading, writing and client acknowledgement are different facts.

Each client has its own cursor. A blocked live write cannot be overtaken. Drain
has one supplied monotonic deadline, capped at the current task SSE's 250 ms;
a repeated write cannot reset it. Timeout/disconnect closes only that cursor and
retains the result for another client. A fast subscriber progresses independently.
The tests subscribe successfully before simulating blocked live publish, then
exercise drain, timeout, disconnect, retention, gap and stale incarnation paths.
These are pure writer-outcome fixtures, not socket/drain or live-provider evidence.

This slice does not implement SSE socket cancellation or journal restore.
The browser port proposal also needs explicit Computer-call/semantic-block payload
agreement with Desktop/Core; no generic invoke/eval route may fill that gap.

## Parity map

| Existing source/test family                                                   | Go preparation evidence                                                                                          | Remaining cutover evidence                                                           |
| ----------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| `task/remote.ts`                                                              | Five leases; sixth waits; same task cannot own two views; release needs settled lifecycle and exact delivery ACK | Real WebContentsView creation, navigation, document observation and close/drain      |
| `domain/operation`, `app/services/operation`, `chat-operation-ledger.test.ts` | Known result metadata survives undelivered observation; unknown is non-retryable and not reusable                | None: the Go ledger owns the format, private-file bounds, atomic writes and recovery |

The queue deliberately adds waiting where the current registry returns capacity.
The Go Turn also rejects previously used Computer call IDs, which the hunt model
in `tests/hunt/turn.ts` does not.
The synthetic lifecycle fixture declares provider outcomes; it performs no browser,
HTTP, native host or filesystem durability observation. It is not live acceptance.

## Source checks under the accepted root Go module

Use Core's root module and the installed toolchain; do not create a nested module:

```sh
GOTOOLCHAIN=local GOPROXY=off go test -race -cover ./apps/engine/modules/chat/...
GOTOOLCHAIN=local GOPROXY=off go vet ./apps/engine/modules/chat/...
node tooling/check-go-architecture.mjs
```

Chat production domain/app/contracts use approved pure standard-library and
module-owned dependencies only. Injected tests label their synthetic owner,
persistence and serialization evidence. They prove no installed or provider route.

The required broader gate is one canonical `task ci:fast` run reserved through
Lead. On this accepted base it includes `task test:core` (root Go race/vet,
generated bridge and import checks, transitional nested Go checks, protocol and
strict desktop bridge checks). Targeted tests or prior pre-K0 gate evidence do
not replace that exact new-range gate or its independent review. A source build
still does not prove that Go owns production admission.
