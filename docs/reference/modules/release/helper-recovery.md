# Go installed-helper recovery policy

`app/services/recovery` prepares the existing helper's `inspect_recovery`
and `reconcile` behavior in Go. The desktop now selects the Go helpers: its
updater spawns the attested `farol-backend` in `run-closed-release-helper` or
`run-live-release-helper` mode and never falls back to
`resources/native/update_helper.py`, which stays in the tree and package under the
[bridge rule](../../../installed-update-helper.md#retiring-the-python-helper-bridge-rule). A build without the compiled Go core refuses updates
(`UPDATE_HELPER_GO_CORE_REQUIRED`) and is updated manually. This service itself has
no CLI, new journal, background recovery loop or relaunch route.

The existing input application owner parses one independently captured request
through a consumer-owned port. Recovery then uses the same operation's verified
journal, complete no-follow entry observations, expected app-tree checks, native
namespace effects and durable journal publication through its runtime port.
Trusted composition must bind that runtime to the same request and retain the
existing lease, slot, routes and admission until actual native return. Input
validation and an observed pair grant no effect authority.

## Native port implementation

`infra/native/execution.With` implements the runtime port inside one active `route.WithFiles` borrow. Composition supplies the same parsed request, the existing operation journal, its original absolute deadline, and the existing owner's lease/slot/admission and retained-unknown callbacks. Raw descriptors or request fields do not replace the live borrow. This adapter opens no route, acquires no lease, creates no second journal and selects no CLI route.

The adapter observes the five fixed names with no-follow descriptor-relative queries and checks a complete second scan. Only `ENOENT` proves absence. Sequential mutation-sensitive scans are not an atomic namespace snapshot. `rejected-target.json` is a record-presence observation, never an app-tree or namespace-effect operand. App-tree checks compose the existing physical verifier with the pure identity policy. A negative match requires an inspected original verification refusal; opaque, cleanup, native and cancellation failures remain errors. Namespace effects delegate to the existing one-attempt rename/exchange primitive under the owner's fence.

Methods serialize actual synchronous native return, including cleanup. They capture the original deadline once and enforce it independently of delayed timer notification; later caller contexts cannot renew it. Retained interfaces refuse after `With`, including after a panicking callback. Each effect consumes its attempt before I/O or cancellation; uncertainty is retained by the existing owner and survives a fresh adapter. The journal uses `ReadHelper`'s 8192-byte preparse bound and the existing revision-based CAS. Readback supplies no startup, effect, helper-exit or durability acceptance beyond the existing repository's own completed persistence contract. A scope that already completed a namespace or journal effect retains uncertainty in that same owner if a later method, the application callback or scope cancellation prevents completion; a successful individual call does not settle the enclosing recovery.

Disposable native filesystem tests cover tree identity/digest observations, fixed entry mutation, rename/exchange identity readback and borrowed-handle preservation. Route/admission/journal seams in these adapter tests are symbolic; the production entry refuses a missing live borrow. Deadline, actual-return, scope, classification and retained-unknown tests do not prove a live lease, installed helper, real process exit, package or OTA/rollback acceptance.

`WithAdmittedInstallation` adds the admitted installation port under that same original scope and requires the caller's rejection repository, composed with the same operation descriptor and journal admission/gate. `Prepare` uses the bounded helper reader's confirmed-absence revision and the existing CAS to create only prepared; an existing, invalid or unreadable journal is never adopted. Subsequent phase writes retain the original revision chain. `RejectTarget` delegates the fixed failed-directory identity comparison to the borrowed repository. Each method consumes its effect attempt before cancellation or I/O; successful CAS or record acknowledgement makes a later fence refusal uncertain in the same owner. Real disposable journal tests cover absence, refusal, physical phase readback and post-write unknown retention; focused port-failure tests use symbolic rejection. Additional Darwin composition uses both actual repositories with one original gate and owner, verifies the physical rejected-directory binding and proves that a post-record fence refusal blocks the same journal writer. Admission, lease, route and quiescence remain symbolic, and these tests invent no app-tree acceptance, namespace exchange or terminal rollback phase. Neither entry closes a borrowed repository or selects the helper CLI.

## Application policy

`Inspect` is repeatable read-only preflight. `Reconcile` consumes one attempt
before any I/O or cancellation check, shared across copied wrappers. It never
retries a failed port, starts a prepared exchange in recovery, removes retained
state or replays a historical launch. A pre-exchange prepared pair records
`cancelled`; an already exchanged pair can finish naming its predecessor and
record `verified`. Repairs for the former two-rename crash gaps preserve their
existing exact-pair checks and predecessor-state refusal.

`domain.PredecessorStateUnqualified` retains the narrow measured-version guard
for 0.1, beta-3, beta-1-through-9 state readers and beta-1-through-11 completed
process readers. A false result makes no general state-compatibility claim.
Forward recovery of an incompatible predecessor is limited to `recover` at
`rollback_started`, with an intact exact target and predecessor and no staged,
failed or rejected-target entry. The pair is checked again after the owner
fence. Settled rollback retains the original distinction between an authenticated
source app and merely owned failed directory bytes.

Dependency failures retain their exact causes behind closed outer text.
Opaque or malformed errors remain internal; wrapping a refusal beside an I/O
failure cannot downgrade it. Concurrent cancellation keeps both causes. Every
possibly effective namespace or journal call retains uncertainty through later
failures, including inspected refusals. Bounded traversal of joined error causes
conservatively retains uncertainty for oversized or cyclic graphs. No failure
offers another dispatch.

The pure application checks its context around ports and final success. Native
ports must independently enforce the original absolute budget and earlier caller
deadline, including when cancellation delivery lags. They retain synchronous
process and descriptor custody; application context checks cannot prove native
cleanup. Final helper exit-70/exit-79 classification is done in the Release updater (`terminal`, below).

Static outcomes from the original Python AST cover 4,354 phase/pair rows and
1,024 predecessor-version pairs, with the original source digest checked by Go
tests. Instrumented port tests cover effect/journal order, fence replacement,
one-shot consumption, cancellation and internal/unknown provenance. A separate
composition uses the actual Go input decoder and application owner, including
refused inputs that cannot reach a runtime. These fixtures do not verify native
trees, mutate an installation or establish Darwin, packaged, clean-Mac or OTA
acceptance. The existing `domain/recovery.go` startup assessment remains a
separate observational subset; it is unchanged by this preparation.

## Admitted installation policy

The `app/services/execution` service, which the desktop reaches through the selected Go helper entries, owns apply and explicit rollback policy over consumer-owned `HelperInstallationRuntime`. Its independent captured-request parser has no effects or admission authority. The same trusted operation owner supplies the runtime only after its actual route, slot, lease, stopped-writer and continuation gates; this application opens no path, process, route or journal. Copies share a one-shot attempt consumed before cancellation or port I/O. Native ports independently retain original absolute deadlines and actual-return custody.

Apply requires the exact owned source/staged pair, no previous/failed/rejected entry, accepted tree observations and the same device before preparing the original journal from confirmed absence. It exchanges only the measured pair, verifies the displaced source, fences the move to previous, writes new_installed and checks the installed target. An opaque target-verification error remains an error. Only a confirmed negative tree match may restore the same predecessor, quarantine the measured failed target, durably record its rejection and write rolled_back. That settled negative update returns the existing target_verification code with no incomplete-scope error; it is not a successful update, helper exit, relaunch or startup proof.

Explicit rollback accepts only verified/completed/launch_requested with an exact owned app/predecessor pair and no staged, failed or rejected entry. The existing predecessor-state predicate refuses the known incompatible historical versions. It fences each destructive namespace transition, preserves the failed target and verifies the restored source before rolled_back. It does not manufacture rejected-target evidence for an otherwise accepted target. Every later failure after a confirmed effect remains uncertain, including a known refusal; joined or opaque errors retain their causes behind closed text and cannot inherit a nested refusal classification. Symbolic policy tests assert ordering, pair custody, refused phases/versions, no-effect preflight, copied/concurrent one-shot behavior and late-result suppression. These are not native installation, process, lease, package or OTA evidence.

## Inherited-role process fixture

`channel.TestProcessCompositionInheritedHandshake` starts a fresh Go test
executable with explicit `os/exec.ExtraFiles`: request fd3, ACK fd4, BORROWED
regular lease fd5, and continuation fd6. This is a declared fixture ABI matching
the launcher role layout, not production role authentication or the production helper
entry. Stdin and captured stdout/stderr provide test coordination only.

The child uses the real request/channel owners, input parser, protocol service
and JSON codecs. The parent closes its inherited transport ends, seals request
EOF, checks one bounded correlated ACK plus EOF, and supplies continuation. One
case seals a correlated continuation; another withholds EOF past the child's
original deadline, observes nil bytes, then proves a late write and fresh read/ACK
bounds cannot revive the consumed attempts. No installation effect is admitted.

The parent holds a real disposable flock. Parent/child snapshots compare fd5's
identity, flags and unchanged offset (queried without movement), including after
transport cleanup; the parent also checks its contents. A separately opened
description must contend before, during and after child execution, then acquire
only after that same child is reaped and the parent's last alias closes. Snapshots are observations, not a
syscall audit or proof against arbitrary transient mutation. Unsupported flock
filesystems skip this witness without claiming qualification.

`exec.Cmd.Wait` observes the exact child's exit and joins both diagnostic copying
producers. A child terminal line alone is only a pre-return receipt. Each run
retains its private `farol-helperchannels-process-*` directory under the host's
normal temporary directory, with stdout, stderr and a parent terminal receipt,
including failures/skips. Abnormal cleanup may kill only that retained fixture
process handle; killed or unknown execution fails and never counts as drained
product Quit.

These are real process/descriptor transport witnesses only. Request predecessor,
build, process-start and acceptance values remain synthetic. They do not prove
production inherited-role authentication, original application quiescence or
admission, full helper CLI composition, relaunch, install/apply/recover/rollback,
package, OTA or Python retirement. Existing source/native evidence is unchanged.

## Closed-predecessor updater scope

The Release updater (`apps/engine/modules/release/app/services/updater/closed.go`, with the
native custody in `apps/engine/modules/release/infra/native/updater`) composes the existing
request parser, protocol and JSON codecs, byte-channel owners, physical routes, slot verifier, handoff verifier,
bound native process observer and update lock. The scope itself has no CLI selection; the two entries described below wrap it. Only
closed `apply` and `rollback` requests with explicit `legacy` or `shared`
`installLocation` and their physical slot binding are supported. Missing closed
proof or the optional-location legacy branch refuses before native admission.
Pre-ACK application readiness joins closed custody here. Execution is composed
and is selected by the desktop's closed apply/rollback (see the end of this
section); relaunch is refused.

The trusted launch supplies actual, distinct `os.File` owners for request fd3,
ACK fd4 and continuation fd6. Their ownership transfers on call, including
failure. It supplies the already exclusively locked authoritative fd5 as a borrow
and keeps that File and every alias unchanged through actual return. Explicit
role checks inspect only those supplied Files; they cannot authenticate the
producer or prove absence of dup aliases. A misplaced borrowed lease is never
adopted for transport cleanup. The scope never duplicates, seeks, reconfigures,
unlocks or closes fd5. The existing handoff verifier performs its independent
contention probe and idempotent inherited exclusive check; it acquires no fresh
authoritative predecessor lease.

The original absolute deadline is supplied before request work and captured with
any earlier caller deadline before constructors or I/O. `waitSeconds`, copied
wrappers and fresh caller contexts cannot renew it. Native checks independently
observe that absolute end, including when context timer notification lags.
Request bytes are EOF-sealed and parsed once. The protocol holds independent
values for both full builds, operation, process birth, predecessor state/start/quit
digest and lease identity. The physical canonical slot additionally binds location.
A `Milestone` is created from that parsed request before any native work.

One live route borrow retains home, applications, state, update and operation
Files. Before and around the ACK/continuation boundaries, the same native owner
rechecks those routes, the slot, inherited lease custody, actual process absence
and the exact confirmed quit receipt. Live PIDs refuse even with a different
birth token; unknown/error observations never establish absence. After the first
custody proof, still inside the borrow, it runs application readiness (apply:
journal absent, no previous/failed/rejected entry, verified app and staged trees
on one device; rollback: the `closed_rollback_pair`) through the existing
`journal.WithObservation`, `execution.WithObservation` and `Milestone.Inspect`
owners over the borrowed Files and the original bound. A single updater-local
observation admission (not a writer admission) supplies the private gate, the
scope's own custody check and sticky uncertainty. A provably clean pre-ACK
refusal (see below) sends the one `refused` frame instead; any other readiness
error, panic or late result exposes nothing and emits no frame. Otherwise it emits
one correlated `closed_predecessor_ready` frame after another custody check. The
readiness result and Milestone are retained for the single execution step.
Continuation
is one bounded EOF-sealed frame checked against the original protocol request.
Only after continuation and another closed-custody check does it acquire the
existing update lock. The parent's inherited lease remains caller-owned.

A single internal synchronous callback can borrow the same Files, captured request
and original bound for later composition of the existing journal/execution owners.
Its fence compares the complete request and rechecks the same native admission,
including the update lock. Copies share one nested borrow attempt and sticky
uncertainty. Retained wrappers refuse after scope closure. Failed fences, callback
errors/panics and final cleanup failures retain exact private causes behind closed
public text. Scope closure joins already entered callbacks and native method
returns before once-only owned cleanup, even after cancellation. No descriptor
closure runs detached. If the existing process observer reports unknown cleanup,
that remains unknown under its original retained observer; this updater scope does
not invent a completed Wait or create a replacement cleanup owner. Its cleanup
now explicitly calls that ORIGINAL observer's Join before releasing the update
owner and the surrounding borrowed-route lifetime. Join waits for already entered
native return and stream drain; it starts no replacement probe, signal or retry,
and its uncertainty remains an original error cause. Independent update-close
failure is retained too. The exact fd5 borrow stays inside the synchronous
RawConn.Control callback through that return; no descriptor escapes the callback.

ACK exposure and EOF are transport evidence only. In the closed helper `request.relaunch` is refused
before any IO or frame (the relaunch gate is closed), and the closed helper supplies no
relaunch capabilities, so its launch port is inert. Inside the callback scope, which holds the acquired update lock and is
shared with the live helper below, a single-consume `execute` composes the existing journal and rejection repositories
under one writer admission and one gate, then runs `Milestone.Execute` once
through `WithAdmittedInstallation`. The admission refuses unless the update lock
was actually acquired, and custody is rechecked before and after Execute: a
failed fence is unknown, never success. The desktop launcher
(`startInstalledUpdateHelper`) selects the `farol run-closed-release-helper` entry
below when it transfers the promotion lease and the live `farol run-live-release-helper`
entry otherwise; both call it through this scope, and Python is no longer an
alternative. Both entries share one absolute process budget
(`EntryBudget` in `apps/engine/modules/release/domain/updater/budget.go`, 600 seconds): the desktop's 300 second readiness ceiling,
the request's 120 second maximum wait, and 180 seconds for the staged copy, promotion
and relaunch. A 120 second budget from process start let a maximal wait spend the whole
bound before execution began (the earlier bound, now replaced). It is captured before any request IO and never extended. The pure
`terminal` (`apps/engine/modules/release/app/services/updater/terminal.go`) maps its outcome to the Python contract: success
`{"phase","operationId"}` exit 0; a result code or a direct, clean application
refusal `{"phase","error","operationId"}` exit 70; everything else
(internal, uncertain, wrapped or non-Failure errors, malformed phase or code)
`{"phase":"unknown","error":"internal","operationId"}` exit 79.
`apps/engine/modules/release/command/updater` is the executable entry
`farol run-closed-release-helper`. It accepts no further argv (any extra argument
exits 2 with no descriptor or stdout use) and fixes its original absolute
bound at process start plus 600 s (`EntryBudget` in
`apps/engine/modules/release/domain/updater`, shared with the live entry). The native custody
(`apps/engine/modules/release/infra/native/updater/custody.go`) wraps fd3 request, fd4 ACK, fd5
borrowed lease and fd6 continuation only there.
The request's `waitSeconds` (at most 120 s) cannot be read before request work and
never tightens it. It runs the callback's single `execute`
and writes exactly one `terminal` line to fd1 in one non-blocking
write with SIGPIPE ignored and any error ignored, as `emit_terminal` does; the
exit code is that line's mapping (0, 70, 79) and a panic is 79. A clean refusal
returned by `execute` settles the custody scope and reports 70; any other outer
error governs and is 79.

Pre-ACK refusals follow `update_helper.py` `main()`: once the request is parsed
and before any handoff frame, a refusal emits ONE `refused` handoff frame
(`BuildHandoff(..., Refused, code)`, `{"phase":"refused","error":code,...}`, as
`emit_handoff(request, "refused", code)`), then the terminal line
`{"phase","error","operationId"}` and exit 70. The desktop settles that frame as
`refused` with the code as the reason (`native/helper.ts`) and does not
quit. `apps/engine/modules/release/app/services/updater/refusal.go` owns the rule for both entries. A refusal
qualifies only when it is provably clean: a DIRECT, non-nil error of an owner
whose own flags say neither internal nor uncertain (`executionapp.Failure`,
`handoff.Failure`/`Code`, `slot.VerificationFailure`, `route.Error`,
`lock.Failure`, `input`/`protocol` failures, `wait.Failure`)
with a well-formed phase and code, and no uncertainty retained before the
judgement. Readiness cannot rely on its scopes' error chain, which they re-wrap
as internal, so the updater's `ready` (`readiness.go`) records the clean `Milestone.Inspect` refusal
at its site and lets the read-only scopes settle; the same holds for the route
scope, which records a sent refusal and settles with its normal custody
verification. Wrapped, joined, opaque, internal or uncertain errors, a refusal
after the first frame (ready or `waiting_for_exit`), a bound already elapsed, any
failure of the refused frame's single write attempt (never retried) and any
cleanup failure afterwards keep today's outcome: no further frame and exit 79.
A refusal before the request is parsed also stays 79 with no frame (Python exits
70 there without a frame; this divergence remains). The terminal line names the
refusal's own operation ID. The lane `tests/native/updater/closed_test.go` runs
the compiled entry under the same gate with real digest-matching trees: apply to
`verified`, closed rollback to `rolled_back`, the pre-ACK refusals (missing and
changed staged trees send the refused frame and exit 70) and the relaunch and
extra-argv refusals.

`apps/engine/modules/release/app/services/updater/live.go` and the same command package add the
live-predecessor sibling `farol run-live-release-helper` for apply and rollback, each
with or without `relaunch` (Quit-and-install and "Install update now"), and for
`recover` with `relaunch: true` (the desktop's Recover button): fd3 request and
fd4 ACK, no fd5 lease or fd6 continuation. In the Python order it takes the update lock, captures the original
running marker, completes pre-ACK readiness, positively confirms the exact pid and
process start, emits `waiting_for_exit`, waits for that process to exit (counted from
the wait by `waitSeconds`, never past the original bound), then takes the promotion
lease and verifies the Quit receipt before the single `execute`; terminal mapping,
no-replay and sticky uncertainty are the closed owners'. Offline recover
(`relaunch: false`, which has no production caller), a closed predecessor and a
request without an install location refuse before any IO.

A relaunch request that ends after the ACK with no launch asked for gets its app
back where the helper knows from its own calls which build the slot holds. An
attempt that asked for neither an exchange nor a launch (a journal write on a
full disk, a `ps` that timed out, a preflight that changed its mind), or only for
an exchange that was certainly refused, such as `exchange_unsupported`, opens the
installed app once: the source of an apply with the hint phase
`rollback_completed`, the target of a rollback with `completed`. An attempt that
could not write a journal phase, or the rejected-target record of a
compensation, after a swap opens the slot's build once as well, when every
exchange it asked for returned success: the target after an apply's exchange
(`completed`, after its executable signatures are checked), the source after a
compensated apply or a rollback's exchange (`rollback_completed`). A write that
was attempted and failed leaves the runtime unable to do anything further; where
only a check before the write failed, the compensation may still run. Either way
startup settles by the installed content, whatever phase the journal kept; it
reads no rejected-target record. Either counts as not written whatever stopped
the write, a custody check that failed inside it too; custody is checked again
before the open.

Each of these opens happens only on certainty: the wait saw the process gone, or
signal zero answers ESRCH later (an app slower to quit than `waitSeconds` is
asked about until 180 s before the original bound, which leaves room for the
lease, the digest and the open); the promotion lease and the Quit observation
succeed; a custody check passes right before the open; and the slot's tree digest
is the expected build's. None reads or writes the journal, so startup settles the
operation as after any interrupted helper, and the terminal outcome is unchanged.
Nothing is opened after a frame that could not be sent, a failed Quit, a custody
check that fails right after the exit or right before the open, a panic while
waiting for the exit, a recover request, a launch that was asked for, an exchange
that did not say whether it happened, a tree that differed or could not be
verified since the last swap that returned success (a target that did not match
and stayed in the slot is not opened; once a compensation swaps it back, the
restored source is judged by its own verification), or any other failure after a
swap that left no launch behind. A panic inside the
execution before an exchange, or a custody check that fails during it, does not
stop the reopening by itself: custody and the digest are checked again before the
open.

Every launch the helper makes is `/usr/bin/open -n`. The LaunchServices root of
the desktop still runs while the helper does, from the bundle in the slot or the
one swapped out of it, because it waits for this helper; without `-n` `open` may
count it as the running app, only activate it, drop the arguments and return
zero. That holds for the first launch of a verified target, for the reopenings
above and for the launch of the restored source after a compensated apply, a
rollback or a recovery that settled `rolled_back`. The reference helper passes no
`-n`. A second start of the root from the same slot neither refuses nor hands
over: it holds no lock and starts its own Electron, and Electron's
single-instance lock and the promotion lease keep a second app out. The
installer's first launch passes `-n` as well.

Live recover runs the apply order (`update_helper.py` 1366-1376): marker capture,
pre-ACK readiness (the original `inspect_recovery`, observation only), process
identity, `waiting_for_exit`, exit, Quit proof, then one `Reconcile`. `recovery.Policies` adapts `recovery.ObserveCaptured`
and `NewCaptured` as the `HelperRecoveryPolicies` port, and the live helper attaches it
to the Milestone for `recover` only; apply and rollback carry no policy and the closed
helper still refuses recover. A recovery relaunches when it settled `verified` or `rolled_back`
(for `verified` it follows the relaunch contract below, with the hint action `recover` and phase
`completed`). A `cancelled` outcome never launches; a `rolled_back` one launches
the restored source with `-n`, as a compensated apply does. A live
rollback gets no post-Quit reconcile: its preflight phase set plus `Readiness.Recheck`
matches Python.

Relaunch follows `update_helper.py` run() (1382-1403) through the existing
`Milestone.Execute`. After `verified` it verifies the
permanent installed slot, journals `launch_requested`, measures
this helper process, builds the hint with phase `completed` and this helper's own pid
and start, and opens the image once with `/usr/bin/open`, following the Sparkle and
Squirrel.Mac model the owner chose (`relaunch-image-verification.md`). A zero exit
journals `completed`; a clean nonzero launch is `launch_failed` (exit 70, phase
`launch_requested`). The helper's open result does not prove a new GUI primary;
native installed acceptance must observe it. A relaunch request that settles
`rolled_back` journals `rollback_launch_requested`, opens the restored source in
the permanent slot and journals `rollback_completed`. The live helper alone supplies the launch capabilities
(`RelaunchArguments` from the bound protocol, `MeasureSelf` over the native probe and
the process-wait policy, joined before return); the closed helper supplies none and
still refuses relaunch. A timeout or other unknown outcome of `open` keeps the
journal at `launch_requested` and exits 79; the desktop reads the journal on its next
start and reconciles it. The accepted tree and installed Go/Electron executable
signatures are checked before open. The outer bundle is still unsigned and the
pathname launch has no atomic binding to the verified bytes.
Its pre-ACK refusals (update lock, marker, readiness, process identity, custody
fences, slot binding) follow the same refused-frame rule: a provably clean
refusal sends one `refused` frame instead of `waiting_for_exit` and exits 70.
The desktop selects it with no Python fallback.
`tests/native/updater/live_test.go` runs the compiled entry against a scratch
`/bin/cat` predecessor under `FAROL_LIVE_HELPER_NATIVE=1`. It has no apply or recover
relaunch case on the compiled entry, since `/usr/bin/open` is the only launch seam.
The launch is exercised in `infra/native/execution`:
deterministic Milestone relaunch tests (in `runtime_test.go`, which also holds the recovery ones) and, under
`FAROL_RELAUNCH_NATIVE=1`, `TestNativeMilestoneRelaunchEndToEnd` over scratch bundles,
which replaces `open` with a direct exec of a scratch executable and covers zero and nonzero open outcomes. Updater wiring
tests (`live_test.go` and `execution_test.go` in `apps/engine/modules/release/app/services/updater`) cover which capabilities each helper carries.
Not covered: the real LaunchServices `/usr/bin/open`, a shared install end to end
(it needs a root-owned Applications parent; the canonical-slot argument binding
is covered by `launchBound` and the argument tests), and any packaged or installed
run. The former private capture witness no longer covers this path. Also not
covered: that an `open -n` of a reopening or a restore starts a new process with
the hint while the root of the same bundle runs. The case is in the opt-in
`TestDesktopLauncherNativeRelaunchAfterHelper` and has not been run on a Mac.
Not covered either: that the opened app starts on a disk that is really full. It
probably does not: the copy of its image into `installed-execution/.capture-*`
fails and `DESKTOP_STARTUP_FAILED` has no notice. A later launch removes the
partial copy before it copies again.

The `closed_predecessor_ready` frame is selected: the desktop launcher
(`native/helper.ts`) reads it as the readiness handshake and then
transfers the promotion lease. It is transport evidence only and grants no
application effect by itself; execution still needs the continuation frame and
the custody rechecks above.

`apps/engine/modules/release/app/services/updater/closed_test.go` uses private symbolic native/transport seams with
the real parser/codecs. It checks correlation, order, boundary refusal, original
bounds, sticky uncertainty, copied/retained wrappers, joined return, panic and
cause retention, and with a symbolic readiness seam: its order before the frame,
refusal containment, the original bound, panic retention and the observation
admission's nil/ended refusals. These deterministic tests prove no physical inherited role,
lease, route or process. `apps/engine/modules/release/app/services/updater/updater_test.go` is a separately gated
Darwin fixture: Root alone allocates it with `FAROL_CLOSED_HELPER_NATIVE=1`. Each
case creates a fresh disposable home, actual predecessor process, inherited
fd3/fd4/fd5/fd6 helper child and physical slot/lease/routes. It retains directories,
stdout/stderr and actual `exec.Cmd.Wait` receipts, including failures. The parent
holds its lease through helper Wait and checks independent contention and flags.
A parent append after Wait checks the shared offset without seeking fd5 or aliases.
Neither fixture establishes production role authentication, original application
Quit, full helper readiness, clean terminal success, Dev/installed acceptance,
package/OTA acceptance or Python retirement.

## Captured readiness and application library

The `execution.NewMilestone` library, used by both selected entries, composes the original apply,
recovery and rollback policies over one independently copied request from the
original parser/protocol owner. `execution.NewCaptured` and
`recovery.NewCaptured` use those captured values without reparsing the wire.
Copies of a milestone share one consumed execution attempt, including missing
readiness, cancellation and concurrent calls. The independently parsing `Bind`
entries retain their existing behavior.

`InspectInstallation` accepts only `HelperInstallationObservation`. Apply requires
confirmed journal absence, an owned exact source/staged pair, no previous, failed
or rejected-target entry, verified trees and one device. Rollback preserves the
original predecessor-state guard and exact settled app/predecessor pair. Closed
rollback accepts only verified/completed; the live branch also observes
launch_requested. Closed phase refusals report the observed phase, while later
pair/tree/journal refusals retain the original refused phase and closed rollback
codes. Independent journal values and complete entry observations are repeated
around tree verification. A malformed, unreadable, mismatched or outcome-unknown
journal fails inspection; no failed read is retried as clean absence.

A readiness value retains private observations without writer, lock, namespace,
ACK, terminal or retry authority. Admitted execution repeats the observations.
Closed rollback additionally compares the original journal revision, phase and
exact pair before the first effect. In this policy library, offline recovery
retains the original crash-gap reconciliation path, although both entries refuse
offline recover; live recovery delegates its preflight to the original recovery
policy.

`HelperRecoveryPolicies` is the installation consumer's port. Trusted composition
must adapt `recovery.ObserveCaptured` and `recovery.NewCaptured` to
`Observe` and `Bind`; pure application services import no sibling service. The
observation-only recovery service cannot reconcile. Missing required policies or
native dependencies refuse; no substitute recovery engine or runtime is created.
Factory inputs are independent copies of the original request.

`infra/native/execution.WithObservation` projects the original native owner's
bounded reader, route fences, original absolute deadline, serialization and actual
return custody into an observation-only interface. It opens and closes no route,
repository or borrowed descriptor and obtains no writer admission. ReadJournal
returns independent values without seeding the installation writer's CAS chain.
ReadPhase and Prepare retain their original admitted revision ownership. A sole
classified return preserves its original code and private cause; multiple
independent failures retain opaque joined provenance. Native observation still
requires an independently valid original reader and custody owner; the library
cannot manufacture pre-ACK admission.

A helper log record carries the first execution code of a failure, else its
first recovery code, else `helper_failed`. The updater reads at most 128 causes;
an answer beyond them, as behind a cycle, is `helper_failed`.

The native execution runtime implements the relaunch effects: verification of
the permanent installed slot, self-measurement (`MeasureSelf`), relaunch-argument
building (`RelaunchArguments`) and the single `/usr/bin/open` launch
(`relaunch-image-verification.md`). Self-measurement and argument building are
optional `Config` capabilities that only trusted composition installs. The live helper (`farol run-live-release-helper`)
installs them only for a relaunch request; the closed helper supplies none and still
refuses relaunch. With a relaunch request and no installed capability, the runtime refuses without marking
completed. The arguments it dispatches must name the image it verified (the
shared `/Applications/Farol.app` or the owner's `~/Applications` slot);
any other application path refuses before an effect. Historical private
capture records remain under their original recovery owners.

Like the retained Python reference helper, the relaunch hands `/usr/bin/open -a`
a pathname after verifying the image through held descriptors. A writer running
as the same user can still replace that path between verification and
LaunchServices resolution. Copying is not a same-user exclusion boundary (see
[install namespace](install-namespace.md)), and this port neither narrows nor
widens that window. The helper does not look at the launched process afterwards;
native installed acceptance must observe the successor. The unsigned outer
bundle has no Developer ID guarantee. Deterministic tests cover callback ordering,
effect fencing, known versus unknown failure classification and the zero, nonzero and
unknown `open` outcomes with disposable fixtures. The gated native lane runs the
Milestone over scratch bundles with `open` replaced by a direct exec, but not
LaunchServices, a physical shared or installed image, or a packaged run.

This is independently buildable source foundation. This library does not itself
provide transport/ACK, terminal classification, physical installation and recovery
qualification, resource manifests, generated bindings or product selection. Boot
composes the readiness gate, ACK and terminal mapping only in the closed
and live helper entries above; the relaunch capabilities are composed only in the live
helper for a relaunch request, the closed helper refuses relaunch and recover, and
offline recover is refused by both. The desktop selects these entries and the
Python helper is retired from the update path (its file remains until deletion). Pure
application/input tests and race/vet are policy evidence; native and updater tests run
their physical cases only in their gated lanes and are otherwise compile-only. Neither
establishes native admission, a live filesystem/process, full CI, package, installed,
OTA or release acceptance. Root owns independent review, integration and those gates.

## Existing-only journal observation

`journal.WithObservation` opens the original operation through a borrowed route
File and the consumer's `HelperJournalObservationAdmission`. That admission
rechecks route/slot custody and shares the original gate and retained uncertainty;
it supplies no stopped-writer or update-exclusion proof. The callback receives a
sealed `Observation` with only the original bounded `ReadHelper`. It exposes no
writer constructor, CAS, prepare, repair, descriptor or close capability. Copies
share the original repository lifetime and refuse after synchronous cleanup.

Reads do not create a journal, seed a writer revision or repair malformed state.
The original deadline and before/after admission checks remain in force. Native,
callback and cleanup causes stay behind closed public error text; failed or late
reads retain uncertainty in the original owner. Subsequent effect composition
must independently obtain full writer admission and reobserve that same journal
under its update and instance exclusion. Observation alone is never a readiness,
ACK, effect, retry or ownership grant.

The explicitly gated disposable Darwin fixtures check existing-only reads,
physical route binding, scope expiry, independent values, refusal/uncertainty and
private callback-cause retention. Their admission and lease are symbolic. These
checks do not prove a production predecessor, real lease or full pre-ACK helper
composition, and do not select Go or retire the Python helper.
