# Selected Codex App Server client

This package implements the Task-owned Go `client.Provider` producer. It attaches
to the explicitly selected existing Codex App Server through the selected CLI's
`app-server proxy --sock` pipes. That client never launches a server, discovers a
socket, reads authentication, or reconnects a lost client. Only `Daemon`, below,
asks Codex to start its own shared server.

Trusted boot supplies an immutable selection, qualified executable/schema
digests, saved project and physical writer identities, execution policy, resolved
model/effort, grant lifetime, and a mandatory current-grant recheck. `New` is inert.
`Options.RecheckDispatch` is immutable, mutation-only trusted Root wiring. Root
must create the original retained Client with the exact initiating Parent peer
and owning Task/journal intention check already connected. It receives the
actual `task.Intent` before each `thread/start` / `turn/start` / `turn/steer` /
`turn/interrupt` write, after all
awaited qualification/history, write-lock waiting and frame construction. It
checks current original Parent and exact selected Task/binding/intent; it does
not issue admission. Its owner-gate callback performs value checks only and
returns before provider IO. No context values, late guard rebinding or replacement
Client may recover possible-effect work. A nil hook leaves construction/Observe
available for source-compatible reads, advertises no effects through Supports,
and makes attempted mutations sticky unknown without launching qualification.
Hook failure/cancellation after a durable intent remains unknown without Send
or retry; if thread creation already happened, its partial lineage is retained
and the later turn start is prevented. A handed off task, which has an admission
and no Chat parent, is told more: its mutation that was kept back before the first
byte is refused with `TASK_NOT_SENT`, also when the connection was lost by then. Reads do not invoke this mutation hook.
The originally qualified connection identity and account epoch are carried to
each mutation write. They are matched after the write lock and again after the
awaited Binding/dispatch checks. `account/updated` or `account/login/completed`
during lock waiting or a guard invalidates this witness; no newer epoch is
accepted, no requalification or replacement connection is attempted. The same
unknown/partial-lineage fence applies before thread creation, between thread
and turn, and before exact follow-up. Withdrawal after writing begins cannot
undo bytes or attest remote cancellation; this is a point-in-time pre-write
check, not a remote account/Parent CAS.

`NativeBoundary` implements the actual macOS executable, socket, physical root,
Git identity and exact proxy process checks. Other platforms are unavailable.
Schema evidence and initialize home/platform checks do not identify an account
or prove Codex Desktop visibility. No live installed capability is claimed here.

With a dispatch hook present, `Supports` performs fresh project/model catalogue
checks on one connection and advertises create and active Message. Continue and Cancel each additionally require their own independent bound witness
described below; an ordinary create/status selection leaves both unsupported.
An effort-capable model requires the resolved binding's explicit effort; the client never rewrites the binding with a guessed default.
Create reserves its bounded local operation fence before qualification, sends
one `thread/start`, publishes its verified lineage, then sends one `turn/start`
and publishes the full reference. The owning Task journal must persist intent
before invoking this producer. The local fence does not replace that journal.

Any uncertain mutation reply, failed lineage callback or post-effect recheck
failure fences all later mutations in this client. Known failure before mutation
has no provider effect. Reuse of the same operation never sends it again; changed
payload is a conflict. The operation fence retains at most 8192 entries without
eviction. Failed launch/initialize and lost transport are final for the client.
Creating a replacement client is not authorization to replay durable pending work.

Observe reads an exact project/worktree/model-bound thread, traverses bounded
turn pages to establish a unique exact turn, and accepts a completed result only
with one explicit final-answer item from that turn, at most 64 KiB to match the
Go Task result contract. It asks for 100 items a page and to the reach of 3200;
of a selection with the message proof, which only a handed off task has, it asks
10 a page as `Evidence` does, so that items with large output stay within a page
(a selected read asks 100 whatever it has). A completed turn that gives no one
such answer within those bounds (none, two, a longer one, more items, the time of
the look, or a page over the transport's 8 MiB) is told as completed with `Unreadable` and no result: reading again gives
the same, and a handed off task would keep its folder for good. A selected read
and a delegation's status keep that turn unknown, as before. Requests retain the
existing 8 KiB message limit. Duplicate identities, malformed data, cursor
cycles, failed reads and changed grant/connection epoch are unknown. Observation
never settles a pending mutation or issues admission.

`Lifecycle` is the same read without the items. A lost message or stop is judged
by it, so that a page too large for the transport does not end the connection
the search for the message needs. The search reads 10 items a page. Its bound is
the same: 3200 items, a page over the transport's 8 MiB, or the time of the look.

A look that had at least five seconds stops paging while a quarter of its time is
left, so that what was read can still be checked, and takes that as its bound. A
shorter one pages until its time is over and is unknown.
Provider terminal evidence and parent delivery acknowledgement remain separate.

`Evidence` reads what the same stored items show of the work of one exact ended
turn, under the checks of Observe; a running turn is refused. The result is the
domain's `TurnEvidence`: the lifecycle, the exit codes of the first 64 command
items, the names of changed files, counts of command, file change, failed file
change and other items, and a list of gaps. [The handoff status](../../handoff.md)
is its one caller; it is composed only where a launch carries the see right, and
no launch does yet.

It needs the message witness, which covers the `asc` order it asks
`thread/items/list` in, and is unknown without it. A stored item carries diffs
and output, so it asks for 10 items a page, to the reach of 3200 items, and stops
paging while a quarter of its time is left, which `truncated` tells. Where the
caller has a deadline, the read takes three quarters of what the client's own
close of at most 2 seconds leaves of it, and with less than 1 second starts
nothing and is unknown, so that a read that hangs still leaves its caller time to
close the client and to answer. One reply
over the transport's 8 MiB still ends the connection it came on. So the profile
lifetime opens a client for each such read, with no dispatch check, and closes it
after: the client that controls live work is not the one at risk. A turn with so
large a page has no answer, and asking again gives the same.

**What it gives is what Codex reported, not what Farol saw.** Farol has seen no
process exit and looks at no file, which is why the fields are called
`ReportedCommands`, `ReportedExitCode` and `ReportedPaths`. A caller that shows
them says so.

- An exit code is an integer 0 to 255 of a command marked `completed` or
  `failed`. A `declined` or `inProgress` one has none, and neither has a command
  that could not be started, for which Codex stores -1.
- A name is the `path`, and for a move also the `move_path`, of a file change
  item marked `completed`; the diff is never decoded. It is given relative to the
  writer root, and only when the stored path is absolute and clean, lies under
  that root by name, and is at most 1024 bytes of valid text without control,
  format or line-separating characters, variation selectors or characters drawn
  as nothing. U+FE0F alone of those stays, as part of an emoji in a name. Every
  other mention is counted in `UnnamedPathCount`, so a name with a joined emoji
  is counted and not given. The first 64 distinct names are given. A name may be
  of a file that a move or a delete took away.
- A command or file change item whose status is missing or is none of
  `completed`, `failed`, `declined` and `inProgress`, and a completed change that
  cannot be read, make the whole answer unknown.
- Names are the owner's project data. They are only in the returned value; the
  client logs and stores none, and the answer holds no command line, output, file
  content or other vendor text.

No path, command or file change field is part of what the handoff proof of
`infra/clients/probe` asks of a host, which covers of items only
`thread/items/list`, its entries (`turnId`, `item`) and the `agentMessage` and
`userMessage` items. The entry is proven by the definition that the list's rows
refer to, whatever its name. Its `item` is a `ThreadItem`, or any of a
`ThreadItem` and flat variants that each name their type, as Codex 0.180.0 lists
them; every `agentMessage` and `userMessage` among them must carry what the one in
`ThreadItem` does, and the message proof asks every `userMessage` for its
`clientId`. An entry that says `outputDeferred` left a saved output out. Farol
asks for no deferral; an `agentMessage` entry that says so gives no final answer,
so the turn is unreadable, and command and file change counts are unchanged.
The shapes above are those of the
schema that CLI 0.177.4 generates, and no check holds a host to them: a changed
exit code field gives no code, and a changed file change shape gives no answer.

CLI 0.177.4 was run once on macOS with a temporary `CODEX_HOME`, no account and a
scripted model on the loopback interface. It stored:

| What happened                             | Stored                               |
| ----------------------------------------- | ------------------------------------ |
| `false`, `exit 3`, a missing program      | `failed` with 1, 3 and 127           |
| a shell that killed itself                | `failed` with 137                    |
| a working directory that does not exist   | `failed` with -1                     |
| a patch with relative and `..` paths      | `completed`, absolute clean paths    |
| a move                                    | old `path`, new `kind.move_path`     |
| a patch that could not write one file     | `failed`, and another file written   |
| a patch that did not match                | no item at all                       |
| a command still running at the turn's end | no item until the command has exited |

That is one version with one permission setting, and no refused approval: it is
not a qualification of any host. So every answer carries `changed_paths` (commands
write files, and a failed change may have written), `command_lines` (what ran is
not read) and `history_completeness` (a late command is added afterwards, and
nothing proves that history keeps everything). `exit_codes` means some command
has none; `other_items` means an item that is no command, file change or message
may have done work; `truncated` means a bound was reached.

Task's profile lifetime claims this same lazy client for one read over the exact
thread and turn of the existing Computer authority publication, which Root names
to it. It
retains one reader/client for the profile lifetime, without selecting a Chat
parent, admitting a Task, or writing either journal. Fresh current-source and
exact-reference checks surround physical verification and later disclosure.
Changed or withdrawn authority, a failed claim, and a lost connection cannot
retarget or replace that lifetime. Its dispatch hook always refuses effects.
Completed result text is opt-in provider-history evidence, not a retained Task
journal result.

The optional trusted `NativeLaunch.CodexRead` input now composes that reader in
`NativeRuntime`. It names the existing `codex` host slot and the canonical temp
parent supplied by the native launcher. Construction is inert; the first read
retains one profile, one qualified empty scratch, one reader and its original
client. A nil selection preserves ordinary startup. `ReadSelectedCodex` accepts
only the result opt-in; it cannot choose another thread or turn.

Quit and retirement join the original client and read handlers before publishing
an ACK, using one fixed cleanup budget. Invalid or mismatched ACKs refuse before
closing this reader. A proved metadata refusal before any client claim remains
sticky for reads but does not itself prevent known resource cleanup. Opening,
claimed-client, physical release and late-exit uncertainty still block cleanup.
Scratch closure releases only original descriptors and retains every directory.
The scratch owner's qualified device and inode travel with its path, and the
native boundary compares them on every verification, including the first one and
the one before launch, before it looks at the executable and again after. The
client still starts by path, so a swap by the same user between the last check
and the start itself is not detected.

A changed executable can act only by being started: bytes swapped in between
their measurement and the start would run as the proxy and carry every later
request and effect. After the start a change on disk only means that the selected
Codex is no longer the one the grant names, so no further effect may be sent once
it is seen. That a new file at the name, or a write into the running image, does
not reach the proxy already started rests on the operating system and is not
checked here. The native boundary
therefore hashes the executable in full before every start. Any other
verification hashes it only when the boundary has no full measurement to rest
on: none yet, or the name no longer leads to the measured file with the same
device, inode, size, mode, owner, group, link count, modification and change
time. A file changed less than two seconds before a measurement is not rested
on, since a coarse file clock can give a second write the same times. Grant,
publication and lease checks happen as often as before.

Those times show a write, a rename, a change of mode and new times set with
`utimes`, since a user cannot set the change time back. They do not show at once
a store through a writable shared mapping that already existed when the file was
read: on macOS they move only when the mapping goes away, so such a change stays
unseen until then or until the next start. It starts nothing: the running proxy
was started before, from bytes read in full, and the next start reads them in
full again.

One composition takes its grant checks and its clients from the same
`NewNative`, and `Native.Verifier` makes a new check for every sealed authority.
Their boundaries share the latest measurement and nothing else: each keeps its
own account of the socket, scratch and executable it has seen. So the first
operation of a client reads an unchanged executable twice, once for the
grant and once before the start. The measurement lives in memory only and is
never stored or restored.

`Revisions.Head` names the commit a worktree is at, for a handoff that expects
one. It reads Git metadata through the reader the boundary uses and starts no
process, so no hook, configuration or environment of the repository takes part.
It follows at most four symbolic refs, `HEAD` among them, as Git does, reads a
ref from its own file or else from `packed-refs` (at most 8 MiB), takes a
worktree's own refs from its Git directory and every other from the common one,
and accepts SHA-1 and SHA-256 names. A ref that is missing or odd, a name with
characters outside letters, digits, `.`, `_` and `-`, and a reftable repository
are unavailable, never guessed; the boundary accepts no reftable repository
either. A read that a change crossed is made once more; one whose context ended
is not, and keeps that error. The object itself is not read, and nothing keeps
the folder at the answer. The length of a name is not checked against the
repository's object format, which would mean reading its configuration. The
answer is only shown, or compared with a revision a caller names: a corrupt ref
equals no name that Git gave, and nothing is opened, run or stored by it.

The portable `task.codex.selected.read` method is registered only on an admitted
connector when trusted composition explicitly selects `NativeLaunch.CodexRead`
and the same current publication contains the complete source and exact pair.
Its private launch receipt carries that selection witness. The validated socket
handshake and witness jointly gate the `codex_selected_thread_read` MCP tool;
ordinary backends omit both. Requests accept only the result opt-in. The adapter
holds one Computer read lease, checks the original publication around provider
IO, and rejects crossed selections, oversized text or invented retention.

Portable tests exercise real Go transport/Task adapters with a controlled proxy,
and real TS socket/bridge/MCP adapters with controlled backend replies. These are
separate in-memory segments, not a live native or installed end-to-end proof.
The real launcher does not select this source. Native scratch/runtime/client
joins, trusted launcher wiring, current account/host qualification, final review
and one real external T0 read remain separate gates. No create, Continue, active
steer or Shell authority follows from this read.

Follow-up of an ended turn uses `Task.Continue`, never `Message`. Trusted boot
must supply `Options.Followup` with a `codex-followup-schema/v1` witness from
`inspectCodexFollowupHostContract`. Its independent digest covers the descending
`thread/turns/list` sort direction as well as the baseline handoff snapshot. The
baseline create/status digest alone cannot qualify follow-up. Qualification is
bound to the whole immutable selection, including executable, schema, host,
profile, saved project, physical writer, model/effort, policies and grant times.
This value is trusted composition evidence, not live permission or account proof.

The owning Task service must persist a new durable intent, select a strictly
higher Task epoch and a different Farol turn through existing trusted admission.
The producer requires valid task-bound admission, but cannot prove advancement
from a dispatch alone; use the owning service/journal, not a direct MCP shortcut.
It does not alter selection, issue a grant, revive old admission or settle pending
work. If the current grant's recheck is tied to an old closed Farol turn, boot must
explicitly select a fresh client/grant lifetime for the known terminal task and
new admission. That is a concrete composition requirement, not automatic client
replacement. Never replace a client to replay a pending/unknown operation, recover
a refused launch, reconnect a lost transport, or bypass a denial.

Continue verifies the same project/writer/model-bound thread and the exact latest
parent turn, completed, failed or interrupted, using descending history. A
running or unrecognized parent status is refused. It sends exactly one `turn/start` on
that thread, with pinned model/effort and policy, publishes the new exact pair,
and requires the history prefix to be `[new turn, parent]`, the parent ended as
observed before the write, before a known ACK. The vendor method has no parent CAS;
a concurrent mutation or contradictory post-effect history becomes sticky unknown.
The client accepts completed, failed and interrupted parents, while
`app/services/profile` `Selector.Continue` currently selects only a completed
task with a closed admission, so neither a failed turn nor a stopped one is
followed up through it.
Partial/lost ACKs, persistence callback failure and post-effect grant/epoch changes
retain available lineage and fence all later mutations. No reconnect is attempted.

Message uses the existing Task owner's durable intent and active admission, the
same binding/account epoch and original dispatch hook, and the existing handoff
schema witness. The transferred actual CLI 0.160.1 schemas confirm the covered
`turn/steer` fields; no extra follow-up witness or new engine is needed. The
producer verifies exact project/writer/model-bound thread membership and one
unique active turn through bounded pages, rereads the same thread's membership
after those awaited pages, then sends one `turn/steer` with
`threadId`, `expectedTurnId` and one bounded text input. The vendor's required
active-turn precondition prevents substituting a completed or replacement turn.
The membership reread shares the original deadline/epoch and is a point-in-time
witness; the vendor supplies no remote project/writer/model membership CAS.
An exact completion notice during qualification/write-lock/owner-hook waiting
also prevents the write, and so does one for the last turn reported ended while
nothing controlled it. No thread, turn, reconnect or replacement is started.

Only an ACK naming the same exact turn publishes the existing reference once.
Missing, crossed or malformed ACKs, failed persistence callbacks and post-effect
grant/account changes retain that reference and fence all later mutations.
Running is a nonterminal control acknowledgement, not fresh lifecycle or result
evidence: completion after the ACK does not invent cancellation, rollback or
retry. Steering preserves the original execution dispatch's event sink, including
when called through `DispatchObserved`; its ACK does not reassign terminal facts
to the Message operation.

A start whose reply was lost is settled by reading, never by sending again.
`NewTurn` (port `client.TurnFinder`) takes the thread, the last turn known
before the send (or the thread alone when it had none) and the client message ID
of the lost start, and reads only `thread/read`,
`thread/turns/list` and `thread/items/list`. It answers that turn's ID as found
when all of this holds: the exact project/writer/model-bound thread has exactly
one newer turn; the same page reaches the known, ended turn, or with no known
turn the thread has one turn and no more; and the `clientId` of the first user
message of that turn is that ID. A lookup needs no message witness: only a start that had
it was sent with an ID, and the ID in the turn is the proof. A known turn needs
the follow-up witness, which covers the newest-first order.

Not found is a complete, valid read without exactly one such turn. A lookup that
could not be made or read is an error that wraps `task.ErrUnknown`, never "not
found": an unavailable client, a lost connection or an elapsed budget, another
thread, a page without rows or cursor, a malformed or
repeated row, a thread that ends without its known turn, a page that holds no
known turn although it had room for it, a page with a cursor and no turn at all,
a newer turn after one that still runs, a `clientId` that is neither null nor a
string, and a first user message that may be on a page that was not read.

Not found never says that there will be no turn. A server that accepted a start
may run it later, after the sending client and its connection are gone, and no
method read here names a queued request or bounds that delay.

A create or follow-up of a task with an admission and no Chat parent, which is a
handed off task, sends `clientUserMessageId` on its `turn/start`: the operation
ID, which the journal stores with the intent before the send, is used for one
send only and becomes the dispatch ID of the turn. What a Chat delegation sends
does not change. Message text is compared nowhere, so a turn typed by hand in
Codex does not settle the operation, whatever it says. A turn with another
`clientId`, none, or from a Codex that keeps none is not found, never a guess.

That the schema has `clientUserMessageId` on `TurnStartParams` and
`TurnSteerParams`, the user message's `clientId` and the `asc` order of
`thread/items/list`, which makes the first message read the first one sent, is a
fact of its own: a `codex-message-schema/v1` witness from
`inspectCodexMessageHostContract`, supplied as `Options.Message` and bound to the
whole selection like the follow-up one. The handoff witness does not ask for the
any of them, so a Codex without them keeps everything else. Without the witness
this client refuses create and follow-up of a handed off task with
`TASK_CONTROL_NOT_QUALIFIED` before it reads or sends anything, and a lookup is
an error before it reads anything.

A steer of a handed off task is named the same way, with its own operation ID,
where the client has the witness; without it the steer is sent as ever. `Steered` looks for that ID in one turn: it reads
the turn's items oldest first until a user message has it or the pages end. Not
found is a read of the whole turn without it. A page that cannot be read or
trusted, a repeated cursor and a history longer than `maxPages` pages are errors
that wrap `task.ErrUnknown`; a client without the witness reads nothing and
answers `task.ErrUnsupported`.

The host probe reads the message witness and the interrupt witness beside the
handoff one and saves neither. The desktop states them with the record of the
host, and a launch that may control tasks puts them into the publications of the
same executable (`inbound/peers/source`, `Facts.Controls`), where `Published` binds
them to the selection. A witness that was not measured over the published
handoff schema is left out, and the publication stands. That an installed Codex
gives the ID back is established by its schema only, not by a recorded run.

Files that change while the probe reads them withdraw both saved proofs, the
handoff and the follow-up one, on purpose, also when only the read of the
follow-up saw the change: the engine takes no host whose two proofs disagree on
that. The proofs of the message and the interrupt go with them.

Cancel interrupts one exact active turn. It is unsupported unless trusted
composition supplies `Options.Interrupt`: a `codex-interrupt-schema/v1` witness
with its own digest, bound to the whole immutable selection like the follow-up
one. Zero is the default: `Supports` then reports no Cancel, and a Cancel is
refused before any host check or launch. `AuthoritySnapshot` and
`ProfileSelection` carry the witness to the profile lifetime's clients, and
`ProfileSelection.Interrupts` reports it. It is absent by default:
`inspectCodexInterruptHostContract` proves it from the generated schema and only
the publications of a launch that may control tasks carry it, as told above for
the message witness. No launch turns that on yet. Granting or withdrawing it
changes the sealed snapshot like any other change of the publication. Even over
a granted selection, a Chat turn's task never advertises stop, because its
lifetime's write hook refuses the interrupt. With a witness, Cancel takes the
steps of Message: the same intent and admission checks (an empty message; a
complete or absent parent), the turn between two reads of its thread, the
dispatch hook, and the refusal of a turn whose completion was already reported.
It proves less than Message, under every selection: exactly this thread and that
exactly this turn runs. The thread's project, folder and model, the lists of
models and projects, and a turn that the client cannot read refuse no Cancel, as
they would refuse every later one too. A newer turn of the thread that is listed
as running does: one runs at a time, so the named one has ended. An older one
does not: the named one began after it, and its history can lag for good. The
order is certain only with the follow-up witness, which covers the newest-first
sort. Without it, as always over a `StopOnly` selection, the age of another turn
is not known and it refuses nothing. The turn is looked for in at most 3200 turns
of its thread. `Supports`
still proves the whole selection. It then sends one `turn/interrupt` with
`threadId` and `turnId`; the vendor's matching reply is the acknowledgement, and
the client reads nothing from its body. A known receipt is `running` with
`cancelRequested`: the stop was requested and acknowledged, and only a later
observation says how the turn ended, which may be `completed`. A refusal before the write is a known no-effect
receipt. A lost reply, an RPC error, a failed persistence callback or a
post-reply grant/account change is unknown and fences all later mutations, and
so does a refusal at the write boundary, except for a handed off task. A client already fenced by an earlier
uncertain mutation sends no interrupt. Through `DispatchObserved` the stopped
turn keeps its original event sink.

A `Selection` with `StopOnly` only stops. The owner's way makes one where no
route gives a stop or passes for one, as [the owner's methods](../../handoff.md#the-owner) tell.
`New` refuses it with a follow-up or message witness, `Supports` reports at most
Cancel, and Create, Continue and Message are refused. Its connection sends only
`initialize`, `thread/read`, `thread/turns/list` and `turn/interrupt`. `Verify`
and `Launch` prove its executable, socket and scratch and ask nothing of the
project, the writer or Git, and Codex proves the exact thread and its one running
turn, not the thread's project, folder or model. It reads no item of a turn, so `Observe` of a completed
turn is unknown, and Evidence and a lookup of a lost operation fail.

The source producer and controlled-peer tests do not activate product control or
qualify the serving instance, account, provider or native host. Trusted Root must
join Message through the existing exact Task admission and active-reference owner.
Consent requests
on the shared connection are left unanswered, without retaining their payload.
Other server requests receive only the existing unsupported-method response.
RPC errors do not attest that a mutation had no effect. Account-change notices
invalidate the local catalogue epoch without reading or retaining auth state.

The wire is the existing vendor JSON request/response shape over RFC 6455 at
`ws://codex-app-server/rpc`, using only the exact proxy pipes. No Farol protocol or
private listener is introduced. JSON rejects duplicate keys, invalid UTF-8,
excessive nesting and trailing values. Messages are bounded to 8 MiB; calls share
one 20-second absolute budget capped by grant expiry. Proxy stderr is discarded
with a 64 KiB bound. Close signals only its exact proxy once and requires exit
proof within a two-second cleanup budget; it never claims cancellation of the provider task. The deadline bounds proof even before a delayed context timer
notification arrives. A late exit leaves the original UNKNOWN result retained.
Signal refusal or
missing exit proof is unknown, with no escalation, fallback or relaunch. A child
that had already ended when it was to be signalled refused nothing; its observed
exit is still required.

Hermetic tests inject a source-only pipe peer and OS boundary. They exercise the
production client and WebSocket/RPC implementation but prove no actual host,
socket, subscription, installed catalogue, process cleanup or provider operation.
Product/MCP registration, accepted integration, serving schema/host qualification,
native tests and bounded live create/follow-up/steer acceptance remain with Lead.

The follow-up slice is source-only and unaccepted on its delegated base. Its
hermetic tests do not qualify installed schema, real parent delivery, lost-ACK
recovery or a production tool catalogue. Those gates and integration remain Lead-owned.

## Opt-in original proxy lifetime qualification

`process_test.go` authors one target, built on macOS and Linux, for the original
`NativeBoundary.Verify`/`Launch`, real `nativeProcess.Close`/`Wait`, and current
Client late original registration. Lead qualified the six selected cases on
macOS with Go 1.26.2 on 9 October 2026; the original terminal and retained
unknown diagnostics are recorded under
`_output/evidence/connection-reliability-20261009/task-native-proxy-26f1e19e/`.
This is bounded adapter evidence, not provider or product acceptance. Native
execution and integration belong to Lead. Ordinary test collection has no
fixture effects. Without `FAROL_TASK_NATIVE_PROXY_QUALIFICATION=1`, this target
explicitly skips; a skip is not native qualification.

After freezing the source, Lead runs only this target from the repository root,
upfront in the host-native lane, with the local Go toolchain/dependencies:

```sh
GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off FAROL_TASK_NATIVE_PROXY_QUALIFICATION=1 go test ./apps/engine/modules/task/infra/clients/codex -run '^TestNativeOriginalProxyLifetimeQualification$' -count=1 -timeout=60s -v
```

The cases cover selected original Close/Wait and exact child exit; changed
executable bytes, socket inode and physical project/writer root rejected by
original Verify without launching; and an original Client closed while the
real Launch return is delayed. A counting wrapper delegates unchanged to that
same child. Late registration must close/wait once, perform no protocol IO,
retain the exact original connection, and never renew the two-second cleanup
budget. The final case lets that budget expire before registration and requires
the original unknown result to remain unknown after same-child exit observation.
Both registration cases require an actual Wait deadline equal to the first
Client Close's original deadline; a missing or substituted deadline fails even
if the child exits promptly.
Real signal refusal is not deliberately induced; existing hermetic refusal
tests remain separate evidence, not native refusal qualification.

Every case creates a fresh private `farol-proxy-*` root in `temporaryRoot`
(`/private/tmp` on macOS, `/tmp` on Linux), disposable Git repository, owned
Unix socket and fixed synthetic executable bytes. The helper accepts exactly
`app-server proxy --sock <owned socket>`; `/bin/bash` builtins alone install a
TERM trap, write PID markers and self-exit after a ten-second deadline (a
pending builtin read is bounded to one second). It has no descendants or
provider protocol and never connects the socket. Verify uses normal host UID,
executable, Git and filesystem semantics. Project and writer share this one
fixture Git root; separate-worktree topology is not covered. The Client grant
clock and authority callback remain controlled test ports; this does not qualify
current owner consent or real host/provider selection.

The suite has a 45-second shared context, three-second fixture Git init,
two-second readiness and unchanged original two-second Client cleanup budgets.
Same-child exit observation is bounded to 12 seconds; final cleanup can observe
for at most 12 seconds outside the suite context, keeping work plus cleanup
within 57 seconds under the 60-second test-binary timeout. No test is parallel.
Failure stops subsequent cases. The fixture self-exit is independent of cleanup
and cannot turn missing exit proof into successful Close.

`qualification.log` records only synthetic selection/physical identities and
original launch/cleanup facts; `child.pid` and `term.pid` come from the same
owned child. These are test diagnostics, not production receipt/schema evidence.
Deletion requires successful assertions, known original child exit, closed exact
socket handles and the unchanged outer root identity. Unknown launch,
termination, exit, evidence or socket closure retains the root. The expired
registration case intentionally retains its root/error even after exit is
observed. Cleanup only observes the original `cmd.Wait` collector; it never
signals again, calls another Process.Wait, looks up a PID, escalates, falls back
or relaunches. Failed/partial deletion is not retried. A hard test timeout leaves
the root for Lead. Fresh cases do not retry any old unknown operation.

This lane qualifies only exact owned proxy lifetime and physical selection.
It does not qualify provider/schema/live T0, account/authentication, process
groups/descendants, packaging, installed Farol, Dev or live outputs.

## The control socket

The boundary of a route, the connection that approves one and `Daemon` find the
socket through one rule, and admit two forms of its canonical path:

- the path is itself a socket of this user, not writable by group or others,
  reached through no link;
- the path is the link that Codex's daemon leaves: its text is exactly
  `<temp>/codex-daemon-<uid>/<SHA-256 of the path>`, with `<temp>` `/private/tmp`
  on macOS and `/tmp` on Linux. The folder of the link belongs to the user and
  others cannot write to it; the daemon folder is a real directory of the user
  with mode 0700, reached through no link; the target is a socket as above. The
  link is read again after the target was verified, and a difference refuses.

The pinned identity is the device and inode of the socket that is connected to,
so a replaced target is another server. The proxy gets the verified path, which
for Codex's link is the target; the route and the daemon's answer go on naming
the outer path. A dangling link of Codex's form, which may stay after
`daemon stop`, is a socket that is not found.

Codex's update, a restart and `daemon stop` replace the server while Farol runs.
`ServerIdentity`, the device and inode that `ServerOf` measures, is part of a
`Selection` as live authority: it is never saved, and zero means that none was
measured. A grant of the handoff measures it at every read, so a grant, its
authority and its clients are of one server, and the next grant takes the one
that listens then. With a non-zero identity the boundary admits that socket
alone. A client never changes the server it has seen. `RecheckJournal` compares
the reads without the identity, since stored work does not depend on a server.

## The shared server of an account

`Daemon` implements `client.CodexDaemon`: `Ensure` makes sure that Codex's own
shared app-server of one home runs and says which one it is. Farol never owns,
stops or kills that server, and nothing is connected to it yet.

It measures the proven executable in full, as a launch does, and then runs
`app-server daemon version` without a shell, in the private scratch folder, with
a closed standard input and exactly `HOME` (the account), `CODEX_HOME`, `PATH`,
`NO_COLOR=1` and `TERM=dumb`. Only where that command exits with a failure, or
answers a status other than a running one, does it run `daemon start`. So after
a start whose end was not seen, the next call asks first. An answer that cannot
be read is unknown and starts nothing.

The output of both streams is read together: the one JSON object with `status`,
among log lines, within 64 KiB. The rule in `domain/codex` admits only the
`pid` backend, the control socket of this home, a managed executable below its
`packages/app-server-daemon` and one version for both. The adapter then proves
the [control socket](#the-control-socket), resolves the managed `current` link
inside the package folder, requires a signature of OpenAI and measures the
digest.

A release of the Codex inside ChatGPT.app has at `bin/codex` not the program but
a shell script that runs `../CodexCLI.app/Contents/MacOS/codex`. The adapter
takes that program instead only where the resolved managed file is
`releases/<name>/bin/codex`, is at most 4 KiB and has exactly the known digest of
that script; it reads nothing of the script's meaning. The program passes every
check of a managed file, and the script keeps its checks of owner, mode and
unchanged identity. `Server.ManagedPath` and `ManagedDigest` then name the
program. Any other script is refused for want of a signature. The version of the
server may differ from that of the asking Codex, since a start from another
Codex does not replace an installed release.

The verdict and the digest are kept only for the unchanged identity of a
file that had settled. No answer is kept between calls.

One observation runs at a time and its callers share it. A caller that leaves
ends only its own waiting. The observation is bounded to one minute, `version`
to ten seconds and `start` to thirty; `Close` ends it. Only the command that
Farol ran is killed, never its process group, and pipes that a child of it still
holds are closed one second after its exit.

`CODEX_DAEMON_UNAVAILABLE` says that the command could not be run or failed,
`CODEX_DAEMON_IDENTITY_MISMATCH` that the executable, the answer or a measured
file is not what it must be, and `CODEX_DAEMON_START_UNKNOWN` that it is not
known whether the server runs. The tests use script stand-ins and qualify no
installed Codex.

## Models and repositories of an agent

A route's connection also lists the models of its Codex (`model/list`, hidden
ones included) by the page reading that the client uses, and refuses a list with
a repeated cursor, a model named twice or a default effort that is not listed.

`Folders.Repository` proves a folder that an agent may work in: a canonical path
reached through no link, with an ordinary `.git` directory that is its own common
directory and a `HEAD` that names a commit. Linked worktrees, submodules, bare
repositories and an unborn `HEAD` are refused with
`TASK_AGENT_PROJECT_UNAVAILABLE`. Both directories are measured before and after
the reading of Git. Neither operation decides a permission or starts work.
Computer's answer for such a repository below the approved folder names no Git
common directory; `infra/peers/approval` admits that only with full commands.

## Source layout

Files carry one admitted word each. `selection.go` owns the trusted `Selection`
and its validators, `boundary.go` the consumer-owned `Boundary` and `Process`
ports, `qualification.go` the follow-up and interrupt schema witnesses,
`daemon.go` the shared server of an account,
`socket.go` the control socket as every reader of it sees it,
`message.go` the shared control of a running turn, `cancel.go` its interrupt,
`evidence.go` the read of an ended turn's commands and changes,
`client.go` the `Options`, limits and `Client`, `event.go` observed dispatch and notifications,
`proxy.go` and `websocket.go` the App Server transport, `json.go` the strict
parser and field accessors. Each file has its co-located unit test; exported
names are unchanged.
