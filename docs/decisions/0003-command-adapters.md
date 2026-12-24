# ADR-0003: Command adapters for one-shot commands

Status: Accepted. The owner chose option A on 2026-12-15. This record lands
with the command table, the checker rules and the characterization tests; each
command family then moves out of `boot` in its own pull request.
Date: 2026-12-15
Amends: [ADR-0002](0002-uniform-names-tests-composition.md) (the import rule for
the command kits; see [Relation to ADR-0002](#relation-to-adr-0002)).

## Context

`boot/application.go` dispatched 15 one-shot commands besides `serve`. Their
code is about 7,000 lines in 44 boot files. They have no desktop methods, so
ADR-0002 decision 5 (`modules/<module>/desktop/<feature>`) gives them no home,
and ADR-0002 decision 3 leaves `boot` five composition files without logic.
Argument handling, input decoding, the call into the module, settlement and
output writing had nowhere to go, and nothing said who may import what.

| Family                         | First arguments                                                                                                           | Owner     |
| ------------------------------ | ------------------------------------------------------------------------------------------------------------------------- | --------- |
| Release helper                 | `run-closed-release-helper`, `run-live-release-helper`                                                                    | `release` |
| Install                        | `run-install-release-swap`, `publish-installed-slot-binding`                                                              | `release` |
| Desktop launcher               | `run-desktop-launcher`                                                                                                    | `release` |
| Empty-profile recovery         | `prepare-empty-recovery`, `inspect-empty-recovery`, `inspect-prepared-empty-recovery`, `prepare-installed-empty-recovery` | `chat`    |
| Preserved-profile recovery     | `discover-preserved-profile`, `observe-preserved-profile`, `prepare-preserved-recovery`                                   | `chat`    |
| Native inspection and terminal | `inspect-native-state`, `inspect-terminated-profile`, `record-native-terminal`                                            | `chat`    |

Facts the move must respect:

- The installed host, the update agent and the owner-beta harness depend on
  the product contract of each command: exit codes, stdout and diagnostics
  bytes, inherited-descriptor handling and close order, deadlines and the
  moment each starts, acknowledgement fences. No command is renamed.
- Exit codes differ per command. `publish-installed-slot-binding` exits 75
  when its acknowledgement is short; `inspect-native-state` exits 1 with a
  diagnostic; the closed and live helpers make exactly one attempt and return
  the original code; the launcher passes every native code through unchanged. There is
  no shared settlement rule.
- `pipe.ReadPipe` already consumes and closes its descriptor on every path. The
  launcher passes `*os.File` streams through unchanged; a wrapper that takes
  ownership twice or wraps a stream changes behavior.
- Five Chat-side recovery and inspection files open Computer infrastructure
  directly, and four files use `transport/desktop` helpers and the generated
  wire. Two source-bound checks read boot files by path
  (`tooling/runtime-launch-manifest.mjs`, `tests/e2e/lib/owner-beta-update-pair.mjs`).

## Decision

### 1. The thin-shell rule

All business logic, rules, orchestration and state transitions belong to Go
modules (`domain` and `app`). A command adapter only parses arguments, calls
its own module and maps the result to bytes, acknowledgement and exit code.
`boot` only wires. Neither the table nor an adapter decides policy.

### 2. Module command adapters

`modules/<module>/command/<feature>/` is the inbound adapter for one command
family, the counterpart of `desktop/<feature>`. It owns argument validation for
its suffix, input decoding, the call into its own module's `contracts` or
`app`, the family's settlement and output bytes, and its exit codes.

Ownership, by directory (each name is admitted by the checker vocabulary;
`helper` is a catch-all name and refused, so the release helper uses `updater`):

| Family                                       | Adapter                            |
| -------------------------------------------- | ---------------------------------- |
| Release helper                               | `modules/release/command/updater`  |
| Install                                      | `modules/release/command/install`  |
| Desktop launcher                             | `modules/release/command/launcher` |
| Empty-profile and preserved-profile recovery | `modules/chat/command/recovery`    |
| Native inspection and terminal record        | `modules/chat/command/inspection`  |
| Trusted serve launch                         | `modules/computer/command/launch`  |

A family PR may choose another admitted word; the checker decides.

### 3. Import rules (`GO_COMMAND_DEPENDENCY`)

A command adapter may import its own module's `contracts`, `app` and `domain`;
kernel `domain` and `app`; kits, `pkg/pipe` among them; `netgex/command`;
`pkg/ipc`; and `gen/desktop/v1`. This is the set the analyzer allows. It never imports its own `infra`, another module
(`GO_CROSS_MODULE`), kernel infrastructure, any `desktop` package, another
`command` package (a subpackage of its own feature included), a framed kit,
`boot` or `cmd`. Shared wire parsing lives in a kit, or one
adapter that serves several families; sibling adapters never import each other.

Review rule, not enforced by the analyzer: an adapter imports `gen/desktop/v1`
and `pkg/ipc` only when its family owns a wire protocol, and then the
wire-to-application mapping stays inside that adapter. A family without a wire
protocol imports neither. The analyzer allows both unconditionally, so
reviewers hold this limit.

Only `boot` imports a command package in production code. Module `infra`,
`transport/*`, kits, kernel and generated code may not import one, and
`netgex/command` (`GO_RPC_IMPORT`) and `pkg/pipe` are importable by `boot` and by
command adapters only: they stay refused for every other module layer, contracts, kits and
desktop adapters.

### 4. The runner (`netgex/command`)

The table is the package `command` of `github.com/legrch/netgex`. Farol has none
of its own: a `pkg/command` is `GO_UNCLASSIFIED`.

```go
type Command struct {
    Name string
    Run  func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int
}
func New(commands ...Command) (Table, error)
func (t Table) Dispatch(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) (code int, found bool)
```

`Run` has the exact signature `boot.Run` hands on. `New` refuses an empty
name, a duplicate name and a missing entry. `Dispatch` matches `args[0]`
exactly, passes `args[1:]` itself (no copy, no edit) and the caller's stream
values untouched (an `*os.File` stays an `*os.File`), returns the command's code
unchanged, and returns `(0, false)` for no match or no arguments. Two things stay
Farol's. `deferred` in `boot` registers a module's constructor so that its
dependencies are built only when its command runs. `Dispatch` of
`computer/command/launch`, which owns the `serve` the usage line names, is what
`boot.Run` calls: it dispatches, and answers no match with the usage line on
diagnostics and exit 2; `boot` holds no such condition (`GO_BOOT_LOGIC`). `serve` is a table entry too, owned by
`computer/command/launch`, which parses and checks the trusted launch and
receives the Task read decode, the Shell metadata decode and the server from
`boot`. The runner adds no deadline, logging or
recovery: each family creates its deadline at the same event as today. An entry
with another signature is registered through a plain forwarding function that
passes the same values, never a stream wrapper. The table is static: `boot`
builds it from a fixed list on each call. That the real table builds is proven
by the characterization test that recognises every command, and `New`'s
refusals (empty, duplicate and missing-entry commands) are pinned by the
library's tests. A table that cannot be built is the zero one, which `Dispatch`
answers as an unknown command (exit 2, usage line, nothing on stdout). `boot`
cannot reach that by construction and keeps it only as a guard against a panic;
it has no injection seam.

### 5. Descriptors, infrastructure and shared helpers

- A shared descriptor kit is created only when two real consumers with
  identical semantics exist (ADR-0002 shared-package rule). If it is, it offers
  three distinct primitives, not one take-and-close rule: consume (ownership
  moves once), duplicate (an independent owned copy), borrow (no close, valid in
  a scope). A family never consumes the same descriptor again after
  `pipe.ReadPipe`; role checks, error classification and close order stay in the
  family.
- Infrastructure built from an inherited descriptor is reached through a
  consumer-owned factory port in the module's `app/port`; `boot` fills it with
  the infrastructure constructor and holds no logic.
- Before any recovery or inspection family moves, one seam adds Computer-owned
  contract operations for the scoped access and mutation observations those
  files use, Chat-owned values, a Chat consumer port and a Chat `infra/peer`
  adapter, composed in `boot`. The seam keeps the store's lock order,
  synchronous visitor, final rechecks and joined cleanup errors, pinned by tests
  on today's code first.
- The command table is `netgex/command` and stream setup `pkg/pipe`; the flags of a
  selected profile are parsed by their owner, `profile.ParseBinding`; Chat
  admission and operation policy to Chat `app`; directory-claim mechanics to
  Chat `infra`. Each shared file moves in the first pull request that depends on
  it, with its consumer list.

### 6. The per-command contract

A command's settlement and output rule is its product contract and is pinned
before the command moves and kept by the move. The contract is per command, not
shared:

| Command                               | Rule that must survive                                                                                                                                                                                  |
| ------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `publish-installed-slot-binding`      | Exit 0 only after the full `SLOT_BINDING_OK\n` write; a short write or an unknown publication exits 75 and never permits replay                                                                         |
| `inspect-native-state`                | Exit 1 with a diagnostic line on refusal                                                                                                                                                                |
| `record-native-terminal`              | Fencing holds while the retirement store is open; the acknowledgement follows the durable attempt; the commit follows only the host's exact echo within the deadline                                    |
| closed and live release helper        | Exactly one attempt; the original code is returned unchanged                                                                                                                                            |
| empty and preserved recovery commands | In-scope publication and the exact host acknowledgement precede the final acknowledgement; a missing or crossed one is never treated as delivered                                                       |
| `run-desktop-launcher`                | Streams pass through unwrapped and stay `*os.File`; every native exit code passes through unchanged; exit 78 with the platform's own diagnostic line for real files, and silently for a non-file stream |
| the others                            | Characterized from today's behavior, one row each, before any move                                                                                                                                      |

Delivery failures (a full or vanished observer, a short write, a missing or
crossed acknowledgement) are tested separately from successful output.

### 7. Packages and what is true at merge

| PR     | Content                                                                                                                                   | True at merge                                                                                                                                                                                                                                                                                    |
| ------ | ----------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 0      | This record; `cli.Command` and `cli.Table`; `boot/application.go` as one table calling today's functions; checker rules; characterization | Every command behaves byte-identically; `tests/integration/command` drives `boot.Run` and pins dispatch, exit codes and bytes on inputs refused before any effect. The literal `"publish-installed-slot-binding"` stays in `boot/application.go` for `tests/e2e/lib/owner-beta-update-pair.mjs`. |
| R1     | Desktop launcher moves to `release/command/launcher`                                                                                      | The launcher still exits as before with untouched `*os.File` streams; the manifests are updated.                                                                                                                                                                                                 |
| R2, R3 | Install family, then release helper                                                                                                       | Source-bound manifests and the owner-beta pair point at the new owner in the same pull request; one-attempt semantics and codes unchanged.                                                                                                                                                       |
| C0     | Chat to Computer recovery seam                                                                                                            | No family moved; lock order, visitor, rechecks and cleanup errors pinned before and after.                                                                                                                                                                                                       |
| C1-C3  | Empty recovery, preserved recovery, native inspection                                                                                     | Each after C0; shared helpers moved as in decision 5; the per-command contract proven.                                                                                                                                                                                                           |

No pull request changes an exit code, byte or deadline. A defect found during a
move gets its own fix pull request with a failing test first. The shared table
and the shared recovery files have one integrator.

## Rejected options

- **Thin entries in `cmd/farol/<family>.go`.** About 1,500 lines of settlement
  policy would sit outside any module, `cmd` would import module application
  packages (not admitted) and command tests would be split from their owners.
- **Adapters stay in `boot`, policy in services.** One non-composition boot
  file per family and a permanent `GO_BOOT_LOGIC` exception list contradict the
  five-file end state.

## Enforcement

Added to [`tooling/check-go-architecture.mjs`](../../tooling/check-go-architecture.mjs),
beside the ADR-0002 rules:

| Code                                                                              | Rule                                                                                                                                                                       |
| --------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GO_COMMAND_DEPENDENCY` (new, blocking)                                           | Command adapter import directions (decision 3).                                                                                                                            |
| `GO_LAYER_DIRECTION` (extended)                                                   | Module `infra` may not import a `command` package, as for `desktop`; module `app`, `domain` and `contracts` already refuse it.                                             |
| `GO_TRANSPORT_DEPENDENCY`, `GO_KIT_DEPENDENCY`, `GO_KERNEL_TO_MODULE` (unchanged) | `transport/*`, kits and kernel may not import a `command` package.                                                                                                         |
| Scope `command`                                                                   | Files under `modules/*/command/**` form their own scope in `tooling/go-architecture-enforcement.json`, migrated for the naming and test-pairing rules from the first file. |
| Vocabulary                                                                        | The word `command` is admitted for the `command` layer directory; `pkg/command` is refused.                                                                                |

Each allowance and refusal has a positive and a negative fixture in
`tests/architecture/go-architecture.test.ts`.

## Consequences

- Each family leaves `boot` with zero analyzer rows for its new files, its
  per-command contract proven, and `boot/boot.go` holds one registration
  table.
- `netgex/command` holds one public type pair and a reader-visible table; it
  imports only the standard library.
- The characterization lives in `tests/integration/command` and drives only the
  exported `boot.Run`, so `boot` gains no test file and no baseline row; a
  family pull request keeps its rows there until its adapter has its own tests.
- Whole-command witnesses that drive the real `cmd/farol` entry for inherited
  descriptors move to `tests/` with an explicit repository-root fixture; the
  distinction between self-executed Go test binaries, compiled command fixtures
  and packaged witnesses is kept.
- Not decided here: the descriptor kit (needs two real consumers) and the exact
  Computer contract shape of the recovery seam; each gets its own brief.

## Relation to ADR-0002

`boot` and module command adapters may import the command table, `netgex/command`,
and the command kit, `pkg/pipe`, and nothing else may. What the kit imports itself
(other kits, the standard library and the kernel domain) is stated in ADR-0002.
