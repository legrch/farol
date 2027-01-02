# Desktop/Core checkpoint K0

> The desktop renderer uses React Setup and Settings. The candidate results below
> apply only to their pinned builds.

K0 is an additive backend foundation. The installed Electron application still uses its existing backend. Only the trusted host imports `apps/desktop/engine/bridge/client.ts`; React and remote pages do not receive this client or its pipe.

The accepted Go migration layout places the Core-owned host client, framed decoder and generated TypeScript wire under `apps/desktop/engine/bridge`. `tooling/tsconfig.desktop-core.json` makes these modules direct strict compiler roots, independently of test imports. Desktop owns the trusted Electron host integration point and its frontend directory move; K0 supplies the importable client and disposable process witness. Lead owns reconciliation of repository-wide layout instructions during integration.

Run `go build ./apps/engine/cmd/farol`, then `farol serve --state-directory <path> --owner <id> --home <path>`, as [the Computer module reference](reference/modules/computer/README.md#starting-the-engine) says. [`apps/engine/modules/computer/inbound/cli/launch`](../apps/engine/modules/computer/inbound/cli/launch/serve.go) parses and checks the trusted launch flags and the one optional descriptor; `boot` registers it and composes the server. The build owns `boot.BuildID`, set with `-ldflags "-X github.com/legrch/farol/apps/engine/boot.BuildID=<accepted-build-id>"`; development defaults to `development`. The host launches the exact accepted executable with inherited stdin/stdout pipes. Each process generates a fresh 128-bit random incarnation. The Go serve API owns closable input/output pipes and closes both exactly once on every terminal return; context cancellation closes those exact endpoints to interrupt idle reads and blocked writes, and passes the same context to the module handler. Module journals still decide OS/provider cancellation outcomes. The CLI lifetime follows its inherited pipes. K0 does not implement an endpoint discovery service, global per-profile lock, app installation, automatic restart, or MCP socket attachment.

## Normal startup and empty-profile reopen candidate

The local candidate at source `c1d67c072edb72c2d36d46e83474c868612e6b34`
was built with `task package` and declared Go inputs on 4 October 2026. Its build ID
is `478c020d323b1ec0114e1b38a2270f9ddedf83109706b8c030db4d42f0eab17b`;
artifact SHA-256 is
`4e1099c9f91ed84659e31b80bd00505d083114a40745635fda0c3dfa1c88000c`.
It remains unsigned `io.github.legrch.farol`, version `0.1.9-owner.beta.1`,
build `11`. These are local candidate facts, not a release or installation.

`tests/e2e/go-core-startup.e2e.mjs --run-native --reopen` exercised the actual
packaged `main.cjs`, React Home, a Computer name change with no workspace grant,
Settings/Graphite, and two confirmed ordinary Quits around a same-profile reopen.
The independent snapshots retained the same profile and physical root identity,
Computer identity and Appearance; the second Go lifetime had a new backend
generation. All test-owned windows were hidden and unfocused. The controlled
site counted zero attempted and accepted provider Sends. The successful disposable
profile was cleaned; the receipt retains its identity, journal and handoff witnesses.

Evidence is retained locally as
`_output/evidence/go-core-startup-f9ff846d-903c-4aeb-b2fb-755933b7fb19.json`.
The harness has 114 browser-free self-checks. `tests/integration/go-core-startup.test.ts`
covers actual Go-host process lifetimes and post-connect startup abort. The frozen
`4c88e84` aggregate passed 7,038 main tests, 125 renderer tests and the Go core gate;
the subsequent narrow abort correction at `c1d67c0` passed 37 host unit tests,
three real-host tests, strict typechecking and an independent targeted recheck.
This reuses unchanged aggregate evidence; it does not claim a new full aggregate
or full-range formal acceptance at `c1d67c0`.

A fresh empty workspace projection now leaves the acknowledged Go authority
withdrawal in place. It does not publish an invalid empty approval or weaken Go
validation. Normal Quit captures the actual live owner's retirement receipt,
acknowledges it, observes the original child's unforced normal terminal event,
and uses an attested narrow recorder. A successor needs that exact handoff and
an independent host drain witness. Late/unknown publication and forced or
unconfirmed closure cannot become a clean successor. Failure after browser
connection uses `abortStartup()` and never publishes retirement.

That candidate accepted **only the same build and an empty Chat registry**;
the newer read/Discard milestone below extends this bounded successor path. Go result bodies remain in memory within one backend lifetime.
Provider-used turns, retained-result recovery across restart, cross-build update,
installation and live-provider compatibility remain unqualified. Transitional
TypeScript policy outside the newer read/Discard slice remains active. Production Go browser control
translations are not qualified. The older K0/K1 sections below describe their
original lower evidence boundaries, not these later packaged claims.

## Go read-preview, Discard and same-profile reopen

Packaged source `f1186ae5dd6e1b52cd79cfa264458cbb0b7594e4` passed the normal-main
read/Discard/reopen journey on 4 October 2026. Build ID:
`453fac7026dcb72b2552c0af344f61ec058aa6656598394c27f175e6a2362e44`.
Artifact SHA-256:
`671d2157a0e1257bd53e366854b0f0e46b0397389e706d451f42dcdc058909fe`.
The package retains the preview identity/version above. No installation or live
provider qualification occurred.

The exact harness at `e630195b5d71efe78e09b3130c32bc7ade999524` used
`tests/e2e/go-core-startup.e2e.mjs --run-native --reopen --read-discard`, with
explicit package, metadata, source, build and artifact pins. It exercised ordinary
preload configuration commands and the real Go child. A disposable multibyte file
produced a preview of 92 bytes and 74 UTF-16 characters. Duplicate prepare returned
the same operation and unchanged journals. Explicit Discard committed the exact
Go `admit → cancel → acknowledge` history; a second Discard added no writes.

Two ordinary Quits observed exit code 0, no signal, confirmed drain and removal of
the run marker. Between them, the same profile and physical roots reopened with
a new Go backend generation and an empty successor registry. Computer settings,
workspace identity and Graphite were retained. All windows remained hidden and
unfocused. The controlled site independently counted zero attempted and accepted
Sends. The successful disposable profile was cleaned after the final Quit.

The retained local report is
`_output/evidence/go-core-startup-e4cc62f3-688b-4d66-b309-d3dd32426c09.json`.
Two earlier harness attempts remain failed: one observed the lazy Browser before
opening it; the other assumed fresh Home on configured-profile reopen. Their
profiles and reports were preserved, not retried or relabelled as passes.
Production bytes did not change during those harness corrections.

The source gate at `bcde314` passed 7,079 main tests, 125 renderer tests, Go
race/vet, generated/import/type checks, Hunt and secret scans. The subsequent
handoff-size fix passed its pure/race/vet and native repository checks, plus a
narrow independent recheck. Eight cancellations and a receipt near the byte bound
now complete all four handoff stages; both regressions failed against the former
16 KiB codec. `RetirementWrite` is bounded to 1 MiB with a separate 32 KiB reserve
for later-stage metadata. The original live-owner receipt, host ACK, exact
unforced child terminal and independent host drain remain mandatory.

This is a scoped packaged witness, not whole-range cutover acceptance. In that
f118 package, workspace verification still uses the legacy listing helper; the
newer Settings milestone below replaces those calls. The
preview exposes path/bytes/character counts, not a content hash. The controlled
page proves readiness only, not a real account or model selection. Normal Go Send
is explicitly unavailable until a legitimate provider/control-profile producer
is qualified; a Go-owned preview cannot fall through to legacy Send. Provider-used
retirement, cross-build recovery and result-body persistence remain open.

The current regression map keeps lower and higher boundaries separate:

| Case                         | Executable evidence                                                                                                                                                                                                                          | Layer and scope                                                                                                      | Remaining boundary                                                                      |
| ---------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| C06 useful output            | `TestReadIntentPromotionRetainsActualOwnerThroughUsefulResultAndFollow` in `apps/engine/modules/chat/app/capabilities/lifecycle/promote_test.go`; `TestReadIntentSameOwnerPromotionAndFollow` in `tests/integration/task/readintent_test.go` | Real Go owners with controlled ports; useful output, retained result and same-conversation follow-up                 | Normal provider browser and selected Responses client                                   |
| C07 independent expectations | `tests/e2e/fixtures/go-read-discard-witness.mjs` self-tests plus the pinned packaged harness above                                                                                                                                           | Independently observed journals, preview metadata and physical Send ledger                                           | Duplicate actual Send/browser-generation sensitivity belongs to the Send journey        |
| C08 policy ownership         | `TestAReadOnlyTaskIsSentOnceOverTheRealOwners` in `tests/integration/chat/readonly_test.go`; packaged read/Discard above                                                                                                                     | Framed Go composition and actual normal host/Go lifecycle                                                            | Full browser-used queue/cancel/release journey                                          |
| C12 one active owner         | `TestReadIntentRevokedDuringVerifyNeverPhysicallySends` in `tests/integration/task/readintent_test.go`; no-fallback branch in normal preview and packaged Go journal witness                                                                 | Ingress/direct-handle revocation test; final guard removal fails owning regressions; normal read succeeds through Go | Other Computer mutations and explicit legacy-build implementation have not been retired |

These rows map only the current slice. They do not mark the complete C01–C12,
M01–M12 or React R01–R45 obligations accepted. Local native execution also does
not prove containment across every browser, Node, Go and child-process network
path.

## Go-owned Settings delivery

Settings lets the owner pick, add and check folders and follow the folder guide.
ChatGPT tools browse, search and edit files. The window shows any pending edit
saved by an earlier build. Go reads both stored shapes, checks the corresponding
journal and offers the result for acknowledgement. The settings hold stays in
place until the window acknowledges that offer. See the [folder commands](reference/modules/computer/folder.md).

## React read-preview and explicit account confirmation

Package `ac580aa026f9c126297e461a349461067177e30e` passed the normal production
main/React account journey on 4 October 2026. Build ID:
`920503234237bc2930ef24ec466649cff51d4aafd5c8ac8da5b61e6d0052af1f`;
artifact SHA-256:
`c17a0f1b822a7b842ccfc3a4b4ff72fb627207868e482164f3e86967e47a08e1`.
It retains the unsigned preview identity, version `0.1.9-owner.beta.1`, build
`11`. The package is preserved independently of the older milestones above.

The pinned package used an isolated profile with a
controlled loopback site and a synthetic session endpoint. After ordinary
preload workspace setup, an explicit Diagnostics refresh updates the React
controller. The subsequent Choose file, Inspect current account, Use this
account and Discard actions are real React controls. Navigation remounts and
same-revision refresh retain the exact preview and confirmation receipt.

The independently counted session reads were exactly `0 → 1 → 2`: one inspection
and one fresh observation before confirmation. Known duplicate inspection and
confirmation commands added no reads; navigation added no account effects.
Confirmation calls the original Go read-intent approval and retains its private
grant in Go. No raw account ID, session, principal key or approval handle enters
the UI. The UI displays safe preview metadata and correlated confirmation state.
There is no independent native Go approval-RPC counter: no reapproval is supported
by these read counts together with the pinned host's cached-command contract,
not by unchanged journal bytes alone.

Exact Discard, normal Quit, same-profile/build reopen with retained settings and
Graphite, then another normal Quit all passed. Both Go lifetimes exited 0 without
a signal, with confirmed drain and removed run markers. All windows were hidden
and unfocused; the owner guard passed. The fixture counted zero attempted and
accepted Sends throughout. The successful disposable profile was removed after
known cleanup. The local report is
`_output/evidence/go-core-startup-0ec68aa1-b329-4122-8dc9-eb74e938f1c1.json`.

Two earlier account harness runs stopped before inspection. The first matched
the entire wrapping label including option text; the second had not refreshed
the controller after preload setup. Both reached ready and had confirmed clean
Quits with zero account reads/Sends. Their reports and profiles remain preserved;
each corrected run used a fresh profile. Only harness code changed between these
runs; the selected package remained identical.

The frozen source gate at `93c8cc8` passed 7,422 main tests (four skipped, two
todo), 163 renderer tests, 164 protocol/architecture tests, Go race/vet and the
static gates. Narrow reviewed UI fixes were followed by 169 renderer and 329
related unit tests under Node 26.7.0. The final harness has 770 browser-free checks.
These reuse unchanged aggregate coverage; they do not claim a new full aggregate
or formal acceptance of the entire outstanding cutover range.

This witness does not qualify a live signed-in account, entitlement, an atomic
provider/account binding, a production model/control mapping, useful streaming
or a Chat Send. Normal Go Send still refuses until that composition is qualified.
Window receipts survive component remounts, not host restarts. Provider-used turn
retirement, persisted result bodies and cross-build recovery remain open.

| Obligation                                   | Executable evidence                                                                                                                                                                                                                                                            | Boundary and remaining witness                                                                                                                          |
| -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| M03 current account approval                 | `separates inspection, explicit confirmation, fresh observation and Go approval` in `apps/desktop/chat/account/verification.test.ts`; `TestReadIntentAccountExplicitApprovalIsRequiredAndRetained` in `tests/integration/task/readintentaccount_test.go`; pinned package above | Injected host/Go policy plus real packaged confirmation. Live account change at actual Send remains unqualified.                                        |
| M09 retained outcome, account-command subset | `retains an unknown approval before fresh current checks after expiry/retirement` in `apps/desktop/chat/account/commands.test.ts`                                                                                                                                              | Exact IPC outcome retention and zero extra physical account reads. This does not qualify Responses replay or unknown provider Send recovery.            |
| M11 truthful confirmation                    | `never upgrades inspection to approval without explicit confirmation` and `does not display approval until its evidence intention is settled applied` in `apps/desktop/renderer/chat/readonly/ChatReadonly.test.tsx`; pinned React confirmation/remount witness                | Component guards have pre-fix failure evidence; actual package displays only the correlated confirmation. This is not model or entitlement attestation. |

## Wire and generation

`api/desktop/v1/schema.json` is the single schema authority. `farol-wire/2` is a deliberately small local generator, not a general schema framework. Run `node tooling/generate-desktop-wire.mjs`; `--check` fails on drift. It uses the locked repository Prettier and Go formatter. Generated Go and TS contain the schema SHA-256; changing the schema requires regenerating both files. Validator templates are generator implementation, not independently authored DTOs. The source format is version 2: method metadata contains read/effect strings, and version-1 metadata is refused by the generator. Wire request/result/event envelopes use protocol 2.0, which differs from 1.0 only in sequenced request IDs; the source-format version is not an on-wire protocol revision. Accepted host/backend build provenance and generated schema digests bind the corresponding artifacts.

Frames have a four-byte unsigned big-endian length and 1..1,048,576 UTF-8 JSON bytes. Admit size before allocation. Duplicate keys, invalid UTF-8, depth above 32, unknown envelope fields, numeric request IDs, batches and trailing JSON are refused. A truncated or invalid frame ends the connection; stdout is protocol only, stderr is diagnostics. The TS client counts at most 64 KiB diagnostic bytes and retains no diagnostic contents.

JSON-RPC 2.0 request IDs are opaque ASCII strings, 1..128 characters with letters, digits, `.`, `_`, `:`, `/` and `-`. They are never coerced to numbers. On the wire every request ID is sequenced (see the connection bounds below); a host caller's own ID never reaches the wire and is restored on the reply. Faults without a recoverable request ID use JSON-RPC `id: null`. Requests use `params: { context?, operationId?, body }`. The handshake body carries major/minor, exact expected build and profile. Major must match and the requested minor must be supported. A launcher that starts an engine over a state directory cannot know the profile the engine opens, so it sends the reserved profile ID `unstated`; the verified reply then establishes the actual profile ID, and its `profileMutations` says that the profile takes mutations. A host that expects a particular profile still sends that ID, and the reply must name it. Adopt context only from that verified handshake result. All subsequent requests bind the exact profile and backend generation. The host remains responsible for accepted executable provenance and IPC sender checks; a handshake alone is not product workspace authority.

Every response echoes request and operation IDs. Outcomes are `ok`, `unavailable`, `unsupported`, `refused` or `unknown`. Unknown methods produce a JSON-RPC fault. Known but unregistered module capabilities return unavailable. Owner data and its worst-case JSON escape expansion are bounded before response serialization; oversized owner output returns `unknown`/`owner_output_bound` without content or replay, preserving request/operation identity. This does not prove a module-owned effect was cancelled. Operation status is explicitly unsupported until its authoritative module owner supplies retained state. It must never dispatch a mutation to answer an observation. Request IDs cannot repeat on one connection: each carries the next sequence of its lane, so a connection has no lifetime request count. The server ends a connection after 64 consecutive requests refused before any owner runs; the client limits in-flight requests to 32 and stops admitting while its writer is backpressured. A timeout or loss after dispatch is unknown and never resends, restarts or switches executors. Whether it closes admission is described below. Fatal failure ends an owned child's input, waits five seconds, then stops that exact child; cleanup is confirmed only by a terminal child observation, with a six-second observation budget. Unconfirmed cleanup stays unknown and `close()` reports it. `Client.onEnded` tells the phase in which an owned child was lost with its observed exit; a child whose exit was not seen within that budget is told as `unobserved`, and again if its exit is seen later. Nothing restarts it. Borrowed children are never stopped. Backend cleanup does not prove cancellation of an OS child/provider operation; module journals still own those unknown outcomes.

PID, uint64 counters and sequences use canonical decimal strings (0..18446744073709551615). JSON numbers use IEEE-754 binary64 value semantics in both peers. Bounded integer fields validate the decoded integer value and its range; `1`, `1.0` and `1e0` decode identically. JSON number token precision is not retained: a sub-ULP fraction such as `1.00000000000000001` also decodes to `1`. Decoded non-integers and out-of-range values are refused. Exact uint64 values use decimal strings, independent of JSON number rounding. Timestamps are UTC RFC3339 with up to nine fractional digits. File ranges are UTF-8 byte offsets, never JS UTF-16 indexes. Transport does not add raw filesystem byte-name support. Module adapters own their independent app/contract DTO conversion.

K0 events admit only `changed` and `gap`, binding context, stream and decimal sequence. Authoritative snapshot events are unsupported until the owning module defines the complete snapshot/acknowledgement contract; a generic payload cannot clear staleness. The client rejects old incarnations/regressions and marks gaps stale; an event cannot change its trusted incarnation. A throwing event observer is unsubscribed; remaining observers and frame parsing continue without changing transport or pending outcomes. No event-producing business service is enabled in K0. Authoritative resnapshot/retention, cancellation, durable operation binding and delivery acknowledgement remain module-owned integration work.

## Quit while the engine starts

A start can take long: a large store, a volume that answers late, a predecessor
that still holds the store. Quit ends it instead of waiting it out. While the
desktop checks its own resources nothing was written and nothing was spawned, so
the start ends at once ([`abandon.ts`](../apps/desktop/engine/bridge/process/abandon.ts)). A
spawned engine that has not answered the handshake is sent SIGTERM, also while it
still reads or has not taken its Shell metadata. The engine does not handle that
signal: it ends where it is. Nothing was asked of it, and what
its start had written the next start finishes or removes, as after any kill,
also on a profile no engine served yet. So Quit's receipt and the run marker say
what they said before the start. An engine that had failed by itself, or had to
be killed after the ordinary close's five seconds, leaves the start unconfirmed,
and the trace of the Quit names why: the engine's own failure code, or
one that says that the cleanup is unconfirmed.
Once the handshake answered, Quit drains the engine as before.

## Composition and next read slice

The optional desktop `Outcome.nativeRefusalReason` carries only a closed native
process refusal class from the Computer contract. It leaves `status`, `code` and
operation identity unchanged. JSON clients normalize unknown native-refused
reasons before validating the complete correlated response. The
[operations log schema](reference/operations-log.md#native-process-refusal-diagnostics)
defines its journal projection; no native error text crosses this field.

The optional `Outcome.refusalReason` has one closed value,
`workspace_read_only`. Computer sets it on a refused connector write, edit or
removal only when its sealed approval refused it because, and solely because,
the target workspace is Read only. The original `AUTHORITY_CAPABILITY_DENIED`
or `AUTHORITY_PATH_DENIED` code, refused status and never-retry semantics stay;
the desktop bridge drops the field on any other code.

`apps/engine/cmd/farol` is thin; `boot` wires concrete adapters. `server.New` accepts only explicitly named methods from the canonical schema. A module-owned adapter maps `envelope.Request` to independent module contracts and supplies `desktop.Outcome`. With its methods a module gives what the shared code would otherwise have to know of them: the lane of a read that waits long (`Method.Lane`), and the list of the methods a connector's socket may serve, each with those it needs beside it (`Published`). `boot` joins the lists and hands them to the listener, which refuses a shared method that is not on them. Each connection also serves its own `computer.member.join`, `computer.member.leave` and `computer.member.observe`, which the lists do not check. Module ownership follows the approved package dependencies and explicitly wired owning contracts. The method registry carries read/effect admission only and makes no runtime owner claim. The canonical schema classifies each method as read or effect; generated immutable lookup functions enforce operation identity, and registrations supply only a handler. Effect methods require an operation ID and read methods reject one, but Core supplies no generic durable operation journal: module owners must bind intent durably before effects and reconcile uncertainty. K0 registers no effects.

Computer owns `computer.workspace.read` and all filesystem authority. K1 adds its typed read body/result only after the Computer contract is agreed, then injects disposable trusted repositories through composition. Core supplies the common boundary and never recreates filesystem policy. The existing desktop host chooses the integrated executable; this file does not claim that production uses Go.

## Verification

`node tooling/check-core.mjs` runs generation drift, architecture, root Go race tests/vet, the focused real child-process TS contract tests and strict TypeScript compilation. The repository still requires `task ci:fast` before acceptance. A nested `resources/native/go` module is tested separately whenever it exists; the accepted K0 base predates that release-owned range, so root success cannot qualify it. Go race evidence here is Darwin/arm64 only.

The process/status test compiles the actual executable with `k0-test`, launches a disposable child, verifies its PID/build/profile/incarnation and records round-trip duration. Fixtures qualify hostile wire behavior, not installed application, browser, provider, workspace or update behavior. All processes and test state are owned and disposable; no visible UI is launched.

JSON strings and keys must contain Unicode scalar values. Escaped unpaired UTF-16 surrogates are rejected before Go can substitute U+FFFD; valid pairs, literal backslash escapes and an explicitly named U+FFFD remain distinct valid values. Generated schema validation and the framed decoder share this rule, so a malformed spelling cannot select another path.

The accepted Go in-process contract is a thin owning facade with independent DTOs and explicit mappings; it may delegate to its own application/domain. Neighbors can reach only published contracts through peer adapters. The legacy TypeScript DTO-only contract direction does not replace this Go facade rule. The import guard prevents infrastructure/neighbor leakage. Source review verifies facade delegation, independent DTOs, absence of implementation aliases and explicit mappings.

Malformed owner output is contained as `unknown`/`owner_output_invalid` with exact request/operation/context correlation and no data or replay. Normal bounded replies encode once; invalid output uses one small correlated fallback, preserving the shared pipe for subsequent requests. Canonical operation identity is checked before unavailable/unsupported returns, so missing effect IDs and extra read IDs are refused even when the capability is absent.

`farol-wire/2` carries the protocol 2.0 bounds: 1 MiB frames, depth 32 and 64
consecutive invalid requests (`maxConsecutiveInvalidRequests`). The generator
refuses missing, coerced or different limit metadata, the protocol 1.0
`maxRequests` field and any other major before producing either peer.
Regenerating types alone cannot change framing or admission.

Every request on a connection (the inherited desktop pipe or one connector
socket stream) is sequenced under one random per-connection nonce. Ordinary
requests use `desktop-call:<nonce>:<uint64 sequence>`, starting at 1 with the
handshake. The three registered read-only reciprocal polls (`chat.browser.next`,
`computer.settings.document.next` and `computer.connector.health`) use their own
lanes,
`desktop-poll-<lane>:<nonce>:<uint64 sequence>`. The Go reader keeps only the
nonce, the last ordinary sequence and one counter per poll lane, so state is
constant and memory is bounded by in-flight work. Any other ID is refused as
`unsequenced request ID`; a replayed, out-of-order or skipped sequence, a
foreign nonce or an exhausted uint64 as `invalid request sequence` (`-32600`).
An ordinary sequence is consumed as soon as it is admitted, before handshake,
context, method and identity checks, so a refused request cannot be resent and
the next one stays admissible. A poll is admitted only after its current
context, registered method, closed body and absent effect identity are checked;
a refused poll does not advance its lane and cannot invoke an owner. Operation
IDs remain the module-owned effect fences.

The browser (`chat.browser.next`) reciprocal poll has one reverse-poll queue,
[`pkg/exchange`](../pkg/exchange/exchange.go): eight live browser calls, each
delivered at most once and answered at most once, with the poll and command
deadlines checked again under the delivery lock. The settings lane only waits for
a newer [settings state](reference/modules/computer/settings.md#how-the-desktop-asks);
it carries no command.

Two kinds of call end alone when they are not answered in time: a read that stays
readable, and any call whose caller takes a late answer. The caller gets an error,
and the late answer is checked and handed to its receiver, or dropped without one.
At most sixteen calls of one method that expired alone or still could are out at a
time; a seventeenth is refused before it is sent, and other methods are not held
up. After such an expiry the client asks `core.status` once, for 15 seconds, and one
question is out at a time. Any answer keeps the connection. None ends it, unless a
call whose loss ends the connection is still within its time then: that call may
hold Go's reader, so the question decides nothing and that call decides by itself.
The late answer of such a question is known for what it is.

The answer of any other call is final for somebody. That is every effect without a
receiver, and the methods that are reads by their wire kind but hand something out
once, record something, or have an owner that gives its channel up with the answer:
`expiresAlone` in [`lane.ts`](../apps/desktop/engine/bridge/channel/lane.ts) names them. Losing
such a call ends the connection, and its outcome is unknown.

Go serves one ordinary request after the other. A read without a receiver
therefore waits at least 15 seconds, longer than a save takes, whatever shorter
timeout its caller names. A final call is given those 15 seconds on top of its own
time, up to 30 in all. An absolute host deadline cuts either shorter.

An effect in the list below is not given up at that limit: the client asks the same
question and lets the effect wait until that is settled, at most 15 seconds more. A
question that was out already may end sooner: then it asks once more, and the effect
keeps its 15 seconds.
This holds only for an engine that is there and silent. One whose end is seen, or
whose pipe closes, ends the wait at once. An effect with a host deadline is not
waited for longer, and none is while Quit is under way or an owner's
Stop runs: they hold `hurry()`, which also ends a wait that is already past its
limit.

Wire responses are checked before the host maps a sequenced ID back to its
caller's ID. An unknown outcome is never asked for again by the client.

Caller IDs are checked only against live calls (`duplicate_request_id`); the
`desktop-call:` and `desktop-poll-` prefixes are reserved. The connector client
likewise refuses a live duplicate operation ID and otherwise relies on the
module operation stores. A request refused locally consumes no sequence. A
reconnect is a new client and a new server with a fresh nonce from sequence 1.

Malformed frames, refused sequences, stale contexts, unknown methods and
invalid operation identities are answered with a fault and counted; any
admitted request, including a capacity refusal, resets the count. At 64
consecutive invalid requests the server ends that connection (on the host pipe
the backend exits), so a broken peer cannot spin the reader indefinitely while
a valid stream is unbounded.

Desktop, backend and the connector adapter ship in one bundle. A protocol 1.0
peer is refused before any owner runs: its unsequenced handshake gets
`unsequenced request ID`, and a 1.0 backend refuses a 2.0 handshake as
`incompatible backend identity`. Deterministic regressions serve 12000
ordinary requests and 12000 polls on one Go pipe, more than 6000 ordinary
requests through the framed host client and 10000 on one connector stream, and
cover sequence refusals, the invalid-request bound and reconnects. These are
protocol evidence, not an overnight native or installed-app witness.

Closing or fatally failing a borrowed Client detaches only that wrapper's stream, child and drain handlers, clears its observers and rejects its pending requests. It leaves the owner's child, streams and foreign listeners intact. Owned-child terminal observation and cleanup remain separate.

### What proves a lost effect

Go writes the answer of a request that is not concurrent before it reads the next
one, and the same reader answers `core.status`. So once the question that followed
such an effect is answered, the answer of that effect has arrived before it. The
list `ordered` in [`schema.json`](../api/desktop/v1/schema.json) names the effects
this is relied on for, and both peers are generated from it: Go refuses to serve
one of them beside others, and the desktop waits longer for no other. A new method
gets the longer wait only by being added there. The answer says more than any read
sent afterwards could:

| Effect                                               | Existing read            | What only the answer tells                            |
| ---------------------------------------------------- | ------------------------ | ----------------------------------------------------- |
| `task.registry.*`                                    | `task.registry.read`     | which command made the state; the ticket of a Cancel  |
| `chat.operation.*`, `chat.check.*`                   | `chat.operation.read`    | whether the record is durable; the grant of a Send    |
| `chat.task.submit`, `finish`, `cancel` and `recover` | `chat.operation.read`    | the same, and what the finished task left             |
| `computer.check.claim`, `prepare` and `advance`      | `computer.check.observe` | whether this claim was the first; the right to a Send |

The owners of these effects therefore ask nothing again after a slow answer: they
get it, and nothing is in doubt. `chat.task.prepare` is not in the list: it runs
beside other requests, and no read proves its end. Where Go itself answers
`unknown`, a read proves no more: the registry is fenced and shows its last
committed state, and a ledger record that can be read may not survive a crash. That
doubt stays until another engine has read the files.

### What an ended engine leaves unknown

Main starts another engine in the place of a lost one
([the order of it](startup-recovery.md#an-engine-lost-while-the-app-runs)). This is
what that one can answer by reading, and what it cannot. A request that was
written to the old pipe is never written to the new one, so the outcome of that
one click stays unknown in every row; the table is about the state behind it.
Paths are below `apps/desktop`.

| Place                                                       | Unknown for the owner                         | After the restart                                                                                                                            |
| ----------------------------------------------------------- | --------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| **Resolved by reading**                                     |                                               |                                                                                                                                              |
| `chat/tabs/remote.ts`                                       | whether a task command was saved              | `open` reads the registry and ends every doubt about what it holds                                                                           |
| `chat/ledger.ts`                                            | whether an operation record was stored        | `reopen`, once both journals were recovered; an intent without a result is the exception below                                               |
| `chat/retained.ts`                                          | the saved conversation                        | `reopen` reads the record                                                                                                                    |
| `settings/product.ts`, `engine/bridge/computer/settings.ts` | whether a settings change was saved           | the document of the new link shows it                                                                                                        |
| `connector/{command,remote}.ts`                             | whether the tunnel client runs or stopped     | it ended with its engine; Go settles a saved unknown runtime as it starts, `reset` clears the view                                           |
| `computer/connector/stops.ts`                               | whether an owner's Stop was done              | the new engine is asked for a Stop of its own; until one is done it resumes nothing and Quit stays unconfirmed                               |
| `computer/folder/edit.ts`                                   | an edit whose result was not delivered        | `observe` reads the journal: written, failed, or never admitted. One only prepared stays unknown                                             |
| `chat/tabs/remote.ts`                                       | the context of an earlier version             | the new engine is asked to recover; a summary it does not prove over keeps its fence                                                         |
| **Stays unknown**                                           |                                               |                                                                                                                                              |
| `chat/preview/commands.ts`                                  | a one-shot Send with a stored intent          | not sent again; the shared journal stays closed until the owner resets the conversation                                                      |
| `settings/product.ts` (key)                                 | a key change that ended between its two saves | the fence over the change stays, as after an app relaunch, until the owner enters a key again in Setup                                       |
| `operations/interrupted.ts`                                 | a command or connector call under way         | no result; the notice in Activity is asked of each engine, but not written beside an earlier one that is still kept                          |
| `operations/store.ts`                                       | Activity entries sent without an answer       | counted as lost; those not sent go to the new engine                                                                                         |
| `engine/bridge/computer/evidence.ts`                        | a support report                              | the file may be there; only the owner can look                                                                                               |
| `host/quit/drain.ts`                                        | whether the engine closed in order            | with a successor its close counts; without one Quit stays unconfirmed                                                                        |
| **Held for the dead engine**                                |                                               | let go in the desktop host by `engineReplaced()` of its owner, once that engine is gone and before Chat is admitted again; not in the window |
| `chat/preview/lost.ts` (a conversation)                     | whether its last message left                 | the host admits other ChatGPT tasks; every command of it answers `CHATGPT_CONVERSATION_UNCONFIRMED`                                          |
| `chat/preview/lost.ts` (a preview, an account check)        | nothing: neither sent anything                | the host admits another one; a discard of the lost preview succeeds, a Send of it is refused                                                 |

The window is not told of any of this. It keeps the old conversation, its preview and
the intent that holds a new one off until it is loaded again, so in the same window no
new direct conversation can begin. That is an open gap: no shipped build opens the
direct conversation yet.

A lost conversation is in no journal that the new engine reads, so nothing but the
answers above holds the owner off from a second message, as after an app relaunch. A
one-shot task is different: its stored intent keeps the shared journal closed.

Facts (`host/computer/facts.ts`), holds and plain reads leave nothing: they end with their
engine and are pushed or asked anew.

## Typed contracts

The workspace calls `computer.workspace.read`, `list`, `search`, `catalogue` and `bootstrap` are methods of a protobuf contract, `api/proto/computer/v1/workspace.proto`. `apps/engine/modules/computer/inbound/rpc/workspace` registers them on a `connect.Server` that has no listener, and `boot` opens them there with `rpc.Bind` from an explicit list of procedures. A method that is registered and not listed is served nowhere and is no capability. The option `outer_name` of a method, `api/proto/method/v1/name.proto`, is its name on the desktop wire; two opened methods with one name fail the start.

`api/desktop/v1/schema.json` stays the authority of the wire. The adapter checks a body against it before protobuf decodes it and an answer before it is written, so field names, decimal strings, refusals and their order are those of the wire. An interceptor given to the server in `boot` runs once around every opened method. `envelope.Result` maps a classified error to its outcome, and the module gives a refusal its details; any other error stays unknown. A caller that left is refused until the factory is asked for a lease, also when an interceptor waited in between.

The schema says `json` for `entries`, `matches`, `workspaces`, `instructions` and `complete`. The contract has fields for them, and the adapter checks each value before it is written: an entry by its rules, a match, a workspace and an instruction by its own shape in the schema.

`pkg/invocation` holds what every typed call needs: the body is admitted by its shape, the method is asked once and its answer is checked. A call that ended before its method had the request is refused with the code of the module, or else ends as a cancelled one; after that the method's own answer stands. For a lost answer, or one that does not fit its shape, the kit returns the error, and the module names the outcome: the operation ledger leaves it unknown, and the two archive reads, which have no effect, answer `CHAT_ARCHIVE_UNAVAILABLE`. No error asks a method again.

A message spells itself where it has the members of its shape. A 64-bit number is a decimal, and a member that is raw JSON (`json` in the schema) is `bytes` in the contract: the JSON of one value, which reaches the method without the spaces between its tokens. The kit compares both messages of a method with their shapes when the engine starts, so a member that one side lacks stops the start and not a call.

The stored replies `chat.retired.list` and `read` (`api/proto/chat/v1/archive.proto`) and the ledger `chat.operation.read`, `acknowledge` and `recover` (`operation.proto`) are typed the same way, in `apps/engine/modules/chat/inbound/rpc`. The files of `apps/engine/boot/container` list the procedures that are opened, beside the owner that each serves; the workspace list stands in `boot/container/workspace.go`, beside the connector that takes it.

Run `node tooling/generate-rpc.mjs` after a change of a contract. It needs `buf` and builds the two plugins from the versions in `go.mod`; `--check` compares the committed code with the digests in `api/proto/generated.json` and needs neither. Only `apps/engine/modules/*/inbound/rpc`, `pkg/invocation`, `boot` and generated code may import these libraries.

## K1 disposable Computer read checkpoint

`ComputerReadRequest`, `ComputerReadResponse`, `ComputerReadRefusal`, range and page types of the wire are authored only in the canonical schema and generated in both languages. The adapter in `apps/engine/modules/computer/inbound/rpc/workspace` checks a body and an answer against that schema, converts to Computer's final independent workspace contract and checks exact result correlation; [Typed contracts](#typed-contracts) says how it is opened. Owner/session/task/participant/turn/call/workspace/path values are preserved; task epoch, request generation, byte counts and all page offsets/sizes use uint64 decimal strings. Range length is a bounded JSON integer, 4..262144. The native contract still refuses offsets above its existing safe bound; lossless wire encoding does not broaden filesystem admission.

A refusal preserves Computer's classified code and source with `retry: never`; malformed typed bodies use `invalid_read_request`/`transport`. A valid refusal includes the exact request correlation. Neither requests nor methods carry roots, grants, trusted home or revocation commands. Core adds no Computer policy, filesystem implementation, command execution or journal.

The read receives the trusted context of its owning server. After native disclosure, it measures the complete encoded response with that exact context before the server writes a frame. HTML/control escaping can expand a 256 KiB native result beyond the unchanged 1 MiB frame ceiling. That case returns typed `refused`/`output_bound` from `transport`, with no content, widening or retry; the pipe remains usable.

`tests/native/core/read.go` is a Darwin-only test executable. Its trusted startup composes `accessrepo.New`, privileged Put methods, `filesystem.New(trustedHome)`, `service.New(access, native, clock)` and `contract.New(service)` for a disposable physical root. Test-only startup flags revoke the participant after native IO and drop a read response after handshake. These seams are absent from production modes and the wire. Production `farol serve` continues to leave Computer unavailable. The TS tests run the actual Client through this executable, verify full/ranged UTF-8 bytes and correlations beyond JS precision, root escape, post-read revocation, output expansion, malformed input, stale backend generation, absent backend and response loss without replay.

Focused generation/import fixtures, Go race/vet, real disposable reads and strict TS compilation are preparation evidence. K1 is not installed desktop acceptance, production authority persistence, provider/command parity or Computer R4 acceptance. Prerequisite Computer preparation remains feature-only; aggregate gates and required independent review remain integration work.

K1's Unicode regression supplies a malformed path while an explicitly named U+FFFD file exists in the disposable tree and proves refusal before native IO. Its `--race-refusal` fixture injects Computer's classified native error to qualify route code/source/retry preservation only. The actual changed-file regression belongs to Computer's filesystem tests; this synthetic route vector is not native race proof.

## Stored coding tasks

The ten methods that delegated a coding task from a selected Chat turn, the
selection of that turn and the delivery of a result to a parent were deleted on
2026-12-31; Git keeps them. Coding work starts by handoff. A stored task that
names a Chat parent, or a stored delivery action, is still read, is left out of
the handoff and the owner's list, and keeps what it occupies.

No launch composes a Claude process for a task. The unconnected launch path
was deleted on 2026-12-31; Git keeps it. A stored task whose provider is
`claude` is still read.

The native profile layout includes a separate private `task` child, held by the
same qualified profile lifetime. First provisioning creates it; opening an older
profile without this child fails instead of repairing or migrating it. Its
physical metadata creates no task, active admission or process permission.
Existing profile update/recovery must be qualified separately before deployment.

The existing Settings publication carries raw parsed settings facts and the
sampled clock as facts of the source. The Go Task
[current-source owner](reference/modules/task/inbound/peers/currentsource.md) derives
the saved host/model source inside that same publication. The former positive `taskCodex`/`taskCodexRead` ingress and active
TypeScript eligibility projection are retired. Original grant dates and policy
digest remain exact; missing/stale provenance stays absent and derivation errors
refuse publication. Settings changes use the Go Task comparison and existing
Computer projection, then await the negative fence before saving. Only exact
successful readback is published. Failed host writes retain the desktop's
in-process withdrawal across recovery reads; durable restart reconciliation
remains separate.

The concrete Codex client requires an immutable dispatch check at the physical
mutation write boundary; service checks alone cannot cover later provider
qualification waits. The transport also retains the originally qualified
connection and account-notification epoch: a change observed while waiting for
the write lock or the guard prevents a new write. These are pre-write checks, not
atomic remote cancellation. A partial thread creation retains its original
lineage and is not retried through another client.

## Chat and Computer

A Chat turn has no Computer attachment of its own. ChatGPT reaches the Computer
only through the connector, whose session admits one participant and leases each
call ([who admits a participant](reference/modules/computer/access.md#who-admits-a-participant)).
The former `chat.computer.*` methods, their relay and `ChatComputerBridge` had no
desktop caller and are gone.

What Chat still shares with Computer is its running owner: `ShareChat` in
`apps/engine/boot/container` gives the read intents of a started root the Chat host
of the same root, and refuses any other. `ReadIntent.Current()` is the live
projection of the turn promoted from that intent; it is absent once the turn has
ended. The lifecycle keeps the durable `request-computer` and `resolve-computer` journal
entries, because an older journal can hold them.

## Controlled normal desktop Chat

The current ordinary typed Chat witness is source
`56ed39412082b943dc72ba1860c15de1fad102c0`, build
`36631f24990c837d31cf2317642deb1564acc22123dc5160475916ef4fd34fd9`,
paired unsigned app digest
`87c88f8b035a4d520334ca5ab3e356901a05430ad509efcd310d74c650e614bb`.
The pinned Dev build used typed input and a history reopen. Actual React **Check account**, **First message** and
**Use this account and send** reach the existing Go resolver, private account
approval and conversation owner without a workspace, file read or Computer grant.
The same client owns useful early output, retained result, explicit ACK,
settlement/release and Follow in the same provider conversation.

The exact native run passed both turns, ordinary Quit, one same-profile/build
successor, and React reads of both original saved answers. The independent ledger
ended at two attempted/accepted Sends and six synthetic account GETs. Exact
original inspect/start commands returned retained replies; a changed prompt was
refused. Those probes did not change the provider ledger, journal, configuration
or current turn. There were 159 independent Computer observations with 35 retained
stage snapshots, all showing zero grants/participants and unchanged physical roots.
These observations do not instrument every transient native operation.

Both children exited 0 without a signal, Go drains and run-marker removal were
confirmed, and the disposable site/profile were removed after known cleanup.
All 42 recorded window sets were hidden and unfocused. Package verification,
relocated verification, Dev preflight and final source/artifact re-attestation
passed. Receipt `go-core-startup-0e95b53e-6121-4674-8e99-6c6218a4e4aa.json`
and command exit 0 bind this evidence to the paired Dev bytes. It does not qualify
an installed runtime or a live provider.

The full aggregate at `f976b4fd` passed 8,487 main tests, 388 React tests,
164 protocol/architecture tests, Go root/nested race/vet, generation/import,
strict TypeScript, lint, formatting, Hunt, output and secret checks. The later
changes are harness-only: a reviewed typed diagnostic fix passed 19 focused tests
and 1,303 offline checks, and preflight was corrected to bind an erased type-only
file through the whole source tree rather than the runtime input ledger. The
earlier `bd9ebf42` package passed packaging but failed that preflight before any
profile or application launch; it remains separately preserved and unlaunched.
No runtime-input, source-tree or startup validation was relaxed. These bounded
reviews and checks are not full-range R3/R4 cutover acceptance.

The preceding file-derived witness remains preserved at source
`e31c636346c4bfddf390d3959ba54ff9383a352d`, build
`4c66385bd417ec55c9adc61dec62cde8978159755a13b8f25afe9350b56d4b5e`,
paired unsigned app digest
`4fd8d6105e44f75e1a3d57c63a43722b3d22cc46731b43bd9901a68524b9f5a7`.
It passed the two-turn journey below, confirmed ordinary Quit, then one new
backend generation in the same profile/build. Actual React **Load saved answers**
and **Read turn** controls discovered and read both original result IDs and exact
113/98-byte answer bodies. The successor's journal and configuration stayed
unchanged during those reads. The fixture ledger stayed at two attempted and
accepted Sends and six synthetic account GETs, including Home remount and the
second clean Quit. No live turn, composer or Follow authority was restored.

Both exact children exited 0 without a signal, Go drain confirmed, run markers
were removed and disposable roots were removed only after known cleanup. All 49
recorded window sets were hidden and unfocused. Relocated package verification,
Dev preflight and final source/artifact re-attestation passed. Local receipt
`go-core-startup-323443b8-634a-44ca-9692-b4c408ce4ee1.json` records the run;
the command exited 0. This launched the paired attested Dev bytes, not the
packaged app or an installed runtime.

The complete bounded aggregate at `e31c636` passed 8,361 main tests, 330 renderer
tests and 164 protocol tests, plus Go root/nested race and vet, generated bindings,
import rules, strict TypeScript, lint, formatting, Hunt, output and secret checks.
Narrow independent review found a bootstrap-recovery cache invalidation gap;
eight regressions failed the old code, passed the correction at `35cd4b9`, and
its targeted recheck was clear. The source and harness reviews are not formal
full-range R3/R4 acceptance. The first aggregate's sole failure was a missing
explicit IPC test inventory entry; `e31c636` added the already guarded history
channel, and the full rerun passed.

The earlier one-lifetime witness remains preserved at source
`05ffee490ec8c413372a472ac982338fa01ffbf1`, build
`4d4e044ba711d8a19f030203b03e0eaecf8e93f407c738b2a85d12f12bacdf93`.
Its paired unsigned app digest is
`b2b632ba495f4acda911dbbc6a19a3a817674ff51f5a7b8a36b774812274c99a`.
Package build, relocated standalone verification and exact Dev preflight passed.
The actual normal-entrypoint Dev run passed both turns and **ordinary clean
Quit**: the exact Electron child exited 0 without a signal, Go drain confirmed,
the run marker was removed, and disposable fixture cleanup completed. The
independent ledger recorded exactly two accepted Sends and six synthetic account
GETs. All 38 recorded window sets were hidden and unfocused. The terminal journal
was v3 with both retired turns and durable result publications.

Local native receipt `go-core-startup-bb5ed032-ba0b-486a-a784-934c4ad89cc3.json`
records this run; the command exited 0. Production behavior was covered by the
complete aggregate at `44f77aa`; the later `05ffee4` change updated only the
offline harness/documentation, with 1052 witness checks and 15 focused tests.
Narrow independent source reviews found no P1/P2 findings. This is not full-range
cutover, live-provider, installation, app-restart or historical UI acceptance.

Earlier source `5724af71e3bd8f97b6d5de8e594723998615a566` passed the controlled two-turn
journey through normal `main.cjs`, the real Go child, physical browser adapter and
React Home UI. The pinned Dev candidate used the
loopback behavioral site, synthetic account and an explicit Dev-only control and
settled-output profile. The test-side generator withholds future output and
counts physically accepted Sends independently of the production adapter.

Both turns exposed useful Markdown text at stream cursor 4 while generation was
still incomplete. Each final result reached cursor 9, survived Home remount,
remained unacknowledged until the actual ACK button was clicked, and then acquired
independently read Go journal evidence for acknowledgement, settlement and release.
Follow preserved the provider conversation, profile/backend, original owner,
session, task/epoch and participant. It used a new turn/operation and generation.
The first result remained retained after the second; the ledger ended at exactly
two attempted and accepted Sends, with no extra Send or implicit ACK on remount.

That earlier preserved build is
`469b1ffdbb5cc8d9c658d6d237b80714fdad0763074d2539dccecb7e0fcbc5a4`.
The paired unsigned app was built and independently verified with artifact digest
`fcc156705c3d9b10780d9e6b6694c353b73950f3af0db92edb771c25fef0751b`.
This witness launched the attested **Dev candidate**, not an installed app.
Local native receipt `go-core-startup-92285d32-ec76-4041-8866-4ab48f37cc4f.json`
separates the passing journey from the failing exit: the original Electron child
exited 0 without a signal, but ordinary Quit reported `go-core` unconfirmed.
The harness returned failure and retained/quarantined its profile; that profile
must not be reopened or its operations replayed. No clean-retirement, restart
restoration, current-provider or full hermetic-containment claim follows.

The current presentation retains canonical Markdown as literal text. A raw-prose
expectation incorrectly rejected escaped punctuation in the earlier witness.
The oracle now uses independent expected Markdown kept outside the provider
scenario; production receives no expected answer. Focused evidence includes:

| Layer              | Executable check                                                                                             | Boundary                                                                       |
| ------------------ | ------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------ |
| React / controller | `apps/desktop/renderer/chat/readonly/ChatReadonly.test.tsx`, two automatic polls through the real projection | Cursor 0 → 1 → 4, useful text while running, one Send, no result ACK or Follow |

Earlier memory-only candidates retained answers within a backend lifetime.
Current source composes the bounded native result store, with the same
8192-byte answer limit, 1024-result limit and 8 MiB aggregate payload limit.
Exact terminal publications enter journal v3 and clean-retirement receipts;
retirement re-reads the original bytes and metadata before publication. No
result, ACK, settled worker or Send authority is inferred from orphan files.

`tests/engine/history_test.go` exercises actual Go startup, two
completed and acknowledged turns, retirement/ACK and two successor boots,
including an empty intervening retirement. Both original results remain exactly
readable from storage; successor browser-command count is zero. Browser
observations are an explicit fixture; the processes and their exits are real. A
missing or corrupt store refuses startup without repair
(`tests/integration/retirement`). These tests also exercise
current-authorized lookup and read through normal boot and the typed Desktop
API. The actual app witness above supplies the separate Electron restart and
React read boundary. Open never creates an absent result store, so older
memory-only profiles have no automatic migration path.

History discovery traverses the existing fully validated handoff chain. It pins
the exact consumed head, keeps original owner/profile/turn/result identity across
empty intervening retirements, bounds pages to 32 and completed entries to 1024,
and refuses gaps, uncertainty or crossed roots. Boot mints read authority only
after normal startup succeeds and closes it before retirement. The current read
lease is checked after acquiring the handoff gate and before disclosure. Reading
returns original delivered result bytes; it cannot mint a live handle or Send.

The named Desktop read methods are `chat.history.list` and
`chat.history.result`. Their generated schema digest is
`05a6a29594e7f1b43335bfa6e9ef0a4c6cde837825718d89b16f4a746ccd999d`.
The narrow preload projection and React Home view keep bodies out of Activity and
command intents. Context withdrawal, runtime gaps and failed/incompatible
bootstrap invalidate cached text and pending replies, including recovery with the
same context. History actions remain explicit; remount does not issue reads.

| Layer                                    | Executable evidence                                                                                                                                                                                                                                                 | Covered source or artifact / remaining boundary                                                             |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| Pure authority and closed history policy | `apps/engine/modules/chat/app/services/history/service_test.go`, `apps/engine/modules/chat/app/services/history/list_test.go`, `apps/engine/modules/chat/app/services/history/read_test.go`, `apps/engine/modules/chat/app/capabilities/history/capability_test.go` | Current reader scope, guard-wait revocation, late outcomes, original receipt identity; no native host claim |
| Native repository                        | `apps/engine/modules/chat/infra/repos/handoff/disk_test.go`, `apps/engine/modules/chat/infra/repos/handoff/write_test.go`, `apps/engine/modules/chat/infra/repos/handoff/inventory_test.go`                                                                         | Real disposable files, roots, complete chain, missing/corrupt/unknown fences; no Electron process claim     |
| Normal Go boot and wire                  | `tests/engine/history_test.go`, `apps/engine/modules/chat/inbound/rpc/history/`, `gen/desktop/v1/wire_test.go`                                                                                                                                                      | Two original results through two successors and exact typed mapping; browser facts are fixtures             |
| Desktop and React                        | `tests/unit/chat-history-{bridge,view,wire}.test.ts`, `apps/desktop/renderer/chat/history/*.test.ts{,x}`, `tests/renderer/chat-history-controller.test.ts`                                                                                                          | Current context, bounded payloads, no effect commands, cache/late-reply invalidation; no native focus claim |

Production translations and output profiles remain
unqualified. External Responses new-user-turn delivery/settlement and selected
Codex compatibility are separate from this UI journey. No second registry or
model engine is added.
