# Cloud source integration

Use `task ci:cloud` for the owner-authorized Linux source integration boundary.
It runs toolchain, types, lint, formatting, architecture, runtime inventory,
documentation, selected source tests, renderer tests, Hunt source properties/mutations, full Go Core and
secret checks under the existing owner guard. After independent review and
these checks pass, the Lead merges the existing source PR and verifies main.

This does not replace `task ci:fast`, its full native coverage thresholds, a
package build or installed acceptance. Darwin/Seatbelt, Apple tools, APFS,
reviewed compiler/runtime resources, clean-Mac setup, live providers and
OTA/rollback remain separate gates. Missing Mac hardware does not prevent
portable implementation or reviewed source integration.

## Selection and evidence

The existing scope runner accepts `--scope=cloud`. It includes new ordinary
test files by default and records exact deferred files and mixed-case selectors
from `tooling/cloud-test-prerequisites.mjs`. Stale declarations fail planning.
Run `task test:cloud -- --list` to inspect the complete plan. Results are under
`_output/evidence/test-scopes/`, including selected files, source-selection hash,
commands, original-child observations, assertion counts and the NOT RUN list.
Root and nested Go race/vet and protocol checks run separately in `test:core`.
The build-bound `hunt:report` requires an exact authenticated build and remains
in full CI, NOT RUN in Cloud source. Its three source property/mutation suites
are included here. Ordinary Cloud groups use two Vitest workers, matching the
existing full runner; other scopes and their deadlines are unchanged.

Some deferred integration files mix portable policy with physical host
requirements. Their portable cases are also NOT RUN in this profile unless a
mixed-file selector explicitly includes them. The selected build-provenance,
promotion flow and CLI, installed update runtime, connector launch loader,
native Computer reader, read-only Computer MCP and supervised backup cases
remain in Cloud. Do not describe this partial selection as full native coverage
or as proof that every deferred failure is native. Existing full CI still runs
those files without these selectors.

## Kernel locks on Linux

The product takes its locks with the BSD flags of macOS `open(2)`, through
`src/pkg/lock/open.ts`. Tests on Linux resolve that one file to
`src/pkg/lock/linux.ts`, which opens and then locks with `/usr/bin/flock`:
`vitest.config.ts` does it for tests and `tests/support/linuxlock.mjs` for the
plain Node processes they start. No option or environment variable selects it,
and the build refuses an application bundle that contains it. A green Linux run
is evidence about the logic above the lock, not about the lock macOS ships, so
the native scope still runs every suite in `nativeLockFiles`, including those
Cloud also runs. A change to `src/pkg/lock`, the promotion lease, the execution
fence or the MCP lifetime lock needs that native run.

## Computer helper on Linux

The reviewed workspace helper (`resources/native/safe_open.py`) exchanges names
with macOS `renameatx_np` and runs under Apple's attested interpreter. Its bytes
and digest do not change for Linux. Tests there hand the client, through its
`attestInterpreter` option, the stand-in `tests/support/linuxhelper.py`: it runs
only the pinned bytes with `/usr/bin/python3` and answers `renameatx_np` with
`renameat2`. It refuses to load on macOS and no application bundle reaches
`tests/`. Python 3.11 and later print a deprecation warning when the helper
imports `sre_parse`, and the production adapter deliberately refuses any stderr;
the stand-in silences that one import and nothing else. A green Linux run says
nothing about Apple's interpreter or the macOS exchange, so the native scope
still runs every suite in `nativeHelperFiles`.

Required resources differ: Darwin APIs, the fixed `/private/tmp` connector
route, the release producer's fixed trusted Node paths, and Apple's Python are
distinct conditions. Shell activation does not authenticate those resources. Do
not suppress the product's stderr refusal, relax interpreter attestation or
widen supported product dependencies to make a fixture pass. Go-aware normal
file/search operations do not select that legacy helper.

## Independent Shell qualification

`tests/fixtures/shell-qualified-process.go.txt` is an immutable, non-executed
copy of the process source that platform record
`macos-26A434-arm64-installed-runtime-v29` pins. Its SHA-256 is
`9bf6c2283166f7fbc8a08e76c6f210af34cb59a27657efea5811a36dfd6f2cbc`,
the independent platform pin. Only import paths and their order differ from the
natively qualified v28 source; the native qualification of v29 is owed. It changes only with a reviewed native
requalification. Producer/consumer contract tests use
that fixture, so negative tests reach their intended changed/missing/link
conditions instead of failing early on unrelated live-source drift.

A separate test compares actual current process bytes to the independent pin:
an unqualified source must refuse with `SHELL_SUPPORT_INPUT_CHANGED`. A passing
refusal test does not qualify current Shell source, enable its declaration or
make packaging available. Native qualification and reviewed pin updates remain
required before current-source Shell/package acceptance. Never replace a pin
with an observed hash solely to pass a check.

## Review and delivery

Use fresh, read-only independent native reviewers with the configured role and
model/effort ladder. A host driver integration failure is distinct from actual
agent availability. When its formal lifecycle API is unavailable, retain actual
native review outcomes and explicit limits; do not manufacture formal-driver,
close or usage receipts. The Lead inspects findings, closes relevant checks and
owns source acceptance and merge.

Keep source, packaged, installed, live and owner-accepted states separate in the
private re-entry handover. Preserve failed aggregates and unknown outcomes;
never replay effects or weaken hooks/confinement to claim completion.
