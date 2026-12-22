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
| `Gate`             | Dedicated per-owner no-IO serialization, normally `infra/gate.New()`                         |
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

The ordinary request owner calls `Admit` using its trusted admitted owner/session/
task/TaskEpoch/participant/turn/operation identity and intent digest. These fields
must come from the real ordinary Chat request lifecycle, not be copied from an
incoming Computer body, provider status or an ambient latest-task lookup. The
profile/backend must match the captured scope. The actual queue admission and a
known exact journal append precede handle publication. Known duplicate admission
returns the same handle without another journal write; a changed epoch,
participant, digest or other identity conflicts. Closed routes cannot reopen.

Each `Handle` has private owner/identity state and immutable `Binding()`. Only the
exact registered handle is current; a struct copy or another owner's handle is
refused. There is no public handle constructor or lookup by request IDs. Capture
this handle once via `app/services/admission.New(handle)` and then
`contracts/admission.New(service)` for Computer's peer adapter. Use that same
published guard throughout one qualified Computer operation and final disclosure.
This is membership evidence; Computer still owns permission and execution leases.

`modules/chat/app/capabilities/consent` holds the account-only final Send guard
for ordinary typed Chat. The start scenario and the conversation adapter name it
only through `modules/chat/app/ports/capability`: `ModelConsent.Capture` records
the account-scoped model before admission and `ConversationConsent.Bind` builds
the guard of one conversation. Trusted composition makes the one implementation
with `consent.New`; it keeps no conversation, grant or capture.

A captured model is opaque. `Bind` accepts only a capture made by the same
instance that binds it, and a nil capability binds nothing. To `Bind`, the absence
of a capture means no model recheck. The adapter's admission of an approved
account refuses that absence, and refuses a `Bind` that answers neither a guard
nor an error, both with `chat_account_authorization_invalid`. A follow-up turn
keeps the guard of its conversation. A start composed without consent fails at the
capture with `chat_model_capture_invalid`, which the desktop reports as
`chat_start_model_capture_invalid`, and admits nothing. The adapter is not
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

Nothing will start a conversation turn whose creator was refused the queueing,
replaced or not, so `Retire` records it as cancelled with `NOT_DISPATCHED` before
it checks the registry: a `cancel` and an `acknowledge` entry, one durable write
each in operation ID order, and no release, since the turn never had a view.
`FreezeAdmissions` alone records nothing, and a turn whose creator is still
queueing it is left alone and keeps retirement `Unsettled`. A write that is not
confirmed leaves the owner unknown: no receipt, and no write is repeated.

The compound `chat.conversation.start` wire effect now resolves the existing Go
model policy, mints the private account approval and calls `CreateAuthorized`.
`modules/chat/desktop/turn` serves it and owns the handle registry;
`modules/chat/app/services/start` owns its order.
It returns the original handle and immutable selection before Prepare or Send.
The normal host's explicit inspect/confirm flow supplies the observed principal;
it grants no Computer access. `chat.conversation.account.revoke` uses the same
retained account service across all successor handles. Each admitted account
owner has exactly one revoke attempt, kept as a marker rather than a ledger
slot. Once that marker is set, the in-memory withdrawal completes even if the
caller leaves; such a caller still gets the unconfirmed answer. Chat ingress
keeps every claimed operation ID for the whole backend lifetime in a compact
`fence` set with no eviction and no count cap, so a late or lost result can
never mint replacement work and withdrawal never depends on spare capacity.
Unknown outcomes remain consumed. A client that re-sends an ID
after a Farol restart is not deduplicated; closing that needs a durable table.

`ReadConversationClient.startAuthorized` uses this effect and the existing
Prepare/Send/progress/frame-ACK/result-ACK/Follow path. It retains the original
attempt, including errors, and refuses changed input or crossing start paths.
The host must preserve one active PrepareNext consumer. The exact assembled
typed-start path passed at `56ed3941` with the controlled provider; production
account/profile qualification remains open.

| Case subset                            | Executable source evidence                                                                                                                                                                                                                   | Layer and remaining witness                                                                               |
| -------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| M03 account recheck/withdrawal         | `TestChatStartFinalAccountMismatchPreventsOriginalAndSuccessorSend`, `TestChatStartRevokeAnyHandleHasNoBrowserIOAndPreventsSend`, `TestChatStartOutlivesFormerLifetimeAdmissionBudget` in `modules/chat/desktop/turn/{start,revoke}_test.go` | Actual Go owners, injected journal/browser. Native/current provider account change remains separate.      |
| M07 early output and exact second turn | `TestChatStartResolvesApprovesAndFollowsOnlyAfterACKAndSettlement` in `modules/chat/desktop/turn/start_test.go`                                                                                                                              | Actual Go resolver/approval/lifecycle; injected browser. Typed React/DOM witness is separate.             |
| M09 lost admission/replay              | `TestChatStartDuplicateOperationIncludingLostJournalOutcomeNeverCreatesSecondOwner` in `modules/chat/desktop/turn/start_test.go`; authorized-start cases in `apps/desktop/bridge/conversation.test.ts`                                       | Go injected publication and TS injected transport; neither proves provider uncertainty recovery.          |
| Explicit confirmation                  | `apps/desktop/chat/confirmation.test.ts` and `apps/desktop/chat/verification.test.ts`                                                                                                                                                        | Mechanical current-binding/principal comparison and retained attempts; no real browser account authority. |

The assembled M07 and known-command-repeat M09 subsets use
`go-core-startup.e2e.mjs --chat-two-turn --chat-typed --chat-history-reopen --run-native`
with exact source/build pins. At `56ed3941`, actual React first Send and Follow
produced exactly two accepted fixture Sends; explicit ACK and Go settlement/release
preceded Follow. Original inspect/start replay and changed-prompt refusal left
the provider ledger, journal, configuration and current UI unchanged. Independent
Computer observations found no grants or participants. This does not establish
provider-unknown recovery or every transient native operation; those retain their
separate lower-layer and live qualification requirements.

The injected `TestChatAccountAuthorization*` tests in
`modules/chat/desktop/turn/consent_test.go` map the M03 account-recheck subset to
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

1. `StageConversation` captures the immutable input, selection and final Send
   check on the exact admitted handle. It writes nothing and the turn stays
   `Admitted`, outside the queue. An exact repeat returns the same staged
   conversation; changed input conflicts.
2. `Conversation.Confirm(ctx, live)` writes the one `promote-conversation` entry
   and, while that write is still pending, asks `live`. True publishes the
   promoted handle. False writes the ordinary `cancel` entry from the same pending
   candidate (`NOT_DISPATCHED`) and then publishes the handle as cancelled.
   Either way the writer is released only afterwards, so no preparation ever sees
   a refused turn. Repeating it after known writes does nothing. A lost write of
   either entry fences the owner and is never repeated.

A staged turn cannot be reserved, so `PrepareNext` serves the other queued turns
in their order. It refuses Send, Cancel, withdrawal, every other transition and
delivery reads with `CHAT_TRANSITION` (`CHAT_LIFECYCLE_UNSETTLED` once the owner
is unknown), keeps its admission, so nothing is admitted in its place, and keeps
retirement `Unsettled`. It has no expiry and never becomes refused or cancelled
by itself. It is not durable: the journal holds only the admission, and a restart
restores no queue. `PromoteConversation`, for a consumer without checks of its
own, does both steps under one hold of the Chat gate.

The context of `Confirm` bounds only the wait for the writer. Once a write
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
`CHAT_LIFECYCLE_BUSY`, or, for `Cancel`, `Finish` and an observation reply,
fences the owner. The only code that repeats on Busy is this promotion, which
holds the effects gate and runs its stage and confirm in sequence. So no holder
of a Computer lock waits for the writer. The writer is held for as long as the
fence check takes, and overtaking it fences Chat as with any pending write.

### Waiting for another write

Another conversation's write holds Chat's one writer. `StageConversation` and
`Confirm` then answer `CHAT_LIFECYCLE_BUSY` before writing or changing anything.
Computer's peer adapter repeats exactly that answer every 10 ms until the
caller's context ends or two seconds pass, holding Computer's effects gate and no
Chat gate. Every other answer is final. The writer is held for a whole browser
Prepare or Send, not only for a journal write, so the wait can end first:

- At the stage nothing was captured. The promotion is refused with
  `CHAT_LIFECYCLE_BUSY`, the root is not poisoned and the preview can be promoted
  by a new operation. The desktop acts on exactly this answer to
  `chat.readintent.promote`: it answers `CHATGPT_CONVERSATION_BUSY`, forgets the
  attempt and lets the owner send the same preview again, which repeats every
  desktop check. Each click carries its own `attemptId`, so a late copy of an
  earlier one gets that click's answer while the preview exists, is refused as not
  found afterwards, and never promotes. Any other answer,
  including this code from another method or step, keeps the original attempt.
- At `Confirm` the outcome stays `read_intent_promotion_unconfirmed` with a
  poisoned root and a turn left staged. This is an accepted limit: there is no
  discard path.

The browser reply that ends such a Prepare or Send arrives on the desktop pipe,
so `chat.readintent.promote` runs off the pipe reader; the effects gate still
serializes it. `chat.readintent.resolve` and the account `approve` and `revoke`
wait for that gate off the reader too. The gate runs overlapping calls one at a
time, in no promised order; each needs the receipt or approval ID of an answered
call. A withdrawn preview refuses approval and resolution, while an owned approval
can still be revoked.

`chat.turn` and `chat.readintent.withdraw` write Chat's journal off the reader as
well, so a browser reply is read during that write, or during their wait for the
effects gate. No reply fences Chat by meeting it: an observation of the reply
answers Busy and takes the event again, and a Prepare or Send holds the journal
until its reply is settled, so neither write can begin in between. Other requests
read then meet a held journal, as against any write off the reader: a
`chat.conversation.cancel` overtakes it and fences Chat.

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
4. Completion and Cancel serialize with the entire current callback. An accepted
   idle completion/cancel withdraws membership before retention/journal IO. If a
   closure overtakes an in-flight transaction, it immediately closes that route
   and poisons the owner's unresolved transaction. It starts no parallel write or
   compensating browser call. The late reply cannot publish its candidate.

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

Desktop must enforce its lease, backend/view/document generations, conversation,
byte/sequence bounds and the absolute deadline at its actual IO boundary. The
owner's pre-effect check cannot make unlocked native IO atomic with a concurrent
revocation. Once the recorded effect starts, concurrent revoke is conservatively
unknown; even a later successful reply cannot restore membership. Browser errors
and raw adapter diagnostics never become journal text. There is no eval, script,
URL, cookie or storage capability. No second Chromium/DOM engine is introduced.

`Apply` accepts a closed content-free transition set: Enqueue, Accept, AwaitOwner,
Resume, Delta, Request/ResolveComputer, Acknowledge, Settle/SettlePrepared and
Release. Irrelevant fields and crossed identities are refused before persistence.
It records metadata only and executes no Computer operation or browser call.
`Conversation.Observe` validates one bounded semantic event and maps it to those
transitions. Cancel/Dispose use the existing browser port and exact reservation.
Every incoming event must bind the captured view/document generation; body
correlation cannot select another live handle. Source and controlled-port checks
do not qualify all native cancellation and disposal outcomes.

## Result, delivery and slot reuse

`Finish` derives terminal state under the gate, withdraws membership, copies only
bounded result bytes into the accepted retention port, then commits metadata.
Known retention must match route, result and byte count. Unknown retention or its
late reply cannot publish result-ready or settled absence. Repeated Finish cannot
repeat retention. Normal startup uses the bounded durable result store. The
journal retains exact publication metadata, not prompt/answer/raw error text;
Activity remains content-free. Retirement re-reads the retained bytes before
publishing its handoff. A stored file alone cannot establish a completed result,
delivery ACK, settled lifecycle or reusable worker.

Cancellation before Send retains the original known-cancel policy, including
separate positive cleanup for a reserved surface. Cancellation after Send stays
Unknown. Client ACK and positive exact lifecycle settlement are separate; both
are required for Release. Historical identity/binding remains unchanged after
slot reuse, and the old route cannot open the new document.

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
`app/services/lifecycle/conversation_test.go`:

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
open the active Chat writer's result namespace. The recovery-only
`chat.archive.list/read` methods remain absent from the normal owner. The
desktop adapter `modules/chat/desktop/archive` maps both reads and their closed
outcomes; `boot` only registers it when the runtime composed the archive.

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

## Preserved nonempty recovery selection

`app/capabilities/archive.Policy.Select` compares an independently preselected scope, physical roots and digests with bounded canonical observation metadata for nonempty original Chat. It selects `chat-retired-<OperationID>` and copies only the observed unresolved-results flag. A namespace with zero writes, turns, plans and results qualifies only when results remain unresolved; recorded retirement alone does not qualify. The original empty-recovery and interrupted policies retain their existing predicates.

The original host and child lifetimes may be unobserved. New build, host-lifetime and child-launch IDs identify only future initiating maintenance. Recorded retirement and unresolved results are historical metadata that settle nothing. An initial handoff has zero steps and a zero digest; a nonempty handoff requires a nonzero digest. The existing canonical handoff scanner remains responsible for chain validation. Caller-supplied physical identities and digest equality do not independently prove native identity or custody.

A selected plan is neither recovery, current admission nor successor authority. It manufactures no retirement, ACK, terminal or effect success. Retained locks, complete canonical scans, exact native maintenance and process exclusion, whole-profile custody, and a new real owner's ACK and terminal remain enclosing prerequisites. Deterministic pure tests cover only metadata selection and refusal; native maintenance, archival, assembled restart and live qualification remain separate Lead-owned work.

## Closed nonempty profile composition

The `app/services/preservation` service joins the existing Computer access lock, handoff, lifecycle, results and mutation claims in that order under one captured original absolute deadline. It validates canonical nonempty Chat and exact independently selected completed owner-settings records, or the separately checked empty mutation namespace. Task stays exactly empty. The full parent namespace admits only those three module roots, an optional physically retained `profile.json`, and at most eight pre-existing `chat-retired-<UUID>` archives. Unknown parent or module entries refuse. Prior archives are bounded opaque historical custody, with no effect or current-authority interpretation; every original byte and descendant physical version is rechecked. The existing archive inventory limit remains 2,052 entries, 1 MiB per file and 4 MiB total per archive. Exceeding a bound refuses without deleting or pruning history.

Separately admitted closed maintenance can preserve the original Chat by one exclusive sibling rename under the permanent pending intent, then create and actually retire a fresh empty maintenance generation. The original nonempty or unresolved history receives no manufactured retirement, ACK, terminal or replay permission. One real initiating host must acknowledge the fresh publication, observe its actual child and terminal recorder, and complete the existing marker handoff before normal startup. Lost or late ACK and every effect uncertainty retain the pending fence and original archive; a normal writer remains refused. Original profile metadata and previous archives remain physically unchanged. An unchanged directory/file snapshot is an observation under cooperating locks, not atomic confinement against hostile same-user mutation.

The explicit `-preserved-profile-native` lane retains every disposable fixture. Actual Go/File edit/read/ACK, Chat lifecycle/results and filesystem claims run with controlled browser, Settings/consent and initiating-ACK doubles. Tests cover all claim locks, full namespace/physical custody, final changes, fixed deadline including lagging timers, original UNKNOWN preservation, prior archives, and a withheld normal writer after lost/late ACK. These are Go/filesystem witnesses; automatic desktop selection, Electron child/terminal custody, same-profile writable restart, provider behavior and installed acceptance remain separate unqualified work.

The `command/recovery` adapter serves the three Dev-only commands below over
that service; the native inventory, archive and namespace effects are
`infra/native/recovery` adapters, and boot only composes them.

The Dev-only `observe-preserved-profile` command returns a canonical selection
after the same composite's final rechecks and claim closes. Its request must
leave all three Chat digests zero; only the private read-only entry discovers
them. The preparation entry always requires independently selected exact
digests and rechecks the repositories again. Before its first storage effect,
the preparation command also compares every selected mutation Binding with its
complete Go wire encoding. Only the four existing optional Identity zero fields
may be omitted. Missing, empty or partially materialized Connector objects and
other omitted Binding fields are invalid input; read-only inspection can still
observe their equivalent typed values without authorizing preparation. This
refusal happens before the permanent pending intent or archive rename. The host
retains its strict post-write intent comparison and actual ACK/terminal gates. The inspection reply explicitly
sets `recoveryAuthorized: false`; metadata is not a historical ACK, process
receipt or permission to prepare. Both commands retain an original five-second
absolute budget fixed before parsing or IO, bounded strict frames and actual
pipe deadlines. A host must additionally observe the original successful child
close; receiving a complete-looking frame alone does not confirm the operation.
Disposable native observation tests retain profile/workspace hashes and physical
metadata, including blocked Unix-pipe reads and writes. They qualify no Electron
host, promotion/connector exclusion, terminal recorder or writable restart.

The separate Dev-only `discover-preserved-profile` entry accepts an empty
current backend generation and zero values for all three Chat digests. It uses
the existing canonical lifecycle inspector to capture the current scope,
rechecks the selected physical roots and closes that diagnostic qualifier before
the complete preserved observation reacquires its original claims. One captured
absolute deadline spans both phases. Profile/physical root identities, access
digest, the complete selected owner-mutation set and future maintenance
identities remain independently supplied and verified. The known-scope
observation and preparation entries retain their existing requirements.

The explicitly selected previous-session composition retains its guarded
preserving-maintenance path before a read-only or successor child. Ordinary
compiled-Go startup selects the separate current-claim path described in
[Startup recovery](../../../startup-recovery.md#independent-fresh-admission); it
does not call this previous-session composition or Consume. It borrows the
original admission handle and full verifier; the enclosing Electron owner
retains release and proves current singleton ownership and absence of admitted
current runtime work. The collector selects an existing profile, physical roots,
raw access digest, every owner mutation binding/full-byte digest and the original
run/config/optional Quit snapshots. It neither filters uncertain phases nor
derives the old generation. A changed namespace or pinned object refuses the
snapshot. Canonical Go discovery and the later separately fenced observation
and preparation still own journal qualification and maintenance policy.

The existing legacy Desktop record reader is shared as typed
`apps/desktop/update/obligations.ts`; its CLI import remains a
compatibility entry. Both consumers use the same original writer schemas,
decode limits, two-read comparison and pending-work policy. Native Go journal
policy is unchanged. The startup handoff retains the original full verifier
after archive-pin verification, immediately before the final pending-intent
rename. A late installed-replacement or current-host failure preserves that
pending fence. The caller may then offer the existing saved Settings/read-only
composition without retrying maintenance. Successful preparation permits a new
cold generation while retaining the predecessor's ACK/terminal as unobserved;
it never writes a successful predecessor Quit.

Go readonly preparation owns its Go admission without creating a duplicate legacy
Desktop journal entry. Legacy preparation and cancellation still use the original
legacy owner. For an older duplicate, startup may select only a fully parsed
`prepared` / `readonly` record with `result: null`. The original private root,
file identity, bytes and phase remain pinned under the original startup admission.
After canonical preserving maintenance and connector reconciliation, the host
moves that exact file into the existing retired Chat archive as
`legacy-chatgpt-prepared.json`, under the unchanged recovery pending intent.
Archive custody and the final owner/intent checks precede cold-start eligibility.
The maintenance receipt records only `selectedLegacyPreparation` with disposition
`selected_for_retirement`, including when a later connector reconciliation or move
refuses. It makes no completed-relocation claim before the move. Physical archive
custody and the final pending-intent transition establish retirement separately.
The corresponding Go outcome remains `unobserved`; this relocation supplies no
legacy dispatch, Go ACK or successful predecessor terminal. Malformed records, attachments, `dispatch_intent`, retained
results and every other pending obligation retain their existing refusal.
Legacy record opens use nonblocking file descriptors so an unsafe FIFO is refused
without waiting for another process. Disposable filesystem tests preserve these
fixtures and qualify neither a live provider nor installed recovery.

The initial application wiring retains the existing Dev-only Go command scope.
Real disposable selection/final-file/lease tests and controlled composition
checks do not qualify Electron recovery, retained-history availability after a
writable restart, installed command scope, production use or beta acceptance.
Those remain separate native integration gates.

Discovery returns the same metadata-only inspection envelope with
`recoveryAuthorized: false`. Its host adapter permits only the observed current
generation and canonical digests to change; profile, physical roots and future
identities remain exact. It requires the original request write, one bounded
strict reply and the same child's successful normal close. Forced or missing
close, crossed scope, extra data and deadline loss remain unconfirmed, without a
replacement call. Native library tests retain nonempty results, UNKNOWN,
completed File records and physical custody, including refusal under held
claims and visitor failure. These library and CPU adapter checks do not establish
actual CLI-child execution, current Electron host exclusion or automatic startup
recovery. Those remain separate native selection gates.

`TestNativePreservedProfileDiscoveryWithBuiltCore` is a separate opt-in gate
requiring a clean source-matched attested build and both `-ingress-native` and
`-preserved-profile-native`. It observes actual CLI children through the host
adapter on fresh retained profiles with empty and completed-File mutation sets,
checks canonical scope/digests and byte/physical custody, and requalifies built
resources afterward. A compiled test binary or unflagged skip is not this gate.
Browser and Settings remain controlled fixtures; no current Electron host
exclusion, preparation or automatic writable recovery is selected by this test.

The separate closed Dev host composes observation, preparation and the existing
terminal/marker completion under the same promotion and Computer drain leases.
`tooling/recover-empty-chat.mjs --preserve-nonempty` retains the existing exact
source/build/profile and selected run/config checks. A selected historical Quit
remains pinned by exact bytes and digest; an omitted Quit selection instead
requires repeated confirmed absence of `last-quit.json`. It preserves old ACK
and terminal facts as unobserved, pins the original archive across relocation,
and moves the original marker/intent only after the new child's completion.
The absent-Quit branch first observes the canonical Go selection, then uses the
existing native MCP stop and schema-2 crash reconciliation before preparation
can archive Chat. Exact retained run/config digests identify the failed run;
the original promotion and Computer exclusions and repeated canonical host
proofs remain prerequisites. The existing closed-Computer durable-work guard
must also admit the connector-owned mutation and delegation journals. The separate Go snapshot
does not inspect those namespaces. Every host proof repeats that read-only guard
under the original exclusions, including inside native MCP reconciliation.
Inactive markers retain their bytes and physical
identity in the selected MCP journal archive, with historical stop explicitly
unconfirmed. Unsafe markers, retained shell groups and unavailable lifetime
claims refuse before Chat preparation. Only the current maintenance lifetime
confirms its own stop. This branch never invents a failed-Quit digest; repeated
native zero-wait idle checks accompany the existing proofs.
Its completion records `originalQuitScope: "absent"`, with no retained Quit or
upgrade of historical ACK/terminal facts. CPU port tests cover ordering,
appearing Quit receipts and failed proofs. The explicit
`TestNativePreservedProfileHostWithBuiltCore` gate requires an attested clean
build and both `-ingress-native` and `-preserved-profile-native`; compilation or
an unflagged skip is not native acceptance. It includes both historical Quit
scopes, absent-Quit cold File/Chat with and without inactive MCP markers, exact
schema-2 journal custody, and refusal of unsafe or leased MCP instances and
prepared/outcome-unknown connector mutations. Refusal cases preserve private
bytes and physical custody. Browser, Settings and original desktop history stay
controlled fixtures. Normal UI access to
retired history, automatic startup selection and actual Electron writable
recovery remain separate acceptance work.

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

The host (`apps/desktop/bridge/recorder.ts`) adds a fourth stdio pipe.
When the child's standard output ends, it requires exactly one LF-terminated
strict UTF-8 line carrying the expected acknowledgement. Only for such a line
from a child that has neither failed nor been killed does it write the received
bytes back, once; otherwise it ends the stream empty. It resolves only after a
clean close with exit 0.

An attempt without its commit is `CHAT_HANDOFF_STORE_UNKNOWN` to every reader,
including builds that predate this exchange, so a killed recorder, a failed
reply and a failed fence marker all leave the step unconsumable and never
retryable. Every other stage is still written as one attempt and commit pair,
and `Publish` refuses the Terminated stage. Openers and inspection leases report UNKNOWN, not REFUSED, when the fence or a
step with only one of its files exists and the claim is missing or unusable. A
retained lease applies the same rule at every recheck. Under a claim that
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
  binary requires it. `tooling/complete-known-empty-chat.mjs` pins one older
  backend, so it can no longer complete the single incident it was written for.

## Checks and integration handoff

`infra/repos/lifecycle.AcquirePreservationInspection` retains the original existing read-only claim over a complete canonical snapshot, including nonempty writes, plans, recorded retirement and UNKNOWN history. Its copied `Inspection` contains metadata only. The original caller's absolute deadline is captured once before IO and remains effective even if context timer delivery lags. Every final `Verify` re-decodes the snapshot and checks the original named physical file, claim, scope and digest; failure poisons that lease, while `Close` releases only its descriptors. This separate observation path neither relaxes empty-only inspection nor constructs a lifecycle writer, clean retirement, successor, live handle or replay authority. Whole-profile preservation, original process/Computer settlement and fresh-owner admission remain separate enclosing work. The explicit `-chat-preservation-native` fixture lane checks actual disposable files, flock, byte/metadata preservation, substitution, relocation, cancellation and deadline expiry with synthetic canonical records; it does not prove an assembled writable restart.

`infra/repos/handoff.AcquirePreservationInspection` separately retains the existing handoff claim over an initial empty namespace or a full canonical chain containing nonempty recorded retirements. The same canonical transition, replay and cross-build rules run through the existing no-write/no-poison scanner facade. Original empty-only callers retain their original scanner and predicates. Observation copies scalar/stage metadata without retirement receipts or live origin/terminal capabilities; a chain with no records carries no persisted scope binding, so composition must independently bind lifecycle and roots. Each canonical head must otherwise name the selected current scope through its original publication or consumed successor. The original fixed deadline and physical identity/digest rechecks govern the whole retained lease. Corrupt or staged handoff namespaces remain refused and incomplete or UNKNOWN-fenced ones are UNKNOWN, all without repair. This observation is not original host/child closure, whole-profile preservation or admission. Pure chain tests and the explicit disposable native lane cover all stored stages, complete ancestor validation, cross-build/replay refusal, lock retention, substitution, relocation and expiry; recorded synthetic ACK/terminal values are not actual process receipts.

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
