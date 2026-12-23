# Standalone build and verification

The repository is self-contained. It does not require a sibling V0 checkout,
private Brain files, an installed Farol, a signed-in browser, or a live provider
to run its deterministic checks. The supported package target remains macOS
ARM64; the source split does not introduce a new runtime or state identity.

All repository-generated output lives under `_output/`: `build/app` holds the
development bundle, `package` holds the sealed candidate, `coverage` holds
Vitest reports, `evidence/<lane>` holds immutable attempts, `logs` is for
non-receipt logs, and `tmp` is for repository scratch. Evidence-bound phase
logs stay with their attempts. Isolated homes and browser profiles remain in
OS temporary storage. `_output/` is ignored by Git; old `dist/`, `coverage/`,
and `artifacts/` directories remain ignored solely to preserve historical
local bytes. Current tooling never writes new output there.

Use Node 24.20.0 or 26.7.0 with npm 11.19.0. The Node installation must contain its
matching npm CLI under `lib/node_modules/npm/bin/npm-cli.js`; the dependency
provenance test refuses an incomplete toolchain installation. Select that
installation on PATH before installing or checking dependencies.

```sh
npm ci --ignore-scripts --no-audit --no-fund
node node_modules/esbuild/install.js
node node_modules/electron/install.js
node tooling/prepare-tunnel-client.mjs --download
npm run check:toolchain
task ci:fast
```

The two explicit setup scripts belong to the locked compiler and Electron
packages. Compiler and embedded-runtime digests remain enforced. Do not replace
the reviewed digest files to make a mismatched local install pass.

`task ci:fast` runs typecheck, lint, formatting, architecture, the complete
coverage suite, Hunt and source/history secret scanning. Hunt builds the product
and requires a clean committed tree. During implementation, run the targeted
tests and coverage first, inspect the complete diff, and make a coherent checkpoint
commit before the final clean-tree gate. A checkpoint is not final acceptance.
Commands that build `_output/build/app` require an exclusive build phase: Quit
the running source Dev and confirm its original processes have finished before
running Hunt, build-producing integration checks, CI or packaging. Do not replace
the Go executable while the live application's terminal recorder still needs it.

```sh
task package -- --go-inputs=/absolute/path/go-build-inputs.json
npm run verify:package
```

Packaging starts with an empty environment and isolated Python guard. Its fixed
PATH prefers the declared Node 24.20.0 in the owner's standard nvm location,
then system/Homebrew locations; it never inherits the caller's PATH. The selected
interpreter must be a declared Node version. It accepts only exact
committed inputs, authenticated compiler/dependencies, the reviewed Electron
runtime, and matching resource/receipt contracts. For `0.2`, packaging requires
declared Go backend inputs and a Go-enabled build manifest (schema 4). The unsigned
artifact uses package schema 7 at `_output/package/Farol.app`, including the real
`farol-backend` and its `core-artifact.json`. Creating it does not install or
activate anything. See the [approved Go input declaration](../README.md) for the
Go 1.27.3 SDK, independently approved SDK digest and authenticated offline module
inputs. The separately authenticated native archive helper is also required;
backend inputs do not replace its toolchain checks. Historical schema 6 packages
had no required Go backend, and schema 5 used `Farol.app`.
The hidden NEW bundle/profile identities remain compatibility boundaries;
moving an existing preview install to the current basename requires the explicit
[closed product cutover](product-cutover.md). `task run` is a separate owner action.

The owner guard preserves the frozen V0 installation boundary using standalone
path declarations. Tests use disposable homes. Its synthetic mutation tests
prove detection and declared-churn exceptions; the guard is not a write sandbox.
The tunnel-client version and digests required by tests are frozen separately in
`tooling/external-dependencies.json`, without importing the V0 runtime registry.
The bundled full CLI is pinned to upstream 0.0.16. Passive connection status
consumes its aggregate `/health?details=true` endpoint. The 0.0.14 health listener
only exposed `/healthz`, `/readyz` and metrics; a successful connection check on
those older bytes could therefore coexist with an unavailable passive status.
See the upstream [0.0.14 listener](https://github.com/openai/tunnel-client/blob/v0.0.14/pkg/runtimehealth/health.go)
and [0.0.16 listener](https://github.com/openai/tunnel-client/blob/v0.0.16/pkg/runtimehealth/health.go).
Both architecture inventories and the packaged arm64 archive, executable and
license/notice digests stay independently pinned. Build-time archive preparation
copies only the named client and notices, not the separate cloudflared executable.

Native packaged checks remain separate:

```sh
task test:e2e:guided-setup:package -- --behavior
task test:e2e:setup-config-error:package
task test:e2e:update:package
```

These consume the sealed package, except that the retired guided composite reports
`NOT_RUN` and supplies no acceptance evidence. The current source-build Setup
journey uses disposable state and a local attachment fixture; it does not qualify
the packaged UI or external ChatGPT. Configuration-fault and updater tests do not
prove an installed swap, app-and-state restoration or the first launch after helper
completion. See [test scopes](testing-standalone.md) for the current boundaries.

The broader preview fixture suite has separate display requirements:

```sh
task test:e2e -- --skip-native-focus
npm run test:e2e:computer:package
```

The first command requires an eligible secondary display. For an explicitly
authorized unattended run on the built-in display, use
`task test:e2e -- --built-in-display-only --allow-primary-display --skip-native-focus`.
The built-in-only flag excludes external monitors even when they are connected.
Omit `--skip-native-focus` only when the current owner grant explicitly permits
native focus of isolated test-owned windows. The inactive-reopen focus fixture
runs only with that grant and the explicit built-in-display flags. Skipped
focus rows are not native focus acceptance. Native fixtures are not
live-provider or daily-driver acceptance. Keep each run's report and cleanup
result, including failures and blocked rows.

Each complete lane records the positive cases of the removed Product Agent
separately as `NOT_QUALIFIED`. The lane still requires its active feature cases
and proves that the former start/rejoin commands are refused as
`TASK_COMMAND_INVALID` without host or child effects. A selected run never substitutes for either complete
lane, and a default-off lane result never qualifies Product Agent.

The GitHub workflow is manual-only, has `contents: read`, retains complete history,
and does not persist checkout credentials or publish artifacts. It uses the
[documented macOS ARM64 runner](https://docs.github.com/en/actions/reference/runners/github-hosted-runners).
The workflow runs only on explicit manual dispatch; its result belongs to the
exact dispatched SHA. Enabling automatic CI or releases is a separate decision.

Enable the local push gate in each new clone with:

```sh
git config core.hooksPath .githooks
```

The gate scans all local Git history and all tracked/nonignored source files,
including untracked additions. Ignored generated dependency/cache/output trees
are not source. Public visibility still requires separate image, history,
privacy, and license review; a clean secret scan is not that clearance.
