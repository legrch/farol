# Farol architecture

Status: transitional source architecture. The React + TypeScript UI and Go backend
target is accepted; complete product cutover and distribution acceptance are pending.

## Decision

The target has four Go product modules: `computer`, `task`, `chat`, and `release`.
React + TypeScript owns Farol UI; plain TypeScript owns Electron, preload and
browser/DOM mechanics. Go owns backend policy, state, orchestration and native
execution. Modules communicate through consumer-owned ports and published
contracts; HTTP is not an internal module boundary.

A normal host starts an attested engine, which composes the four modules. What the
engine does not decide yet runs in the Electron main process: the order of the
steps of a turn and of a connector check.
See the [bounded packaged startup/reopen witness](desktop-core.md#normal-startup-and-empty-profile-reopen-candidate)
and the remaining cutover limits there.

`apps/desktop` owns the Electron main/preload host adapters; the ChatGPT page
adapter remains under `apps/desktop/chatgpt`. The tunnel client runs the Computer MCP server as
the engine's own command, `farol computer-mcp`, which needs neither Electron nor
JavaScript. There is no other Computer MCP server.

One folder of `apps/desktop` holds one subject:

| Folder            | Holds                                                                    |
| ----------------- | ------------------------------------------------------------------------ |
| `boot`            | the composition of the main process                                      |
| `engine`          | the engine's process, its session and, in `bridge`, the calls to it      |
| `host`            | the life of the process: startup, runtime, profile, lock, recovery, Quit |
| `chat`            | accounts, history, task tabs and the read-only preview of a conversation |
| `chatgpt`         | the ChatGPT page: the driver, the page scripts and physical input        |
| `computer`        | approved folders and the connector                                       |
| `settings`        | the commands of the settings document that belong to no other subject    |
| `operations`      | the operations log as the window reads it                                |
| `shell`, `window` | the menu, navigation and shortcuts; the native window and its views      |
| `ipc`             | the contract between the main process and the window                     |
| `renderer`        | the React window                                                         |
| `resources`       | the attested resources of the bundle                                     |

Farol starts no runtime child. The local runtime step of startup
(`apps/desktop/host/runtime/start.ts`) rechecks the installed execution resources and
marks the shell ready; a refused recheck fails startup there.
The `--demo` argument shows static synthetic task pages from data URLs, with no
server behind them.

On macOS, closing the last window disposes views while keeping the application
alive. Dock activation or a matching second launch recreates one window. Real Go,
connector and Shell owners retain their independent drain and unknown-effect
fences.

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

After that trusted startup, the resource digests constrain later resources and
child launches, which run from the bundle. Initial host trust does not waive these
checks. Developer ID signing, notarization and an externally qualified first-code
admission policy remain separate distribution decisions. See
[release limitations](github-release-contract.md) for the current unsigned package
contract.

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

The TypeScript lives under `apps/desktop`. The architecture gate parses static
imports, re-exports, aliases, literal dynamic imports and CommonJS `require`,
rejects dynamic loaders, cycles, unclassified production files, imports that leave
the source tree and production imports of tests, and runs both positive and
deliberately invalid fixtures. The renderer imports no host module, React stays in
the renderer, and composition-only `boot` imports no external package.
The desktop source receives strict TypeScript, lint and architecture checks.
The same gate reports the ADR-0002 TypeScript mirror (one-word names,
co-located tests, test- and logic-free `boot`)
against exact baseline rows; see
[TypeScript enforcement](decisions/0002-uniform-names-tests-composition.md#typescript-enforcement).
Shared CSS-pixel layout values live under `apps/desktop/ipc/shell/geometry.ts` so native views,
IPC validation and the renderer use the same geometry without a host dependency.

No new test may slice production source. `tooling/check-source-slicing.mjs`
(part of `npm run architecture`, covered by `tests/architecture/source-slicing.test.ts`)
parses every code file under `tests/` and every co-located `*.test.*` or `*.spec.*`
file elsewhere in the repository, and refuses one that executes code derived, by data
flow inside the file, from an fs read (or a bundler `?raw` import) of a production
`.ts`/`.tsx`/`.mts`/`.js`/`.mjs`/`.cjs`/`.go` file under `src/`, `apps/`,
`pkg/`, `cmd/` or `tooling/`. The path is evaluated as a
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

The engine's code lives in `apps/engine`: `cmd`, `boot`, `modules` and `kernel`.
The root keeps one `go.mod`, `api`, `gen`, the kits in `pkg`, `tests` and
the development tool `cmd/dev`.

Every call enters a Go module through its `inbound` folder, one adapter for each
kind of caller ([ADR-0007](decisions/0007-every-entry-through-inbound.md)).
`apps/engine/modules/<module>/inbound/peers/<topic>` is the door of a neighbor, a thin
published in-process facade. It may import its own application/domain to delegate
to the owner, and deliberately shared pure kernel vocabulary. Its request/response
DTOs remain independent: no aliases to app/domain/transport types, no exposed
implementation types, and explicit conversions at the boundary. This Go facade
rule does not change the TypeScript DTO-only contract rule above.

Go neighbors still cross module boundaries only through `infra/peers` to the
owning module's `inbound/peers`. That door cannot import infrastructure,
boot, executable hosts, or neighbor internals. The Go import gate enforces these
edges; source review verifies delegation, independent DTO signatures, absence
of implementation aliases and explicit mappings. The shared desktop server imports
no module, not even its contracts; it uses kernel domain/app, `pkg/ipc`,
the generated wire and flat `pkg` kits. A call of the desktop or of a connector has a
protobuf contract and is served by its module's own adapter,
`apps/engine/modules/<module>/inbound/rpc/<feature>`, which may also use its own
application services; the common transport remains the shared server. `inbound/rpc` is
the only module layer that may import the contract libraries
([Typed contracts](desktop-core.md#typed-contracts)). `boot` owns concrete composition
and lifetimes and holds no logic.

`apps/engine/boot` holds the build identity and the application (`app.go`), the command
table (`commands.go`) and the server of `serve` (`server.go`);
`apps/engine/cmd/farol` hands it the process arguments and streams.
The table holds each command's name, taken from its module, and a root; the
root builds the command's dependencies only when that command runs. Every
composition is in `apps/engine/boot/container`, one module or subject per file
([ADR-0005](decisions/0005-assembly-container.md)): a typed getter per
wired component, kept by `pkg/assembly`, which only `boot` may import. The start
of `serve` is one sequence in `serve.go` over the storage, Chat, Computer,
Settings and Task areas; it records each owner in the `container`, which keeps no
area. `serve` passes it the build identity. The runtime's
white-box tests sit beside it until they leave for their own places.

## Shared infrastructure decision

Go shared code follows
[ADR-0002](decisions/0002-uniform-names-tests-composition.md): kernel domain
values under `apps/engine/kernel/domain` and flat `pkg/<word>` kits for module
infrastructure, adapters and boot. Application layers share two
packages of the kernel: the lock, `apps/engine/kernel/app/pkg/gate`, and the
passive clock, `apps/engine/kernel/app/pkg/clock`, which only tells the time of
day; account milliseconds, timers and monotonic clocks stay with their modules.
The shared peer that the decision also allows has no consumer today and does not
exist. Module failures and cancellation remain separately owned.

## Isolation and evidence boundary

The preview identity is `io.github.legrch.farol`, its product name is
`Farol`, and its state lives only under its distinct Electron
`userData` root. Browser views use `persist:farol-runtime` in an ordinary launch
and E2E runs the same bytes under a throwaway `HOME` plus an explicit
`--user-data-dir`, so that partition resolves only inside the test root. Loopback ports
are allocated by the OS and protected with per-run bearer values. No
tunnel, provider slot, global MCP registration, launch agent, legacy state path, or
installed browser profile is used.

The `--demo` task pages are static synthetic documents. Ordinary product
composition is separate: `ChatGptRoute` owns the isolated Farol partition and bounded
submission lifecycle, while Computer's filesystem client
(`apps/engine/modules/computer/infra/clients/filesystem`) supplies descriptor-relative
list/read/search and guarded edit operations under persisted Computer approval.
Under the old protected-files policy the file tools deny `.git`; under the root-scoped
policy the owner's folders alone decide. Enabling or disabling command authority
advances the Computer generation and withdraws the verification made before; Farol
then checks the folders and connects again. A regular repository and an exact linked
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

The N2 authority core is implemented as a runtime-derived task-applicable grant
(`authority.Grant`). It covers the approved workspaces and cannot exceed the
underlying Computer approval. Paths that the owner excludes are carried into the
deny list of the file tools. Prompt text is never authority. Farol starts no native
Codex Agent: the Product Agent and its setup lineage check were removed. What a task
that an earlier version gave one still means is in the
[Task module](reference/modules/task/README.md).

The tracked machine-readable ownership table is `resources.json` and the build copies
it to `Contents/Resources/app/resource-manifest.json`. Tunnel, global MCP/provider
registration, native Computer/Agent ownership, updater, and login-item identities
remain explicitly absent rather than reserving global resources.
