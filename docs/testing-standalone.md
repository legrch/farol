# Standalone test entrypoints

This source inventory covers the `tests/e2e/*.e2e.mjs` entrypoints that stood at
`c3616b5a2371a9d78dbaa1c8adc435974328760c` and are still here. It records existing selectors and
prerequisites, not execution or acceptance. The later C09 TSX discovery correction
does not register these scripts in `test:unit`, `test:integration` or `test:fast`.
See [testing scopes](testing.md) for the commands that are implemented.

The external Go connector switch has additional tests outside this historical
E2E inventory. `tests/unit/go-computer-mcp.test.ts` uses the MCP SDK in memory;
connector client/host/launch/verification unit files use bounded offline fixtures.
`go test -race -p 1 -run '^TestNativeConnectorSocket' ./pkg/socket`
uses real disposable Darwin sockets and files and needs the exclusive native
lane. It does not launch Electron, a child backend or a provider. Existing E2E
scripts that construct `computer-launch.json` select the legacy adapter; they do
not prove the normal desktop `computer-go-launch.json` path. That path still
needs measured package, normal Dev and genuine external-client evidence.

`tests/integration/go-connector-launch.test.ts` covers the production protected
launch loader using real disposable files, path substitution and one bounded
`mkfifo` child. It requires the same native lane and does not establish normal
application startup. Cloud also runs it on Linux with `/tmp` standing in for the
loader's `/private/tmp`, which is no evidence about the macOS path. Authoring or compiling this suite is not native execution
evidence.

`go-computer-mcp.e2e.mjs` consumes an independently pinned schema-4 candidate:

```sh
node tests/e2e/go-computer-mcp.e2e.mjs --check \
  --candidate-root /absolute/preserved/app \
  --source-sha <40hex> --build-id <64hex>
```

Replace `--check` with `--run-native` only in the exclusive native lane. The
runner verifies the build/input/core manifests and every joined production
source against the candidate's sealed input ledger. It compiles a separate
recorded test controller; it does not rebuild the candidate. Its source-matched
DesktopGoCore constructor opens disposable authority and the real Go publisher,
then the candidate's actual MCP executable serves a bounded legacy stdio client.
The journey covers catalogue/bootstrap/list/read/search, a hash-bound create/edit,
duplicate suppression, retained result after reconnect, current authority
withdrawal, ordinary closure and refusal with the selected backend closed.
MCP children close through EOF without signal escalation. Go uses the production
host cleanup and clean-retirement checks; a failed or forced retirement does not
pass the journey. Failed or uncertain fixtures remain preserved. Reports record
candidate and controller identities and content-free request progress.
This is native adapter composition, not normal Electron startup, a tunnel,
ChatGPT-client, installed workflow or complete network-containment qualification.
The standalone entry is not registered in an aggregate by this documentation.

On Linux only, `--run-native --tested-app` takes no pins and drives the test
application under `_output/linux-app` in place of a candidate. It qualifies no
candidate, and the Shell modes are reported as not run there. The hosted
`go-computer-mcp` lane is this mode; see
[Continuous integration](development/ci.md).

The shared identity import surface in `tooling/harness-identity.ts` and witness
configuration in `tooling/exact-package-witness-inputs.mjs` are declared
attested harness entries. The candidate builder compiles them and their transitive
imports through the same source/dependency input hook as packaged scripts. It
is not an exception to the witness's byte comparison. Exact test-owned controller
inputs are declared separately in `tooling/exact-package-witness-inputs.mjs`;
new helpers and dependencies must occur in the sealed ledger.

`node tooling/build.mjs --check-witness-inputs` compiles the actual candidate
script graph with writes disabled, then checks every transitive input of the
registered exact-package witnesses against that graph and the exact controller
exceptions. `task test:witness-inputs` runs this cheap check on Darwin, where the
reviewed packaging compiler is available; `task ci` and the hosted `native` job
include it, and the Linux `task ci:cloud` gate does not. It does not build Go/native resources, execute a
witness, allocate a profile, or replace an existing candidate. Candidate builds
repeat the same coverage check before sealing their input ledger.

The separate `connector-daily-lifecycle.e2e.mjs` packaged witness keeps a bounded
fixture journal of TERM delivery, exit-handler entry and completion of the
synchronous atomic exit-receipt write. It copies those observations into the
suite report unconditionally from cleanup's `finally` path, before deleting
owned roots, including when recovery times out or Quit fails before receipt
validation. Trace discovery is independent of terminal receipt parsing; each
available journal is retained even if another trace cannot be read. Read
failures are reported separately and fail cleanup without replacing the
original case failure.
The journal is diagnostic only: every owned tunnel still needs its original
`phase: "exited"`, `exitCode: 0` receipt and confirmed process/group absence.
A running receipt or a tunnel killed before its own exit receipt is never
converted into a clean exit.

Connector mutations have separate lower-layer evidence:

- `TestConnectorV3*` in Computer domain and repository tests checks exact retained
  bytes, full uint64 connector generation, immutable origin and shared-key
  conflicts. Repository effects are injected memory storage.
- `TestConnectorMutation*` and `TestConnectorObservation*` in the mutation service
  use injected authority, journal and native ports to check one-effect execution,
  expiry, current read guards and retained uncertainty.
- `TestConnectorContract*` checks explicit DTO mapping and original result copies.
- `TestConnectorMutationRead*` in `tests/integration/computerroot` joins the real connector/execution read
  policy with injected storage and endpoint, including final withdrawal.
- `TestConnectorMutationRoot*` joins the same mutation owner, Settings operation
  ledger and retirement gate. It checks concurrent duplicates, current-authorized
  observation after reconnect, and uncertainty surviving connector close. Native
  storage, effects and endpoint drain remain explicit doubles.
- `TestConnectorMutationWire*` invokes the actual registered Go handlers with
  those owners. It covers strict request identity and bounds, write/edit receipt
  mapping, duplicates, closed slots, current read authority and original retained
  provenance after reconnect.
- `apps/desktop/mcp/engine/connector.test.ts` uses injected streams to check required
  effect IDs, same-stream duplicate suppression, exact outcome correlation and
  unknown transport outcomes. It does not execute a native socket or mutation.
- `apps/desktop/mcp/engine/change.test.ts`, `connector-mutation-wire.test.ts` and the
  mutation cases in `go-computer-mcp.test.ts` check the generated field limits,
  current/original identities, content-free outcomes, handshake advertisement
  and existing MCP fence/drain with injected clients and in-memory SDK transport.

These selectors neither run native effects nor qualify the external mutation
route, clean retirement, installed recovery or a live ChatGPT connector.

`go test -race -p 1 -run '^TestNativeConnectorMutation' ./tests/engine`
builds the real `farol` binary and starts it the way the desktop does, with an
actual private socket, mutation journal and disposable workspace. It covers
create, collision, exact-hash edit, stale preimage refusal, reconnect
observation, duplicate suppression and current authority withdrawal. Workspace
consent, the browser page and the MCP adapter are the test's own. No Electron,
MCP process, provider or real host retirement is exercised. It needs no flag and
no exclusive native lane. The `TestNativeSettingsMutation*` suites in
`apps/engine/boot/container` protect the shared owner's Settings and retirement
behavior, with explicit fixture terminal/host facts; they need `-ingress-native`.

The gated tests skip in a plain `go test`. The core gate runs them in the
`ingress-native` step (`node tooling/check-ingress-native.mjs`): every package
that has one, listed there, as a whole with
`-ingress-native`, one package at a time and without `-race`. The step is part of
`task test:core` (the `portable_core_rest` job, the `linux.yml` job of that
part and `task ci`) and of `task test:core:native` (the Mac core lane), and these run it
after their race run. The cloud shards schedule it as a step of its own, not tied
to the race run of these packages. It drops test selection flags from `GOFLAGS`
and fails when a package passed no test or a test skipped for want of the flag. Tests behind the
`farol_native_process` tag and the
measurements (`-soak`, `-journal`, `-cold`, `-idle`, `-fresh-scale`, `-record`)
still run only when selected by hand.

The complete `task test` union remains open. A missing binary, artifact,
predecessor, containment mechanism or authorized display leaves its required
scenario blocked. A check-only, build-only, selected reproduction or blocked-focus
result is not a complete-suite pass. Do not invoke these scripts as one batch
without reconciling their prerequisites and original operation outcomes.

## Existing scripts and scopes

All names below are relative to `tests/e2e/`. "Default" means no scenario flag.
Development and package artifacts are distinct evidence inputs. Adapter tests
exercise production collaborators but do not establish the normal application
journey. Native-client compatibility below uses synthetic upstreams and does not
prove a live authenticated provider or whole-process containment.

After the Setup redesign, explicit retirement is coverage evidence of `NOT_RUN`, not a passing native journey. Source behavior remains covered by `npm run test:renderer` and the focused help-routing, Setup-helper and retirement unit tests. Those checks do not replace built-app, native-host, installed or live-provider evidence.

`sign-in-continuity.e2e.mjs` adds a separate current journey to the historical
inventory below. It requires a clean exact schema-4 build, explicit absolute
`FAROL_RENDERER_TEST_ELECTRON_ROOT` validated by the runtime contract, and no
selector.
Hidden Electron/Go uses disposable state and a synthetic loopback browser/popup
to verify one shell, explicit Sign in return, retained document identity through
popup cancellation/navigation/search, wide and compact native bounds, zero Send
and clean drain. Separate shell/browser captures are not a composited native
screenshot. It does not qualify Google, live sign-in, a tunnel, an installed
workflow or foreground OS focus.

| Entry                              | Scope and selectors                                                                                               | Required inputs and limits                                                                                                                                                                                                                                                                                                   |
| ---------------------------------- | ----------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `chatgpt-public-source.e2e.mjs`    | Adapter: `--run-native`; `--run-native --composer-only`                                                           | Declared Node, esbuild, Playwright, pinned Electron and controlled source. Hidden production DOM adapters. `--build-only` with optional `--composer-only` is preparation, not execution.                                                                                                                                     |
| `go-chat-normal.e2e.mjs`           | Adapter composition: `--run-native --candidate-root <absolute> --source-sha <40hex> --build-id <64hex>`           | Clean schema-4 candidate with Go core, pinned tools/dependencies, macOS arm64. Includes two turns, Computer read/revocation and lost-Send-ACK cases. Uses production constructors, not normal main/UI. `--contract`, `--check`, `--build-only` are lower boundaries.                                                         |
| `preview.e2e.mjs`                  | Partial assembled application: default or `--only=<selector>`; special Setup-dependent modes are retired          | Removed Setup/Settings dependencies emit named `NOT_RUN`, `qualifying: false` records. Remaining selectable segments are `ordinary-startup`, `legacy-start-order`, `fence-unheld`, and `fence-reconciled`. Their partial report is `SELECTED`, never full-lane `PASS`. Native requirements still apply to runnable segments. |
| `dev-onboarding-startup.e2e.mjs`   | Partial assembled application: default; `--installed-tunnel-client`                                               | Current startup/navigation, saved-workspace readbacks and lifecycle checks remain runnable. The removed partial-profile overview continuation is recorded in `retirements`; its presence makes the final status `NOT_RUN`. Cleanup failures remain failures. No full native Setup or live-provider qualification.            |
| `react-shell.e2e.mjs`              | Assembled application: no declared selector                                                                       | Clean schema-3 build, absolute `FAROL_RENDERER_TEST_ELECTRON_ROOT`, reviewed runtime digest, Playwright. Hidden normal main/UI with synthetic document.                                                                                                                                                                      |
| `guided-setup-selection.e2e.mjs`   | Retired legacy composite for all declared selector combinations                                                   | Validates its ordered selectors, then emits `NOT_RUN`, `qualifying: false` before harness effects. Its removed overview, advanced-policy and challenge-card prerequisites prevent current native coverage; exit zero is not acceptance.                                                                                      |
| `setup-config-error.e2e.mjs`       | Assembled application: default Dev + Preview; `--dev-only`; `--packaged`                                          | Main artifact, Electron/Playwright, disposable malformed/unsafe configuration. Owner-preview idle admission applies.                                                                                                                                                                                                         |
| `go-core-startup.e2e.mjs`          | Assembled application: exact artifact invocation and cases below                                                  | Schema-4 normal main plus Go core; packaged case also binds schema-7 artifact metadata. Hidden disposable profile and exclusive native lane.                                                                                                                                                                                 |
| `codex-responses-contract.e2e.mjs` | Native-client compatibility: `--binary=<path> --sha256=<digest> --version=<exact-output> --source-commit=<40hex>` | macOS, independently selected binary digest/version, disposable home/workspace and synthetic Responses server. Real create/resume observation; no Farol/Go business-delivery ACK or live-provider claim. Source commit is caller-selected metadata.                                                                          |

## Scenarios that must remain separate

`preview.e2e.mjs` retains ordinary Dev and package runs, plus:

- Package soak: `--lifecycle-soak`, which starts no workload and fails. The Dev
  soak is `tests/e2e/lifecycle-soak.e2e.mjs`, with `--cycles=<integer>` (50, at
  least 20), `--seed=<integer>` in `0..2147483647` and `--idle-ms=<integer>` in
  `0..120000`.
- Dev persistence fault: `tests/e2e/persistence-fault.e2e.mjs`, without options.
- Predecessor/state compatibility:
  `--two-generation-state --predecessor-artifact=<absolute manifest>`.
  This requires two distinct sealed generations and the predecessor's own
  verifier/tooling; development mode is refused.

The three special modes start no workload today: it needs the removed native
Setup dialog, so each says `NOT_RUN` and exits with a failure.

Special modes are mutually exclusive and exclude `--only=<selector[,selector…]>`.
Selected reproduction reports `SELECTED`. `--skip-native-focus` leaves focus
evidence blocked. `--built-in-display-only` and `--allow-primary-display` do not
create permission to use an unavailable or unapproved display.

`go-core-startup.e2e.mjs` consumes exact selected bytes:

```text
Dev:
--run-native --candidate-root <absolute build/app>
--source-sha <40hex> --build-id <64hex>

Package:
--run-native --packaged <absolute Farol.app>
--artifact-metadata <absolute artifact.json> --artifact-sha <64hex>
--source-sha <40hex> --build-id <64hex>
```

An optional `--dependency-root <absolute path>` selects already-installed
dependencies. Preserve fresh startup, packaged `--reopen`, packaged
`--reopen --read-discard`, its `--read-account` and/or `--edit-snapshot`
extensions, and separate packaged `--reopen --settings-edit-mutation`.
Mutation excludes the read cases. Read-account is synthetic account evidence;
edit-snapshot covers Prepare/Cancel, while mutation covers Apply/Observe/delivery.
Dev `--chat-two-turn` excludes those cases; `--chat-history-reopen` requires
`--chat-two-turn`. Its Dev-only `--chat-typed` variant starts through the ordinary
first-message form without workspace selection or Computer admission; it can use
the same history-reopen witness. `--contract`, `--self-test` and `--check` do not execute native
startup.

## Coverage union and prerequisites

Nine entries have no Task/npm alias at the inventoried source: both MCP fault
wrappers, Claude MCP, grant renewal, public-source DOM, Go Chat composition,
Go core startup, React shell and Responses compatibility. Existing aliases also do not enumerate
every scenario flag. A future aggregate must account for both, without treating
alias presence as coverage.

The older preview/React/Dev-onboarding harnesses require schema-3 build manifests;
Go witnesses require schema 4, and packaged startup requires artifact schema 7.
This is a source-level compatibility constraint. Artifact availability and
equivalent scenario coverage must be reconciled before adapting or retiring a
harness. Merely relaxing schema checks does not qualify its startup protocol.

Parent-owned `.e2e.entry.ts` files, `legacy-app.fixture.cjs`,
`inactive-reopen-focus.fixture.cjs` and `tunnel-client.fixture.cjs` are source or
runtime inputs, not independent suites to run twice. The inactive-focus fixture
explicitly acquires native focus and retains that separate authority requirement.
The tunnel fixture remains synthetic.

Keep `task test:core` until its generated-wire, architecture, root Go
race/vet, protocol and strict desktop/root TypeScript checks are mapped. The
source test scopes do not replace those gates. Full release qualification also
retains applicable installed workflows and explicit live-provider checks, outside
the deterministic engineering union.
