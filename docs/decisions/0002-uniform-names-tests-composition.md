# ADR-0002: Uniform names, tests, composition and shared code

Status: Accepted. Wave 0 lands this record and the checker; existing code
migrates module by module behind a per-rule enforcement switch.
Date: 2026-11-13
Partly supersedes: [ADR-0001](0001-application-operations.md) (see
[Relation to ADR-0001](#relation-to-adr-0001)).

## Context

ADR-0001 fixed application operation shapes and one-word package names, but
left file names, tests and the composition root to review. On `main` at
`bb8381d7682318524963506a3ae091a17d6560e0` the checker in this record measures
591 production files outside the word vocabulary, 236 tests without a
same-named source, 238 files with behavior but no test, 195 test files plus
`testdata/` and 162 files outside the target file set in `boot/`, and 4,030
units of logic inside `boot/` (2,876 conditions and statements, 147 extra
top-level types and 1,007 lines beyond the budget, in 347 per-file rows). The
underscore ban made Go's own platform suffixes impossible, so platform words
were glued into stems (`anchordarwin.go`). Any module import of a new
`pkg/<word>` was refused, so stateless helpers (bounded reads, digest and
descriptor predicates) were copied into 24 packages. ADR-0001's hand-reviewed
exact-row baseline (117 rows) cannot be maintained by hand for the roughly
2,100 findings the rules below produce, so this record keeps exact rows but
generates and shrinks them with the checker.

The owner decided the rules below on 2026-11-13. The design inputs are the
private refactoring audit of that date (conventions N/L/O/B/T and K1-K6, the
kernel and `pkg` design, and the chat/task, computer/release and boot
inventories).

## Decision

### 1. Names

- A Go package directory, its `package` clause and a Go file stem are each
  **one word from one admitted vocabulary**: the `words` set in
  [`tooling/check-go-architecture.mjs`](../../tooling/check-go-architecture.mjs).
  The vocabulary is an admission list reviewed word by word, not a dictionary.
  A file stem may also be the lower-cased name of an exported method or function
  declared in that file (`VerifyCatalogue` in `verifycatalogue.go`). Catch-all
  stems and those listed below as not admitted stay refused, and directories
  still need a word.
- The `package` clause equals the directory name (`main` under `cmd/`).
- A two-word name is a rare exception: an explicit row in
  [`tooling/go-architecture-enforcement.json`](../../tooling/go-architecture-enforcement.json)
  with a `reason` and a `removal` condition. It signals a decomposition problem;
  the target count is zero. Never admit a compound into the vocabulary.
- `_` appears only in `_test` and in suffixes the Go toolchain itself
  interprets: `x_<GOOS>.go`, `x_<GOARCH>.go`, `x_<GOOS>_<GOARCH>.go` and their
  `_test` forms, using the toolchain's known lists. `unix` is a build tag, not a
  file-name suffix (`x_unix.go` would build on every platform), so a Unix-only
  file uses `//go:build unix`. Protoc-generated `*.pb.go` under `gen/` keeps
  its existing exception.
- Catch-all stems stay banned and gain `info`, `record`, `base` and `impl`.
- Plural names remain reserved for grouping directories without Go files
  (`services/`, `capabilities/`, `contracts/`, `repos/`, `clients/`).

### 2. Tests

- `x.go` has at most one test file, `x_test.go`; `x_darwin.go` pairs with
  `x_darwin_test.go`. A test file must have its source file. The one unpaired
  test is `<package>_test.go` for package-level tests. Facet suites
  (`*native_test.go`, `*race_test.go`, journeys) fold into their subject's test
  or move under `tests/`.
- Outside `boot`, `cmd` and `gen`, every paired file except `<package>_test.go`
  declares a top-level `Test…`, `Fuzz…`, `Benchmark…` or `Example…` function
  (`GO_TEST_HOLLOW`).
- Every production file **with behavior** has its test. A
  **declaration-only** file needs none. Mechanically, a file is declaration-only
  when it contains no function literal outside function bodies and every
  top-level function or method either has no body or is trivial. A trivial
  function is a constructor named `New` or `New<Upper>…`, or a `String`,
  `Error`, `GoString` or `Unwrap` method, whose body is exactly one `return`
  statement containing no function literal. Interfaces, error values,
  constants, plain value types and `doc.go` are therefore declaration-only;
  any other method body (`Valid`, `Retry`, `init`) is behavior. A
  package-level variable initialized by a call (`var ErrMissing =
errors.New("missing")`, `var pattern = regexp.MustCompile(…)`) is not
  behavior: error values are explicitly declaration-only, and an initializer is
  exercised by the tests of the functions that use it.
- The rule applies outside `boot/`, `cmd/` (thin entry points) and generated
  `gen/` code. Do not add empty test files for declaration-only files.
- Decided by the owner on 2026-12-31: nothing below `boot` holds a test or a
  `testdata/`, `boot/container` included. It only configures and assembles, so a
  test there shows a rule in the wrong place: the rule moves to its module and
  the test with it. The wiring is proved from outside, over the public commands
  and pipes, under `tests/`.

### 3. Composition root

- `boot` holds `app.go` (the application), `commands.go` (the command table) and
  `server.go` (the server of serve). Its subpackages are `boot/container` and
  `boot/launcher` (amended 2027-01-01): one file, which assembles only the supervisor of the
  desktop for the packaged app's own program and imports only what that takes: the
  release module's command, supervisor and clients, `pkg/assembly`, the clock and
  the command table.
  The typed calls that are opened stand there beside the owners they serve
  (amended 2026-12-31: before, `boot/bind` held them). Test data and tests of the engine's public
  behavior belong under `tests/` (decision 2).
- In `boot/container`, `container.go` records what every module shares,
  `shared.go` wires shared values, `serve.go` orders startup, `close.go` orders
  shutdown and `commands.go` holds the one-shot roots. Each module has its file,
  `chat.go`, `computer.go` and `task.go`, and subjects have their own:
  `authority.go`, `chatingress.go`, `claude.go`, `computeringress.go`, `connector.go`,
  `connectorcalls.go`, `conversation.go`, `operations.go`, `profile.go`, `settings.go`
  and `workspace.go` ([ADR-0005](0005-assembly-container.md)).
- Every literal of a module's `Deps` in `boot` is itself the argument of
  `complete` or `assembly.Complete` (`GO_UNCHECKED_PARTS`, no baseline and no
  exception). A literal kept in a variable, a returned one and one inside another
  are no different. A part that a launch does without is a value that says so, not a nil.
- Module constructors build and connect. Required owners are checked once
  before serving. Modules own decisions and callbacks. The consumer's
  `infra/peers` translates a neighbor's published contracts.
- A module's `infra` mirrors `app/ports`: it holds only `clients/<name>`,
  `peers/<name>` and `repos/<name>` (`GO_INFRA_SHAPE`). What only helps a client
  or a repository, such as its codec, lies in `internal/<word>` below it, so the
  folder itself shows what the adapter can do. A peer has no helpers.
- No logic: no `switch`, `for`, `select` or `go` statement; `if` only as
  `if err != nil` (including `if v, err := pkg.Open(a, b); err != nil`: one
  call of a plain selector chain declared with `:=` into a list ending in
  `err`, with no nested call, conversion, function literal, `&&` or `||` in
  its arguments). Each file has at most 400 lines. Outside the container
  the module namespace is the only top-level type. The container admits private
  wiring structs and keeps the four public wiring types, each in the file of its
  subject, for the whole-graph fixtures.
- Reusable mechanisms live in `pkg`; decisions live in modules.

### 4. Operations

- A service operation takes `context.Context` alone or with a
  `<Method>Command` or `<Method>Query` that has at least one field.
  It returns `(*<Method>Result, error)`. An operation with nothing
  worth returning returns only `error`, never an empty result. A command is
  always called `cmd` and a query `q`.
- `Request`/`Response` are used at published contracts and the desktop wire,
  never as application types; contracts never declare `Command`/`Query` types.
  The checker enforces the suffixes for types declared in `app/services` and
  in `contracts`; other application packages (such as `app/ports`) are held by
  review.
- This is a recorded deviation from the owner's sc-platform project, which uses
  `Request`/`Response` in every layer. ADR-0001 rejected application
  `Request`/`Response` because intent stays invisible and invited aliasing.
- ADR-0001's session-protocol exemption stays. Exempt packages must be listed
  by exact path in the checker's `sessionPackages` set; none is listed until
  the owner names them.

A reader can find each client and peer operation in the directory listing.
In a module's `infra/clients` and `infra/peers`, each exported method on an
exported type has its own file named after the method in lowercase and a
matching test. The file declaring the type and its constructor may also hold
the single operation that gives the package its purpose. Private receivers,
`Error`, `Unwrap`, `Is`, `As`, `String`, `Close`, the methods of `encoding/json`
and `io` with their own types, and the build-constrained refusal in `unsupported.go` are exempt.
The verb `Record` admits `record.go` and its test here.

A service folder is one subject:

- `service.go` holds `Service`, its dependencies and `New`, and no use case. A
  use case is an exported method of `Service`, or an exported function or method
  that takes a `Command` or a `Query`.
- Name each operation in camel case with a verb followed by its entity, counting
  an initialism as one word. Give it its own file whose stem is a lowercase part
  of the name, as in `CloseRegistry` in `close.go` and `ReadTurnState` in `state.go`.
  A file that declares `For` and the method it is named after, on a type of the
  same file, is one too: the door of ADR-0004 whose arguments are live objects.
- A use case file reads from top to bottom: `Command` or `Query`, `Result`, the
  exported operation, then the private helpers and types used only by it.
- A step shared by several use cases is a private method in `service.go`. What
  several subjects need is
  `app/capabilities/<name>/capability.go`, with at least two consumers. A rule of
  the thing itself is domain.
- A name of `app/services` or `app/capabilities` is exported only when another
  production package uses it, or a used signature, a `Command`, `Query` or
  `Result`, or an interface needs it. Nothing production exists only for a test.
- More than 20 production files in a service is a reason to look for a second
  subject, never an automatic split.

### 5. Desktop adapters live in modules

Each module owns one inbound desktop adapter directory,
`modules/<module>/desktop/<feature>/`. It maps `desktop.Request` to its own
module's contracts or application services and back. It may import its own
module's `contracts`, `app` and `domain`, kernel domain/app, kits, `pkg/ipc`,
`gen/desktop/v1` and the framed kits `pkg/envelope`, `pkg/server` and `pkg/socket`. It never imports
its own infrastructure, another module (`GO_CROSS_MODULE`), kernel
infrastructure, `boot` or any other desktop package, including a subpackage
of its own feature (`GO_DESKTOP_DEPENDENCY`); shared wire helpers live in
a kit. Only `boot` imports it; the framed kits import no module
adapter.

### 6. Shared code

```text
apps/engine/
  kernel/domain/<word>/      values and classifications; importable by every
                             layer; imports only the pure stdlib allowlist and
                             kernel domain
  kernel/app/pkg/<topic>/    what application layers share, such as the clock
                             and the gate; importable by module app,
                             infra, desktop adapters, transport, kits and
                             boot; not by contracts
pkg/
  <kit>/                     flat one-word infrastructure kit
```

- Kernel admits only those two shapes (`GO_KERNEL_LAYOUT`). A rule the kernel
  owns is written once: a Go file outside it that spells the expression of
  `digest.Valid` or `uuid.V4` again is `GO_KERNEL_COPY`. So is a function body
  that makes a random UUID by hand (`rand.Read` of `crypto/rand` with the
  version mask `0x40`), where `id.Random` of `pkg/id` is called instead, and one
  whose `sha256.Sum256` is only spelled with `hex.EncodeToString(sum[:])`, where
  `digest.Of` of the kernel is. These two read the production Go of
  `apps/engine`, `cmd` and `pkg` without generated files, the files that
  `compilerInputs` pins and the owner of the rule. A package of the
  kernel's values that fewer than two owners import (a module, `boot`, a kit or
  another such package) is `GO_KERNEL_USERS`: it moves into its one user.
- Published contracts import kernel domain only (`GO_CONTRACT_LEAK`). A shared
  peer port belongs to its consumers' `app` and the shared adapter, never to the
  owner's contract surface.
- A kit (`pkg/<word>`, an admitted non-catch-all word, flat) is importable by
  module `infra`, desktop adapters, other kits and `boot`;
  never by module `domain`, `app` or `contracts`, kernel or `pkg/ipc`. A kit
  imports only the standard library, external modules, kernel domain/app,
  other kits and `pkg/ipc`; never a module, `boot`, `transport`, `cmd`, `gen`
  or kernel infrastructure (`GO_KIT_DEPENDENCY`).
- Every shared package needs at least two real consumers with identical
  semantics and contains no business type. Shared implementations own no
  mutable cross-consumer singleton state.

This replaces the rule under which the checker refused any module import of a
new `pkg/<word>`.

### 7. TypeScript

TypeScript mirrors the same tree and module names (`agent` becomes `task`),
uses one-word file names and co-located tests. New tests that slice code out of
source text are banned. The rules that can be checked statically are
reported by the TypeScript gate described under
[TypeScript enforcement](#typescript-enforcement).

A co-located test is `name.test.ts` (or `name.test.tsx`) in the folder of
`name.ts` under `src/` or `apps/desktop/`, importing its subject as `./name`.
[`tooling/test-placement.mjs`](../../tooling/test-placement.mjs) is the one
placement rule. Scope discovery finds the test and the planner runs it in the
unit scope, and therefore in `fast` and `cloud`: in Node under
`vitest.config.ts`, or under `vitest.renderer.config.ts` (jsdom) when it sits
in `apps/desktop/renderer/`. A test that needs real processes or native
collaborators is reviewed into `integrationUnitFiles` in
`tooling/test-scope-plan.mjs`, as a legacy unit file would be. `tsc` and
`npm run lint` check it with its source. It never enters a bundle:
`tooling/build.mjs` refuses a test-named build input
(`BUILD_INPUT_TEST_SOURCE`) and the import rules refuse a production import of
a test (`ARCH_PRODUCTION_TESTKIT`). Only `.test.ts(x)` is admitted beside
source; a `.test.mjs` or `_test.go` there fails discovery instead of being
skipped. Moving a `tests/unit` file beside its subject keeps its scope; then
run `node tooling/check-architecture.mjs --write-baseline` to drop the rows the
move clears.

### 8. Backend policy

Backend policy lives in Go modules: not in `boot`, not in Electron.

### 9. Failure classification

[`kernel/domain/failure`](../../apps/engine/kernel/domain/failure/failure.go) is
the one classification of a failed operation: what the caller may assume
about its effect.

| Kind                 | The caller may assume                                                        | Desktop outcome |
| -------------------- | ---------------------------------------------------------------------------- | --------------- |
| `Unknown` (the zero) | The effect may have happened. Never retry, replay or report it as refused.   | `unknown`       |
| `Unavailable`        | Refused before any effect: a required capability or dependency is not ready. | `unavailable`   |
| `Refused`            | Rejected before any effect; an unchanged repeat is refused again.            | `refused`       |
| `Failed`             | Attempted and failed in a known state: no clean refusal, but not uncertain.  | `unknown`       |

- Invalid input, conflict and not found are codes of `Refused`, not kinds.
  Cancellation is no kind: before any effect it is `Refused`, after a
  possible effect `Unknown`.
- `Failed` exists because Release keeps `Internal` apart from both a refusal
  and `Uncertain`, and the closed helper boundary reports it as unknown while
  the release walkers do not count it as uncertain. One kind set without it
  would change one of those outcomes.
- A module type classifies itself additively with `Kind() failure.Kind`, which
  answers `Unknown` on a nil receiver, or returns `*failure.Error`
  (`New`, `Wrap`, `Code`).
- `failure.Of` classifies at a boundary: `Unknown` for an unclassified branch,
  any `Unknown` node, a nil error or a graph over 128 entries (cycles
  included); otherwise the most severe outermost kind. `failure.Marked`
  reports only an explicit `Unknown` (or an oversized graph); a module uses it
  where its own effect state decides certainty.

All error values and error types of a module's domain stand in one file, `domain/errors.go`, in the
package `domain` itself, so a caller writes `domain.ErrNotFound`. Only that file and
its test lie directly in `domain/`. It imports the kernel and no entity, so every
entity may import it. Where two entities would share a name, the name starts with the
entity: `ErrOperationNotFound` (`GO_DOMAIN_ERROR`).

An entity of the domain is closed: its fields are private. It comes into being by
`New`, or from storage by one function of its own package that checks what it read.
Callers read it by getters and change it only by methods that say what happens
(`GO_DOMAIN_ENTITY`). A fact that keeps no rule, such as a stored row, a request or
an answer, stays an open struct; what builds one is named after it (`NewRecord`).

Migration rule: a module keeps its own code constants, failure types and
error texts and classifies them through the kernel; it adds no private
uncertainty walker. Each adapter has one mapper from kind to its wire outcome,
the desktop one in `pkg/envelope`. A migration pull request moves one
module, proves parity with a table test against the classification it
replaces, and lists every `Of`/`Marked` site that a newly classified type can
reach, because classifying a type widens those sites.

## Relation to ADR-0001

| ADR-0001 statement                                                                                                                                              | ADR-0002                                                                  |
| --------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| Operation types table, effect classification, explicit mapping, no DTO aliases, operation files, services versus capabilities, domain privacy, wire-name freeze | Kept.                                                                     |
| "Underscores appear only in `_test.go` and generated files."                                                                                                    | Superseded: also Go toolchain `_GOOS`/`_GOARCH` suffixes.                 |
| "package and directory names need not match"                                                                                                                    | Superseded: the clause equals the directory.                              |
| "Production file semantic word counts … remain manual review concerns; the existing lexical file-name guard remains unchanged."                                 | Superseded: file stems are checked against the package vocabulary.        |
| Catch-all list `util` … `manager`                                                                                                                               | Extended with `info`, `record`, `base`, `impl`.                           |
| "Facet suites (`native`, `race`, `fuzz`, `integration`, `composition`) are legitimate without a same-named production file."                                    | Superseded: no unpaired tests except `<package>_test.go`.                 |
| "A test without a same-named subject is reviewed, not rejected."                                                                                                | Superseded: rejected.                                                     |
| "Composition across services belongs in `boot` or integration tests."                                                                                           | Superseded: integration tests under `tests/` (2026-12-31).                |
| "Tests sit next to their subject" and "Do not add empty test files for symmetry."                                                                               | Kept; every file with behavior now has its test.                          |
| "Go file-naming rules do not apply to TypeScript."                                                                                                              | Superseded by decision 7.                                                 |
| W0 report baseline `tooling/go-architecture-baseline.json` (exact rows; reports never change the exit status; no update command)                                | Superseded by the enforcement switch below; the baseline file is removed. |
| Session-style protocols keep role-style methods.                                                                                                                | Kept; exempt packages are listed by path.                                 |

## Admitted words

ADR-0001's 60 words stay. This record admits the words the inventories
request, each for the package or file that needs it:

| Word                                           | Needed by                                                                                                                                                                                                                                                                              |
| ---------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `budget`                                       | `task/app/capabilities/budget`                                                                                                                                                                                                                                                         |
| `credential`                                   | `chat/app/services/credential`                                                                                                                                                                                                                                                         |
| `handle`                                       | `chat/app/capabilities/lifecycle/handle.go`, the bound handle of one turn                                                                                                                                                                                                              |
| `history`                                      | `chat/app/services/history`                                                                                                                                                                                                                                                            |
| `model`                                        | `chat/app/services/model`, `chat/domain/model`, `task/app/services/model`, `task/contracts/model`, `task/infra/model`                                                                                                                                                                  |
| `openai`                                       | `chat/infra/clients/openai`                                                                                                                                                                                                                                                            |
| `peer`                                         | `chat/infra/peer`, `computer/infra/peer`, `task/infra/peer`, `pkg/kernel/infra/peer`                                                                                                                                                                                                   |
| `plan`                                         | `chat/infra/plan`                                                                                                                                                                                                                                                                      |
| `progress`                                     | `task/infra/progress`                                                                                                                                                                                                                                                                  |
| `recovery`                                     | `chat/domain/recovery`, `chat/app/services/recovery`, `release/app/services/recovery`                                                                                                                                                                                                  |
| `settings`                                     | `task/app/capabilities/settings`, `task/contracts/settings`, `task/infra/clients/settings`, `computer/app/capabilities/settings`, `computer/app/port/settings`                                                                                                                         |
| `thread`                                       | `task/contracts/thread`                                                                                                                                                                                                                                                                |
| `audit`                                        | `computer/domain/audit`                                                                                                                                                                                                                                                                |
| `channel`                                      | `release/infra/native/channel`                                                                                                                                                                                                                                                         |
| `check`                                        | `computer/app/services/check`, `computer/infra/repos/check`                                                                                                                                                                                                                            |
| `clone`                                        | `release/infra/native/clone`                                                                                                                                                                                                                                                           |
| `connection`                                   | `computer/domain/connection`                                                                                                                                                                                                                                                           |
| `dev`                                          | `cmd/dev` (replaces `cmd/faroldevcontrol`)                                                                                                                                                                                                                                             |
| `document`                                     | `release/infra/document`                                                                                                                                                                                                                                                               |
| `identity`                                     | `release/infra/native/identity`                                                                                                                                                                                                                                                        |
| `input`                                        | `release/app/services/input`, `release/infra/native/input`                                                                                                                                                                                                                             |
| `hold`                                         | `computer/infra/clients/hold`                                                                                                                                                                                                                                                          |
| `inspect`                                      | `pkg/inspect`                                                                                                                                                                                                                                                                          |
| `lock`                                         | `release/infra/native/lock`                                                                                                                                                                                                                                                            |
| `machine`                                      | `computer/infra/machine`                                                                                                                                                                                                                                                               |
| `move`                                         | `release/infra/native/move`                                                                                                                                                                                                                                                            |
| `preview`                                      | `chat/app/capabilities/preview`, the one held preview of a saved conversation                                                                                                                                                                                                          |
| `probe`                                        | `release/infra/native/probe`                                                                                                                                                                                                                                                           |
| `protocol`                                     | `release/app/services/protocol`, `release/infra/native/protocol`                                                                                                                                                                                                                       |
| `route`                                        | `release/infra/native/route`, `computer/app/capabilities/route`                                                                                                                                                                                                                        |
| `scratch`                                      | `computer/app/services/scratch`, `computer/domain/scratch`, `task/infra/repos/scratch`                                                                                                                                                                                                 |
| `slot`                                         | `release/app/services/slot`, `release/infra/native/slot`                                                                                                                                                                                                                               |
| `stop`                                         | `computer/app/capabilities/stop`, `computer/infra/repos/stop`                                                                                                                                                                                                                          |
| `tree`                                         | `release/infra/native/tree`                                                                                                                                                                                                                                                            |
| `wait`                                         | `release/app/services/wait`                                                                                                                                                                                                                                                            |
| `activation`                                   | `computer/app/capabilities/activation`                                                                                                                                                                                                                                                 |
| `chat`, `computer`                             | `boot/container/<subject>.go` (decision 3)                                                                                                                                                                                                                                             |
| `install`                                      | `release/infra/native/install`                                                                                                                                                                                                                                                         |
| `ledger`                                       | `computer/app/capabilities/ledger`                                                                                                                                                                                                                                                     |
| `publication`                                  | `computer/app/capabilities/publication`, `computer/contracts/publication`                                                                                                                                                                                                              |
| `read`                                         | `task/app/services/read`                                                                                                                                                                                                                                                               |
| `relay`                                        | `chat/app/services/relay`                                                                                                                                                                                                                                                              |
| `retirement`                                   | `chat/app/services/retirement`                                                                                                                                                                                                                                                         |
| `session`                                      | `chat/app/services/session`                                                                                                                                                                                                                                                            |
| `descriptor`, `exchange`, `limit`, `profile`   | kits `pkg/descriptor`, `pkg/exchange`, `pkg/limit`, `pkg/profile`                                                                                                                                                                                                                      |
| `fields`, `websocket`                          | kits `pkg/fields`, `pkg/websocket`, `computer/domain/fields`                                                                                                                                                                                                                           |
| `boundary`, `catalogue`, `daemon`, `selection` | `task/infra/clients/{boundary,catalogue,daemon,selection}`                                                                                                                                                                                                                             |
| `consent`, `page`                              | `task/infra/clients/catalogue/{consent,page}.go`                                                                                                                                                                                                                                       |
| `digest`, `failure`, `fence`, `root`           | `pkg/kernel/domain/{digest,failure,fence}`, `chat/domain/root`                                                                                                                                                                                                                         |
| `uuid`                                         | `kernel/domain/uuid`                                                                                                                                                                                                                                                                   |
| `opaque`                                       | `kernel/domain/opaque`                                                                                                                                                                                                                                                                 |
| `fake`                                         | `pkg/fake` (test doubles)                                                                                                                                                                                                                                                              |
| `fault`                                        | `computer/infra/repos/access/internal/fault`                                                                                                                                                                                                                                           |
| `contract`, `service`, `server`, `doc`         | `contract.go` (ended: `inbound/peers` stands in `server.go`), `service.go`, a desktop adapter's `server.go` and `doc.go` (role files of this record and ADR-0001); `capability.go`, and `server.go` of `modules/<module>/rpc/<service>` with the public `Server`, `New` and `Register` |
| `unsupported`                                  | `unsupported.go`, the single `//go:build !darwin` fallback per package (Go has no "not darwin" suffix)                                                                                                                                                                                 |
| `walk`, `scan`, `change`                       | `computer/infra/clients/filesystem/internal/{walk,scan,change}`                                                                                                                                                                                                                        |
| `executable`, `argument`, `place`              | `computer/infra/clients/tunnel/internal/{executable,argument,place}`                                                                                                                                                                                                                   |
| `report`                                       | `computer/infra/clients/tunnel/internal/process/report.go`                                                                                                                                                                                                                             |
| `reduction`, `proof`, `sighting`               | `computer/domain/{reduction,proof,sighting}`                                                                                                                                                                                                                                           |
| `verdict`                                      | `computer/domain/verdict`, how an operation ended and the code that says so                                                                                                                                                                                                            |
| `versions`                                     | `release/domain/versions`, `release/app/services/versions`, `release/infra/repos/versions`, `release/inbound/jobs/versions`                                                                                                                                                            |
| `job`                                          | `release/inbound/jobs/versions/job.go`                                                                                                                                                                                                                                                 |

The C6 process migration also admits `host`, `macho`, `measure`, `mount`, `namespace`, `path`, `platform`, `python`, `scope`, `spawn` and `watchdog` for the corresponding files in `modules/computer/infra/clients/process/`. `macho` names the Mach-O format parser; the other stems name the existing mechanism or subject. The migration carries existing infrastructure-to-service imports and unpaired platform-test findings to their renamed paths; it does not qualify those remaining architectural findings or migrate the computer enforcement scope. Custom-tag native test consolidation remains in C8.

The G2b vocabulary (owner-approved 2026-11-27) admits the plain file stems the
target trees need, plus `selftest` (the single compound exception, D47), `json`,
`codec`, the directory words `integration`, `startup`, `launcher`, `updater`,
and the singulars `error` and `detail`. The approved list lives in the checker's
`words` set.

Not admitted: `helper` (catch-all stem; the release update agent is `updater`),
the catch-alls `value`, `controller`, `adapter`, `shape`, `group` and `links`,
`native` and `events` (name the file by what it does; use `event`), plurals such
as `errors`, and the platform or placeholder names `darwin`, `linux`, `unix` and
`other`. Any further word is admitted only in review.

The shared command-line mechanism is the table of modes, `netgex/command`, and
one kit, `pkg/pipe`, the inherited streams of a one-shot command. The kit imports
only other kits, the standard library and the kernel domain: any other import,
including a third-party module, is `GO_KIT_DEPENDENCY`. Only `boot` and module
command adapters ([ADR-0003](0003-command-adapters.md)) import the two.

`envelope`, `server` and `socket` are the names of the framed kits: the envelope
of a desktop call, its framed server and the private socket. They import no
module, no `boot` and, of the generated wire, only the envelope; a module's name
in a text of theirs is `GO_KIT_NAMES_MODULE`. `GO_TRANSPORT_ROOT`
refuses a `transport` at the root, and `GO_ENGINE_ROOT` one under `apps/engine`.

`pkg/invocation` is the framed kit of a typed call: it admits a body by the shape
of the wire, asks the method once and checks the answer. It alone of the kits
reaches the call libraries and `gen/method/v1`, which names a method for the
desktop. Only `boot` and `modules/<module>/rpc` import it (`GO_RPC_IMPORT`).

Package names that shadow a Go predeclared identifier or a standard-library
package, such as `error` or `json`, are discouraged even though the shared word
set admits them as file stems; review rejects such a package directory.

## Enforcement

[`tooling/check-go-architecture.mjs`](../../tooling/check-go-architecture.mjs)
implements every mechanical rule. Blocking rules fail the executable (and
`task test:core`) everywhere:

| Code                                                | Rule                                                                                                                                                                                                                                                      |
| --------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GO_SHORT_NAME` (changed)                           | One lowercase stem plus only `_test` and toolchain `_GOOS`/`_GOARCH` suffixes.                                                                                                                                                                            |
| `GO_GENERIC_NAME` (changed)                         | The generic stems are refused with any suffix. What a constructor needs is `Deps`, never `Dependencies`. What `New` makes is a `Repo` in `infra/repos`, a `Client` in `infra/clients` and `infra/peers`, a `Server` in `inbound/rpc` and `inbound/peers`. |
| `GO_KERNEL_LAYOUT` (new)                            | Kernel admits only `domain/<word>` and `app/pkg/<topic>`.                                                                                                                                                                                                 |
| `GO_TEST_HOLLOW`                                    | A paired test file declares no top-level test, fuzz target, benchmark or example (decision 2).                                                                                                                                                            |
| `GO_KIT_DEPENDENCY` (new)                           | Kit import directions (decision 6).                                                                                                                                                                                                                       |
| `GO_DESKTOP_DEPENDENCY` (new)                       | Module desktop adapter import directions (decision 5).                                                                                                                                                                                                    |
| `GO_LAYER_DIRECTION`, `GO_CONTRACT_LEAK` (extended) | Kits for module infra and adapters; no kit in pure layers; no import of a module adapter.                                                                                                                                                                 |
| `GO_EXCEPTION_STALE` (new)                          | An exception row that matches no finding or sits in an unmigrated scope.                                                                                                                                                                                  |
| `GO_REPORT_NEW` (new)                               | A report finding with no exact baseline row, or a boot-logic amount above its row.                                                                                                                                                                        |
| `GO_BASELINE_STALE` (new)                           | A baseline row with no finding, in a migrated scope, or with an amount above the current one.                                                                                                                                                             |

These new blocking rules have no finding on `main`; several replace the former
blanket refusal of any unknown `pkg` path, which was also blocking. Migration
rules report everywhere and block only where a scope is migrated:

| Code                      | Rule                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| ------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GO_PACKAGE_NAME`         | Package directory or clause outside the vocabulary.                                                                                                                                                                                                                                                                                                                                                                                                      |
| `GO_PACKAGE_DIR`          | `package` clause differs from the directory (`main` under `cmd/`).                                                                                                                                                                                                                                                                                                                                                                                       |
| `GO_FILE_WORD`            | File stem outside the vocabulary. A file of a service or a repository may also carry one word of a method that it declares.                                                                                                                                                                                                                                                                                                                              |
| `GO_CATCH_ALL_NAME`       | Catch-all package or file stem.                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `GO_TEST_ORPHAN`          | Test without its same-named source (except `<package>_test.go`).                                                                                                                                                                                                                                                                                                                                                                                         |
| `GO_TEST_MISSING`         | File with behavior without its test (outside `boot`, `cmd`, `gen`).                                                                                                                                                                                                                                                                                                                                                                                      |
| `GO_BOOT_TEST`            | Test or `testdata/` under `boot/`, `boot/container` included (decision 2).                                                                                                                                                                                                                                                                                                                                                                               |
| `GO_BOOT_FILE`            | `boot/` or `boot/container/` file outside its list, `boot/launcher` beyond its one file, or another subpackage ([ADR-0005](0005-assembly-container.md)).                                                                                                                                                                                                                                                                                                 |
| `GO_BOOT_LOGIC`           | Logic in `boot/` (decision 3): one row per kind and file with an amount.                                                                                                                                                                                                                                                                                                                                                                                 |
| `GO_OPERATION_SHAPE`      | Service method, application type or contract type shape (decision 4).                                                                                                                                                                                                                                                                                                                                                                                    |
| `GO_CAPABILITY_DIRECTION` | Capability imports a service (ADR-0001).                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `GO_INFRA_SERVICE`        | Infrastructure imports a service (ADR-0001).                                                                                                                                                                                                                                                                                                                                                                                                             |
| `GO_DTO_ALIAS`            | DTO alias across operations or owners (ADR-0001).                                                                                                                                                                                                                                                                                                                                                                                                        |
| `GO_ENGINE_ROOT`          | A folder of the engine outside `apps/engine`, or one there beside `boot`, `cmd`, `kernel` and `modules`.                                                                                                                                                                                                                                                                                                                                                 |
| `GO_UNREACHED_PACKAGE`    | A package of `apps/engine` or `pkg` that no command imports on darwin or linux, unless `unreachedPackages` in the checker names it with a reason.                                                                                                                                                                                                                                                                                                        |
| `GO_UNREACHED_EXCEPTION`  | An exception for a package that a command does import.                                                                                                                                                                                                                                                                                                                                                                                                   |
| `GO_TRANSPORT_ROOT`       | A file in a folder of transports at the root.                                                                                                                                                                                                                                                                                                                                                                                                            |
| `GO_UNCHECKED_PARTS`      | A `Deps` literal in `boot/` that is not the argument of `complete` (decision 3).                                                                                                                                                                                                                                                                                                                                                                         |
| `GO_KERNEL_COPY`          | A production Go file spells an expression that a kernel predicate replaces, or makes a UUID or a digest by hand.                                                                                                                                                                                                                                                                                                                                         |
| `GO_ROLE_FILE`            | No `capability.go` with `Capability` and `New`; no `server.go` with `Server`, `New` and `Register`; two public methods of one role in one file (ADR-0004); a `Repo`, `Client` or `Server` of an outer layer in another file than `repo.go`, `client.go` or `server.go`.                                                                                                                                                                                  |
| `GO_ONE_LINE`             | A function or method with a statement whose body stands on the line of its `func`, but a simple getter.                                                                                                                                                                                                                                                                                                                                                  |
| `GO_INFRA_SHAPE`          | A folder below a module's `infra` other than `clients/<name>`, `peers/<name>` or `repos/<name>`, or `internal/<word>` directly below a client or a repository.                                                                                                                                                                                                                                                                                           |
| `GO_DOMAIN_ERROR`         | An error value of a domain, or a type with the method `Error() string`, outside `domain/errors.go`; another file directly in `domain/`; a package of a module imported by `errors.go`.                                                                                                                                                                                                                                                                   |
| `GO_DOMAIN_ENTITY`        | An exported field of a domain type that a `New` or a `Rehydrate` of the same file makes.                                                                                                                                                                                                                                                                                                                                                                 |
| `GO_DOMAIN_ALIAS`         | An alias on the import of a path with `/domain/` or ending in `/domain`, in a test too, unless the file imports two packages with the same name.                                                                                                                                                                                                                                                                                                         |
| `GO_IMPORT_NAME`          | A package of a module imported under another name than the one below.                                                                                                                                                                                                                                                                                                                                                                                    |
| `GO_PORT_NAME`            | A type in `app/ports` cannot end in `Key`, `Lookup`, `Claim`, `Proof`, `Filter`, `Query`, `Command`, `Request`, `Response` or `Outcome`.                                                                                                                                                                                                                                                                                                                 |
| `GO_PORT_METHOD`          | A port method takes at most one value besides context and callbacks. Group several inputs in a `Params` struct and return at most one value besides error, counting a timer (`<-chan time.Time`) with its stop function or a context with its cancel function as one. A method of a repository port names a verb and what the store keeps, as in `SaveTask`. `Close` and the methods of a value that a port method takes or hands out may keep one word. |
| `GO_FUNCTION_DEPENDENCY`  | A function, in any spelling of its type, that an owner in `app/services` or `app/capabilities` is made with: in a field of `Deps`, in an exported field of an owner, in a parameter of a function that makes one, or in a `Params` of such a function.                                                                                                                                                                                                   |
| `GO_IMPORT_HIDDEN`        | A receiver, parameter, named result, `:=` or `var` with the name of a package that its file imports.                                                                                                                                                                                                                                                                                                                                                     |

What an owner works with is a port, so that its type says what it is and a test
gives a double of it. A function stays in three places:

- The clock is `func() time.Time`; in a field it is called `Now`.
- A call gives a function, as an argument of the method or in its `Params`, where
  the function belongs to that call alone: a step that runs under the lock or the
  transaction the call holds, or the question whether its sender still may
  (`SendAuthorization`, `HandoffCaller`), which what the call began keeps until it
  ends.
- `For` makes the view of a service that lives inside one such call, and nothing
  keeps it.

A named function type is no way around the rule, and neither is a slice or a map
of functions.

No function is written on one line (`GO_ONE_LINE`): put its body on lines of its
own. Two forms stay on one line: an empty body `{}`, and a simple getter, which
has no parameters and one `return` of one value that is a field path of the
receiver, a constant, a literal or a package-level name. A call, a conversion, an
operator, a composite literal, an index or an address is no simple getter. The
rule reads the declarations of the production Go of `apps/engine`, `cmd` and
`pkg`; function literals are not declarations, and generated files are not
judged. The files that `compilerInputs` of `tooling/shell-platform.json` pins are
left out, by that list itself: their bytes change only with a native
qualification.

The rules of a service folder (decision 4) block everywhere, without an
exception. `GO_CLIENT_FILE` and `GO_INTERNAL_EXPORT` still report: every offender
of the day they landed has its exact baseline row, and a new one blocks.

| Code                 | Rule                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GO_CLIENT_FILE`     | More than one client or peer operation in a production file, or an operation in a file with another name outside the constructor exception.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `GO_SERVICE_FILE`    | A service package without `service.go`, or whose `service.go` declares no `Service` or no `New` that returns `*Service`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `GO_USECASE_ORDER`   | In a use case file, a declaration before the operation that is not its input or result, a result before the input, or one of them after the operation. The first operation of the file is judged. One operation name on several receivers, each with exactly one `Command` or `Query` of the same written type, is one use case: the types stand at the top, then the operations with the inner one first and nothing else between them, then the private helpers (which one is inner is left to review). A second use case in the file, unless all are methods of `Service` (`GO_ROLE_FILE`), and the input or result of another receiver's use case declared in another file. |
| `GO_SERVICE_EXTRA`   | A use case in `service.go`, a stem unrelated to the operation, or a file without a use case, a matching private step of `Service` or the door of ADR-0004.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `GO_OPERATION_NAME`  | An operation of a service, of its handles or of a free function that takes a `Command` or `Query`, whose name lacks a verb followed by an entity in camel case.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `GO_INTERNAL_EXPORT` | An exported function, type, constant, variable or method of a service or capability without a user in another production package. What the standard itself demands is not judged: `Service` and `New` in `service.go`, `Capability` and `New` in `capability.go`, where `New` answers the pointer to that type, alone or with an error.                                                                                                                                                                                                                                                                                                                                         |

Production code has a production caller. The test
[`tests/tooling/unused`](../../tests/tooling/unused/unused_test.go) walks from
the engine's programs down their calls, as they are built for darwin and for
linux, and fails on a function that it does not reach. Its list of exceptions
carries a reason for each. It does not see an interface method that nobody calls:
the interface counts as its user.

The desktop has the same rule by names, in
[`tests/architecture/desktop-callers.test.ts`](../../tests/architecture/desktop-callers.test.ts).
It does not judge a name that is declared more than once or a class field that
holds no function, and any other mention in production text counts as a use.

Two more are notes (`NOTE` lines and `notes` in `--json`). They have no baseline
and never change the exit status:

- `GO_CAPABILITY_USERS`: a capability that fewer than two packages outside
  `boot` import. Its consumers reach it through ports that `boot` fills, so
  imports cannot count them, and a blocking rule would refuse correct wiring.
- `GO_SERVICE_SIZE`: a service package with more than 20 production files. The
  number asks for a look; it cannot decide ownership.

A finding's scope is its module (`computer`, `task`, `chat`, `release`) or its
top-level directory (`boot`, `cmd`, `gen`, `pkg`, `transport`). The
enforcement file holds:

- `migrated`: per rule, the scopes where it is blocking. A scope is added only
  when its count reaches zero. The list only grows: the architecture test pins
  a floor (`migratedFloor` in
  [`tests/architecture/go-architecture.test.ts`](../../tests/architecture/go-architecture.test.ts)),
  so removing a migrated scope fails the test.
- `baseline`: one exact row per report finding in an unmigrated scope, for
  every migration rule (`code`, `file`, `detail`, as ADR-0001's baseline had).
  A finding without its row fails `GO_REPORT_NEW`, even when the same change
  fixed another finding of that rule and scope; a row without its finding, or
  in a migrated scope, fails `GO_BASELINE_STALE`. `GO_BOOT_LOGIC` rows also
  carry an `amount`: the occurrences of that kind of logic in the file (`if`
  conditions, `for`, `switch`, `select`, `go`), the top-level types beyond one,
  or the lines beyond the budget. A higher amount fails as new, a lower one as
  stale until the row is lowered. Nothing is counted per scope, so no fix can
  pay for a new finding.
- `exceptions`: exact `code`/`file`/`detail` rows with `reason` and `removal`,
  effective only in a migrated scope. Blocking rules cannot be excepted.

At Wave 0 every scope is in report mode for every migration rule and the
baseline holds exactly the findings on `main`, so the gate stays green with no
production change.

`node tooling/check-go-architecture.mjs --write-baseline` is the only writer.
It never runs implicitly, and it only shrinks: it drops stale rows and lowers
amounts to the measured value, while new findings stay failing.
`--write-baseline --admit-new` also adds rows for the current new findings and
raises amounts; use it only for a reviewed reason (for example a move that
carries an existing finding to a new path), where the added rows are visible
in the diff.

### One field on a line

Give each struct field and each interface method its own line. Split names
that share a type, so `First, Second int` becomes `First int` and `Second int`
on separate lines. In a literal with two or more named fields, put each field
on its own line. A table row in a `_test.go` file may occupy one line of up to
120 characters. Empty structs and literals with one field may stay on one line.

Run `go run ./tests/tooling/field-lines` to list violations and
`go run ./tests/tooling/field-lines -write` to fix them.

### Names of imported packages

The owner's rule of 2 January 2027, shared with the sister project, applies
even to a single import (`GO_IMPORT_NAME`). Under `apps/engine/modules/<module>/`,
domain packages keep their plain name. Append the folder's role to the package
name once, so `turn` in `app/services` becomes `turnsvc` and `turnsvc` stays
`turnsvc`. Omit the alias when the package already has the required name.

The generated code of a module goes by the module's name: `gen/chat/v1` is
`chat`. A file that also imports a domain package of that name calls the
generated one `chatv1`.

| Folder                         | Role     |
| ------------------------------ | -------- |
| `domain`                       | none     |
| `app/services`                 | `svc`    |
| `app/capabilities`             | `cap`    |
| `app/ports`                    | `port`   |
| `inbound/rpc`                  | `rpc`    |
| `inbound/cli`                  | `cli`    |
| `inbound/jobs`                 | `job`    |
| `inbound/peers`, `infra/peers` | `peer`   |
| `infra/repos`                  | `repo`   |
| `infra/clients`                | `client` |

- When imports in one file share a name, prefix each package that has a role
  with its module, as in `chatrepoport` and `taskrepoport`.
- Of two domain packages, the one its module is named after stays plain.
  Prefix the other with its module. A package outside these layers, including
  a nested package, also takes its module prefix when it shares a name with
  a domain package or an import from outside the modules.
- If two collisions still produce the same name, the author splits the file.
- A variable never hides an imported package (`GO_IMPORT_HIDDEN`): rename the
  variable.

Both rules read every `.go` file of the repository outside `testdata/`, tests
too. They block in every scope and have no baseline rows; `--rule <code>` lists
the findings of one of them.
`go run ./tests/tooling/rename-imports . <list>` applies the list of
`GO_IMPORT_NAME`, and skips a file in which a new name is already taken.
`GO_IMPORT_HIDDEN` reads tokens, not types: it does not see a local constant,
type or type parameter, it takes the last element of the path for the name of a
package from outside the repository that has no alias, and it names a variable
whether or not the package is used where the variable lives.

### Migrating a module

1. Run `node tooling/check-go-architecture.mjs --scope <module>` for that
   module's report lines and the per-rule, per-scope count table (`--json` for
   the machine form).
2. Fix the findings in behaviour-preserving pull requests. Renames never change
   wire symbols, persisted keys, journal schemas or error code strings. Every
   such pull request runs `--write-baseline` to drop the fixed rows; each
   `GO_BASELINE_STALE` message names the row and the value to set.
3. In the pull request that brings a rule to zero for the module, add the
   module to that rule's `migrated` list and add the scope to
   `migratedFloor`. A remaining two-word name needs an exception row the owner
   has reviewed.
4. Run `npm run test:architecture` and `task test:core`.
5. After merging `main` into the branch, or before integrating parallel
   migration pull requests, rerun the checker on the merged tree and run
   `--write-baseline` there before pushing: two branches that each removed
   rows or lowered the same amount can merge cleanly and still leave rows
   that the merged tree no longer matches.

### TypeScript enforcement

[`tooling/check-architecture.mjs`](../../tooling/check-architecture.mjs) keeps
its blocking `ARCH_*` import rules and adds decision 7 through
the same enforcement switch as the Go checker
([`tooling/architecture-enforcement.mjs`](../../tooling/architecture-enforcement.mjs))
and its own file,
[`tooling/ts-architecture-enforcement.json`](../../tooling/ts-architecture-enforcement.json)
(`migrated`, exact `baseline` rows, `exceptions`; `--write-baseline` only
shrinks, `--admit-new` adds reviewed rows; `TS_REPORT_NEW`,
`TS_BASELINE_STALE` and `TS_EXCEPTION_STALE` block). A rule blocks in every
scope listed for it under `migrated` and reports against the baseline rows
elsewhere; `migratedFloor` in `tests/architecture/ts-architecture.test.ts` keeps
a scope from leaving that list. The checker scans `src/` and
`apps/desktop/`. A scope is the module under `src/modules`, otherwise the
second path segment (`apps`, `boot`, `pkg`, `ui` under `src/`; `desktop` for
`apps/desktop`).

| Code                     | Rule                                                                                                                                                                                                                                                                          |
| ------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `TS_LAYER_FOLDER`        | `src/modules/<m>` uses a Go module name and only `domain/<concept>`, `app/port`, `app/services/<feature>`, `app/capabilities/<role>`, `contracts/<feature>`, `infra/{peer,repos/<aggregate>,clients/<system>,<mechanism>}`; grouping folders hold no files.                   |
| `TS_FOLDER_WORD`         | Every source folder name is one lowercase word.                                                                                                                                                                                                                               |
| `TS_FILE_WORD`           | A file stem, without `.test` and `.d`, is one lowercase word. A `.tsx` file that exports components carries the name of one of them, as in `SetupProgress.tsx`, and so does its test. No file is called `port`, `ports`, `type` or `types`: it carries the name of its theme. |
| `TS_TEST_MISSING`        | A file with behavior (a function body or a module-level statement that is not a declaration) has `x.test.ts(x)` beside it; not in `boot`, declaration files or generated files.                                                                                               |
| `TS_TEST_ORPHAN`         | `x.test.ts` has a same-named source beside it.                                                                                                                                                                                                                                |
| `TS_BOOT_TEST`           | No test under `src/boot` or `apps/<host>/boot`.                                                                                                                                                                                                                               |
| `TS_BOOT_LOGIC`          | Composition holds no `if`, `?:`, `switch`, loop, `try` or class, and stays within 400 lines; one row per kind and file with an amount.                                                                                                                                        |
| `TS_APP_MODULE_INTERNAL` | Application code under `apps/desktop` and `src/apps` imports a module only through its `contract`/`contracts` layer.                                                                                                                                                          |
| `TS_RENDERER_IMPORT`     | Source outside the renderer tree (`apps/desktop/renderer`) imports nothing from it, type imports included.                                                                                                                                                                    |

The import rules classify `contracts` as the contract layer, keep co-located
tests out of the production import graph and refuse a production import of a
test file. Not mechanised: a word vocabulary for TypeScript names (a glued
compound passes `TS_FILE_WORD`), singular versus plural folder names outside
the module tree, the `apps/desktop/<area>` layout, placement of the existing
`tests/unit` suites (their subject mapping needs review), the boot file set
and the ban on new source-slicing tests. Behavior inside string literals
(page scripts) is invisible to `TS_TEST_MISSING`.

## Alternatives considered

- **Per-scope count ceilings instead of rows.** Rejected: one change could fix
  one finding and add another of the same rule and scope without any count
  moving. Generated exact rows cost a larger data file but keep every new
  finding visible.
- **Make every new rule blocking at once.** Impossible without one
  unreviewable rewrite of every module.
- **A dictionary or word splitter for names.** Rejected as in ADR-0001: an
  explicit admission list keeps every new word a deliberate review decision.
- **A shared `transport/desktop` holding every handler.** Rejected by decision
  5: handlers would need a published contract per call and grow one package
  past any reviewable size; the module owns its adapter.
- **Application `Request`/`Response` as in sc-platform.** Rejected, see
  decision 4.

## Consequences

- No production Go or TypeScript changes, renames or moves land with this
  record. Later waves rename and move per module and flip the switch.
- `tooling/go-architecture-baseline.json` is replaced by
  `tooling/go-architecture-enforcement.json` (source
  `bb8381d7682318524963506a3ae091a17d6560e0`).
- Run `node tooling/check-go-architecture.mjs` for blocking violations, report
  lines and the count table; `npm run test:architecture` and `task test:core`
  run the same checker and its fixtures.

### Limits of the mechanical checks

- All shape checks are lexical over a token stream with Go's semicolon
  insertion, not a Go parser or type checker; Go compilation still owns syntax
  and types.
- Declaration-only: a function type immediately followed by a composite literal
  on the same line (`map[string]func(){…}`) reads as a function literal, which
  errs towards requiring a test. The checker recognizes test declarations but cannot tell what they cover.
- Boot logic: closures, methods implementing ports and logic hidden in calls
  are review concerns; the check counts statements, conditions (the whole `if`
  header must be `err != nil`, optionally after that single call assignment),
  types and lines.
- Service folders: `GO_INTERNAL_EXPORT` judges a method by its name, so a
  selector of the same name in any other package, any interface method and the
  usual standard-library methods count as a use; exported struct fields are not
  judged. It errs towards silence.
- Operation shape: only exported methods on `Service` in `app/services` are
  checked. Whether an operation is a `Command` or a `Query` by effect, a
  non-nil result on success and DTO placement stay review concerns. The
  session list is empty until the owner names it.
- Shared code: the two-consumer test, identical shape and failure mapping, the
  no-business-type rule and singleton state are review concerns.
  The checker does not scan test imports,
  so test-only use of `pkg/fake` is not enforced, and boot-only kits are not
  modelled until the owner admits one.
- TypeScript (decision 7) is reported by the TypeScript gate within the limits
  listed under [TypeScript enforcement](#typescript-enforcement); backend
  policy in Electron (decision 8) is not mechanised.
- `cmd/` is outside the test-pairing rule; its development tool keeps untested
  logic until it moves into a kit.
