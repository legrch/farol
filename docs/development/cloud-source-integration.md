# Cloud source integration

Use `task ci:cloud` for the owner-authorized Linux source integration boundary.
It runs toolchain, types, lint, formatting, architecture, runtime inventory,
documentation, selected source tests, renderer tests, Hunt source properties/mutations, full Go Core and
secret checks under the existing owner guard. After independent review and
these checks pass, the Lead merges the existing source PR and verifies main.

This does not replace `task ci:fast`, its full native coverage thresholds, a
package build or installed acceptance. Darwin/Seatbelt, Apple tools, APFS,
reviewed compiler/runtime resources, clean-Mac setup, and live providers
remain separate gates. Missing Mac hardware does not prevent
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
connector launch loader, native Computer reader and read-only Computer MCP cases
remain in Cloud. Do not describe this partial selection as full native coverage
or as proof that every deferred failure is native. Existing full CI still runs
those files without these selectors.

## Kernel locks on Linux

The product takes its locks with the BSD flags of macOS `open(2)`, through
`apps/desktop/lock/open.ts`. Tests on Linux resolve that one file to
`apps/desktop/lock/linux.ts`, which opens and then locks with `/usr/bin/flock`:
`vitest.config.ts` does it for tests and `tests/support/linuxlock.mjs` for the
plain Node processes they start. No option or environment variable selects it,
and the build refuses an application bundle that contains it. A green Linux run
is evidence about the logic above the lock, not about the lock macOS ships, so
the native scope still runs every suite in `nativeLockFiles`, including those
Cloud also runs. A change to `apps/desktop/lock`, the promotion lease, the execution
fence or the MCP lifetime lock needs that native run.

## Host resources

Required resources differ: Darwin APIs, the fixed `/private/tmp` connector
route, the release producer's fixed trusted Node paths, and Apple's Python are
distinct conditions. Shell activation does not authenticate those resources. Do
not widen supported product dependencies to make a fixture pass.

## Independent Shell qualification

The current record is `macos-26A434-arm64-engine-watchdog-v40`, qualified
natively on 31 December 2026 after the process adapter moved among the clients.
Two of its checks failed once before they passed; see
[the record](../reference/modules/computer/infra/process.md).
The previous record was `macos-26A434-arm64-engine-watchdog-v39`.
The declaration tests below check source consistency only.

`tests/fixtures/shell-qualified-process.go.txt` is an immutable, non-executed
copy of `apps/engine/modules/computer/infra/clients/process/process.go` from the
natively qualified `macos-26A434-arm64-engine-watchdog-v34` record at
`9b14b61f4`. It includes open input and rolling output for Full commands.
Its independent SHA-256 is
`4ae2c2fb36460a6e40137943daa1916e51204c10864357da8b42e957182c24a1`.
It changes only with a reviewed native requalification. The declaration tests check the
current compiler inputs against the candidate record and separately verify
that substituting the old v34 source fails the current digest check.

A separate test compares actual current process bytes to the independent pin:
a source digest mismatch must refuse with `SHELL_SUPPORT_INPUT_CHANGED`. A passing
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
