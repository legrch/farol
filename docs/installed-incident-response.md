# Installed application incident response

An owner report that Farol will not launch or reconnect is an incident. Restoring a usable installed application takes priority over feature
work and broad acceptance or repeated formal review cycles.

## Restore first

1. Establish the exact installed path, version, observed failure, and owned
   process state. Preserve the existing application, profile, workspaces,
   connection settings, journals, and recovery evidence using recoverable moves.
2. Select a known working package or a bounded hotfix. Run relevant regression,
   type, and static checks, inspect the owned diff, and commit coherent source.
   Build with `task package` from clean committed bytes; retain compiler,
   dependency, source, resource, and package attestation.
3. Verify the packaged application's actual startup, normal quit, and reopen
   with disposable state. These checks establish packaged lifecycle behavior;
   they do not establish the installed profile or live connection.
4. Restore the owner's authorized installation promptly: quit Farol and put the
   working application at `/Applications/Farol.app`
   ([install a new version](guides/updates.md)). Keep the recovery evidence until
   the replacement has been read back and launched.
5. Verify the installed application's startup and connection, then perform
   bounded real Computer checks: files, Bash/Git, process cancellation, and
   reconnect. Record source, packaged, installed, and live results separately.
6. Resume aggregate acceptance and risk-based formal review after restoring
   usability. Report open findings and limitations explicitly. An emergency
   installation does not by itself authorize public release or accepted-main
   advancement.

The Lead should use existing owner grants for diagnostics and installation rather
than repeatedly asking for them. A machine restart interrupts other applications
and requires an explicit owner decision when it is necessary.

## Select the exact installation

Resolve an installed incident by the canonical bundle path, not the display
name. Historical build bundles can also be named Farol, and macOS may select
one of them when asked to open an application by name. For the owner's global
installation, launch only `/Applications/Farol.app` through its outer launcher.
Never launch a historical bundle or its embedded vendor executable as a fallback.

Before interaction or replacement, compare the installed version and source/build
receipt with the actual process paths and the running UI's accepted resource
identity. A visible window or a matching display name alone does not identify
the installed build. Binding to an already running native window is distinct
from executing an embedded vendor runtime directly.

When the owner retires an old installation, stop only its positively identified
processes and remove that exact bundle from the active installation path using
recoverable custody. Unregister the retired bundle's path. Preserve its source,
profile and uncertain-operation evidence. Keep one canonical installed path;
retain replacement custody outside ordinary application launch locations.
Do not alter unrelated Dock entries or choose between identically named icons
without confirming their target identity.

## Preserve uncertain work

Recovery must not replay an operation with an unknown outcome, invent process
cleanup evidence, discard journals, reset credentials, or replace a working
profile with an empty one. When prior write descendants cannot be excluded, use
the explicit preserved-state recovery contract and genuine native evidence.

## Evidence and follow-up

The recovery backend separates stored archive observations from Computer
readiness. After one Computer store constructor refuses, it can expose only
the existing archive reader when that constructor explicitly confirms that no
native description was acquired or that every acquired description was closed.
Missing receipts, unknown cleanup or unknown publication still refuse startup.
The original component error is retained; the store is not reopened or repaired.
Profile, physical-root, current-owner and archive-claim checks remain effective.

The Desktop consumes the original validated, immutable handshake capabilities.
All five Computer methods must be present together or absent together. In the
archive-only case it sends no Computer deactivation or publication probe, and
folder queries remain unavailable. Partial or broadened recovery surfaces
refuse. A live Computer store still requires its original publication ACK;
unknown publication never selects the archive-only path after dispatch.
Archive data stays `stored_unconfirmed`, with no predecessor drain, effect
settlement, historical identity change or authority inferred from readable text.
Disposable native cases cover a malformed Computer snapshot and an independently
held Computer lock; they do not prove recovery of an existing installation.

Retain the incident's failing observation, selected source and package identity,
representative checks, exact installation result, and first successful live
operation. Each incident should add regression coverage for its actual cause.
Track broader acceptance and deferred findings after restoration instead of
holding the user's working installation behind another complete review ladder.

## Cold backend startup deadline

The desktop uses a bounded 15-second budget for the original Go startup,
including Shell metadata delivery and the first handshake. Runtime attestation
and retained journal initialization can exceed the ordinary two-second RPC
budget on a cold launch. Ordinary operation deadlines remain unchanged. A late
or missing startup response stays outcome-unknown; increasing the budget never
retries a failed startup or settles its retained run marker.

Before that spawn, the host qualifies its compiled resources and the nested
Shell runtime within one separate 10-second budget
(`CORE_QUALIFICATION_BUDGET_MS`). That work hashes about 320 MiB, which takes
about 0.3 seconds on an idle Mac but measured 2 seconds on a busy launch. The
former 2-second budget therefore refused one start in fifteen. The two budgets
run in sequence, so a cold launch spends at most 25 seconds of budget before it
either becomes ready or refuses. The qualification deadline is checked between
filesystem operations and does not interrupt one that is already pending, so a
stalled filesystem call can hold a launch past that sum. The qualification budget is liveness only: digests and
the final file-identity recheck decide integrity. A spent budget refuses with
`core_resources_deadline_expired` or `shell_runtime_deadline_expired`, never
with the unqualified code, and is not retried; the user opens the app again.
Qualification time is not taken from the child's budget, because a shortened
handshake would turn a slow but working launch into an outcome-unknown failure.

## Idle settings poll after a desktop delay

A delayed desktop event loop can make an expired timer run before an original settings or browser poll reply already waiting on stdout. The client allows both reciprocal poll lanes one IO observation turn for that original response, retaining its exact correlation and sending no replacement request; the storage pump retains its own empty-poll check. Only a validated empty response of the correct poll shape from the same Go generation can resume polling after the deadline. The fired timeout remains authoritative even if the wall clock moves backward. A late command never reaches physical storage, even when the command's own deadline would still permit it. Missing, malformed, crossed or changed-generation responses still fence delivery; ordinary RPC, storage-write and reply-ACK deadlines keep their existing unknown-outcome behavior. No fence is cleared and no write is replayed.

The native pipe regression blocks the Node event loop for 16 seconds with a controlled empty peer response. It proves queued-IO recovery for that boundary, together with deterministic expired-command and missing-response cases. It does not establish the cause of a historical incident, Electron file-picker behavior, Go state reconciliation, startup-marker recovery or installed application acceptance; those require their own disposable native witnesses.

The Go storage exchange treats readiness as a wake-up, retaining the original command in its pending slot until a valid poll acquires it. It checks the poll's cancellation and deadline together with the command's original deadline under the delivery lock. Expiration before this admission returns an empty poll without consuming, replacing or renewing that command; a subsequent valid poll may receive it once. A command already issued to the host still retains the existing lost-reply and unknown-write fences. Go regression tests cover expiry and cancellation during lock contention, unchanged command identity/bytes/deadline, and concurrent poll delivery followed by quiescence. They exercise the reciprocal storage port, without physical configuration writes or proof of Electron or installed recovery.

The explicit packaged native startup harness mode `--settings-idle-delay --reopen` blocks the real Electron main loop for 16 seconds in each of two disposable same-profile lifetimes, checks unchanged Go lifecycle bytes and ready Settings, and requires confirmed ordinary Quit before reopening. It retains bounded browser-failure diagnostics and readiness classifications; failed or uncertain profiles are preserved without another launch. This synthetic-provider scenario does not exercise a native file picker, lost write, Force Quit, tunnel interruption, arbitrary descendant cleanup or the installed production profile.

## Withdrawal during execution resource recheck

The original asynchronous resource recheck remains part of the admitted startup.
After it returns, connector Configure and the local runtime start must recheck
Quit/stop and the original transport observation epoch before dispatch.
Stop or Quit while that filesystem check is pending must produce no later
native launch. Resource validity does not establish current admission. The
source-level host fixtures exercise this pending phase separately from real
resource attestation and installed process evidence.

## Connector internal preparation withdrawal

Configure, Doctor and Start carry the caller's original synchronous admission
check. Configure checks it after resource validation and directory preparation,
then immediately before init. The production anchor starter checks it after
executable/resource validation and immediately before spawn. Quit or
withdrawal of the original recovery observation therefore refuses a late native
dispatch even when the accepted image remains intact. A pre-dispatch withdrawal
is classified as not started, never an unknown spawn or profile-write result.

## Connector polling observations

The explicit Check connection action keeps local readiness, helper-reported polling and external attachment separate. Its metrics adapter reads only the original active child's private loopback `/metrics`, with a one-second abort, no redirects and a 256 KiB/4,096-line bound. It projects only unique numeric reports for `commands_poll_cycles_total`, `commands_poll_errors_total` and `commands_poll_last_successful_timestamp_seconds`; labels, raw bodies, upstream error text, credentials and caller-selected URLs are excluded. Missing, invalid, ambiguous or unsupported metrics remain unobserved.

The existing Go connector owner handles `computer.connector.polling` as a read-only Query on the inherited desktop pipe. It is absent from the external connector endpoint. Original binding/current-owner guards remain required; pending, withdrawn or uncertain owners cannot be restored by a positive sample. Go uses its own injected clock to distinguish a helper-reported success within 90 seconds, an older success, an explicit zero/no-success report, and unknown or future time. This diagnostic neither changes Settings/journals nor grants attachment, permission, replay, restart or clean-retirement authority. The host and renderer recheck the original runtime and generations before displaying the observation. A delayed completion after Stop, owner replacement or terminal child observation is withheld.

The new polling Query retains its original five-second host budget and one-shot request ID. A stalled main loop may run its timer before an original reply already waiting on stdout; the client allows one IO observation turn to settle only that exact pure read. A complete valid response with the original context, binding, samples and state shape is discarded after expiry, returning a known expired-observation refusal while preserving the original bridge. It never publishes late positive polling evidence, resends the request, renews authority or clears an effect fence. A fired timeout remains authoritative through clock rollback. Missing replies and late protocol errors, malformed/crossed data or generations still fence the bridge. All other ordinary RPC, write, command and ACK deadlines keep their existing behavior. The host rechecks the same runtime/owner before reporting expiry; an owner change still withholds that receipt.

Metrics HTTP 503/504 or stale polling do not enter the local health watcher's recovery port. This observation adds no automatic proof refresh or reconnection behavior. Controlled Go policy/boot mapping, HTTP parsing, original-child doubles and DOM cases qualify their stated source boundaries only; actual packaged Electron/Go outage/sleep, live helper compatibility, installation and external-call acceptance remain separate gates.

**Current Setup redesign status:** `connector-polling.e2e.mjs` and its declared variants emit a named `NOT_RUN`, `qualifying: false` record before native harness effects. They depend on removed Settings Diagnostics and Connection projections. A zero command exit is retirement, not a native witness. Current renderer and connector policy tests remain source evidence; packaged outage/sleep, installed and live qualification remain unrun until a current native journey replaces this observer.

The following paragraph preserves the historical witness design; it does not describe runnable current coverage.

The retained historical Dev witness `node tests/e2e/connector-polling.e2e.mjs --run-native` required clean current Go-selected bytes produced by `task package` and verifies the attested development entry, isolated HOME/AppData proof, original hidden Electron/Go child and synthetic helper. It drives normal configuration and actual React Check local connection, stale/no-success/missing/503/504 metrics, a 16-second main-loop stall during held HTTP, ordinary clean Quit and one same-profile successor. A separate fresh invocation with `--go-callback-delay` pauses only the exact original Go PID, starts the explicit check, blocks the main loop and resumes that same Go child to expose queued-RPC deadline behavior. A third fresh invocation with `--network-loss` makes the synthetic helper close its loopback connections (no HTTP status) for a bounded window, then restores them: it asserts the live Connection status leaves the recent state, the product's `/readyz` observation ladder (delays 0, 1, 5, 15 s in `connector-transport-watch.ts`) stays within its length and spacing, the status returns to recent without any click, and the same helper, Go backend and runtime remain. A sustained outage that exhausts the ladder triggers the product's one-shot transport recovery and is not covered. None of these cases exercises a live control plane or actual OS sleep; failed/unknown profiles and original reports are retained without replay, a second Quit or an owner-beta acceptance claim. The existing owner-beta lifecycle gate remains unchanged.
