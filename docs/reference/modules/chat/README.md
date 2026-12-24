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
control/output profiles and ordinary
next-user-turn support in the external Responses adapter remain open. Existing
TypeScript routes outside this accepted slice retain their separate consumers.

## Reference documents

- [Admission ownership](admission.md)
- [Lifecycle owner](lifecycle.md)
- [One-shot ChatGPT operations, step by step](oneshot.md)
- [Conversation conformance](contracts/conversation/conformance.md)
- [Computer relay ownership](contracts/conversation/relay.md)
- [Browser exchange attachment](infra/browser.md)
- [Browser model runtime correlation](infra/modelruntime.md)
- [Lifetime result retention](infra/results.md)
- [Durable result storage adapter](infra/results/durable.md)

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
of closed tasks. `app/ports/repo.ContextStore` is what compaction needs of it.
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

`app/services/session` decides what happens to a context. Compaction uses the
provider, the host compaction codec, the clock and checkpoint names behind
`app/ports/client/context.go`. Each step of the session is durable before the
effect it announces; a summary or a handoff that may have left is only observed,
also after a restart. A turn carrying the exact marker finishes a compaction
that stopped after the offer, a failed retirement included. Calls about one task
run one at a time; a turn that arrives while its thread is compacted is refused
before anything is sent. Which checkpoints reached a conversation is kept in
memory only, so the first turn after a restart repeats the context once.
`tests/integration/continuity` ends a process after each write and effect and
finishes the compaction in another.

A process that ends, or a step that fails, leaves a compaction where it stood.
This is what its thread gets for what comes next. Before reading that state, a
turn, a new compaction, a close and a start first settle it: one of which
nothing was asked is taken back, and a kept summary is stored as its
checkpoint. Settling reads the session again under its lease; it never asks,
reads a page or hands off, and what it cannot read or prove it leaves. Proof
that nothing left also takes back one whose answer was recorded without a
result. A kept summary ends its send: the record of the send goes with its
fence, and a start fences nothing for a result the session holds.

| left as                                                            | a turn                                                     | a new compaction                              | the task closed             | a start                  |
| ------------------------------------------------------------------ | ---------------------------------------------------------- | --------------------------------------------- | --------------------------- | ------------------------ |
| no session stored                                                  | goes                                                       | runs                                          | deleted                     | the fence is reconciled  |
| quiescing, or requested with nothing sent                          | taken back, goes                                           | taken back, runs                              | taken back, deleted         | taken back               |
| requested with a kept summary                                      | stored, goes                                               | stored, given up, runs                        | stored, given up, deleted   | stored                   |
| validated, or durably stored                                       | goes on the earlier checkpoint                             | given up, runs                                | given up, deleted           | kept                     |
| offered                                                            | goes on the earlier checkpoint; its own marker finishes it | naming it, finished; otherwise given up; runs | given up, deleted           | kept                     |
| confirmed, retired, or a retirement that failed                    | finished, goes                                             | finished, runs                                | counted as retired, deleted | kept                     |
| requested with a send that may have left; blocked; outcome unknown | refused                                                    | refused                                       | refused, context kept       | kept, its attempt fenced |

A compaction is given up with its summary and its checkpoint before the next one
is begun, so no host sees two checkpoints of one epoch. A closed task's
confirmed compaction counts as retired without the desktop's retirement: its
stored conversation went with the task, and what was made for its summary, the
page and the fence included, is concluded. The same request asked
again takes its compaction up where it stands and is offered the same
checkpoint; one left unsent is first answered `SUMMARY_NOT_SUBMITTED`. A stored
checkpoint is never offered to another request, as both the replacement and the
completion evidence are bound to the request that made it. A start meets the
compaction of a closed task as its close does, and then sweeps the context. A
retirement that fails again when it is finished stays failed, and refused.

A page that says nothing was pressed, while the record of the send cannot be
removed, is remembered by that process: the next event removes the record and
takes the compaction back. A restart before that loses the proof, and the record
reads as a send that may have left.
`tests/integration/continuity/table_test.go` holds one row of runs for each
reachable cell.

`SummaryTurns`, in the same package, drives the pages of summaries through
`ContextPages` and the connector's execution fence through `ContextFence`,
which boot serves with [computer's fence owner](../computer/connector.md). A
prompt leaves only after `possible_send` is stored, and a recorded request is
only observed. The fence comes down only when the turn is known to be over. A
page sends into the conversation the reference names and no other, and resets
it only while it still shows that one. A note of a send is granted only for the
address the attempt was prepared from and the turn it already recorded, and the
page is looked at once more right before the click. A record that cannot be
read or removed concludes nothing: the compaction stays where it is and the
same ask takes it up again. An ask the desktop
never took, any lost before the submit, a page that cannot be had and a record
that cannot be written before it leave the summary unsent and the session open.
A submit that ends without a granted note is one of them, as the page presses
Send only after one and none is granted once the ask has ended; after a granted
note it stays unknown. Such a session holds no compaction, so the
admission of that epoch holds nothing either: the next one the host asks for,
under its new turn, withdraws the two records and the kept history and is
admitted, and the task can be closed. The same holds for a first compaction that ended before its session
was ever stored, as that write comes before anything is asked; a kept attempt or
summary of it keeps the admission. A completed turn with no usable output is stored blocked first, then
its attempt goes, then its fence. Only a completed turn stores a code that says
so: the desktop's check of a history sees no turn, and where it refuses with
such a code `SUMMARY_CHECK_REFUSED` is stored in its place. A source is retired
only once the desktop says the stored conversation address is cleared.

What a summary may claim is read from the original history the store holds
(`domain/session/evidence.go`): the receipts, the calls with no result and what
the checkpoint the history carries had proven. The desktop reads that checkpoint
off the host's wire and uploads it beside the page's answer. It counts only where
the stored history names its id in a transport marker: a history that names none
carries none, as the replaced TypeScript had it, and one bound elsewhere or
another than the history names blocks the compaction with
`SUMMARY_CHECKPOINT_REFUSED`, as an unreadable one does. Where the store has
its own record of it, that record counts, and the uploaded copy only once the
store has proven it has none. A record that cannot be read concludes nothing: the
turn's attempt and fence stay and it is observed again. `tests/fixtures/history-facts.json`
holds what the replaced TypeScript answered. The ceilings of a handoff are Go's
too: `chat.session.open` answers them and the desktop's codec applies them.

`Recover` is what a start makes of the store for the fence: every summary past
`prepared` is fenced, a store that cannot be read keeps every fence, and a
fence that cannot be reconciled is held by a sentinel record. A context with no
session record and no summary request is no unreadable store: its first
compaction ended before the session was stored. An attempt whose
session is stored blocked by its completed turn is removed instead of fenced,
and only once every task, attempt and session was read. After the fence follows
the store, the start writes what it concluded to `summary-fence-recovery.json`
in the state directory, for diagnostics only; a write that fails decides
nothing. `Shown` is what a restored task shows. The orphan sweep removes only contexts whose every
operation is over.

`desktop/continuity` serves this as `chat.session.*`. The desktop keeps what
only it can do: it parses the host's compaction wire shapes and writes its
handoff (`apps/desktop/provider/continuity.ts`), and types a summary prompt into
a page and reads the answer (`apps/desktop/chat/summary.ts`). Go asks for those
over a queue the desktop polls
(`chat.session.next`, `answer`, `note`); a lost channel makes every open ask
unknown. A history travels in parts of at most 256 KiB, checked by length and
digest before use. The connector's fence crosses no queue: Go raises and lowers
it itself, a close ends the wait for the right to raise, and a raise that has
that right is finished. A call that outlives a client deadline answers with a job
number and its result comes on the queue. From the Quit claim no compaction
starts, the open ones are waited for inside the drain limit, and what is still
open stays unknown with its fence raised. Without the core nothing is compacted,
prepared or deleted. Tests that drive the bridge against it on any platform
use `tests/fixtures/context-session`: `farol serve` takes a state directory only
with a macOS profile.

While `FAROL_MODEL_ENABLED` is false a launch starts no listener and no caller
relay (`apps/desktop/task/launch.ts`; the E2E lanes get the relay, for their
fixture). It asks Go whether a record stands in the fence
(`computer.launch.observe`). Where none does, no context session is opened and
the store stays as an earlier build left it, until a task is closed: the session
is then opened and that task's context deleted. Where one does, or Go does not
say, the context owner starts and reconciles as above, so only a summary that
may have left stays fenced.

### Codex compaction forms

Measured against a loopback fake, without an account, on Codex 0.177.4 (every
row), and for the second row also on 0.179.0, 0.180.0 and 0.180.0-alpha.5.1.
All requests are streamed `/v1/responses` with `request_kind: "compaction"` and
`strategy: "memento"`, the same in the header and the body.

| Provider table                                | `implementation`; trigger, reason, phase                                                                                                  | Answer Codex takes                                                                            | Next request holds                                      | Farol   |
| --------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------- | ------------------------------------------------------- | ------- |
| no capability                                 | `responses`; manual, `user_requested`, `standalone_turn`; auto, `context_limit`, `pre_turn` or `mid_turn`                                 | assistant text; a compaction item is dropped and the thread's last answer becomes the summary | every user message, the summary as one more, no answers | refuses |
| `capabilities = { remote_compaction = "v2" }` | `responses_compaction_v2`, last item `compaction_trigger`; manual, `user_requested`, `standalone_turn`; auto, `context_limit`, `pre_turn` | exactly one `compaction` item                                                                 | user messages and that item                             | takes   |
| same                                          | same, `mid_turn`                                                                                                                          | the same item                                                                                 | the item, without the waiting tool result               | refuses |

The unary `/responses/compact` was asked for by none of these versions; its
answer keeps its form, with the user messages as they were sent, and is
unmeasured. `model_downshift` and `comp_hash_changed` were not provoked and are
refused.

A failed manual compaction leaves the thread as it was and it goes on. A failed
automatic one fails that turn and every later one until a compaction succeeds;
no answer skips it. After `context_length_exceeded` Codex compacts before a
later turn, with the whole history. Farol sends no token usage, so Codex has no
other reason to compact on its own, and `mid_turn` does not arise here.

A Codex that does not know a key under `model_providers` does not start: 0.179.0
and 0.180.0 always, 0.177.4 under `--strict-config`, which the bounded children
use. Older versions could not be measured. One literal,
`apps/desktop/model/build.ts`, declares the capability in both places. The
managed block in the owner's Codex config carries it when the selected, verified
Codex is 0.177.4 or later; otherwise the preview says that long threads cannot be
compacted there, and a block written without it previews as an update. The host
Farol launches is started with it, and once more without it only when the process
exited before it answered `initialize`; `remoteCompaction` on the client says
which it was.

A compaction request may be 16 MiB, a turn 3 MiB, and one compaction above the
turn bound is held at a time, until it has been read into its bounded form. Of
its history the codec keeps what the record of an original holds (960 KiB, 4000
items), the same for the same request. A history that fits and has no base64
data URL or attachment part is kept as it is. Otherwise attachments are
replaced, long texts cut, and the newest items kept beside every unanswered call,
the earlier checkpoint and a stub of each answered call that fits (its name, and
an output that could be a receipt); texts are cut down to 256 characters before a
history is refused, and one marker stands for the rest. The source boundary is
still the digest of the history as sent. The summary prompt takes the newest
items that fit, in a retained conversation too, which may never have had the
older ones.

Codex sends the message of a failed turn again, under the same item id. The
provider keeps, in memory and per thread, the ids of the messages a page proved
it received (an answer's text, a tool call or a completed turn) together with
the conversation that holds them, and leaves them out of a prompt that goes into
that same conversation; the newest is still typed when nothing else is left. In
any other conversation, when the proof or the conversation's address is missing,
and after a restart, the message is typed again. A prompt that left one out is
sent only while the page still shows that conversation; otherwise nothing is
typed. A message left out of a prompt for its length is not marked.

## Route B turn records

`infra/repos/admission` implements the passive `TurnAdmissionStore` port
(`app/ports/repo/admission.go`): the durable guard against submitting one Route B
turn twice. Only the `chat.route` methods open it, so in the product Go admits
every turn. It keeps the directory, file names, bytes and modes of the
TypeScript journal that earlier versions wrote, so their records are read here
and a rollback keeps every one of them. `tests/fixtures/provider-turn-records.json` states that format.

The caller canonicalizes and hashes the turn identity and its intent; the store
takes the two digests only. `Admit` answers exactly one of `admitted`,
`replayed`, `conflict`, `unknown` (a record exists but cannot be read back, or
this call may have created one and could not make it durable) and `unavailable`
(this call certainly created nothing). Only `admitted` permits submission, and a
record is never removed because a sync failed. `Release` answers `released`,
`unknown` or `unavailable`, and is called only for a turn that provably never
reached the provider.

The record directory must be an absolute path to a private directory of the
current user; another mode is repaired, and a directory swapped during a call is
noticed. At its first admission a repository removes regular record files whose
modification time is strictly older than 30 days.

Every `Admit` and `Release` holds an exclusive kernel lock (`flock`) on the
opened directory, the sweep included, so that repositories in one process or in
several cannot remove each other's new records. A call waits for it for at most
two seconds, or until its context ends, and then answers `unavailable`; there is
no lock file. Darwin and Linux have the adapter; other systems admit
nothing. As in the TypeScript journal, the entry of a newly created record
directory in its parent is not synced. The tests inject faults and kill
processes; they are no power-loss or installed evidence.

## Saved conversation record

Go alone reads, decides and writes the one saved ChatGPT conversation of a
profile. `domain/conversation` (`retained.go`, `host.go`, `canonical.go`,
`session.go`) holds the record and the policy over it,
`app/services/conversation` is its one owner for a run, and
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
`Save` and `Clear` answer `written`, `refused` (nothing changed) or `unproven`
(the record may have changed). Only `written` is success, and after any other
answer to a `Save`, or an unproven `Clear`, the profile knows nothing of the
record until the next start, so the write is not repeated.

The desktop asks `chat.conversation.recover` once at start, after the core is
attached, and once more after the window had the notice of a file set aside, and
`chat.conversation.remove` for the owner's reset; what a finished task leaves
goes with that task (`chat.task.finish`). Each is answered `ok`, `refused`
(nothing written, but for the start above) or `unknown`.
`apps/desktop/chat/retained.ts` keeps the last answer and shows it without
asking again: the view, what a task reports and why a new task is not admitted.
A task's own continuity is returned to that task and not kept: what lasts
follows the view. Without a Go core, before an answer and after an unanswered
change it shows `unavailable`, so nothing is sent over a record that is not
proven. An unanswered change is final for the run: no further change leaves, no
later answer replaces what is shown, and Quit and an update stay unconfirmed.
Quit closes it only after every admitted command has ended, and waits for the
calls under way; a finished task that still came too late leaves Quit and an
update unconfirmed. A running conversation is still the desktop's own reason to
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

## Route B turns

A Codex host's turns on the Farol model route (Route B) are a second product
with its own rules, kept as the pure value `turn.Route` in `domain/turn` and
owned by `route.Service` in `app/services/route`. The service is served as the
`chat.route` methods and is the one owner of those turns: it decides each and
writes its task, and the provider and runtime in TypeScript ask it (see
[The desktop side](#the-desktop-side)).
`tests/fixtures/route-turn-cases.json` is the behaviour it is held to, as is the
stand-in owner of the TypeScript tests (`tests/support/turns.ts`), which no
product code reaches.

The provider takes no new initial request while Farol's tasks are not
open. It answers 503 `TASK_STATE_UNAVAILABLE` and gives the turn up before the
turn record or the thread's private context is touched; the Farol model
provider of a Codex host retries no request, so that turn ends there. A repeat
answered from an active turn is not affected. A summary is refused with the same
code, before the private context is touched. A lost Go core counts as not open.

`Route` and `Queue` do not share state because their rules are opposite:

| Rule                    | `Queue` (connected Go chat)   | `Route` (Route B)                       |
| ----------------------- | ----------------------------- | --------------------------------------- |
| Capacity                | five views, the sixth waits   | eight open turns, the ninth is refused  |
| Turn that ended unknown | keeps its view for good       | the thread's next turn runs             |
| Cancel after a Send     | always unknown                | cancelled when the page proves the stop |
| Who numbers a turn      | the caller's `TurnGeneration` | `Route` mints the page-turn epoch       |

`Route` owns thread holds, one turn or summary per thread, the limit, the epoch,
the one outstanding Send grant, the one outstanding Stop, tool calls and how a
turn settles. A transition
returns the next value and a closed answer and leaves its input unchanged. It
holds IDs, digests and facts only; parsing, canonical JSON, digests, stream
numbering and text comparison stay in the adapter.

An admission runs `Receive`, `Admit` (the durable record's answer), `Claim`,
`Advance` (the epoch), then `Start` or `Refuse`. A started turn takes `Grant`,
`Report`, `Call`, `Output`, `Deliver`, `Break`, `Cancel` and `Stopped`, and ends
with `Settle`. `Lost`, `Expire`, `Drain` and `Close` end the host side only: the
slot is freed while the thread stays held until the page returns.

An answer can arrive twice, late or for a replaced turn. Each names the question
it answers, and any other one changes nothing:

| Answer                                | What identifies it                                |
| ------------------------------------- | ------------------------------------------------- |
| `Admit`, `Abandon`                    | the turn's `ID`, never reused, while it is held   |
| `Claim`, `Advance`, `Start`, `Refuse` | the turn's `ID` and the step it has reached       |
| `Report`                              | the `ID`, the epoch and the outstanding `GrantID` |
| `Stopped`                             | the thread and the outstanding `StopID`           |
| `Output`                              | the `ID`, the pending call and every earlier one  |
| `Lost`                                | the `ID` and the open response's `RoundID`        |
| `Summarized`                          | the thread and the running `SummaryID`            |
| `Settle`                              | the `ID`, once: a turn has one page run           |
| `Deliver`, `Break`                    | the `ID`: they state facts, which repeating keeps |

At most one Stop of a turn is out. A `Cancel` meanwhile answers `join`, and no
Send is granted until the answer. A Stop stays out when its turn settles and is
dropped when the thread's next turn is numbered. A Stop whose click may have run
is the turn's only one: a later `Cancel` of the same epoch answers
`outcome_unknown` and asks the page nothing, also after the turn settled. A new
Stop is asked only when the last one provably clicked nothing (`not_yet_bound`,
`page_changed`, `not_running`).

`Settle` believes a page only as far as the turn supports it. A claim it does not
support is unknown for the host, the record and the task. A record is released
only when nothing can have been sent: a page that says nothing was submitted is
believed only if every grant was reported as withheld, declined or nothing to
press. A grant still unreported under a drain or a close leaves the task unknown.

### Stricter on purpose

`Route` differs from today's behaviour in these answers, always towards safety.
[`route-turn-stricter.json`](../../../../tests/fixtures/route-turn-stricter.json)
names each row and event with the answer the shared table has and the one `Route`
gives:

- a completion the rules reject, or a `not_submitted` the turn contradicts,
  leaves the task unknown, where today's task is idle (`KNOWN` in the table);
- that includes a completion that arrives after an expiry or a close;
- a record that could not be made durable answers
  `FAROL_TURN_STATE_UNKNOWN`, not `FAROL_TURN_JOURNAL_UNAVAILABLE`: it may have
  been written.

### The owner

`route.Service` holds one `Route` behind one gate. A transition is taken and
published under the gate, every port is called outside it, and after a call only
the answer of the next transition is believed. It takes IDs, digests and facts
only: no prompt, argument, output or answer text enters it. A refusal is a
`turn.Code`.

| Port                          | What the service asks of it                                 |
| ----------------------------- | ----------------------------------------------------------- |
| `repo.TurnAdmissionStore`     | the durable record: admit and release                       |
| `peer.Tasks`                  | the task registry: begin, launch, settle, and a Cancel      |
| `client.Page`                 | ask a thread's page to stop its turn                        |
| `client.Host`                 | hear an expiry, a close or an unannounced task change       |
| `client.Clock`                | the time, an alarm per admitted turn and per owing thread   |
| `client.CallEntropy`          | what makes a tool call ID unguessable                       |
| `client.Log`, the domain gate | fixed words about a failed effect; serialize the transition |

An admission is `Receive`, `Admit`, `Begin`, then `Start` or `Refuse`, so that
the adapter can do its own work between the steps:

- `Admit` writes the record. Only a record proven written admits the turn.
- `Begin` claims the thread, numbers the turn and asks the registry to mark its
  task running. A registry that refuses, or does not prove the mark, refuses the
  turn and its record is released, since nothing was sent. After an unproven
  answer that names the admission, the service also asks the registry to settle
  that epoch. An admission that is still being written is named later: the
  service then settles it, and the thread takes no turn until it has. A thread
  that still owes the registry a write begins nothing either, and the refused
  turn takes no epoch, so a Stop still out for the turn before keeps counting.
- `Start` asks the registry to launch the turn. No Send is granted before the
  launch is proven, and one that is not ends the turn as a page run that
  submitted nothing.
- A lost host, an expiry or a `Close` once `Begin` was called ends the host side
  and denies every grant, but does not undo the admission: `Start` still
  launches. The caller, which hears of all three, can `Refuse` instead.
- `Refuse` is for a claimed turn that is not run, because its page did not open
  or for the reason the caller names. Its task was admitted by `Begin`, so the
  registry is asked to settle that epoch as idle, owed like any settlement, and
  a Cancel's result already recorded stands.

A grant to press Send cannot be revoked from the owner's process. Only the page
can fence its own dispatch, so `client.Page.Stop` answers `cancelled` only as a
promise: the page proved the stop, fenced the epoch, uses no grant of it
afterwards, also none already given, and reported the outcome of every grant it
used before it answered. A page that cannot promise that answers
`outcome_unknown`. A report that may have sent and arrives after such a proof is
logged as `FAROL_ROUTE_B_SEND_AFTER_STOP`; the task is unknown again where the
registry has not recorded the Cancel, and the record stays.

A `Grant` that a Stop denied stays denied, whatever the Stop comes to. `Cancel`
before `Start` answers `page_changed`. A Cancel of a turn that cannot have sent is
written to the registry without touching the page. Otherwise the service takes
the registry's ticket, asks the page once and writes the result under the ticket;
every Cancel that joined hears that answer, also when the one who asked gave up
and heard `outcome_unknown`. Without a ticket nothing is clicked and the answer is
`page_changed`; nor is the page of a successor turn clicked.

`Settle` releases the record when the rules say so, then writes the registry, and
only then answers the host, with whether the delivered context is to be
acknowledged. A write that fails does not change that answer: a record that stays
refuses a repeat of the turn, and a registry write is owed or given up as below.
The registry gets every settled turn, as unknown where the rules leave the task
untouched.

A settlement or a Cancel's result refused with `TASK_STATE_UNAVAILABLE` was not
stored and may be later. Nobody else can ask for it again, so the service owes it:

- it is sent before anything else the thread would write, and a later write that
  cannot pass it waits behind it in order. While something is owed, `Begin` and
  `Start` are refused with that code, and while a Cancel's result is owed no
  ticket is taken and no Stop asked, since a newer ticket makes the registry
  refuse the result;
- an alarm sends it again after 2 seconds, then after twice as long each time, up
  to 30 seconds, and `Close` sends it once;
- every other refusal is final, and a write that may have been stored is never
  sent again;
- a thread owes at most the settlement and the Cancel's result of its ended turn.

What is still owed when the process ends is lost: a task left running is restored
as unknown at a later start.

`Lost` takes only the response that is open: a report after its `Finish` changes
nothing. An admitted turn is published with its deadline before its alarm is
armed, and one already due expires at once.

`Drain` refuses new work and answers whether a write to the task registry is
still to come: one owed, one in its thread's line or one behind a Stop that is
out. `Close` drains, ends the open host sides, ends the page
attempts, which then count as unknown, disarms the alarms and sends once what is
owed. It returns once
that is done or its context has ended, and says which: a registry call that is
out or waiting its turn is neither cancelled nor overtaken, so an unconfirmed
`Close` leaves the service closed and can be asked again. A call that was still
in the service may start one more late write, which the next `Close` waits for.
`Close` cannot promise
that no click follows a grant given before it: such a turn keeps its record and
settles as unknown, and one that never settles leaves its task running, which a
later start restores as unknown. Both are safe to repeat and to call at once.

What the service needs of the task registry:

- Every call answers in finite time, as unreadable if it must, and as refused
  only when it will write nothing, also later.
- A settlement or a Cancel's result it did not store, and may store later, is
  refused with `TASK_STATE_UNAVAILABLE`, and the same one is taken when it comes
  again.
- The calls of one thread reach it one at a time, in the order of the transitions
  that decided them.
- `Begin` admits the task when the thread has none and names that admission;
  every later call names it, so that a late write of a closed task cannot reach
  the task admitted again for the same thread. A launch without a proven begin is
  refused.
- Epochs start at 1 for each thread of a process, only increase and are not reset
  when a thread's task is closed and admitted again. A registry therefore must
  take a higher epoch for a new admission, and one `Service` must live as long as
  the registry it writes to: a second one would offer epochs already passed.

What the caller of the service must still do:

- answer every new turn of `Receive` with `Admit` or `Abandon`, every `Begin`
  with `Start` or `Refuse`, and every `Start` with one `Settle`;
- hash the request, its intent and each tool call, and keep the call's digest free
  of the call ID, which the service mints;
- name the page's own request in `Call`;
- `Finish` each response written to its end, and report one that could not be
  written with `Lost` and its `RoundID`;
- report `Deliver` only for output it accepted, `answer` only for non-empty answer
  text, and `Break` when the page's stream does not continue it;
- `Grant` before every Send and `Report` what came back under the number `Grant`
  gave, before it settles the turn or answers a Stop as proven;
- reject the pending call that `Lost` or `Host.Ended` names;
- implement `Page.Stop` with the promise above, so that it ends with its context
  and bounds itself, and `Host` so that it does not call the service before it
  returns.

### Over the desktop protocol

`desktop/route` serves one `chat.route.*` method for each service method, with
IDs, digests, counts and closed words only. There is no method for a pending
call: nothing asks for it. `inspect` and `next` are reads. `admit`, `begin`,
`start`, `refuse`, `settle`, `lost`, `cancel` and `next` write to the disk or
wait for the desktop and run beside the pipe reader.
`apps/desktop/bridge/route.ts` is the typed client.

A `turn.Code` answers under that code, in one of two ways:

| Answer                                                                      | Status    | The bridge reads | What it says                                                      |
| --------------------------------------------------------------------------- | --------- | ---------------- | ----------------------------------------------------------------- |
| a proven refusal                                                            | `refused` | `refused`        | the step left nothing that is not proven                          |
| a record or task write not proven either way (`admit`, `begin` and `start`) | `unknown` | `lost`           | the turn is refused; a record may stay, a task may still be moved |

A lost answer is never resent, and the package comment of `desktop/route` says
for each method what Go then still holds and what frees it.

The service is the `Page` and the `Host` of one queue, which the desktop polls
with `chat.route.next`: a `stop` to answer with `chat.route.stopped`, or an
`ended` or a `changed`, which need no answer. An item is handed out once. One
Stop waits at most 150 seconds, the longest Cancel of the desktop app and a
margin, and is otherwise unknown; one `chat.route.cancel` waits at most 25
seconds of that. `changed` says that the task registry may hold a change no
answer announced: after the write of a Cancel, after an owed write, and after any
task write that outlasted its bound. At most one is queued.

The turn service lives over the live task service of the run, through
`modules/task/contracts/turn` and `infra/peer/task`, which gives each registry
call five seconds. A Begin still waiting when they pass is refused and never
writes; one already writing is unproven and finishes on its own. The records are
in `provider-turns` below the launch's state directory, where the desktop app's
journal has them; without that launch argument every method is refused as
unavailable.

After a confirmed seal the queue hands out what it still holds and then answers
every `next` empty at once, so that a close that follows can join the one poll
the desktop keeps out.

The turns close before the live tasks are given up, and at retirement before
Chat is frozen. The close refuses further mutations, closes the service, and
waits for the handlers it admitted and for every registry call, also one past its
five seconds, for at most 30 seconds. Something left then fails the step: nothing
is retired cleanly. Giving up the live tasks is bounded the same way.

### The desktop side

The product builds one owner of this process (`apps/desktop/task/turns.ts`) over
the one bridge of its Go core (`DesktopGoCore.connectRouteTurns`) and gives it
to the Route B runtime. With no Go core every call of it is a lost answer; no
request reaches one, since Farol's tasks are not open then.
`apps/desktop/provider/remote.ts` is that `RouteTurnOwner` over the bridge, and
the provider adapter knows it only by that port.

A Go core counts its turns and epochs from 1, so `task/turns.ts` hands out its
own numbers, which only grow, and knows the current core's from them. When
another core replaces one (`contextHost.replaceRouteTurns`; nothing calls it
yet), the runtime keeps its address and token. Each host of the old core's turns
hears `FAROL_TURN_STATE_UNKNOWN`, and nothing about those turns is sent to
either core. A thread whose old page or summary page still runs takes no request,
no summary and no close until that page ends, although the compaction was given up
with its core: `task/context.ts` counts the pages, across controllers. What such a
page shows is not written to its task, which stays unknown. A Cancel stops the
page of an old turn at its own epoch and writes nothing either; like any summary
on a Codex host thread's page, an old one is not ended by a Cancel. The context
controller is read at each compaction and is replaced before the turns are.

The task of a thread's turn is Go's to write, and `Begin` writes it, so the
runtime runs a turn in this order (`apps/desktop/runtime/route.ts`,
`runtime/lifecycle.ts`):

1. Every check that can refuse the thread comes before the claim: closing, the
   tasks writable and, for a thread with no route yet, the task mutation, which
   is then held, the admission readiness, the length of the identity and the
   removal of a closed task's residue. A refusal claims nothing, and the turn
   ends as not submitted, which releases its record.
2. The claim is `Begin`. Then the page's surface is opened under the claim's
   epoch; a first turn reads the registry for the task `Begin` admitted and
   takes it only under the claim's admission. A surface that does not open
   refuses the claim.
3. The mutation is released, `Start` is asked, the page runs under `Start`'s Send
   grant, and `Settle` ends the turn.

The owner says that the tasks may have changed, and the desktop then reads them
again and publishes, so that a turn that starts, ends or is cancelled is shown
without a command.

A task's Cancel asks which turn the thread is on and holds the page's Send while
its answer is out. A turn whose claim or start is not answered is
`TASK_CANCEL_NOT_YET_BOUND`. A started turn is one `chat.route.cancel`; Go takes
the ticket, asks the page through the `stop` item and writes the result. With no
turn, the Cancel is of the page's own work (a Browser task, a summary, a manual
or restored page): the desktop takes a registry ticket of epoch 0 and writes the
result only while the page is still at the page-turn epoch it was asked at.

Quit claims and starts no further turn and waits, within its deadline, for Go to
answer the `Settle` or `Refuse` of every claimed one, which is when its task is
written. The saves count as unconfirmed where one of those answers was lost,
where Go's drain says that it is still `owing` a task a write, or where the
registry's drain still names the task of a claimed turn as running.

The remote owner keeps only what has to be answered at once or what Go cannot
see: the held threads, the response each turn is on, the epoch a Stop and a
Cancel name and the codes the wire takes.

- A lost answer is thrown, never turned into a refusal, and its call is not sent
  again. A thread stays held unless an answer proves the hold gone, so it can
  stay held until the app restarts. A turn whose `begin` answer was lost is left
  to Go.
- A call that ends or frees something (`refuse`, `settle`, `lost`, `summarized`,
  `abandon`) is asked again only while the transport had no room to run it, five
  times in under two seconds. Under any other transport refusal, or when the
  tries run out, it counts as lost and the thread stays held.
- A Stop for a thread this process never heard of is `not_running`; one whose
  epoch it has not heard is `outcome_unknown`; any other goes to the page with a
  bound of 140 seconds.
- Once the channel is lost no turn or summary is taken, a running page gets no
  grant, also not one Go answers afterwards, its response ends unknown and its
  thread stays held.
  `tests/contract/engine-restart.test.ts` ends a real engine with work under way,
  starts a second one over the same files, and reads from what each received that
  nothing was sent twice.
- Go's `Settle` takes only a started turn. One that no page was asked for ends
  with `lost`, one claimed and never started with `refuse`; both release the
  record.
- A close sends `drain` and a `lost` for each turn before it waits. A response
  already written is not ended by it; Go's own close ends those.

A page run given a grant port (`ChatGptTaskObserver.grant`) asks before every
press of Send, in the step that records the intent, and reports each permitted
press once: `pressed`, `nothing`, `declined`, `withheld` when it did not press,
`lost` or `unreadable` when the click's effect is not proven. A refused, lost or
late answer presses nothing. The run reports nothing submitted only when the
owner took every report. A Stop of such a turn answers `cancelled` only once
every grant asked for it is reported, waiting at most one page call, and
`outcome_unknown` otherwise. A run without the port makes the same page calls as
before.

The page numbers every page turn with its own epoch, which never leaves the
desktop. An admitted turn may also carry the owner's epoch;
`cancelActiveTask({ owner })` compares only with that one, and a plain number
only with the page's.

## ChatGPT operation ledger

`app/services/operation` owns the ledger of one-shot ChatGPT operations: the
shared `<state>/chatgpt-task-journal/chatgpt-task-journal.json` of the chat
window's preview or attachment, and one `<state>/deep-test-<id>.json` per
deep-test attempt. It alone writes those files. The rules are in
`domain/operation`, the files in `infra/repos/operation`, and `infra/lease`
publishes `pkg/lease` as `app/ports/client.Lease`.
`tests/fixtures/chatgpt-task-journal.json` states the steps, the refusals and the
bytes that earlier builds wrote; the Go tests read all of it, and the desktop's
update reader its reading cases.

A change is done (stored and durable), refused (`failure.Refused`, nothing
written) or unproven (`failure.Unknown`, may be written). Done over a record that
needed no write syncs it first; `Read` and a recovery with nothing to write do
not, and permit no Send. A deep recovery that fails after it changed an attempt
is unproven.

A done `Intent` permits a Send only when its result is `Granted`: only for the
call that itself stored the intent. A repeat, after a lost answer or by a second
caller, is done and not granted. An intent that was unproven once is never
answered as done in that process; a restart retains it as an unknown outcome.
`Recover` and `RecoverDeep` each run once and open their journals for changes; a
core that was not asked to recover takes none.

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
Deep-test attempts have journals of their own and do not touch this one.

`Prepare` and `Intent` take the admission lease, as do a deep test's
`Acknowledge` and recovery. A deep recovery takes it once, for the attempts that
were prepared or intended; the retained ones are only read, so the work of a start
does not grow with them. `Retain`, `Discard` and the shared `Acknowledge` take
none. The shared recovery, fresh or not, takes it only for a stored preview: it
reads the record again under the lease and applies its rule to that one, so no
intent is stored between the read and the discard. A lease that is held or cannot
be used fails that recovery, which writes nothing and leaves the journal closed.
A new attempt is prepared only while the history stays within the bounds its
readers refuse past.

Where it differs from the TypeScript journal it replaced: a pipe in a file's
place is refused instead of waited for, the lease is verified again directly
before the rename, a directory that its path no longer names is refused, or
unproven when it moved during a commit, durability is proven for a repeated
answer as above, and a save syncs the state directory and its parent, not only
the journal's own directory. The lease excludes other processes only for the
steps that take it, so one owner writes the ledger at a time.

### The desktop side

`desktop/operation` serves `chat.operation.*`, which recover, read and
acknowledge; a launch without a state directory has none of them. What is
prepared, sent and retained is written in process: in the shared journal by the
prepared task's owner, and in the journal of a deep-test attempt by
`app/services/check`, which `desktop/check` serves as `chat.check.*` (see
[one-shot operations](oneshot.md#deep-test-and-connection-test)).
`apps/desktop/chat/ledger.ts` is the one caller of both in the app:

- a Send follows only a granted answer to the call that stored its intent: a
  deep test's `chat.check.intent`, an attachment task's `chat.task.submit`; any other answer
  that is not a plain refusal drops the preview and is reported as unconfirmed;
- a done answer whose record is not in the phase its command ends in is unknown;
  a cancelled preview keeps refused and unknown apart up to the window;
- recovery is asked once, at the start of the app, before anything can send;
- from the Quit claim no command that writes is admitted, no preview is kept and
  no Send is permitted or clicked. A command already admitted (a submit, cancel,
  acknowledgement, conversation reset or deep test) still writes its result, and
  Quit waits for it, the task saves and the calls under way within its one
  deadline, in one order (`boot/quit.ts`): the commands and task saves, then
  the saved conversation closes, then the ledger, then the core. A command that
  has not ended, an unproven write and a result the ledger refused leave the
  quit unconfirmed. The two previews' own preparation is
  not waited for: it holds a file picker open and sends nothing;
- an installed update waits while a write of the run is unconfirmed or Go does
  not answer.

`apps/desktop/update/obligations.ts` still reads the files, never writing them,
for the tools that run without a core; its schema is
`src/apps/desktop/chatgpt/record.ts`.

## Prepared ChatGPT task

`app/services/task` holds the one task the owner is looking at, read-only or
attachment, and `desktop/task` serves it as `chat.task.*`. The rules are in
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
from the admission to the Send, and `desktop/read` serves them as
`chat.readonly.*`; `app/services/dispatch` sends a queued turn once
(`chat.conversation.dispatch`). [One-shot operations](oneshot.md) has the steps.
An attachment task has both:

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
  page the saved conversation is left as it is;
- `cancel` removes the copies and discards a record that was never sent, or
  leaves the record to the next start (`keepRecord`). It answers whether the
  copies are gone and, beside that, a discard that was refused or unproven: the
  desktop reports a clean-up as failed only where the removal is not confirmed,
  and after its ledger closed it still asks, leaving the record;
- `recover` removes what an earlier run left, once, before anything is taken in.

`infra/repos/staging` keeps the copies under
`<state>/attachment-staging/<operation id>/`, directories 0700 and files 0600:
one to four distinct plain files of this user with one name each, at most 10 MiB
a file and 20 MiB together. A copy that cannot be removed is reported, and no
further file is taken in until the next start. It supports macOS and Linux;
elsewhere nothing is staged. No failure names a file, and neither a prompt nor a
file name reaches a log or a code. The path the picker answered crosses the wire
once.

`apps/desktop/chat/prepared.ts` is the desktop's side. It shows the preview,
opens the picker and drives the page of an attachment task with the message Go
wrote. It asks `current` before the picker, counts the calls that write the
ledger with its own, keeps no preview and permits no click from the Quit claim on, and lets Quit
wait for every removal of copies (`attachment-staging`): first for the admitted
commands, which may still start one, then for the removals, so that a late
failure is in the drain receipt. The core is closed all the same. The saved
conversation is still asked at the same three points: after the picker, with the
submit and directly before the click.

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
nothing. The desktop adapter answers a busy state, event or result read as a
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

The existing Responses model server is a separate adapter awaiting its owned
post-K0 cutover:
message/commentary/answer and reasoning status items share FIFO with tool calls;
a tool-call response terminates a round, not its conversation. Continuation must
validate the complete issued call and canonical previous outputs. Semantic-source
sequence is contiguous, unlike the older Turn's merely increasing delta sequence.
Source observer failures, cancellation and inconsistent final answer are sticky.
The relay must drain the original upstream after downstream disconnect without
retrying it. UTF-16 prompt limits cannot be replaced by Go byte/rune lengths.

This slice does not implement Responses HTTP framing, semantic-source validation,
model authentication, tool continuation, SSE socket cancellation or journal restore.
The browser port proposal also needs explicit Computer-call/semantic-block payload
agreement with Desktop/Core; no generic invoke/eval route may fill that gap.

## Parity map

| Existing source/test family                                                                     | Go preparation evidence                                                                                          | Remaining cutover evidence                                                                                                  |
| ----------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `task/remote.ts`, `runtime/lifecycle.test.ts`                                                   | Five leases; sixth waits; same task cannot own two views; release needs settled lifecycle and exact delivery ACK | Real WebContentsView creation, navigation, document observation and close/drain                                             |
| `domain/operation`, `app/services/operation`, `chat-operation-ledger.test.ts`                   | Known result metadata survives undelivered observation; unknown is non-retryable and not reusable                | None: the Go ledger owns the format, private-file bounds, atomic writes and recovery                                        |
| `provider/chatgpt.test.ts`, `farol-model-streaming-transport.test.ts`, `chatgpt/output.test.ts` | Source behavior vectors documented above; no Responses parity claim                                              | FIFO semantic/tool rounds, exact continuations, final-output validation, body/framing/UTF-16 bounds and same-upstream drain |

The queue deliberately adds waiting where the current registry returns capacity.
The Go Turn also rejects previously used Computer call IDs, which the hunt model
in `tests/hunt/turn.ts` does not.
The synthetic lifecycle fixture declares provider outcomes; it performs no browser,
HTTP, native host or filesystem durability observation. It is not live acceptance.

## Source checks under the accepted root Go module

Use Core's root module and the installed toolchain; do not create a nested module:

```sh
GOTOOLCHAIN=local GOPROXY=off go test -race -cover ./modules/chat/...
GOTOOLCHAIN=local GOPROXY=off go vet ./modules/chat/...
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
still does not prove that Go owns production admission or the shipped model route.
