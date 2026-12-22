# Farol architecture

Status: transitional source architecture. The React + TypeScript UI and Go backend
target is accepted; complete product cutover and distribution acceptance are pending.

## Decision

The target has four Go product modules: `computer`, `task`, `chat`, and `release`.
React + TypeScript owns Farol UI; plain TypeScript owns Electron, preload and
browser/DOM mechanics. Go owns backend policy, state, orchestration and native
execution. Modules communicate through consumer-owned ports and published
contracts; HTTP is not an internal module boundary.

The current source combines that target with remaining TypeScript routes under
`src/`. A Go-enabled normal host starts an attested backend and composes Chat and
Computer; the legacy utility process and its loopback endpoint still serve
unmigrated behavior. The following utility-process description applies to that
remaining route. It is not evidence that every capability has moved to Go.
See the [bounded packaged startup/reopen witness](desktop-core.md#normal-startup-and-empty-profile-reopen-candidate)
and the remaining cutover limits there.

`apps/desktop` and the remaining `src/apps/desktop` sources own the Electron
main/preload host adapters. The desktop-owned Computer MCP child entry and its
socket clients live under `apps/desktop/computer-mcp`; the Go launch route uses
the adjacent bridge without constructing a second Computer owner. Its packaged
entry remains `computer-mcp.cjs`. The explicit legacy launch route remains
transitional and is never selected after a failed Go launch.
`src/apps/runtime` owns the separate parent-owned Node IPC entrypoint. The Chat-owned preview
server adapter lives under `modules/chat/infra/server`; it receives Computer and
UI capabilities at composition rather than importing their implementations.
`src/boot/runtime-server.ts` only wires those concrete dependencies.

The production local runtime is launched as a Node child with IPC, using
`ELECTRON_RUN_AS_NODE=1` and the exact embedded Electron executable. It requires
no ambient Node, npm, Bun or Python runtime. The main process owns its original
exit, IPC disconnection and stream-drain observations; a shutdown ACK or root
exit alone cannot confirm cleanup. Nonzero or forced termination remains an
unconfirmed Quit obligation and must not be recast as a clean drain.

On macOS, closing the last window disposes views and streams while keeping the
application and local runtime alive. Dock activation or a matching second launch
recreates one window against that runtime. Explicit Quit requests bounded runtime
shutdown. Unexpected runtime exit becomes an explicit failed state while keeping
an already open shell available. Lifecycle fixtures select the exact direct child
of their owned main process from native process observations, including private
execution paths; Electron's `getAppMetrics()` does not list Node IPC children.
Historical utility-process fixtures retain their explicit metrics witness, bound
to the same native parent PID. Fault injection rechecks the original process
identity before signaling. This bounded fixture witness does not prove arbitrary
descendant cleanup. The build-qualified in-memory preview runtime has only HTTP, crypto and event
host dependencies, no filesystem or process-execution owners. Its observed
original terminal settles that helper's ownership even after a failed exit;
the failed runtime state is not recast as successful service operation. Missing
terminal observations remain unconfirmed. Real Go, connector and Shell owners
retain their independent drain and unknown-effect fences.

The local package is an unsigned outer Farol bundle with a fixed, argument-safe
launcher. It embeds the pinned vendor `Electron.app` byte-for-byte under its own
Frameworks directory and passes the embedded application directory explicitly. The
outer bundle owns the Farol product and launch identity; the nested Electron
bundle remains a verified runtime dependency rather than rewritten, stripped, or
newly signed executable code.

## Initial host trust and resource lifetime

The local unsigned preview assumes that the owner launches a trusted installed
outer launcher, Electron runtime and desktop main process. Farol's in-process
checks cannot authenticate those first executing bytes against a prior malicious
replacement of the entire public bundle. The shared Applications parent is a
supported installation location, not an external code-signing trust anchor.

After that trusted startup, the accepted independent image digest and private
resource capture constrain later resources and child launches. Those guards
still reject copied root aliases, displaced private images, wrong ownership and
unconfirmed update/custody outcomes; initial host trust does not waive any of
these checks. Private correlated update relaunch and ordinary public-slot launch
have distinct origins. Developer ID signing, notarization and an externally
qualified first-code admission policy remain separate distribution decisions.
See [the installed resource boundary](installed-update-runtime.md) for the exact
snapshot scope and [release limitations](github-release-contract.md) for the
current unsigned package contract.

## Native surface composition

The Browser task page is a native `WebContentsView`; the Watch Rail, task tabs,
dossier, Computer, Activity, Settings, and modal UI belong to the sandboxed shell
renderer. Electron always composites a child view above renderer HTML. Main therefore
owns a closed `SurfaceSection` / `SidebarMode` / `ShellOverlay` layout contract and
hides the selected task view whenever Setup or a shell overlay is active. It never
accepts renderer-provided bounds. This hide-while-overlay strategy preserves the full
Browser viewport during normal work and guarantees that sidebar, task-menu, quick
switcher, Escape, and focus handling are reachable without weakening preload, IPC,
navigation, permission, partition, or network fences.

The canonical owner launcher copies that package into a private per-invocation
snapshot and verifies the snapshot before execution. Product-controlled package
replacement therefore cannot change the bytes between verification and launch or
while the application is running. The Taskfile starts the guard and verifier from an
allowlisted environment, and the child receives a minimal explicit environment;
arbitrary same-owner mutation of the private snapshot is outside this unsigned local
preview's threat boundary. A snapshot is never reused; the launcher removes it after
an observed application exit, while an ungraceful launcher or host death can leave a
private temporary copy behind.

## Enforced dependency direction

The existing TypeScript modules under `src/` use this dependency direction:

```text
domain -> kernel/domain
app -> own domain + consumer-owned app ports + kernel domain/app
contract -> boundary DTO/schema only
infra/peer -> own app port + neighbour contract
infra -> own layers + generic mechanisms
kernel/infra -> kernel ports + generic mechanisms, never product modules
boot -> all concrete composition
apps -> executable host adapters and entrypoints
```

Only `infra/peer` may cross a module boundary, and only to the neighbour's
`contract`. Contract code cannot import domain aggregates or implementations.
`domain`, `app`, contracts, and the pure kernel cannot import Electron, Node host
modules, DOM, filesystem, network, or ambient timer modules. The architecture gate
parses static imports, re-exports, aliases, literal dynamic imports and CommonJS
`require`, rejects dynamic loaders and non-allowlisted pure-layer packages, rejects
cycles and unclassified production files, and runs both positive and deliberately
invalid fixtures. It also rejects host/vendor imports from composition-only `boot`,
all inner-layer imports of executable `apps`, and module imports of UI.
Independent executable applications cannot import one another. Both desktop
source trees receive the same strict TypeScript, lint and architecture checks.
The same gate reports the ADR-0002 TypeScript mirror (plural `contracts`,
`app/services` and `infra/{repos,clients}` folders, one-word names, co-located
tests, test- and logic-free `boot`, application imports of module internals)
against exact baseline rows; see
[TypeScript enforcement](decisions/0002-uniform-names-tests-composition.md#typescript-enforcement).
Shared CSS-pixel layout values live under `src/pkg/shell-layout` so native views,
IPC validation and the renderer use the same geometry without a host dependency.

No new test may slice production source. `tooling/check-source-slicing.mjs`
(part of `npm run architecture`, covered by `tests/architecture/source-slicing.test.ts`)
parses every code file under `tests/` and every co-located `*.test.*` or `*.spec.*`
file elsewhere in the repository, and refuses one that executes code derived, by data
flow inside the file, from an fs read (or a bundler `?raw` import) of a production
`.ts`/`.tsx`/`.mts`/`.js`/`.mjs`/`.cjs`/`.go` file under `src/`, `apps/`, `boot/`,
`modules/`, `pkg/`, `transport/`, `cmd/` or `tooling/`. The path is evaluated as a
bounded set of candidate strings, one per binding alternative with callee names
skipped; any candidate counts, unless it reaches the production match through a
`fixtures/` or `node_modules/` segment. It is followed through bindings, assignments,
member assignments, callbacks and same-file reader helpers, including helpers that add
the root themselves; import specifiers and test titles never count. Execution means
`node:vm`, `new Function`, `eval`, a `load` of derived content (a `data:` URL
built from derived text, a file written from it and then imported, or `module._compile`
of it; a specifier merely computed from text names real modules and is not a load), a
TypeScript/Babel/esbuild transpile followed by a dynamic load, or an esbuild
`stdin.contents` build. Today's 46 legacy slicers are listed by exact path and
mechanism in `tests/architecture/source-slicing-allowlist.json`, which only shrinks: a
listed file that no longer offends fails as stale until removed (`--write-allowlist`
removes entries and mechanisms and refuses any growth; `--init-allowlist` refuses when
the file exists unless `--force-init` is given), and a new offender fails. A reviewed
false positive is waived in the test file itself with a comment line
`// source-slicing: allowed - <reason>` (a reason of at least 10 characters, within the
first 30 lines); the checker prints each waived file with its reason, counts waivers in
its summary, and fails a waiver without a reason or on a file that is not flagged. The
allowlist is for the legacy slicers; a waiver must say why the flagged flow is not
slicing. A test file that cannot be parsed also fails the gate, naming the file. Import
the code under test instead. Tests that only assert on source text are reported, not
blocked. Taint is keyed by variable name file-wide, so a literal executed under a name
that is tainted elsewhere in the file is reported: the error is loud and renaming the
variable clears it. Known limits, not detected: reading a directory (`readdir`) and
then slicing; a co-located test reading a sibling by a relative URL
(`new URL("./main.ts", import.meta.url)`); only `readFileSync`, `readFile` and
`createReadStream` count as reads; binding and helper chains deeper than three;
computed forms such as `globalThis["eval"]`, `Function` reached through a prototype,
`constructor`, an alias or `.call`/`.apply`, and `vm` reached through an alias of a
method, `.call`/`.apply` or `createRequire`; a read helper or vm wrapper imported from
another file; code written to disk and run in a child process (`spawn`, `fork`,
`execFile`); a dynamic `import("...?raw")`; `eval`-like timers with a string argument;
esbuild plugin `onLoad` contents; and flows through object properties beyond the root
binding (assignments to `process`, `globalThis` and `this` are not followed) or through
return values of unresolved calls; a write target that is not a named variable
(`writeFileSync(path.join(dir, "e.mjs"), s)` followed by `import(path.join(dir, "e.mjs"))`);
a path that goes through `fixtures` and climbs out again with `..`, and path
segments passed as a spread array (`path.join(root, ...parts)`). The specifier of
`import()` or `require()` is never treated as a read path. A waiver is matched
only as a parsed `//` line comment starting within the first 30 lines, and a legacy
allowlisted file cannot be waived.

The accepted Go layout uses `modules/<module>/contracts/<feature>` as a thin
published in-process facade. It may import its own application/domain to delegate
to the owner, and deliberately shared pure kernel vocabulary. Its request/response
DTOs remain independent: no aliases to app/domain/transport types, no exposed
implementation types, and explicit conversions at the boundary. This Go facade
rule does not change the TypeScript DTO-only contract rule above.

Go neighbors still cross module boundaries only through `infra/peer` to the
owning module's published contracts. Contracts cannot import infrastructure,
boot, executable hosts, or neighbor internals. The Go import gate enforces these
edges; source review verifies delegation, independent DTO signatures, absence
of implementation aliases and explicit mappings. The common Desktop transport depends on published module
contracts, never module app/domain/infra; it may also use kernel domain/app, `pkg/ipc`,
the generated wire and flat `pkg` kits. Under
[ADR-0002](decisions/0002-uniform-names-tests-composition.md) each module's
desktop handlers move into its own `modules/<module>/desktop/<feature>`
adapter, which may also use its own application services; the common transport
remains the shared server. `boot` owns concrete composition and lifetimes and
holds no logic.

`boot/boot.go` holds the build identity, the command table and the exit code.
The table holds each command's name, taken from its module, and a root; the
root builds the command's dependencies only when that command runs. The Release
commands and Chat's recovery and inspection commands are built in
`boot/container`, one area per file
([ADR-0005](decisions/0005-assembly-container.md), proposed): a typed getter per
component, kept by `pkg/assembly`, which only `boot` may import. `serve` is
composed as a whole by the runtime in `boot/container` (`serve.go`, `chat.go`,
`computer.go` and `task.go`), not yet divided into areas; `boot.NewNativeRuntime`
passes it the build identity. The runtime's white-box tests sit beside it until
they leave for their own places.

## Shared infrastructure decision

Go shared code follows
[ADR-0002](decisions/0002-uniform-names-tests-composition.md): kernel domain
values and shared peer ports under `pkg/kernel`, flat `pkg/<word>` kits for
module infrastructure, adapters and boot, and a boot-built shared peer under
`pkg/kernel/infra/peer`. The TypeScript paths below describe the current
TypeScript tree.

`pkg/kernel/infra/system-clock.ts` is shared because the Chat turn service and
Computer authorization service both consume the same `Clock` semantics. Each receives a
separate object through its own composition; there is no shared mutable singleton.
Module failures and cancellation remain separately owned. Generic SSE framing lives
under `pkg/sse`, because it is a transport mechanism rather than kernel policy.

## Isolation and evidence boundary

The preview identity is `io.github.legrch.farol`, its product name is
`Farol`, and its state lives only under its distinct Electron
`userData` root. Browser views use `persist:farol-runtime` in an ordinary launch
and E2E runs the same bytes under a throwaway `HOME` plus an explicit
`--user-data-dir`, so that partition resolves only inside the test root. Runtime ports
are allocated by the OS on loopback and protected with per-run bearer values. No
tunnel, provider slot, global MCP registration, launch agent, legacy state path, or
installed browser profile is used.

The explicit demo provider and Computer remain controlled fixtures. Ordinary product
composition is separate: `ChatGptRoute` owns the isolated Farol partition and bounded
submission lifecycle, while `NativeReadonlyWorkspace` supplies descriptor-relative
list/read/search, guarded edit operations, and explicitly enabled fixed `git status`
and exact `git head` verifiers under persisted Computer approval. Generic file tools deny
`.git`. The verifier rechecks `verification.run` plus `commands=verification`
against both the task grant and current Computer approval, attests the owner-safe
workspace and signed Apple Git chain, then executes an exact argument vector inside
an Apple Seatbelt profile with network denied, optional locks and repository
file-system monitors disabled, fixed environment, timeout, cancellation, and output
limits. Timeout, output overflow or caller cancellation kills the detached process
group. The caller cannot select an executable, argument, environment, working
subpath, or network policy. Enabling or disabling command authority advances the
Computer generation, invalidates stale verification and native-Agent proof, and
requires a fresh workspace verification. A regular repository and an exact linked
worktree are supported; only the resolved worktree/common metadata roots are
admitted. Arbitrary, symlinked or writable external metadata is refused, and metadata
access never grants the parent directory to generic file tools. The
development and sealed-package E2E routes use a synthetic provider site and temporary
Mac workspace trees, so they prove product composition and containment without
claiming the owner's authenticated provider account was exercised.

A guarded edit is published at one atomic exchange of names (`renameatx_np` with
`RENAME_SWAP`) between a candidate staged in a private `.farol-stage-…` directory
beside the target and the target itself; a create is one `link` that fails if the
name exists. Only the candidate is ever published. The exchange counts only when the
object it displaced is the checked original, verified through a descriptor
afterwards; any other displaced version is exchanged back, unless a newer save has
already replaced the candidate, which then stays at the target. Until an undo the
candidate is visible at the target, so it is deleted after an undo only if it came
back byte for byte unchanged. Success means that publication, nothing kept, and a
final observation, made after the helper's last filesystem operation on the
workspace, that the target still names the published file; a later save wins and is
never touched. Files are deleted only inside the staging directory and only when
their inode was verified immediately before; anything else is kept there for the
owner and the edit reports a conflict or an unknown outcome that is never retried.
The directory itself is removed only with `rmdir`, which never removes one that holds
anything, and a helper that is killed leaves it behind. Disclosed residuals: a writer
that keeps the original, or the briefly published candidate, open and writes through
that descriptor after it was checked; a save landing between the last check before an
undo and the undo, which puts the older version back at the target and keeps the
newer one in staging; and a process that deliberately writes inside the staging
directory, which can substitute what is published or deleted. No isolation from
same-user or root processes is claimed.

The N2 authority core is implemented as a runtime-derived task-applicable `TaskGrant`
/ `ExecutionAuthority`. Permitted delegation from a main Turn through Agent and
Critic preserves that authority for ordinary relevant discovery inside its approved
workspace, without treating the assignment packet's initial filenames as the
security boundary. Explicit owner narrowing, including do-not-inspect paths, is
carried into the native read-only deny list. A delegate still cannot exceed the
TaskGrant, underlying Computer approval, native host-task authority, or an explicit
narrower owner instruction. Prompt text is never authority. A selected and attested
Codex App Server can run both the setup lineage assignment and one owner-written
Product Agent objective for an admitted live task. The root spawns one correlated
child, the child uses only inherited typed Computer read/search or fixed verification
operations, the root waits and reports exact authority evidence, and the product
rejoins the same child before durable result acknowledgement. The setup probe
exercises an allowed focus plus denied foreign scope and configured exclusions; it
returns no workspace names or contents to the child. Product Agent remains without
mutation ownership or network authority.
The read-only Computer response contract binds the full operation semantics, not
only task/call/path identity; malformed or rebound responses remain terminal
outcome-unknown rather than being mislabeled as a known refusal. The Agent app seam
persists assignment/child correlation in a private atomic store with exclusive first
publication and process-serialized monotonic updates, rejoins only the same known
running child after restart, and records result retention separately from an exact
parent-delivery acknowledgement. The in-memory host remains for exhaustive negative
tests, and the product runtime selects the seam through both the bounded native Codex
lineage check and task-menu Product Agent. Neither grants arbitrary commands, network
access, generic handoff, nor proof of authenticated provider work.

The SSE stream is bounded and delivery-aware. Capacity pressure may discard only
events already acknowledged by the receiving client. If the unacknowledged window
is full, that task fails closed with `EVENT_STREAM_CAPACITY_EXCEEDED`; its stream is
closed and late subscribers receive a conflict response. No other task or the
runtime process is stopped by that local failure.

The tracked machine-readable ownership table is `resources.json` and the build copies
it to `Contents/Resources/app/resource-manifest.json`. Tunnel, global MCP/provider
registration, native Computer/Agent ownership, updater, and login-item identities
remain explicitly absent rather than reserving global resources.
