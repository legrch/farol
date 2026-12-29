# Farol GUI test policy

## Portable Linux checkpoint

Activate the pinned local toolchain and use the verified source checkout. With
already-cached modules, this bounded read-only test needs no provider:

```sh
GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go test -mod=readonly ./apps/engine/modules/computer/app/services/mutation -run '^TestConnectorObservationAfterLeaseExpiryPreservesOriginalOrigin$' -count=1 -v
```

Record the actual source SHA/tree, command, platform and terminal result. This
test and `npm run typecheck` provide source evidence only. Native Electron UI,
Seatbelt/process confinement, Keychain, canonical macOS packaging, installed
File Computer and deleting the old application and installing a new version over the kept profile remain `MAC_REQUIRED` until tested on
the exact Mac candidate. A skipped native case or a Linux shell command does
not establish those capabilities. Keep original failures and unknown effects.

## Source test scopes

`task test:unit`, `task test:integration` and `task test:fast` use
`tooling/test-scope-plan.mjs` and `tooling/test-scopes.mjs`. Each accepts
`-- --list` for a read-only JSON plan. The npm aliases use the same runner.

- **Unit:** TypeScript policies/components, React component tests, bounded Hunt
  properties, and Go app/domain plus IPC value/codec tests. Static source checks
  remain source evidence, even when their old path says `integration`.
- **Integration:** actual module/adapter collaboration, process/filesystem/native
  tests, architecture and wire checks, transitional native-release Go tests, and
  the separate disposable ordinary-Git reference fixture. Whole mixed files stay
  here. Pure test files selected as unit are not repeated.
- **Fast:** the complete unit selection.

Discovery accounts for test files under the declared source roots. Reviewed
exceptions correct legacy folder placement; unknown locations, missing declared
files and empty suites fail closed. New or changed tests need a scope review.
Remaining mixed integration files are classified conservatively; their folder
does not upgrade a fixture into native or product evidence.
Co-located `name.test.ts(x)` files beside source under
`apps/desktop/` are discovered too; ADR-0002
[decision 7](decisions/0002-uniform-names-tests-composition.md#7-typescript)
states where they run and how they stay out of the build.
TSX tests outside the renderer directory use the same source classification and
main Vitest configuration as TS tests. Renderer TSX remains in its separate
configuration. C09's discovery subset is checked by
`C09 assigns TSX fixtures to their scope and the actual main runner includes them`
in `tests/unit/test-scope-plan.test.mjs`, plus actual execution of
`tests/e2e/fixtures/scope-discovery.test.tsx`. These are test-runner checks, not
assembled-product or native evidence; the complete-suite union remains open below.
Standalone `.e2e.mjs` native/browser adapter witnesses retain their existing
explicit entrypoints and are not yet part of these registered source scopes.
Their further classification and inclusion remain part of the complete test
contract; the new integration command does not claim to cover them implicitly.
The [standalone entrypoint inventory](testing-standalone.md) records these
scripts, their distinct scenario selectors, required artifacts and known limits.

The runner requires Node 24.20.0 or 26.7.0, Go 1.27.3 and already-installed local
dependencies. `FAROL_TEST_GO` may name the local Go executable. Go toolchain/module
downloads are disabled. Integration Vitest files run in serial groups of at most
16 files, each with a five-minute deadline. This prevents the combined runtime of
several compiler/native suites from exhausting one collection-wide deadline.
Each suite has a declared deadline; suites run once in
sequence, stopping on the first failure or unknown terminal. The cloud scope runs
on after a red suite and still fails; it stops after an unknown terminal or a suite
killed for its deadline. Cleanup observes the
exact owned child and permits at most one bounded termination request. Unknown
children remain recorded and must be reconciled before another native run.
Catchable SIGINT/SIGTERM stops further issuance and uses that same bounded cleanup.
Uncatchable termination and descendant-process cleanup are not proven by a parent
terminal; an interrupted receipt cannot establish that those processes stopped.

Reports under `_output/evidence/test-scopes/<attempt>/report.json` retain the
selection, literal commands, child terminals, logs, selected/executed suite counts,
passed/failed/blocked/not-run suites and actual test counts. Go counts include
subtests. The runner checks exact Vitest files and Go packages rather than treating
exit zero as proof of selection. Zero execution, incomplete reports and selection
changes fail. A prerequisite failure is `BLOCKED` with zero executed suites.
The selection digest binds test/selector bytes, not all production source or a
candidate; reports explicitly describe current working-tree evidence and host
platform. Integration build tests can replace disposable `_output/build` bytes;
preserved candidates must remain in their separate evidence directories.
Complete assertion-failure reports retain their actual counts. Missing, unfinished
or invalid reports leave counts explicitly unavailable; pending Vitest assertions
are not relabelled as skipped tests.

These are provider-free source scopes. An environment allowlist removes inherited
provider credentials, proxy settings and Node injection flags. It is not a sandbox:
normal HOME and host executables remain available, and complete browser, Node, Go
and descendant-process egress containment is not established. Do not describe these
reports as hermetic assembled E2E or live-provider compatibility.

Existing `task ci`, `task ci:fast`, `task test:core`, coverage and package/native
wrappers keep their prior checks. `task test:e2e` still means the existing packaged
Electron lane below. The `task test` aggregate now exists (see
[VM testing](development/vm-testing.md)): it runs each automatic closed-contour leaf
exactly once and deliberately excludes `qa:*` journeys, package-candidate variants,
parameterized witnesses and dev-byte journeys; a `task qualify:live` contract does not
exist, and no alias silently builds a candidate, omits a native prerequisite or
consumes provider quota.

## Evidence hierarchy

Electron tests should not interrupt the owner's desktop merely because they exercise
a renderer. Use the least visible route that preserves the evidence:

1. Pure policy and geometry run under Vitest with no Electron process.
2. DOM and screenshot scenarios run in a `BrowserWindow` created with
   `show: false` and never shown.
   Ordinary `npm run preview` and `task run` launches retain foreground product
   behavior. The explicit `task run -- --hidden` owner option maps only to hidden
   presentation through the same committed-candidate/snapshot/NEW-profile admission.
   It does not enable E2E overrides, debug access, another profile or primary-display
   permission. A hidden owner run still requires normal Quit and cannot prove visible
   interaction. It refuses a second-instance reopen. Ordinary owner requests and
   acknowledgements remain version 2; background-only requests use the distinct version 3
   with required true intent. Older strict version-2 primaries reject that request and
   publish no acknowledgement. The secondary waits at most the existing 10-second deadline,
   then reports `unverified` with guidance to Quit before a hidden launch. That timeout is
   not an explicit refusal acknowledgement, and it never triggers an ordinary reopen,
   protocol fallback or replacement launch.

Preview tests request `--preview-window-mode=hidden` and check window visibility.
The E2E harness also sets `FAROL_E2E=1` for one bounded startup-delay argument;
without that explicit harness marker the delay is ignored. This makes a second launch
during startup deterministic without changing the owner command.

The default preview run exercises a second launch during startup, ordinary
startup, both launch orders with an isolated Legacy fixture and the two
execution fences. It checks demo views and owned process exits. The lane
contract records Product Agent as `NOT_QUALIFIED`.

The following Dev workloads run independently of `task test`.
Hosted Linux runs both over its test application
([the lanes](development/ci.md#hidden-electron-lanes-on-linux)).

`task test:soak` is the separate hidden lifecycle/performance lane. It fixes the
seed, performs five warm-up cycles, then fifty measured create/close cycles in batches
of five ordinary task surfaces (`-- --cycles=<count>` changes
their number, and fewer than fifty is reported as `SELECTED`, never as the lane's
pass). The Chat options and Find a page overlays alternate, and two fixed batches restart the application on the same private state before the final
zero-task restart. The lane records provider navigation separately from local create,
overlay, and close latency, plus windows, `WebContentsView` instances, renderer
contents, the shared download listener, the absence of a runtime child,
main-process file descriptors, Electron working set, and main-process active resources. Its budgets are
declared in the driver before measurement. Every batch must return to zero tasks and
provider surfaces. The result is the `report.json` of its attempt under
`_output/evidence/lifecycle-soak/`; it is
deterministic `FIXTURE_APP` evidence, not authenticated-provider performance.

`task test:persistence-fault` is a separate hidden `SIMULATED_FAULT` lane.
It admits one task durably, then makes the store's directory read-only, so that Go can
commit nothing more, while the provider URL and lifecycle continue changing. The task
must become visibly outcome-unknown, a later owner mutation must fail closed, Quit must
name the saves as unconfirmed, and the retained file must remain at the last
successful snapshot. Its exact-head report is the
`report.json` of its attempt under `_output/evidence/persistence-fault/`.

The final owner journey is separate from automation: `task run` is launched with
the normal home and no test-only application arguments, the harmless Legacy connector
read is repeated around it, and the application is quit by its exact instance. This
live observation must be recorded as blocked when the connector is unavailable; status
JSON is not a substitute.

## Why hidden evidence is still valid

Electron documents that a `BrowserWindow` created with `show: false` paints by
default while initially hidden. Playwright's Electron API can inspect the main
process and capture a renderer screenshot without requiring OS-level visibility.
The hidden preview checks window visibility and process ownership. Native focus
and visible interaction require separate evidence.

Primary references:

- <https://www.electronjs.org/docs/latest/api/browser-window>
- <https://www.electronjs.org/docs/latest/api/screen>
- <https://www.electronjs.org/docs/latest/api/structures/display>
- <https://playwright.dev/docs/api/class-electron>

## Running one journey instead of the whole lane

The ordinary lane launches every instance it declares and drives every case it
owns. `--only=<selector>[,<selector>…]` runs just the segments a selector
names, so a single journey can be re-driven against the real application while
a defect is being fixed. A selector is a segment name or a case-id prefix a
segment owns, and `tooling/e2e-selection.mjs` holds the map; a selector that
matches nothing fails the run before anything launches.

A selected run is reported as `SELECTED`. That status is terminal, so the
attempt still closes honestly, but it is never `PASS`: `evidence-eligibility`
rejects every non-PASS outcome, so a selected attempt can never be bound, and
the lane's required cases are not evaluated against it. Selection is for
reproduction. A qualifying run covers the full lane. Unselected instances
still launch and close.

## When a late harness failure is not a product failure

The runner accumulates its case list as it runs. It hands the live lists to the
evidence attempt with `trackRecords`, so a run interrupted by a late exception
records the journeys it actually executed instead of a terminal receipt reading
`cases: []`.

`close()` reads the application three times — window presentation, runtime
children, and the close itself. An application that has already exited cannot
answer any of them, and Playwright reports that by message alone. Those reads
go through a guard that recognises exactly the "target is gone" shapes and
rethrows everything else. When it fires, the run records a
`closed-before-inspection` observation naming the case that owned the instance,
keeps the run classified as a failure, and does not count a quit it could not
prove. That keeps "the product exited early" distinguishable from "the harness
raced its own close", instead of one opaque exception thrown out of a `finally`
that replaces the real first failure.

## Tests that need the Bash sandbox disabled

`tests/integration/evidence-observe.test.mjs` observes real operating-system
processes. Under the Bash sandbox it fails 3 of 5 — two time out after 30 s
with `condition never reached`, and one reports an extra `PRODUCT_NOT_OBSERVED`
reason — and passes all 5 in under four seconds without it. The same applies to
any Electron or end-to-end run. The failures are an artifact of the sandbox,
not of the code under test.

## A new case is declared in the same commit that records it

`tooling/evidence-cases.mjs` is the independent declaration of what each lane must run, so a case
the runner records but the contract does not declare makes the lane's completeness check
meaningless. Add the declaration beside its siblings in the same commit that adds the
`cases.push`, and run `tests/integration/evidence-cases-contract.test.mjs` — that test is what
catches the omission, and it is cheap enough that there is no reason to discover it from a lane.
