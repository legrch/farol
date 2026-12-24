# Desktop/Core checkpoint K0

> Current UI note (2026-10-22): the Setup and Settings redesign retires the
> Diagnostics page and its standalone Chat/account/history acceptance forms.
> Their renderer components and component-only tests are removed; backend, IPC,
> controller and retained-result capabilities remain. Historical witnesses below
> still describe their pinned candidates, not the new Setup UI. Native journeys
> that require those forms or their old source-input paths must be migrated and
> qualified against the current UI before they can provide new acceptance.

K0 is an additive backend foundation. The installed Electron application still uses its existing backend. Only the trusted host imports `apps/desktop/bridge/client.ts`; React and remote pages do not receive this client or its pipe.

The accepted Go migration layout places the Core-owned host client, framed decoder and generated TypeScript wire under `apps/desktop/bridge`. This is the explicit migration exception to the legacy `src/` source layout. `tooling/tsconfig.desktop-core.json` makes these modules direct strict compiler roots, independently of test imports. Desktop owns the trusted Electron host integration point and its frontend directory move; K0 supplies the importable client and disposable process witness. Lead owns reconciliation of repository-wide layout instructions during integration.

Run `go build ./apps/engine/cmd/farol`, then `farol serve --profile <id>`. [`apps/engine/modules/computer/command/launch`](../apps/engine/modules/computer/command/launch/serve.go) parses and checks the trusted launch flags and the one optional descriptor; `boot` registers it and composes the server. The build owns `boot.BuildID`, set with `-ldflags "-X github.com/legrch/farol/apps/engine/boot.BuildID=<accepted-build-id>"`; development defaults to `development`. The host launches the exact accepted executable with inherited stdin/stdout pipes. Each process generates a fresh 128-bit random incarnation. The Go serve API owns closable input/output pipes and closes both exactly once on every terminal return; context cancellation closes those exact endpoints to interrupt idle reads and blocked writes, and passes the same context to the module handler. Module journals still decide OS/provider cancellation outcomes. The CLI lifetime follows its inherited pipes. K0 does not implement an endpoint discovery service, global per-profile lock, app installation, automatic restart, or MCP socket attachment.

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

| Case                         | Executable evidence                                                                                                                                                                                                                     | Layer and scope                                                                                                      | Remaining boundary                                                                      |
| ---------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------- |
| C06 useful output            | `TestReadIntentPromotionRetainsActualOwnerThroughUsefulResultAndFollow` in `apps/engine/modules/chat/app/services/lifecycle/intent_test.go`; `TestReadIntentSameOwnerPromotionAndFollow` in `tests/integration/task/readintent_test.go` | Real Go owners with controlled ports; useful output, retained result and same-conversation follow-up                 | Normal provider browser and selected Responses client                                   |
| C07 independent expectations | `tests/e2e/fixtures/go-read-discard-witness.mjs` self-tests plus the pinned packaged harness above                                                                                                                                      | Independently observed journals, preview metadata and physical Send ledger                                           | Duplicate actual Send/browser-generation sensitivity belongs to the Send journey        |
| C08 policy ownership         | `TestAReadOnlyTaskIsSentOnceOverTheRealOwners` in `apps/engine/boot/container/readintent_test.go`; packaged read/Discard above                                                                                                          | Framed Go composition and actual normal host/Go lifecycle                                                            | Full browser-used queue/cancel/release journey                                          |
| C12 one active owner         | `TestReadIntentRevokedDuringVerifyNeverPhysicallySends` in `tests/integration/task/readintent_test.go`; no-fallback branch in normal preview and packaged Go journal witness                                                            | Ingress/direct-handle revocation test; final guard removal fails owning regressions; normal read succeeds through Go | Other Computer mutations and explicit legacy-build implementation have not been retired |

These rows map only the current slice. They do not mark the complete C01–C12,
M01–M12 or React R01–R45 obligations accepted. Local native execution also does
not prove containment across every browser, Node, Go and child-process network
path.

## Owner Settings listing through Go

Package and harness source `9671a21d8c359e6dbd5725c48ac6dcf7302b2a77` passed
normal production startup, Settings Verify / Check folder / List folder, and
the read-preview / Discard / Quit / same-profile reopen journey above. Build ID:
`b7440f0e470ab0d166c4a8891fd23674c288344affd156cdc8294da82dbcc560`;
artifact SHA-256:
`69db6c53cbe3a9fde30433cd5f92021af90890292ae6844f01db8a105db2f626`.
The unsigned preview identity and version are unchanged. The package is preserved
separately from f118; neither is a new installed or published release.

In that package all three normal Settings handlers called
`computer.settings.list`; they now ask the
[folder owner](reference/modules/computer/folder.md) through `computer.folder.*`.
The Go app service obtains current owner approval from the same native Computer store,
checks the exact publication and physical directory identity, applies exclusions
and bounded entry validation, and rechecks authority before disclosure. A fixed
15-second lease is not extended by repeated callbacks. No synthetic Chat Turn,
Task or participant supplies owner Settings access. The wire handler allows
withdrawal to complete while native listing is pending. A refused, malformed or
unknown Go response does not invoke a TypeScript listing fallback.

The exact packaged witness used ordinary preload configuration commands. It
observed the Computer store, Chat journal and physical roots independently before
and after each command: zero retained participants and zero Chat writes until the
subsequent real read-intent admission. Verification advanced the approval revision
without changing its generation or scope. The returned list contained only the
synthetic canary; built-in exclusions hid `.ssh` and `.env`. Both ordinary Quits
had exact exit 0, no signal, confirmed drain and removed run markers. The fixture
recorded zero attempted/accepted provider Sends. All windows stayed hidden and
unfocused; the successful disposable profile was removed after known cleanup.

Local evidence is
`_output/evidence/go-core-startup-f65297f4-50ac-402a-9032-3a0e1f8ba940.json`.
The harness has 723 browser-free checks. On the exact source, `task ci:fast`
passed 7,100 main tests, 125 renderer tests, 164 protocol tests, root and nested
Go race/vet, generated/import/type/style/Hunt/output and secret checks. Independent
source review closed two Settings findings after their regression-backed fixes;
this is not formal acceptance of the complete outstanding migration range.

| Obligation                               | Executable evidence                                                                                                                                                                                                       | Boundary and remaining witness                                                                                                                                                                               |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| C08/C12 owner policy and normal Go route | `TestSettingsListUsesPublishedOwnerWithoutChatAdmission` and `TestSettingsListWireWithdrawalWhileNativeWaits` in `tests/integration/computerroot/computersettings_test.go`; exact package above                           | Real framed Go owner plus normal packaged host. Removing concurrent dispatch makes the withdrawal test fail. Other Computer operations remain separate cutovers.                                             |
| Final current authority                  | `TestFinalWithdrawalAndPolicyChanges` in `apps/engine/modules/computer/app/services/browse/list_test.go`; `discards a completed listing if host withdrawal crossed its response` in `apps/desktop/core/authority.test.ts` | Pure app and host boundary; omission of the final owner callback fails the owning regressions. Native withdrawal during a packaged List remains a higher-boundary witness.                                   |
| C07 independent expectations             | `tests/e2e/lib/computer-settings-witness.mjs` plus exact packaged report above                                                                                                                                            | Independently read durable state, physical roots and fixture ledger. No transient admission counter or reply-level executor attestation is claimed; source mapping and package identity establish the route. |

Older unbound folders require explicit binding before
inspection; binding alone never records successful verification. This witness
does not qualify custom exclusions, direct denied reads, edits, shell/Git, live
provider admission or complete network containment. React Chat still lacks a Send
surface, and the normal Go Send path deliberately refuses until its legitimate
account/model/control-profile producer is qualified.

## React guarded edit and retained Go result

Packaged source `04f4f2ad378c0dfb2489134f0b6fc6c47f179508` passed the normal
React/Go guarded-edit journey on 4 October 2026. Build ID:
`64bf86ec797b207f85c59c5ee20e77a2c949b02a7c1f83d702d684c1df7d8924`.
Artifact SHA-256:
`39e9f112046092e1982cd9b540444ed1a243b5dabcb6240034b5c68c1ff404cf`.
It remains unsigned `io.github.legrch.farol`, version `0.1.10-owner.beta.1`,
build `12`. It is a local candidate, separate from the installed access hotfix;
no installation, release or live-provider qualification is claimed.

Harness `a4fb1a98f41f6df54c4bf0605a5251859bbe149d` used the existing startup
fixture with `--run-native --reopen --settings-edit-mutation` and exact
package/source/build/artifact pins. Normal configuration granted and verified a
disposable write workspace. Actual React **Prepare edit…**, **Old text**,
**New text** and **Apply edit** controls performed one unique replacement.
Independent reads found 94 resulting bytes, the expected before/after hashes,
and exactly one canonical owner-v2 record. There was no synthetic Task,
participant, Chat turn or legacy TS mutation record. A duplicate of the known
successful operation was refused without another file or journal change.

The first ordinary Quit deliberately left result delivery pending. The same
package and physical profile reopened with a new Go generation, retaining the
original operation, workspace, path, generation and before hash. Actual UI
**Observe existing edit** and a normal read-only observation returned that exact
retained receipt. One React **Record result delivery** click removed the notice,
cleared pending delivery and advanced configuration revision once. File and
mutation journal stayed unchanged after observation, ACK and both Quits. Both
original child processes exited normally with code 0, no signal, confirmed drain
and removed run markers. Every test-owned window stayed hidden and unfocused;
the independent site ledger counted zero attempted and accepted provider Sends.
The successful disposable profile was removed only after confirmed cleanup.

The local report is
`_output/evidence/go-core-startup-080e3a8a-e8fc-44eb-9c4b-2e860bfd1d21.json`.
Its packaged source and harness source are separate identities. The harness has
945 browser-free checks, including 105 mutation checks. Frozen source `d11984a`
passed `task ci:fast`: 7,491 main tests, 253 renderer tests, 164 protocol/architecture
checks and the Go race/vet/static gates. The subsequent narrow transport fix
passed 81 affected tests, strict TS/lint/format and independent source recheck.
Removing its prewrite proof caused the owning regression to fail; restored bytes
passed. These are scoped checks, not formal acceptance of the complete cutover range.

Go owns native edit execution and retained observation. New native profile/2
provisions its isolated mutation journal. Existing profile/1 is not migrated and
cannot silently enable the writer. An unknown or memory-only mutation prevents
clean retirement; a durable terminal result may survive a clean same-build
restart before UI delivery is acknowledged. The operation identity remains
consumed. A proven local transport refusal before dispatch preserves verification;
a missing record after an uncertain response or new host lifetime is insufficient
to infer non-admission. There is no error fallback from Go to TS execution.

In that historical package, pending delivery and ACK policy still belonged to the
temporary TS configuration service. The newer [Go delivery witness](#go-owned-settings-delivery)
qualifies that policy cutover. Historical pending records still need their reader.
The historical witness does not qualify Go ACK,
legacy-profile migration, cross-build update, all conflict/revocation/failure paths,
create/write/shell/Git journeys, native focus or hermetic network containment.
Normal Chat Send still requires qualified model/control composition.

| Obligation                                   | Executable evidence                                                                                                                                  | Exact layer                                                                                | Remaining boundary                                                |
| -------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------ | ----------------------------------------------------------------- |
| Exact-hash edit and retained receipt         | `TestNativeSettingsMutation*` in `apps/engine/boot/container/settingsmutationnative_test.go`; `mutationEffectWitness` and `--settings-edit-mutation` | Native Go module plus this exact packaged React/Go happy path                              | Packaged conflict, revocation and uncertain publication witnesses |
| No repeated edit after transport uncertainty | `tests/unit/go-settings-mutation.test.ts`; `tests/unit/core-host-context.test.ts`                                                                    | Closed transport and serialized in-memory pipes; branded-proof sensitivity failure         | Broader native timeout/cancel/reconnect matrix                    |
| Result retention versus UI delivery          | `mutationReplyWitness`, `mutationUiAckWitness`, `mutationTerminalWitness` in `tests/e2e/lib/settings-mutation-witness.mjs`                           | Same-package ordinary Quit/reopen and actual UI ACK; independent file/journal/config reads | Go-owned pending/ACK and cross-build recovery                     |
| C07 independent expectations, partial        | `mutationEffectWitness` self-tests reject changed identity, hash, journal, duplicate records and fabricated task metadata                            | Browser-free oracle sensitivity plus independently read packaged facts                     | Provider generation/DOM variants remain separate                  |
| C12 one active owner, partial                | Normal source-selected Go Apply/Observe, host no-fallback tests and no TS record in this packaged witness                                            | Source/transport plus normal packaged Go route                                             | Go-owned delivery policy and remaining shared Computer routes     |

### Retired Settings TS execution

Source `1279490f85c1a0faef3e3f0837010a7c15eb6afe` removes the former Settings
Task/participant executor and the unused TS edit-snapshot adapter. Prepare and
Apply require the normal Go owner, including in development; a build without
that owner refuses them.

The same React edit, unacknowledged Quit, same-profile reopen, retained Observe
and UI ACK journey passed again on that exact source and package:

- Build: `0d409da67a9a3cc0082b4d42942b2250bb25fcfe4eb6655d1fd30488dd227c6d`.
- Artifact SHA-256: `9783ab190c21613389c1be0122ba17ccd5dd9b2751650c37456569cc306e221e`.
- Local report: `_output/evidence/go-core-startup-9b38ece4-40b7-4ea6-89c3-0ebc2a909f80.json`.

There was one measured edit, one owner-v2 record, zero attempted/accepted provider
Sends, two confirmed normal exits and no extra file/journal change after
observation or ACK. Every test-owned window stayed hidden and unfocused. The
successful disposable profile was removed after confirmed cleanup. Package
`04f4f2a` remains separately preserved; neither package is installed or released.

The historical v1 reader uses existing-only, bounded reads. It never creates a
missing directory, repairs permissions or sweeps an uncertain temporary file.
Unsafe records and detected changes return unavailable. The focused legacy tests
cover symlink, hardlink, FIFO and mode refusal, unchanged receipts and temporary
publication preservation. Restoring the old effectful `load` makes four
preservation regressions fail; restoring the corrected bytes passes. Absence of a
historical record still does not independently prove that no old effect occurred;
concurrent directory swaps are not native-qualified by these static fixtures.

Frozen `1279490` passed `task ci:fast` (7,508 main tests, 253 renderer tests,
164 protocol/architecture checks and Go race/vet/static gates). The focused
retirement checks and narrow independent source review also passed. C12's
Settings execution-alternative removal is closed at this package boundary;
Go-owned delivery was qualified later as described below. The shared Computer
routes and complete cutover review remain open.

### Go-owned Settings delivery

The TypeScript bridge bounds only live work. In
`apps/engine/modules/computer/app/services/delivery`, `Delivery` owns the backend
lifetime's publications and receipts and its `Service` owns the attempts; both
admit at most 4096 Apply operation IDs (`delivery.MaxAttempts`). Beyond
that they refuse a new Apply and never execute one twice. Removing that lifetime
cap is separate work. `apps/engine/modules/computer/desktop/settings` owns the wire routes
and the mutation owner they run over; `apps/engine/boot/container/settings.go` only composes that owner.

Packaged source `bef6d56dba4dab91743a9a00a450b91bca451094` passed the normal
React edit, unacknowledged Quit, same-profile reopen, retained Observe and
**Go-owned ACK** journey on 5 October 2026:

- Build: `05a909b31771607ad6ff1fd574b0ed6ae0993354b68dd4739b991a5fe473d5d3`.
- Artifact SHA-256: `6a75463930b99d5260a3c376dfb70766015b47a2a547c4f298f38869104d9b97`.
- Report: `_output/evidence/go-core-startup-cfc89a8d-284a-4697-a882-0f4ec1015969.json`.

The package remains unsigned `io.github.legrch.farol`, version
`0.1.10-owner.beta.1`, build `12`. Package verification before and after the run
bound the unchanged artifact, complete source tree and sealed Go executable.
The harness and package use the same exact commit. No installation, update,
release, live-provider or native-focus qualification is claimed.

Actual React Prepare/Old text/New text/Apply controls caused one replacement
from 92 to 94 bytes and one owner-v2 journal record. The original operation,
profile, workspace, generation, before hash and microsecond timestamp survived
ordinary Quit and reopen. Go retained the result and offered a new live receipt
for that original pending tuple. Actual React **Record result delivery** called
Go ACK, cleared pending delivery and advanced the configuration revision once.
Independent file and journal reads found no second edit after duplicate refusal,
observation, ACK or either Quit. No synthetic Task, participant, Chat turn or TS
mutation record appeared. Both original children exited with code 0, no signal,
confirmed drain and removed run markers. All owned windows stayed hidden and
unfocused. The independent site ledger counted zero attempted and accepted
provider Sends. Successful disposable roots were removed after known cleanup.

Go now owns pending admission, the one-use execution permit, result offers and
exact receipt acknowledgement. The host pumps typed read/conditional-replace
commands through the same configuration writer; it does not own delivery policy
or another mutation engine. The writer preserves unrelated fields and enforces
the original deadline immediately before publication. Lost, late or crossed
storage outcomes permanently fence that lifetime. An acknowledged uncertainty
warning can clear the UI obligation but cannot settle execution or retirement
uncertainty. An edit stays fenced until its own folder, and retirement until the
folder of the uncertain edit, has passed a check after the warning; the check of
another folder settles nothing of that one. The uncertain edit stays unknown and
is never sent again. Normal retirement freezes delivery, reconciles original
pending work, then quiesces the storage pump before the existing handoff.

Existing profile/1 is not migrated and cannot enable the new writer. Historical
TS pending records retain their existing-only observer and ACK path. Cross-build
recovery, the complete packaged failure matrix and measured network containment
remain unqualified.

Frozen production source `8644de8` passed `task ci:fast`: 7,770 main tests
(4 skipped, 2 todo), 253 React tests, 164 protocol/architecture tests and root/
nested Go race, vet and static gates. Four real host/Go-process/config/native-file
integration tests include retained unACKed Quit/rejoin and Go ACK. Independent
source review of `a2ac864..8644de8` found no actionable P1/P2. The only subsequent
change in `bef6d56` corrects the harness's millisecond-only timestamp assumption;
956 browser-free checks and narrow independent recheck passed. The old witness
fails the nanosecond regression. These results do not replace formal review of
the complete outstanding cutover range.

| Obligation                                       | Executable evidence                                                                                                                                                                                                                                                                                                   | Layer and source                                                                                                               | Remaining boundary                                                              |
| ------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------- |
| One pending admission and one original effect    | `TestConcurrentBeginOnePending`, `TestOriginalEditAndSingleConsumedAttempt`, `TestRestoredPendingObserverOnlyAndOriginalGeneration` in `apps/engine/modules/computer/app/services/delivery/service_test.go`; `TestSettingsDeliveryRootApplyThenExactACK` in `tests/integration/computerroot/settingsdelivery_test.go` | Pure/injected ports and framed root at `8644de8`; exact packaged happy path at `bef6d56`                                       | Full packaged conflict/revocation/cancellation matrix                           |
| Exact result offer/ACK and permanent uncertainty | `TestOfferAndACKExactReceipt`, `TestACKNeverClearsNewOrForeignPending`, `TestLostACKPermanentlyFencesDespiteLaterReadback`, `TestOutcomeRetentionAndUIACKCannotSettleEffectFence`                                                                                                                                     | Pure Go app at `8644de8`; real-process rejoin in `tests/integration/go-core-startup.test.ts`; packaged normal ACK at `bef6d56` | Cross-build migration and storage/power-failure qualification                   |
| Typed mechanical adapter, C08 partial            | `apps/desktop/bridge/settings.test.ts`                                                                                                                                                                                                                                                                                | A scripted peer only: no core, no file and no crossed ACK                                                                      | Browser worker allocation and provider Send policy are separate C08 obligations |
| Independent evidence, C07 partial                | `mutationEffectWitness`, `mutationUiAckWitness`, `mutationTerminalWitness` and their self-tests in `tests/e2e/lib/settings-mutation-witness.mjs`                                                                                                                                                                      | Independent file/journal/config reads and exact `bef6d56` package, not an independent Go RPC counter                           | Streaming oracle, DOM corpus and provider generation remain separate            |
| One normal Settings owner, C12 partial           | `TestSettingsDeliveryRootRestoredMissingRecordNeverExecutes`, bridge no-repeat tests and source-bound `--settings-edit-mutation`                                                                                                                                                                                      | Normal Go pending/offer/ACK route plus negative source tests                                                                   | Packaged qualification                                                          |

## Owner Settings edit snapshot through Go

Packaged source `f398f9c15b7960351057b7647ebb055820f05d4d` passed the normal
host/Go edit-snapshot path on 4 October 2026. Build ID:
`df54f25d1653527c9f81430165b3a89aeb1602fdee098169c41966964eddbc1a`.
Artifact SHA-256:
`95b7829b5d6a743877d3e4e299afd26f34ed9e486bcd13b5c23e2eb4eecb7e59`.
It is unsigned `io.github.legrch.farol`, version `0.1.10-owner.beta.1`, build
`12`. Matching version metadata does not make it the separately installed access
hotfix from source `569bd4d`. This React/Go package was neither installed nor released.

In the package below, the source-selected `computer.settings.snapshot` route, since removed,
performed one full Go native read under the current owner approval, with a fixed
lease of at most 15 seconds and final publication/policy checks. Its closed reply
contains only root identity, relative path, raw byte count and SHA-256. It admits
no Chat task or participant. Normal `computer.prepare-workspace-edit` used this
route; it now asks the [folder owner](reference/modules/computer/folder.md)
(`computer.folder.prepare`, then `preview`), which takes the same snapshot in
process. Full
snapshots are bounded to 256 KiB; larger files are refused, never silently paged
or truncated. The native digest includes any initial UTF-8 BOM and line endings.

Harness `0d4296d1bc9149aea143f43b4af26d7cc1ca0bd4` adds `--edit-snapshot` to
`tests/e2e/go-core-startup.e2e.mjs --run-native --reopen --read-discard --read-account`,
with exact source/build/artifact pins. It uses the existing disposable UTF-8 canary
and controlled site. Ordinary configuration commands grant write access, verify
the folder, prepare the snapshot and cancel that exact preview. Independent file
reads confirm 92 unchanged raw bytes and digest
`d5316fef7f10cd316d10cffc1c85f80e5860b7e8559b3ef0ae52eee40a409ed6`.
The retained profile/root/generation, participant map and Chat journal remain
consistent. The harness then restores read access, verifies it and completes the
React account/Discard/reopen journey described below, with account GETs exactly
0 → 1 → 2 and zero attempted/accepted Sends. Both ordinary Quits observed exit0,
no signal, confirmed drain and run-marker removal. All windows stayed hidden and
unfocused. The successful disposable profile was removed after the final Quit.

The local receipt is
`_output/evidence/go-core-startup-ef4e9538-314f-4141-8dbc-ce322a7297a9.json`,
profile `9ceba890-b317-4c63-ade0-28292ea745a8`. The exact package and an
independently digest-checked copy are retained separately from the earlier
account candidate. The witness uses normal preload `configure` for the edit
commands: React currently has no Prepare/edit/Cancel controls. Executor origin
is bound to the packaged source; it is not an independent Go RPC counter. Native
BOM, size-bound, denied/revoked and conflict cases are not established by this
particular packaged witness. This is not full Go mutation, installed workflow,
live account or provider-Send acceptance.

Frozen source `d232b72` passed `task ci:fast`: 7,450 main tests, 169 React tests,
164 core protocol tests, Go root/nested race and vet, generated/import/type/lint,
Hunt and secret gates. The subsequent main convergence changes only three version
metadata files; 49 affected metadata tests pass and the full dependency graph is
unchanged. The policy fix already matched accepted main byte-for-byte; its existing
Go-adapted regression was preserved. The harness has 838 browser-free checks,
including 68 snapshot checks. Independent bounded source review found no actionable
defects in the snapshot cutover; full-range formal acceptance remains open.

| Required boundary                      | Executable evidence                                                                                                                                                                                                                                  | Layer and remaining witness                                                                                                                                                                                      |
| -------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Full metadata and no Chat admission    | In process: `TestSnapshotFullReadMetadata` and `TestSnapshotPreservesNativeDigest` in `apps/engine/modules/computer/app/services/browse/snapshot_test.go`. Removed route: `settingsSnapshotWitness` in `tests/e2e/lib/settings-snapshot-witness.mjs` | App service tests. The physical file/hash observations are of the removed route in the package above; native size/BOM edges remain separate.                                                                     |
| Current authority before disclosure    | In process: `TestSnapshotFinalPolicyChanges` and `TestSnapshotCancellationAndDependencies` in `apps/engine/modules/computer/app/services/browse/snapshot_test.go`                                                                                    | App service evidence. The framed withdrawal tests of the removed route, and the 13 regressions that removing its final authority gate caused, are history; real mid-read revocation is not this package witness. |
| Exact host correlation and no fallback | Removed route. `apps/desktop/core/authority.test.ts` covers the Settings listing, not the snapshot.                                                                                                                                                  | History: closed request/backend/publication/workspace/root/generation checks, one request, no legacy dispatch.                                                                                                   |
| Normal Prepare/Cancel/reopen           | Opt-in `--edit-snapshot --read-account` with the pinned package/harness above                                                                                                                                                                        | Packaged preload + real Go/file system and React account controls. This older snapshot-only witness does not cover Apply; the newer guarded-edit witness above does.                                             |

## React read-preview and explicit account confirmation

Package `ac580aa026f9c126297e461a349461067177e30e` passed the normal production
main/React account journey on 4 October 2026. Build ID:
`920503234237bc2930ef24ec466649cff51d4aafd5c8ac8da5b61e6d0052af1f`;
artifact SHA-256:
`c17a0f1b822a7b842ccfc3a4b4ff72fb627207868e482164f3e86967e47a08e1`.
It retains the unsigned preview identity, version `0.1.9-owner.beta.1`, build
`11`. The package is preserved independently of the older milestones above.

The exact harness `dc45d27c4dc5555195d6487ee2fe97ec7581a7ec` ran
`tests/e2e/go-core-startup.e2e.mjs --run-native --reopen --read-discard --read-account`
with explicit source/build/artifact pins. The account mode uses the existing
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

| Obligation                                   | Executable evidence                                                                                                                                                                                                                                                    | Boundary and remaining witness                                                                                                                               |
| -------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| M03 current account approval                 | `separates inspection, explicit confirmation, fresh observation and Go approval` in `apps/desktop/chat/verification.test.ts`; `TestReadIntentAccountExplicitApprovalIsRequiredAndRetained` in `tests/integration/task/readintentaccount_test.go`; pinned package above | Injected host/Go policy plus real packaged confirmation. Live account change at actual Send remains unqualified.                                             |
| M09 retained outcome, account-command subset | `retains an unknown approval before fresh current checks after expiry/retirement` in `apps/desktop/chat/commands.test.ts`; known duplicate commands in `--read-account`                                                                                                | Exact IPC outcome retention and zero extra physical account reads. This does not qualify Responses replay or unknown provider Send recovery.                 |
| M11 truthful confirmation                    | `never upgrades inspection to approval without explicit confirmation` and `does not display approval until its evidence intention is settled applied` in `src/ui/renderer/readonly.test.tsx`; pinned React confirmation/remount witness                                | Component guards have pre-fix failure evidence; actual package displays only the correlated confirmation. This is not model or entitlement attestation.      |
| C07 independent expectations                 | `accountLedgerWitness` / `accountUiWitness` in `tests/e2e/lib/read-account-ui-witness.mjs`, exercised by the pinned packaged harness                                                                                                                                   | Separate fixture ledger, UI metadata and journal observations; no production expected-answer injection. Zero Sends does not test duplicate-Send sensitivity. |

## Wire and generation

`api/desktop/v1/schema.json` is the single schema authority. `farol-wire/2` is a deliberately small local generator, not a general schema framework. Run `node tooling/generate-desktop-wire.mjs`; `--check` fails on drift. It uses the locked repository Prettier and Go formatter. Generated Go and TS contain the schema SHA-256; changing the schema requires regenerating both files. Validator templates are generator implementation, not independently authored DTOs. The source format is version 2: method metadata contains read/effect strings, and version-1 metadata is refused by the generator. Wire request/result/event envelopes use protocol 2.0, which differs from 1.0 only in sequenced request IDs; the source-format version is not an on-wire protocol revision. Accepted host/backend build provenance and generated schema digests bind the corresponding artifacts.

Frames have a four-byte unsigned big-endian length and 1..1,048,576 UTF-8 JSON bytes. Admit size before allocation. Duplicate keys, invalid UTF-8, depth above 32, unknown envelope fields, numeric request IDs, batches and trailing JSON are refused. A truncated or invalid frame ends the connection; stdout is protocol only, stderr is diagnostics. The TS client counts at most 64 KiB diagnostic bytes and retains no diagnostic contents.

JSON-RPC 2.0 request IDs are opaque ASCII strings, 1..128 characters with letters, digits, `.`, `_`, `:`, `/` and `-`. They are never coerced to numbers. On the wire every request ID is sequenced (see the connection bounds below); a host caller's own ID never reaches the wire and is restored on the reply. Faults without a recoverable request ID use JSON-RPC `id: null`. Requests use `params: { context?, operationId?, body }`. The handshake body carries major/minor, exact expected build and profile. Major must match and the requested minor must be supported. Adopt context only from that verified handshake result. All subsequent requests bind the exact profile and backend generation. The host remains responsible for accepted executable provenance and IPC sender checks; a handshake alone is not product workspace authority.

Every response echoes request and operation IDs. Outcomes are `ok`, `unavailable`, `unsupported`, `refused` or `unknown`. Unknown methods produce a JSON-RPC fault. Known but unregistered module capabilities return unavailable. Owner data and its worst-case JSON escape expansion are bounded before response serialization; oversized owner output returns `unknown`/`owner_output_bound` without content or replay, preserving request/operation identity. This does not prove a module-owned effect was cancelled. Operation status is explicitly unsupported until its authoritative module owner supplies retained state. It must never dispatch a mutation to answer an observation. Request IDs cannot repeat on one connection: each carries the next sequence of its lane, so a connection has no lifetime request count. The server ends a connection after 64 consecutive requests refused before any owner runs; the client limits in-flight requests to 32 and stops admitting while its writer is backpressured. A timeout or loss after dispatch is unknown and never resends, restarts or switches executors. Whether it closes admission is described below. Fatal failure ends an owned child's input, waits five seconds, then stops that exact child; cleanup is confirmed only by a terminal child observation, with a six-second observation budget. Unconfirmed cleanup stays unknown and `close()` reports it. `Client.onEnded` tells the phase in which an owned child was lost with its observed exit; a child whose exit was not seen within that budget is told as `unobserved`, and again if its exit is seen later. Nothing restarts it. Borrowed children are never stopped. Backend cleanup does not prove cancellation of an OS child/provider operation; module journals still own those unknown outcomes.

PID, uint64 counters and sequences use canonical decimal strings (0..18446744073709551615). JSON numbers use IEEE-754 binary64 value semantics in both peers. Bounded integer fields validate the decoded integer value and its range; `1`, `1.0` and `1e0` decode identically. JSON number token precision is not retained: a sub-ULP fraction such as `1.00000000000000001` also decodes to `1`. Decoded non-integers and out-of-range values are refused. Exact uint64 values use decimal strings, independent of JSON number rounding. Timestamps are UTC RFC3339 with up to nine fractional digits. File ranges are UTF-8 byte offsets, never JS UTF-16 indexes. Transport does not add raw filesystem byte-name support. Module adapters own their independent app/contract DTO conversion.

K0 events admit only `changed` and `gap`, binding context, stream and decimal sequence. Authoritative snapshot events are unsupported until the owning module defines the complete snapshot/acknowledgement contract; a generic payload cannot clear staleness. The client rejects old incarnations/regressions and marks gaps stale; an event cannot change its trusted incarnation. A throwing event observer is unsubscribed; remaining observers and frame parsing continue without changing transport or pending outcomes. No event-producing business service is enabled in K0. Authoritative resnapshot/retention, cancellation, durable operation binding and delivery acknowledgement remain module-owned integration work.

## Quit while the engine starts

A start can take long: a large store, a volume that answers late, a predecessor
that still holds the store. Quit ends it instead of waiting it out. While the
desktop checks its own resources nothing was written and nothing was spawned, so
the start ends at once ([`abandon.ts`](../apps/desktop/bridge/abandon.ts)). A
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
`expiresAlone` in [`lane.ts`](../apps/desktop/bridge/lane.ts) names them. Losing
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
waited for longer, and none is while Quit or an update is under way or an owner's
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

| Place                                            | Unknown for the owner                         | After the restart                                                                                                                                         |
| ------------------------------------------------ | --------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Resolved by reading**                          |                                               |                                                                                                                                                           |
| `task/remote.ts`                                 | whether a task command was saved              | `open` reads the registry and ends every doubt about what it holds                                                                                        |
| `chat/ledger.ts`                                 | whether an operation record was stored        | `reopen`, once both journals were recovered; an intent without a result is the exception below                                                            |
| `chat/retained.ts`                               | the saved conversation                        | `reopen` reads the record                                                                                                                                 |
| `configuration/product.ts`, `bridge/settings.ts` | whether a settings change was saved           | the document of the new link shows it                                                                                                                     |
| `connector/{command,remote}.ts`                  | whether the tunnel client runs or stopped     | it ended with its engine; Go settles a saved unknown runtime as it starts, `reset` clears the view                                                        |
| `connector/stops.ts`                             | whether an owner's Stop was done              | the new engine is asked for a Stop of its own; until one is done it resumes nothing and Quit stays unconfirmed                                            |
| `configuration/folder.ts`                        | an edit whose result was not delivered        | `observe` reads the journal: written, failed, or never admitted. One only prepared stays unknown                                                          |
| `task/context.ts`                                | the context of a task                         | `restore` reads the store; a summary it does not prove over keeps its fence                                                                               |
| **Stays unknown**                                |                                               |                                                                                                                                                           |
| `task/turns.ts`, `provider/remote.ts`            | a running turn or compaction                  | Go stores the turn as unknown; the thread is held until the old page ends                                                                                 |
| `configuration/{readonly,deep}.ts`               | a one-shot Send with a stored intent          | not sent again; the shared journal stays closed until the owner resets the conversation, a deep test is kept as unknown                                   |
| `connector/connection.ts`                        | a connection check                            | its record is never advanced by another engine; the owner runs a new check                                                                                |
| `connector/verify.ts`                            | an app check that may have been sent          | the saved mark stays until the owner allows another attempt                                                                                               |
| `configuration/product.ts` (key)                 | a key change that ended between its two saves | the fence over the change stays, as after an app relaunch, until the owner enters a key again in Setup                                                    |
| `operations/interrupted.ts`                      | a command or connector call under way         | no result; the notice in Activity is asked of each engine, but not written beside an earlier one that is still kept                                       |
| `operations/store.ts`                            | Activity entries sent without an answer       | counted as lost; those not sent go to the new engine                                                                                                      |
| `bridge/evidence.ts`                             | a support report                              | the file may be there; only the owner can look                                                                                                            |
| `update/host.ts`, `connector/lifetime.ts`        | an update that was under way                  | the restart waits until the update let go; its outcome is its own journal's                                                                               |
| `quit/drain.ts`                                  | whether the engine closed in order            | with a successor its close counts; without one Quit stays unconfirmed                                                                                     |
| **Held for the dead engine**                     |                                               | let go in the desktop host by `engineReplaced()` of its owner, once that engine is gone and before Chat and updates are admitted again; not in the window |
| `chat/lost.ts` (a conversation)                  | whether its last message left                 | the host admits other ChatGPT tasks and updates; every command of it answers `CHATGPT_CONVERSATION_UNCONFIRMED`                                           |
| `chat/lost.ts` (a preview, an account check)     | nothing: neither sent anything                | the host admits another one; a discard of the lost preview succeeds, a Send of it is refused                                                              |
| `connector/lifetime.ts`                          | nothing: the fence went with its process      | an update asks the new engine for the fence                                                                                                               |

The window is not told of any of this. It keeps the old conversation, its preview and
the intent that holds a new one off until it is loaded again, so in the same window no
new direct conversation can begin. That is an open gap: no shipped build opens the
direct conversation yet.

A lost conversation is in no journal that the new engine reads, so nothing but the
answers above holds the owner off from a second message, as after an app relaunch. A
one-shot task is different: its stored intent keeps the shared journal closed.

Facts (`host/facts.ts`), holds and plain reads leave nothing: they end with their
engine and are pushed or asked anew. `bridge/update.ts`, whose loss is final, is
not used by the app yet; it needs a new driver for each engine once it is.

## Typed contracts

The workspace calls `computer.workspace.read`, `list`, `search`, `catalogue` and `bootstrap` are methods of a protobuf contract, `api/proto/computer/v1/workspace.proto`. `apps/engine/modules/computer/rpc/workspace` registers them on a `connect.Server` that has no listener, and `boot` opens them there with `rpc.Bind` from an explicit list of procedures. A method that is registered and not listed is served nowhere and is no capability. The option `outer_name` of a method, `api/proto/method/v1/name.proto`, is its name on the desktop wire; two opened methods with one name fail the start.

`api/desktop/v1/schema.json` stays the authority of the wire. The adapter checks a body against it before protobuf decodes it and an answer before it is written, so field names, decimal strings, refusals and their order are those of the wire. An interceptor given to the server in `boot` runs once around every opened method. `envelope.Result` maps a classified error to its outcome, and the module gives a refusal its details; any other error stays unknown. A caller that left is refused until the factory is asked for a lease, also when an interceptor waited in between.

The schema says `json` for `entries`, `matches`, `workspaces`, `instructions` and `complete`. The contract has fields for them, and the adapter checks each value before it is written: an entry by its rules, a match, a workspace and an instruction by its own shape in the schema.

`pkg/invocation` holds what every typed call needs: the body is admitted by its shape, the method is asked once and its answer is checked. A call that ended before its method had the request is refused with the code of the module; after that the method's own answer stands. For a lost answer, or one that does not fit its shape, the kit returns the error, and the module names the outcome: the operation ledger leaves it unknown, and the two archive reads, which have no effect, answer `CHAT_ARCHIVE_UNAVAILABLE`. No error asks a method again.

The stored replies `chat.retired.list` and `read` (`api/proto/chat/v1/archive.proto`) and the ledger `chat.operation.read`, `acknowledge` and `recover` (`operation.proto`) are typed the same way, in `apps/engine/modules/chat/rpc`. `apps/engine/boot/bind/<module>.go` lists the procedures of a module that are opened; the workspace list stands in `boot/container/connector.go`, beside the connector that takes it.

Run `node tooling/generate-rpc.mjs` after a change of a contract. It needs `buf` and builds the two plugins from the versions in `go.mod`; `--check` compares the committed code with the digests in `api/proto/generated.json` and needs neither. Only `apps/engine/modules/*/rpc`, `pkg/invocation`, `boot` and generated code may import these libraries.

## K1 disposable Computer read checkpoint

`ComputerReadRequest`, `ComputerReadResponse`, `ComputerReadRefusal`, range and page types of the wire are authored only in the canonical schema and generated in both languages. The adapter in `apps/engine/modules/computer/rpc/workspace` checks a body and an answer against that schema, converts to Computer's final independent workspace contract and checks exact result correlation; [Typed contracts](#typed-contracts) says how it is opened. Owner/session/task/participant/turn/call/workspace/path values are preserved; task epoch, request generation, byte counts and all page offsets/sizes use uint64 decimal strings. Range length is a bounded JSON integer, 4..262144. The native contract still refuses offsets above its existing safe bound; lossless wire encoding does not broaden filesystem admission.

A refusal preserves Computer's classified code and source with `retry: never`; malformed typed bodies use `invalid_read_request`/`transport`. A valid refusal includes the exact request correlation. Neither requests nor methods carry roots, grants, trusted home or revocation commands. Core adds no Computer policy, filesystem implementation, command execution or journal.

The read receives the trusted context of its owning server. After native disclosure, it measures the complete encoded response with that exact context before the server writes a frame. HTML/control escaping can expand a 256 KiB native result beyond the unchanged 1 MiB frame ceiling. That case returns typed `refused`/`output_bound` from `transport`, with no content, widening or retry; the pipe remains usable.

`tests/native/core/read.go` is a Darwin-only test executable. Its trusted startup composes `accessrepo.New`, privileged Put methods, `filesystem.New(trustedHome)`, `service.New(access, native, clock)` and `contract.New(service)` for a disposable physical root. Test-only startup flags revoke the participant after native IO and drop a read response after handshake. These seams are absent from production modes and the wire. Production `farol serve` continues to leave Computer unavailable. The TS tests run the actual Client through this executable, verify full/ranged UTF-8 bytes and correlations beyond JS precision, root escape, post-read revocation, output expansion, malformed input, stale backend generation, absent backend and response loss without replay.

Focused generation/import fixtures, Go race/vet, real disposable reads and strict TS compilation are preparation evidence. K1 is not installed desktop acceptance, production authority persistence, provider/command parity or Computer R4 acceptance. Prerequisite Computer preparation remains feature-only; aggregate gates and required independent review remain integration work.

K1's Unicode regression supplies a malformed path while an explicitly named U+FFFD file exists in the disposable tree and proves refusal before native IO. Its `--race-refusal` fixture injects Computer's classified native error to qualify route code/source/retry preservation only. The actual changed-file regression belongs to Computer's filesystem tests; this synthetic route vector is not native race proof.

## Selected Task common-wire source checkpoint

The source candidate includes generated Task DTOs and `Ingress.Methods()` in
`apps/engine/modules/task/desktop/delegation`.
The facade captures one trusted Task Owner, current turn, provider/model binding
and parent identity. Request bodies cannot select or renew that authority.
Construction does not open a journal, connect to a provider or admit work.
`NativeRuntime` does not register this facade yet; the default unavailable result
remains until trusted selection, provider qualification and lifetime ownership are
composed and accepted. These methods are not exposed to React or remote pages by
this checkpoint.

| Method                       | Operation | Behavior                                                                                                           |
| ---------------------------- | --------- | ------------------------------------------------------------------------------------------------------------------ |
| `task.resolve`               | Read      | Inspect the selected binding and supported capabilities.                                                           |
| `task.create`                | Effect    | Create within the captured owner using the envelope operation ID.                                                  |
| `task.continue`              | Effect    | Continue the exact completed Codex dispatch supplied in the body; the existing journal CAS binds that parent.      |
| `task.resume`                | Effect    | Resume the exact terminal Claude dispatch in the same selected provider session, with a newly admitted invocation. |
| `task.observe`               | Read      | Explicitly observe the current selected provider invocation and retain its state.                                  |
| `task.status`, `task.result` | Read      | Read one exact retained dispatch, including historical results; never poll or dispatch a provider.                 |
| `task.operation.status`      | Read      | Inspect an exact module-owned operation receipt, including retained uncertainty.                                   |
| `task.observation.read`      | Read      | Read bounded progress metadata, cursor/gap state and optionally the retained result.                               |

Progress, terminal provider evidence, retained result and parent delivery are
separate facts. Model claims and plan checkpoints are advisory; a terminal
notification alone does not settle the Task. Default progress contains bounded
correlation and classification, never tool command bodies or private transcript
text. Cursors use decimal uint64 strings. A page contains at most 32 events; the
owning module reports missing history explicitly. A retained unknown receipt is
an observation, not permission to send again.

`tests/integration/task/taskwire_test.go` composes the real framed server, facade, Task
Service, Owner and concrete Codex client against an in-memory storage boundary
and strict RPC peer. `tests/unit/task-wire.test.ts` covers the generated
TypeScript boundary. They qualify source composition only. Native
process/socket/storage behavior, installed provider support, normal app
selection and owner journeys still need separate evidence. Active steering,
cancellation and generic execution are not advertised by this facade.

The selected Claude Root composition defers its Computer execution lease, process
Service, published contract, concrete peer and Host until the Task Owner has
successfully admitted the exact operation. `Supports` requires an independently
supplied host qualifier and does not create an execution lease. The first
selection is one-shot; subsequent observation reuses the same Host and original
lease. Missing qualification stays unavailable, and an unknown selection, process
start or cleanup cannot select a replacement process. When trusted composition
omits a reservation port, Computer's `infra/peer/reservation` maps the exact
process intent onto Task's durable reservation contract of the same selected
route, which publishes it. The original operation,
full admission binding, prepared command seal and representable absolute deadline
must match. A known fresh publication returns `Reserved`; retained state or a
repeat returns `Existing`, which never permits another spawn. Lost publication
acknowledgement fences the original owner; restart or a missing old field cannot
restore permission. No argv, stdin or provider transcript enters the reservation.
This source path still needs a qualified native preparer and normal app startup
selection. Controlled aggregate tests do not qualify native durability or CLI
execution.

The native profile layout includes a separate private `task` child, held by the
same qualified profile lifetime. First provisioning creates it; opening an older
profile without this child fails instead of repairing or migrating it. Its
physical metadata creates no task, active admission or process permission.
Existing profile update/recovery must be qualified separately before deployment.

`tests/integration/task/taskclaude_test.go` exercises that complete Go composition with
controlled native boundaries: useful text precedes terminal output, the result
is retained, and later result reads neither renew an expired lease nor start
another child. `tests/integration/task/taskprogress_test.go` checks Codex metadata
before completion and across same-thread follow-up, including notifications
arriving before the new turn ACK. Failed event publication stays uncertain
without another Send. These CPU scenarios preserve the separate native/provider
and installed-product gates.

`tests/integration/task/taskclauderesume_test.go` extends the controlled chain through
`ResumeExact` and the framed `task.resume` method. The parent dispatch is
checked in the same Task snapshot/journal CAS; the request cannot supply a
provider session or choose latest state. A fresh trusted Root turn composes the
new invocation, while the previous result remains readable without touching the
old process. Lost start ACK keeps the resumed invocation unknown and does not
launch a replacement.

`TaskProfile` composes one journal for the qualified profile and one Task Owner
with its original Codex client per TaskID. Trusted Root supplies each independent
Task admission binding and the explicit parent association; the Chat generation
is not an admission epoch producer. Selection opens no provider connection and
publishes no Task admission. A completed dispatch can continue through the same
Owner/client while earlier results remain retained. Closing first withdraws
facade authority and fences every route, then closes the original clients and
journal once. Unknown cleanup cannot select a replacement lifetime. This Root
join is source-only: its native journal open, ordinary startup selector, current
host/provider qualification and NativeRuntime activation are not accepted.

`profile.Selector`, built by `boot.NewTaskSelector`, mints independent coding identities and selects a fresh scope
for a known completed dispatch. It retains the original actual Chat family;
an unrelated active Chat cannot replace that parent, including after the
original is cancelled. A later turn of the same Chat uses its actual published
parent peer while preserving the original Task Owner, client and provider thread.
`Selector.Current` with `codex.ProfileCurrent` composes this path with Task's immutable selection authority.
That authority compares the current complete grant, host/workspace generations,
model policy and actual handoff/follow-up schema witnesses before and after
physical verification. Each follow-up retains the same current reader and a
separate actual parent peer. Controlled aggregate tests cover same-Chat follow-up
and grant/parent withdrawal during provider qualification.

The existing Settings publication carries raw parsed settings facts and the
sampled clock through `TaskCurrentSourceFacts`. The Go Task
[current-source owner](reference/modules/task/contracts/currentsource.md) derives
the saved host/model source and optional exact-read reference inside that same
publication. The former positive `taskCodex`/`taskCodexRead` ingress and active
TypeScript eligibility projection are retired. Original grant dates and policy
digest remain exact; missing/stale provenance stays absent and derivation errors
refuse publication. Settings changes use the Go Task comparison and existing
Computer projection, then await the negative fence before saving. Only exact
successful readback is published. Failed host writes retain the desktop's
in-process withdrawal across recovery reads; durable restart reconciliation
remains separate.

`Selector.Published` over `TaskProfile.PublishedCodexTurn`, which no production
code calls yet, reads the actual known Root publication on every authority
check, under the existing negative fence. A withdrawn, missing or poisoned source
cannot fall back to old disk data. An identical known publication retains the
original Task client across new publication/settings/store counters and Computer
activation. Root cross-checks the same approved workspace and generation; native
Task scopes with exclusions or without full Git approval remain unavailable
because this adapter cannot enforce those narrower restrictions. Host identity
and qualified private scratch remain fixed Root inputs.

Controlled Go tests cover withdrawal before save while physical verification waits,
withdrawal during provider qualification, same-thread continuation after identical
republication, and current reads before/after Computer admission. Separate TS tests
cover the real Settings queue and bridge mapping with memory/transport doubles.
Together these are source composition evidence; they do not prove a delivered Go
ACK, normal startup or native qualification. A lost transport response after a known
Root commit is distinct from the tested unknown storage commit. No publication or
Task effect may be replayed to reconcile that uncertainty. NativeRuntime Task
activation and the exclusive journal/host/scratch qualification remain required.

`TaskSurface` provides source-only addressing for these retained facades on one
common desktop connection. Trusted Root selects a Task turn and returns an opaque
`TaskHandle`; there is no wire selection or authority-grant method. `TaskRouted*`
bodies carry only that handle and the existing typed request. The surface delegates
to the captured facade, preserving its admission, original client and journal.
A later trusted turn gets another handle on the same Task Owner. Old or missing
handles cannot select another turn; profile closure withdraws all addresses.
The bridge still uses the original operation ID, and reading an unknown operation
after reconnect cannot turn it into a new Send. Protocol method registration does
not establish provider capability or normal startup qualification.

No desktop code calls this routed surface: the protocol methods are registered
in Go, and the TypeScript adapter and its cross-language journey, which nothing
in the product reached, are removed. A future caller must preserve the original
operation ID, partial lineage on unknown outcomes, and never reconnect or resend.

The Task service rechecks the original parent after capability waits, before
admission, before dispatch and before returning a mutation result. Withdrawal
after durable intent keeps the operation unknown without another Send. Historical
queries keep their existing read-authority rules. The concrete Codex client also
requires an immutable dispatch check at the physical mutation write boundary;
service checks alone cannot cover later provider qualification/history waits.
Root constructs that client with the guard from the outset. It checks the same
pending journal intent, host grant and exact current Task route before the final
actual Chat parent read. Profile withdrawal uses an atomic flag, so no profile
mutex or independent Task-gate wait follows that parent read. The transport also
retains the originally qualified connection and account-notification epoch; a
change observed while waiting for the write lock or Root guard prevents a new
write. These are pre-write checks, not atomic remote cancellation. A partial
thread creation must retain its original lineage and cannot be retried through
another client.

The Task parent peer uses the actual retained Chat admission facade. Root binds
it explicitly to the initiating external thread/turn; those IDs are not derived
from the Chat TaskID. Every recheck compares the complete current binding without
provider calls or admission changes. Completion, cancellation and a later Chat
turn invalidate the old association. This supplies the parent check only; current
host/account/model qualification and normal Task startup selection remain open.

## Running Chat to Computer source join

The conversation facade can capture the admission of its actual running owner,
commit a correlated `RequestComputer`, and retain an opaque call until the exact
host result-return acknowledgement. It uses the existing lifecycle journal and
queue. The call context includes logical owner/turn identity, physical browser
lease/document identity, observed user/reply IDs and the source watermark.

The Computer relay service in `apps/engine/modules/computer/app/services/relay` attaches that
same admitted owner to current Computer publication without creating a second Chat
admission; `boot` only composes its owners. It narrows
the first attachment to a read-only workspace, commits Computer membership once,
and selects one bounded execution lease for the actual read. Independent new
conversations receive distinct participants at their original admission; a
same-conversation follow-up preserves its task and participant identity.

`tests/integration/task/chatcomputer_test.go` composes the real Chat owner, browser
adapter, result retainer, admission facade, Computer policy, snapshot
repository, execution lease and workspace service against controlled physical
browser, native persistence and filesystem boundaries. Useful text precedes the
read; an exact simulated host return ACK permits the next separately observed
answer. Lost ACK, crossed identity, cancel, publication uncertainty, revoked
authority and expired leases do not produce a duplicate read or Send. The
participant collision regression is retained as a failing baseline and a passing
corrected source witness.

The inherited desktop registry now includes `chat.computer.read` and
`chat.computer.return`. The relay service selects the existing Chat handle through
`apps/engine/modules/computer/infra/peer/relay` and retains its opaque call;
`apps/engine/modules/computer/desktop/relay` binds an original relay operation to the exact
output UTF-8 digest and byte count. The read creates no return acknowledgement. Only a
matching private receipt can resolve that original call, once. Unknown admission,
lost Resolve acknowledgement or another transport operation cannot repeat the read
or owner callback. Generated Go and TypeScript definitions share the same schema.

`ChatComputerBridge` verifies the common response identity, closed payload, original
operation correlation and exact output bytes. No desktop caller connects that
bridge to the caller relay, so its `invokeOwned` callback has no Go-backed
producer. The Computer relay service owns the attachment and the one-shot order,
Computer's authority and execution services own the lease and the native read, and
Chat owns the lifecycle settlement of its call.

The relay's client (only `tests/support/relay.ts` has one) parses the complete
original result before sending one private receipt through the same endpoint.
The server checks its original bounded operation record and invokes the captured
callback at most once; the callback sends only the captured opaque Go receipt.
Socket write/end is not an acknowledgement. The queued original callback also
rechecks turn closure and expiry before starting any owned effect. Private
receipt fields and operations stay outside the public MCP schema and result.
Lost receipt, callback uncertainty or lost final confirmation never triggers
recovery reconnect, result replay or another tool execution. A lost confirmation
after known Go settlement leaves the client uncertain; it does not undo the
durable Go fact.

CPU evidence covers the real framed Go Server/Chat/Computer composition,
generated cross-language frames, the real relay server/client with in-memory
network and filesystem boundaries, and `ChatComputerBridge` against a controlled
Go transport. No desktop adapter selects it. These are separate controlled
witnesses, not one launched native/provider journey. `Returned=true` by itself
is not evidence: the trusted parsed-result producer supplies the return edge,
and provider consumption requires its separate observation.

After an exact known return, the same running Chat handle can issue another
distinct whole-file read within its original workspace ceiling. The relay retains the
original immutable route selected by that opaque handle and binding, then asks the
existing Computer issuer for a fresh operation lease. It does not repeat membership
admission, widen policy or reuse/extend the prior operation's deadline. The current
Computer and Chat owners are checked on every lease and disclosure phase. A return
attempt or an observed settled owner does not replace the original known Root
receipt; missing/unknown receipt keeps that chain closed.

This remains one attachment for one running turn. Product routing is not built:
nothing in the desktop selects this read for a conversation. A new turn/backend
or follow-up cannot inherit this route; multi-turn Computer attachment remains
pending. No native storage, package, install or live-provider acceptance is
claimed.

## Internal Computer mutation source join

The canonical desktop schema includes `chat.computer.write`,
`chat.computer.edit` and the read-only `chat.computer.mutation.read` observer.
The relay selects the actual running Chat handle before attaching Computer membership.
The initial write attachment requires explicit existing write approval for the
selected workspace and captures task mutation ownership in its original ceiling.
A route first attached for reading cannot acquire write permission on a later call.

Each mutation retains one copied request, one original execution lease and one
Computer service. Chat's durable outstanding call precedes Computer admission;
Computer's durable mutation intent precedes native execution. Repeated execution
and new-key requests on an unsettled relay chain cannot dispatch another write.
Only a known durable completed/failed result can produce an opaque relay receipt;
the original parsed host return, rather than transport delivery or observation,
settles that exact Chat call. A known `memory_only` completion remains readable
under the original lease, but receives no usable relay receipt. Prepared or unknown
outcomes remain fenced. Observations cannot admit, renew, Save, execute or ACK.

The private Go mutation repository preserves the existing canonical v1 identity
fingerprint and content-free records. A fresh permit requires this writer's
confirmed create; an existing-name result can only observe Existing or fence
unknown. Terminal publication is attempted once. New Go-only failure vocabulary
that cannot fit v1 remains in memory instead of silently changing the stored
schema. See [the mutation repository contract](reference/modules/computer/infra/repos/mutation.md) for the exact limits.

Wire text is bounded to 256 KiB per field and existing typed arrays to 128 edits;
empty edits are refused. `Mutation.Check` in
`apps/engine/modules/computer/desktop/relay/mutation.go` additionally bounds the complete
copied mutation to 512 KiB before durable intent. The native 8 MiB capability
does not enlarge the 1 MiB framing envelope or authorize chunking/retry.

A writable Chat/Computer relay join requires already qualified concrete journal
and native workspace owners. It creates no roots and supplies no exclusive
handoff from an old TypeScript writer. Ordinary `NewNativeRuntime` still selects
its read-only join until that handoff and native qualification are accepted. The
framed aggregate tests exercise real Go Chat/Computer services with explicitly
controlled persistence and filesystem ports; they do not qualify native storage,
installed startup, a live provider, or release acceptance.

## Controlled normal desktop Chat

The current ordinary typed Chat witness is source
`56ed39412082b943dc72ba1860c15de1fad102c0`, build
`36631f24990c837d31cf2317642deb1564acc22123dc5160475916ef4fd34fd9`,
paired unsigned app digest
`87c88f8b035a4d520334ca5ab3e356901a05430ad509efcd310d74c650e614bb`.
The existing harness adds `--chat-typed` to Dev `--chat-two-turn`, optionally with
`--chat-history-reopen`. Actual React **Check account**, **First message** and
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
React Home UI. `tests/e2e/go-core-startup.e2e.mjs --chat-two-turn` uses the existing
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

| Layer                       | Executable check                                                                                                      | Boundary                                                                                      |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| Parser / witness            | `tests/unit/read-conversation-witness.test.ts`, real public DOM parser and semantic reducer; all four segment vectors | Exact early text, no future text in raw or encoded form, content-free timeout diagnostics     |
| React / controller          | `src/ui/renderer/readonly.test.tsx`, two automatic polls through the real projection                                  | Cursor 0 → 1 → 4, useful text while running, one Send, no result ACK or Follow                |
| Pure harness                | `go-core-startup.e2e.mjs --self-test`                                                                                 | Exact logical ownership, physical Send counts, result ACK and Go settlement/release witnesses |
| Assembled controlled native | `go-core-startup.e2e.mjs --chat-two-turn --run-native` with exact candidate/build identity                            | Normal startup, both UI turns and clean Quit pass at05ffee4; earlier5724 Quit remains failed  |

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

| Layer                                    | Executable evidence                                                                                                                        | Covered source or artifact / remaining boundary                                                                                                                                                        |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Pure authority and closed history policy | `apps/engine/modules/chat/app/services/handoff/history_test.go`, `apps/engine/modules/chat/app/services/history/authority_test.go`         | Current reader scope, guard-wait revocation, late outcomes, original receipt identity; no native host claim                                                                                            |
| Native repository                        | `apps/engine/modules/chat/infra/repos/handoff/disk_test.go`                                                                                | Real disposable files, roots, complete chain, missing/corrupt/unknown fences; no Electron process claim                                                                                                |
| Normal Go boot and wire                  | `tests/engine/history_test.go`, `apps/engine/modules/chat/desktop/conversation/`, `gen/desktop/v1/wire_test.go`                            | Two original results through two successors and exact typed mapping; browser facts are fixtures                                                                                                        |
| Desktop and React                        | `tests/unit/chat-history-{bridge,view,wire}.test.ts`, `src/ui/renderer/history.test.tsx`, `tests/renderer/chat-history-controller.test.ts` | Current context, bounded payloads, no effect commands, cache/late-reply invalidation; no native focus claim                                                                                            |
| Assembled native                         | `go-core-startup.e2e.mjs --chat-two-turn --chat-history-reopen --run-native`                                                               | Exact `e31c636` Dev candidate, two physical Sends, both clean Quits and React historical reads; installation, cross-build recovery and live-provider qualification remain open                         |
| Assembled typed Chat                     | Same command with `--chat-typed` and exact source/build pins                                                                               | Exact `56ed3941` Dev candidate: typed first message, two physical Sends, retained command replay/refusal, zero Computer authority, both Quits and historical reads; same higher boundaries remain open |

Production translations and output profiles remain
unqualified. External Responses new-user-turn delivery/settlement and selected
Codex compatibility are separate from this UI journey. No second registry or
model engine is added.

## Chat submission observation

`chat.conversation.submission` reports the actual owner snapshot as
`not-dispatched`, `intent-committed` or `unknown`, bound to the exact handle and
backend generation. None permits releasing an external replay guard. In
particular, a queued or prepared handle can report `not-dispatched` and still
perform its original Send later. Lost intent/Send replies remain unknown; even a
known browser `NotSent` after durable intent remains `intent-committed`. These
read methods cannot withdraw a handle or grant a replacement request.
