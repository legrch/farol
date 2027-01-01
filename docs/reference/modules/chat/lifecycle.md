# Ordinary Chat lifecycle owner

Status: integrated Go lifecycle, with qualification boundaries below.
The Go owner uses the existing `domain/turn.Queue`; there is no new delegated task
engine or browser implementation. The earlier admission projection now has an
actual handle producer. Source tests use the concrete per-owner Mutex and injected
journal, browser and result-retention fixtures. The
[controlled normal Desktop journey](../../../desktop-core.md#controlled-normal-desktop-chat)
at `56ed3941` proves an ordinary typed first message without Computer admission,
two React/Go turns, explicit result ACK and settlement, clean
Quit, same-build/profile restart and current-authorized reads of both answers.
That exact Dev witness uses a synthetic provider; later source changes are not
automatically covered. Production account/control/output qualification,
external Responses next-user-turn delivery and
installed acceptance remain open.

## Construct and capture one route

Trusted ordinary Chat composition supplies these dependencies:

| Input              | Required semantics                                                                           |
| ------------------ | -------------------------------------------------------------------------------------------- |
| `journal.Scope`    | Actual profile and fresh backend incarnation from boot, fixed for the owner's lifetime       |
| `Gate`             | Dedicated per-owner no-IO serialization, normally a new `sync.Mutex`                         |
| `Journal`          | Exclusive fresh empty claim; atomic durable CAS append; exact known receipt; bounded context |
| `Browser`          | Desktop's existing narrow capability port, required for Prepare/Send                         |
| `Results`          | Delivery owner's actual bounded retention, required with Browser and for Finish              |
| `ResultBytesLimit` | Positive accepted retention budget pinned by composition whenever Results is supplied        |

Admission-only assembly may omit Browser/Results. Supplying Browser requires
Results and its positive accepted byte budget before a journal can be claimed;
an effective Send therefore cannot lack terminal retention.

`New` calls `Journal.OpenFresh` once outside the gate. A nonempty/reused claim,
wrong scope/revision, error, nil reply or cancelled context yields no owner.
An uncertain claim cannot be repeated or rerouted through a new repository instance.
The journal adapter must enforce scope ownership across all its instances.
The native journal's `NewAfterRetirement` consumes the exact qualified successor
scope and original one-shot clean-retirement proof. Current-authorized history reads
can recover exact retained answers through that chain. They never reconstruct
live conversation handles, current admission or Send authority. See the
[durable result contract](infra/results/durable.md) for its storage and failure
boundaries; arbitrary crash or cross-build recovery is not implied.

The native journal and handoff writers take the shared
[Chat root lock](../../../startup-recovery.md#chat-root-lock) before they create a
claim, so neither shares a Chat root with a fresh session.

`app/capabilities/lifecycle.Capability` answers the ports
`capability.Conversations` and `capability.ReadTurns`. It opens conversations
with `Create` or `CreateAuthorized` and starts a successor with `Follow`.
`Admit` opens a bare read intent using the trusted owner/session/task/
TaskEpoch/participant/turn/operation identity and intent digest. These fields
must come from the real ordinary Chat request lifecycle, not be copied from an
incoming Computer body, provider status or an ambient latest-task lookup. The
profile/backend must match the captured scope. The actual queue admission and a
known exact journal append precede handle publication. Known duplicate admission
returns the same handle without another journal write; a changed epoch,
participant, digest or other identity conflicts. Closed routes cannot reopen.

Each admitted handle (`capability.ReadTurn`) has private owner/identity state and immutable `Binding()`. Only the
exact registered handle is current; a struct copy or another owner's handle is
refused. There is no public handle constructor or lookup by request IDs. Capture
this handle once via `app/capabilities/admission.New(handle)` and then
`inbound/peers/admission.New(service)` for Computer's peer adapter. Use that same
published guard throughout one qualified Computer operation and final disclosure.
This is membership evidence; Computer still owns permission and execution leases.

`apps/engine/modules/chat/app/capabilities/consent` holds the account-only final Send guard
for ordinary typed Chat. `apps/engine/modules/chat/app/capabilities/turn` names it
only through `apps/engine/modules/chat/app/ports/capability`: `ModelConsent.Capture` records
the account-scoped model before admission and `ConversationConsent.Bind` builds
the guard of one conversation. Trusted composition makes the one implementation
with `consent.New`; it keeps no conversation, grant or capture.

A captured model is opaque. `Bind` accepts only a capture made by the same
instance that binds it, and a nil capability binds nothing. To `Bind`, the absence
of a capture means no model recheck. The admission of an approved
account refuses that absence, and refuses a `Bind` that answers neither a guard
nor an error, both with `chat_account_authorization_invalid`. A follow-up turn
keeps the guard of its conversation. A start whose capture fails is refused with
`chat_start_model_capture_invalid` and admits nothing. The service is not
constructed without consent.

Composition supplies an existing private explicit account grant, the original
conversation binding and its selected account ID. The guard checks a fresh
observation from the actual dispatch, requires its approved principal to match
that selected account, then checks the original conversation or its exact current
successor under account -> Chat gates. Follow may change turn, operation and
generation while retaining the same profile, backend, owner, session, task, epoch
and participant. A replaced or revoked grant cannot be restored from a copied
receipt.

This guard grants no Computer access and creates no read intent, model engine or
registry. File-derived conversations retain their existing Computer/disclosure
guard. `CreateAuthorized` captures the function port before journal admission;
legacy unguarded admission cannot replay that binding. A late invalid callback or
context clears an earlier positive disclosure check under the owning gate.

An admitted conversation turn can fail to be queued. Its exact replay returns the
same handle with the creator's error until an explicit queueing publishes, and
`CHAT_LIFECYCLE_BUSY` only while the creator is still queueing it; a creator that
gave up because another write held the owner answers
`CHAT_LIFECYCLE_UNAVAILABLE`. An exact call that its twin overtook is a replay
too. Replay queues nothing. After a lost journal write the owner is fenced and a replay stays
unsettled.

A Follow that was admitted and never queued does not keep its conversation:
another Follow of the same predecessor takes its place, and the replaced turn can
no longer be queued. Its exact replay keeps the creator's error. A restart holds
no latest turn of its own and continues from the last completed predecessor.

`Retire` settles conversation turns that never entered the queue and pending
turns without a reservation. It writes `cancel` with `NOT_DISPATCHED` and
`acknowledge` in operation ID order. These turns have no view to release.
If another writer intervenes after a known cancellation, the same owner can
resume the missing acknowledgement on the next retirement pass.
`FreezeAdmissions` alone records nothing, and a turn whose creator is still
queueing it is left alone and keeps retirement `Unsettled`. A write that is not
confirmed leaves the owner unknown: no receipt, and no write is repeated.

The compound `chat.conversation.start` wire effect now resolves the existing Go
model policy, mints the private account approval and calls `Conversations.CreateAuthorized`.
`apps/engine/modules/chat/inbound/rpc/turn` serves it;
`apps/engine/modules/chat/app/capabilities/turn` owns the handle registry, the one Send
of each turn and its order, behind `ports/capability.Turns`;
`app/services/turn` is its door for the callers of the module, and the read-only
operation asks it for the Send through `ports/capability.Sender`.
`inbound/peers/conversation.Turns` retains a turn that was admitted there, in the
capability itself.
It returns the original handle and immutable selection before Prepare or Send.
The normal host's explicit inspect/confirm flow supplies the observed principal;
it grants no Computer access. Nothing in Farol withdraws that approval: it ends
with its conversation. The registry keeps every claimed operation ID for the
whole backend lifetime in a compact `fence` set with no eviction and no count
cap, so a late or lost result can never mint replacement work.
Unknown outcomes remain consumed. A malformed request, or a start whose policy
cannot be mapped, is refused before its operation ID is looked at: it reached
nothing, also where that ID was spent before. A client that re-sends an ID
after a Farol restart is not deduplicated; closing that needs a durable table.

`ReadConversationClient.startAuthorized` uses this effect and the existing
Prepare/Send/progress/frame-ACK/result-ACK/Follow path. It retains the original
attempt, including errors, and refuses changed input or crossing start paths.
The host must preserve one active PrepareNext consumer. The exact assembled
typed-start path passed at `56ed3941` with the controlled provider; production
account/profile qualification remains open.

| Case subset                            | Executable source evidence                                                                                                                                                                                                                                         | Layer and remaining witness                                                                               |
| -------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------- |
| M03 account recheck/withdrawal         | `TestChatStartFinalAccountMismatchPreventsOriginalAndSuccessorSend`, `TestChatAccountAuthorizationFinalDisclosureRequiresCurrentExplicitApproval` in `inbound/rpc/turn/start_test.go` and `app/capabilities/turn/capability_test.go` of `apps/engine/modules/chat` | Actual Go owners, injected journal/browser. Native/current provider account change remains separate.      |
| M07 early output and exact second turn | `TestChatStartResolvesApprovesAndFollowsOnlyAfterACKAndSettlement` in `apps/engine/modules/chat/inbound/rpc/turn/start_test.go`                                                                                                                                    | Actual Go resolver/approval/lifecycle; injected browser. Typed React/DOM witness is separate.             |
| M09 lost admission/replay              | `TestChatStartDuplicateOperationIncludingLostJournalOutcomeNeverCreatesSecondOwner` in `apps/engine/modules/chat/inbound/rpc/turn/start_test.go`; authorized-start cases in `apps/desktop/engine/bridge/chat/conversation.test.ts`                                 | Go injected publication and TS injected transport; neither proves provider uncertainty recovery.          |
| Explicit confirmation                  | `apps/desktop/chat/account/confirmation.test.ts` and `apps/desktop/chat/account/verification.test.ts`                                                                                                                                                              | Mechanical current-binding/principal comparison and retained attempts; no real browser account authority. |

The injected `TestChatAccountAuthorization*` tests in
`apps/engine/modules/chat/app/capabilities/turn/capability_test.go` map the M03 account-recheck subset to
actual private approval and final Send capabilities. They include requested
account mismatch, revocation/replacement/expiry, crossed lineage, exact Follow
after ACK/settlement, and an expired first-turn capability. The three-turn case
preserves supported TurnID reuse at a later generation. Read-intent promotion is
only the test's existing capability factory; no Computer read or ordinary typed
Create endpoint is exercised. Normal UI/account/profile and native Send evidence
remain higher-boundary requirements.

## Read-intent promotion

A read intent is a bare admission that a Computer preview reads through before
anything is sent. Its promotion takes two steps, because the consumer still has
checks of its own left after Chat has returned the turn:

1. `ReadTurn.Stage` captures the immutable input, selection and final Send
   check on the exact admitted handle. It writes nothing and the turn stays
   `Admitted`, outside the queue. An exact repeat returns the same staged
   conversation; changed input conflicts.
2. `StagedTurn.Confirm(ctx, live)` writes the one `promote-conversation` entry
   and, while that write is still pending, asks `live`. True publishes the
   promoted handle. False writes the ordinary `cancel` entry from the same pending
   candidate (`NOT_DISPATCHED`) and then publishes the handle as cancelled.
   Either way the writer is released only afterwards, so no preparation ever sees
   a refused turn. Repeating it after known writes does nothing. A lost write of
   either entry fences the owner and is never repeated.

A staged turn keeps its bare admission. `PrepareNext` serves other queued
turns in order. The staged turn refuses Send, `ReadTurn.Withdraw`, transitions and
delivery reads with `CHAT_TRANSITION` (`CHAT_LIFECYCLE_UNSETTLED` once the owner
is unknown). It blocks retirement and has no expiry. The journal holds only the
admission and a restart restores no queue.

The context of `StagedTurn.Confirm` bounds only the wait for the writer. Once a write
starts, neither entry receives the caller's deadline or cancellation; `live` is
what sees a gone caller. A crash between the two entries leaves a
`promote-conversation` without its `cancel`. Replay holds that turn as it holds
any queued, undispatched one, and no later owner restores the queue. The journal
format, entry kinds and replay checks are those of any promotion and cancel.

### Computer's check while the writer is held

Computer's read intent stages, registers the handle, checks its caller and
authority, then confirms. A failed check leaves the turn staged. `live` checks
both again and poisons the root before it answers false. Each failure is reported
as `read_intent_promotion_unconfirmed`.

The lock order is Computer, then Chat, and `live` takes the publication fence
while Chat's writer is held. That cannot deadlock. The Chat gate is free while
`live` runs, so a holder of the fence or of the effects gate can still enter Chat.
The writer is not a lock: nothing blocks on it. A caller that finds it taken gets
`CHAT_LIFECYCLE_BUSY`, an observation reply included, whose event the desktop
takes again. The promotion adapter repeats a Busy response while it holds
the effects gate and runs stage and confirm in sequence. So no holder
of a Computer lock waits for the writer. The writer is held for as long as the
fence check takes, and overtaking it fences Chat as with any pending write.

### Waiting for another write

Another conversation's write holds Chat's one writer. `ReadTurn.Stage` and
`StagedTurn.Confirm` then answer `CHAT_LIFECYCLE_BUSY` before any change.
Computer's peer adapter repeats exactly that answer every 10 ms until the
caller's context ends or two seconds pass, holding Computer's effects gate and no
Chat gate. Every other answer is final. The writer is held for a whole browser
Prepare or Send, not only for a journal write, so the wait can end first:

- At the stage nothing was captured. The promotion is refused with
  `CHAT_LIFECYCLE_BUSY`, the root is not poisoned and the preview can be promoted
  by a new operation. `app/services/read` answers exactly this with
  `CHATGPT_CONVERSATION_BUSY` and keeps the preview; the desktop forgets the
  attempt and lets the owner send the same preview again, which repeats every
  check. Each click carries its own `attemptId`, so a late copy of an earlier one
  gets that click's answer while the preview exists, is refused as not found
  afterwards, and never promotes. Every other clean refusal is answered with
  `CHATGPT_CONVERSATION_REFUSED` and keeps the preview too, and the desktop forgets
  that attempt as well; an unknown answer keeps it.
- At `Confirm` the outcome stays `read_intent_promotion_unconfirmed` with a
  poisoned root and a turn left staged. This is an accepted limit: there is no
  discard path.

The browser reply that ends such a Prepare or Send arrives on the desktop pipe,
so `chat.readonly.submit`, which promotes, runs off the pipe reader; the effects
gate still serializes it. `chat.readonly.approve` waits for that gate off the
reader too.

`chat.readonly.prepare` and `chat.readonly.discard` write Chat's journal and stay
on the reader, so no browser reply is read during that write. One that needs the
effects gate while a promotion waits still stops the reader until the wait ends.

`chat.readonly.submit` withdraws a preview that is over off the reader. That is safe because no observation can be resumed
then: the desktop admits no preview and no Send beside a running conversation.
`apps/desktop/settings/chatgpt.test.ts` holds it to that ("sends no readonly
preview made before a conversation" and "admits no second task over a conversation
started under the readonly picker").

## Candidate publication and failure windows

The owner keeps one committed queue and bounded handle registry. Every change
uses an independent `Queue.Clone`, including independent waiting storage and fixed
Computer-call tombstones. Uncommitted candidates never mutate published state.
The existing limits remain five slots, 256 pending requests, 1024 retained request
identities and 128 unique Computer calls per turn.

1. Under the gate, validate the exact handle and transition, capture the previous
   snapshot, derive the candidate and assign a monotonic fence. Mark the global
   transaction pending before releasing the gate. Every current guard is then
   unavailable, including guards for other turns sharing this journal/queue.
2. Perform bounded persistence or a required result-retention effect outside the
   gate. Journal writes include fixed scope, previous/next revisions, exact route,
   content-free transition metadata and any pending narrow browser effect.
3. Check the same pending object, route, fence, context and committed revision
   before and after IO. Only the exact known receipt publishes the candidate.
   A success after withdrawal/cancellation cannot restore positive membership.
4. Completion serializes with the entire current callback. A terminal write
   withdraws membership before retention or journal IO. A valid observation
   cancelled during the browser read returns `Cancelled` before applying the
   event. The cursor and another turn's pending write stay current.

The initial owner permits one transaction in flight, including its coordinated
browser effect. Other changes return classified `Busy` before IO. Pending or
unknown persistence is never known absence. Failed, nil, mismatched or cancelled
replies leave the owner unavailable. Counter exhaustion also withdraws positive
membership. There is no automatic retry, reset, cleanup or reconciliation API.
A future explicit reconciliation owner must resolve the retained journal/effect
before further work; creating another owner over the same scope is forbidden.

`WithCurrent` performs no IO at entry or inspection. It reads independent values
under the concrete gate, invoking its consumer synchronously exactly once on a
successful entry. Consumer errors are preserved. The published projection hides
pending/unknown state and known terminal membership. Unknown outcome stays
unavailable even after ACK; it cannot be converted into a reusable slot.

Lock order remains qualified Computer -> Computer `AccessRepository.WithSnapshot`
-> Chat current gate. No Chat-held path acquires Computer. Consumer callbacks must
be pure, non-reentrant and complete under the gate. Separate Computer updates
happen after Chat releases its gate. No root adapter or native lock-order
qualification is included in this range.

## Narrow Desktop lifecycle

`PrepareNext` selects the queue's next eligible turn internally; callers do not
select a route by ordinal. It commits the exact reservation and pending Prepare
intent before calling Desktop once with the same supplied absolute deadline.
The returned lease must match completely, and the actual view/document/conversation
must pass the domain binding rules. Ready publishes Pending; an exactly bound
OwnerRequired publishes AwaitingOwner. A second known settlement journal commit
precedes positive current membership. Sign-in-required, unavailable, malformed or
uncertain replies leave the reservation fenced; this checkpoint has no automatic
sign-in retry/disposal/reconciliation path.

`Send` captures the active exact domain binding and privately retained admission
digest. It commits Dispatch and a pending Send effect before passing transient
prompt input to Desktop once. Current membership stays withdrawn throughout IO
and the second settlement append. Submitted leaves Running without claiming
provider acceptance. Accept is a separate exactly bound transition. NotSent
retains a known Failed result before publication. A lost/error/nil/mismatched/
invalid/unknown response publishes sticky Unknown if its settlement can be
committed; otherwise the owner remains unresolved. Another Send is refused by
the existing domain intent fence in either case.

A page may report in the middle of an answer that it waits for the owner. The turn then
publishes AwaitingOwner, and a repeated report writes nothing. Accepted, a new part of
the answer, Completed, Refused and OutcomeUnknown say that the wait is over: the turn
returns to the phase it had and takes the event in one step and one journal entry.
Status, commentary and a repeated part move only the observation cursor. A wrong binding
or sequence leaves the turn waiting. A turn that waits since before its Send does not go
on by an event.

Today the page script reports no such wait after a Send: a visible sign-in control ends
the turn as refused with `PHYSICAL_BINDING_STALE`.

When the pipe to the desktop ends, no page answer can come, so every wait for the
page ends then and not at its deadline. What follows depends on whether a
`chat.browser.next` poll was given the command:

- **Given to a poll.** The page may have acted on it. A cut Prepare or VerifySend
  settles nothing: the intent stays pending, here and in the journal. A cut Send
  is committed as unknown. A cut Observe keeps what is known.
- **Withdrawn before a poll was given it.** The command had no effect. A Prepare
  ends its turn as `NOT_DISPATCHED`: one `cancel` takes the place of the pending
  `reserve` in the journal, and the terminal frame is published together with it.
  A VerifySend or a Send settles as the known failure `SEND_NOT_SENT`. An Observe
  read nothing, and the turn goes on.

A command whose deadline has passed before it is handed to the exchange also
counts as withdrawn. None of these is a fault of the owner by itself; a write that
is not confirmed still is. A begun page step
of a dispatch and a read observation outlive the cancellation of their request,
so that these writes happen before the process leaves; no further step begins for
a request that was cancelled, and the turn stays queued. The serve command takes
SIGPIPE, so a desktop that closed both ends of its pipe cannot end the process
before that.

Desktop must enforce its lease, backend/view/document generations, conversation,
byte/sequence bounds and the absolute deadline at its actual IO boundary. The
owner's pre-effect check cannot make unlocked native IO atomic with a concurrent
revocation. Once the recorded effect starts, concurrent revoke is conservatively
unknown; even a later successful reply cannot restore membership. Browser errors
and raw adapter diagnostics never become journal text. There is no eval, script,
URL, cookie or storage capability. No second Chromium/DOM engine is introduced.

`LiveConversation.Send`, `Observe` and `AcknowledgeResult` operate
on the original turn. The private `transition` of its handle takes one step: Enqueue,
Accept, AwaitOwner, Delta, Acknowledge, Settle or Release. It writes metadata
only when the step's answer names the handle's own turn. `Observe` validates one event
against the captured view and document generation. The handle can record
provider identity on first acceptance and uses `finish` for terminal events.

Historical journals can contain `resume`, `request-computer`, `resolve-computer`
and `settle-prepared`. Replay validates these entries. The general cancellation
helper `cancelOn` exists only in tests. Live cancellation belongs to specific
paths such as `ReadTurn.Withdraw`, a refused promotion, an undispatched Prepare
and retirement of a turn that never started.

## Result, delivery and slot reuse

The handle's `finish` derives terminal state under the gate, withdraws membership and
copies bounded result bytes into the retention port before committing metadata.
Known retention must match route, result and byte count. Unknown retention or its
late reply cannot publish result-ready or settled absence. Repeated completion cannot
repeat retention. Normal startup uses the bounded durable result store. The
journal retains exact publication metadata, not prompt/answer/raw error text;
Activity remains content-free. Retirement re-reads the retained bytes before
publishing its handoff. A stored file alone cannot establish a completed result,
delivery ACK, settled lifecycle or reusable worker.

`LiveConversation.AcknowledgeResult` records delivery of the exact result. A bound turn
also needs confirmed quiescence from `Observe`. Whichever arrives
last triggers release. A turn with an unknown outcome keeps its reservation.
After slot reuse the old binding cannot open the new document.

Result acknowledgement and frame acknowledgement remain different operations.
The lifecycle generates bounded Responses frames; the external HTTP adapter is
separate and does not yet establish the business ACK needed for an ordinary next
user turn. The pure stream tests remain source evidence, not selected-client or
live-provider acceptance.

## Text conversation capacity

The current prompt and joined answer limits are each 8192 UTF-8 bytes. A prompt
above that bound is refused before admission. A browser event's larger transport
limit does not widen the joined-answer limit. Retention, frame cardinality and
encoded frame/buffer sizes are additional independent bounds.

If an answer crosses its limit after a useful delta, observation returns
`CHAT_LIFECYCLE_UNSETTLED` and fences the owner. The already emitted text is not
promoted to a truncated completed result. Ordinary observation, Send, Follow,
ACK and replacement admission cannot resolve that fence or free the worker.
This conservative behavior also blocks other work under that lifecycle owner;
automatic cancellation or recovery after overflow is not implemented.

The M10 capacity subset is executable in
`app/capabilities/lifecycle/conversation_test.go`, the first one in
`create_test.go`:

- `TestConversationPromptByteBoundaries` checks 8191/8192/8193-byte ASCII,
  Cyrillic, emoji and escaped-control inputs before actual fixture Send.
- `TestConversationOutputByteBoundaries` first delivers a useful delta, then
  exposes the remaining generated text. It checks exact retained bytes at the
  accepted limits and no completed publication, ACK, Follow or new Send after
  overflow.
- `TestConversationEscapedFrameByteBudget` separates raw answer bytes from
  encoded delivery capacity and checks the same conservative refusal path.

These are pure lifecycle tests with injected browser/journal/retention ports.
The adapter call counter is not a physical provider acceptance ledger. Composer
encoding, actual transport backpressure and packaged/live-provider limits remain
separate higher-boundary witnesses; this is not complete M10 acceptance.

## Stored copies after preserving startup

A normal current Go owner exposes `chat.retired.list` and `chat.retired.read`
for explicit reads of its profile's `chat-retired-<UUID>` result namespaces.
These methods reuse the existing archive application service, current history
read authority, canonical result parser and read-only result claim. They never
open the active Chat writer's result namespace. The
typed adapter `apps/engine/modules/chat/inbound/rpc/archive` maps both reads and their closed
outcomes; `boot` only serves it when the runtime composed the archive.

Retired entries retain `stored_unconfirmed` provenance. Their opaque keys bind
the fixed retired namespace and original result key; the original record digest
still pins content. Even a recorded `completed` outcome grants no HistoryOrigin,
old terminal observation, delivery ACK, continuation or replay. The normal UI
shows these copies separately from confirmed saved answers, as plain text with
an explicit unconfirmed label and no Send, Resume or Acknowledge controls.

Queries stream directories and records with 32-entry pages and an original
five-second context bound, rather than imposing an additional history count
ceiling or eagerly scanning at startup. Selected records and the physical
profile are rechecked before returning. Busy, unsafe, unreadable, changed or
incompatible old namespaces withhold the query; they do not become an empty
history or gate independent app startup. Unresolved records remain visible as
unresolved metadata. Device, inode, owner and claim equality remain mandatory;
observation does not rebind historical device IDs after a host or volume change.

The desktop binds every request and response to the same current host, profile,
backend and renderer history epoch. A replacement, runtime gap or unavailable
response pauses that reader without retry. Constructors perform no archive IO.
Native filesystem/Go composition, renderer tests and assembled hidden Electron
crash/reopen journeys provide distinct evidence; source implementation alone is
not an installed-profile migration or live-provider acceptance result.

## Closed profile evidence

A pending file at `farol-state/go-core.empty-recovery.pending` still blocks
startup. The archived bytes under `go-core/chat-retired-<operation-id>/`
and the replacement Chat's lifecycle, results and handoff files remain
evidence. An unknown outcome grants no authority to retry the operation.

## Terminal record and host confirmation

A successful write of the acknowledgement into a pipe does not show that the
host read it. The Terminated handoff step is therefore completed only after the
host confirms the reply. `record-native-terminal` runs one exchange under one
2 s deadline:

1. `--receipt-fd=3` is mandatory. A missing or other value exits 2 before the
   profile is opened, and so does a descriptor 3 that was not inherited as a
   pipe or socket. The command claims it before it opens anything else.
2. `infra/repos/handoff.Prepare` durably writes and verifies only the step's
   `.attempt` and keeps its original descriptor open under the claim.
3. The command writes the canonical acknowledgement line, closes standard
   output and reads descriptor 3 to its end. Only exactly the same bytes, ended
   before the deadline, confirm.
4. `Finalize` re-verifies the name, identity, metadata and bytes of the attempt
   against the held descriptor, scans the prefix with the publication checks and
   writes the `.commit`. Any other answer abandons the step, which writes the
   `chat-handoff.unknown` fence.

The journal scan reads every name of the Chat directory; the number of unrelated
names has no limit. Builds before this change refused a directory of 2,176 or
more names and could write the `chat-handoff.unknown` fence for that reason
alone. The fence does not record its cause, so an existing one stays: only a
store that is not fenced yet benefits.

The host (`apps/desktop/engine/bridge/chat/recorder.ts`) adds a fourth stdio pipe.
When the child's standard output ends, it requires exactly one LF-terminated
strict UTF-8 line carrying the expected acknowledgement. Only for such a line
from a child that has neither failed nor been killed does it write the received
bytes back, once; otherwise it ends the stream empty. It resolves only after a
clean close with exit 0.

An attempt without its commit is `CHAT_HANDOFF_STORE_UNKNOWN` to every reader,
including builds that predate this exchange, so a killed recorder, a failed
reply and a failed fence marker all leave the step unconsumable and never
retryable. Every other stage is still written as one attempt and commit pair,
and `Publish` refuses the Terminated stage. The openers report UNKNOWN, not REFUSED, when the fence or a
step with only one of its files exists and the claim is missing or unusable. Under a claim that
another owner holds only the fence is evidence, because that owner may be
between the two files of a publication; otherwise a held claim is REFUSED.

Limits of the proof:

- A commit can stay visible after a failed final directory sync. The caller is
  told UNKNOWN and never retries. A complete matching pair proves only that the
  host had confirmed the reply.
- A Terminated pair written by a build that predates the exchange stays
  consumable: during the update that installs it, the retiring old build records
  its own terminal.
- The host and the Go binary of one app ship together. A mixed pair refuses
  before any handoff effect: an old binary rejects the unknown flag, and a new
  binary requires it.

## Checks and integration handoff

Targeted race tests cover the actual owner and real Mutex gate: journal publication
before lost reply, current withdrawal before IO, whole-callback serialization,
completion/cancel during pending journal/browser/retention effects, wrong receipts,
late replies, no repeat Send, exact immutable handles, five-slot waiting/reuse,
Computer call history, counter/retention bounds and metadata privacy.

These fixtures do not themselves qualify durable storage, Desktop binding at
actual IO, Computer's final native disclosure or provider calls. The linked
Desktop evidence records the separate normal-startup and restart witnesses.
Aggregate checks and applicable independent review remain candidate gates.
Installation, live-provider qualification and full cutover acceptance remain
separate from a source checkpoint.
