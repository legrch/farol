# ADR-0004: Passive ports, capabilities and formats at the edge

Status: Accepted
Date: 2026-12-22
Accepted: 2026-12-24
Amended: 2026-12-28, the owner decided that a command, query or result carries no
port value (decision 1, `GO_PORT_VALUE`).
Amends: [ADR-0001](0001-application-operations.md) (capabilities) and
[ADR-0002](0002-uniform-names-tests-composition.md) (the admitted shape of
`app`). Goes with [ADR-0005](0005-assembly-container.md), which decides who
builds the implementations.

## Question

Which shape do application ports, shared application mechanisms, stored and wire
formats and error values take, so that a reader can tell from a path what a type
is and what may depend on it?

The owner asked for this shape on 2026-12-22, before the next features start.
Success is measured by the checker: every rule below blocks in every module,
with no unexplained exception, and no code, wire byte, stored byte or hash
changes.

## Facts

Measured on `e08982934` with `go/ast`, recursively, without `_test.go` files.

| Fact                                              | Count                                   |
| ------------------------------------------------- | --------------------------------------- |
| Production files in the four `app/port` trees     | 96                                      |
| Functions and methods declared there              | 55, of which 12 are empty union markers |
| Test files there                                  | 18                                      |
| `app` files with JSON tags                        | 13                                      |
| `errors.New` inside function bodies               | about 130                               |
| Application services that import another service  | 0                                       |
| Contract packages that hold a concrete `*Service` | most of 17                              |

- One flat `app/port` mixes storage, neighbors, outside clients and mechanisms
  of the module itself.
- `modules/chat/app/services/start` holds `*consent.Model`, and
  `services/preservation` imports `capabilities/archive`. A scenario therefore
  depends on an implementation.
- Release steers control flow by comparing `err.Error()` with literals in three
  services: `protocol`, `execution` and `recovery`. Changing a message would
  change behavior.
- `modules/computer/infra/clients/process` is pinned by content in
  `tooling/shell-platform.json`. Its files import `app/port`, `app/ports/client`
  and `app/ports/capability`, and no service. Changing them needs a new native
  qualification.

## Options

**A. Keep the flat port package and add rules only.** Cheapest. Behavior leaves
the ports, but a path still does not say whether a type is storage, a neighbor
or a mechanism, and scenarios keep importing capabilities.

**B. Split the ports by kind, keep them passive, and put capabilities behind
ports.** Recommended. Every move is a rename or a relocation that the compiler
checks. Cost: wide import churn, one module at a time.

**C. Declare each interface in the service that uses it, without a port
package.** Idiomatic Go and the narrowest interfaces. Rejected: adapters would
import services to name the values they exchange, which is the dependency that
the last wave removed.

A and B can be reverted per module. Delay costs more after new features add
ports to the flat package.

## Decision

### 1. Ports

`modules/<module>/app/ports/` replaces `app/port`. It is a grouping directory
without Go files and admits four packages. A module creates only those it needs.

| Package      | Holds what the application asks of                                                              |
| ------------ | ----------------------------------------------------------------------------------------------- |
| `repo`       | the module's own durable data: aggregates (journals, ledgers, claims), results, spools, scratch |
| `peer`       | a neighbor module, through its published contract                                               |
| `client`     | anything outside the module that is not a neighbor: provider, browser, process, clock, host     |
| `capability` | a mechanism of this module's own application layer                                              |

A port package holds interfaces and the parameter and answer types of those
interfaces that only the application and its adapter exchange, with their
constants and sentinel errors (`errors.New` with a literal). It declares no
function, method, function literal or test.

What a command, query or result carries is a domain type. A live object (a lock,
a slot, a custody, a callback) is given to the constructor or obtained inside,
never handed in or out through a command or result.

Where the object belongs to one call (a slot, the recheck of a caller), a package
function `For(service, object)` binds it for that call. The baseline lists what is
not moved yet. One of its groups stays on purpose: the current turn, its send
authorization and the live conversation of a chat
(`chat/app/capabilities/lifecycle` and `chat/app/capabilities/turn`). The object is
the proof that the caller still holds this very turn. A lookup by its number
could reach the turn that replaced it.

A port may name a type of a lower kind, in this order only: `repo`, then `peer`
and `client`, then `capability`. The opposite direction, and any
import between `peer` and `client`, is refused: opening an installation returns
its journal, but a journal never knows who opened it.

A value shared where that order does not allow an import, a sealed union, and any
type with behavior, including an error type with an `Error` method, belongs to
`domain`. A helper that only one service calls belongs to that service.

An interface holds the methods its consumer calls. It is split by consumer only
when the consumers need different rights or methods.

A method of a repository takes, after the context, at most one value: an id, a
filter, an entity or a struct `{Method}Params` that stands under its interface.
Two values of one type can change places and the compiler says nothing; a struct
names each of them. A function that the method calls back does not count
(`GO_REPO_VALUE`).

The adapters mirror these kinds: a module's `infra` holds only `clients/<name>`,
`peers/<name>` and `repos/<name>` (`GO_INFRA_SHAPE`, ADR-0002). What is state in
memory without IO is a capability and lies in `app/capabilities`.

### 2. Capabilities

- `capability.go` holds the public `Capability` and `New`; each public method has
  its own file, as an operation of an application service does (`GO_ROLE_FILE`,
  owner request of 2026-12-27).
- `app/capabilities/<name>` holds behavior that at least two scenarios share. A
  scenario is an application service or an inbound adapter of the same module.
  Behavior with one user belongs to that user.
- A service names the interface in `ports/capability`, never the implementation.
  Infrastructure does not import capabilities.
- A capability does not call a service. It may use ports and domain.
- A value that carries authority keeps its meaning when it crosses the port. An
  account grant still binds the selection, its scope, the consent revision and
  the right to ask again before Send. It is never reduced to a flag or a copied
  approval.
- The final check keeps its place. For consent it runs inside the live Chat
  callback, under the account guard and then the Chat guard, on the original
  observation and the current clock, so time spent waiting for the Chat gate
  counts against freshness. A captured consent belongs to one conversation and
  is never a memoized component.

Services that today serve only as an injected mechanism for other services move
to `capabilities` under this rule. Whether each one qualifies is decided in its
packet, from its real users.

### 3. Formats

`app` imports no `encoding/json` and carries no `json` tags. The adapter that
stores, sends or hashes bytes owns the codec. Inbound adapters decode before
they call a service.

Where the application needs an encoded size, it asks a port. A SHA-256 it takes
from the pure `kernel/domain/digest`, over bytes that a port gave it. Before a stored, sent or hashed format moves, a golden test of its exact bytes lands on
unchanged code, in a separate commit. Canonical encoders in `domain` are
reported, not blocked, by this record.

### 4. Errors

- An error value or code has one owner: the package that decides it. Errors are
  declared at package level, not created inside a function, and never aliased.
- Control flow uses `errors.Is`, `errors.As` or a typed code. Comparing
  `err.Error()` is refused.
- The errors of `inbound/peers` are plain values: `errors.New`, or constants of a
  string type that implements `error`. The neighbor compares them with
  `errors.Is`. A struct is admitted only when callers read more than its code.
- Codes and texts that reach a caller, a log or the wire stay the same.
- `pkg/kernel/domain/failure` stays the shared classification. No `errs` package
  is introduced: it would only move domain codes that already have an owner.

### 5. Contracts

A contract takes private interfaces in `New` instead of a concrete service. Its
exported signatures, including nested fields, use its own types and kernel
domain values. It maps explicitly and copies slices and maps in both directions,
so a caller cannot change what the owner holds.

### 6. Kernel

The three shapes of ADR-0002 decision 6 stay, at the same path. A shared type or
port still needs two real consumers with identical semantics.

### 7. Pinned process files

The pinned files import no service, and no pin is updated without the
qualification run. Until 31 December 2026 three types stayed in
`modules/computer/app/port` for them. `AccessSnapshot` is now
`domain/authority.Snapshot`, `Root` is `app/ports/client.Root`, and `Clock` is the
kernel's. No module has an `app/port`.

## What can go wrong

| Failure                                                      | Result without protection                         | Protection                                                                   |
| ------------------------------------------------------------ | ------------------------------------------------- | ---------------------------------------------------------------------------- |
| A codec move changes key order, escaping or an omitted field | Old records or hashes stop matching               | Golden bytes on unchanged code; decode of records written before the move    |
| An error becomes a new value with the same text              | `errors.Is` stops matching, retry changes         | Tests of each classification; the outcome inventory of the desktop           |
| Replacing a text comparison misses a text                    | A helper refusal is classified as unknown         | A table test over every text, written before the change                      |
| A capability port drops a field of a grant                   | Send with authority that was not checked          | Tests for withdrawn consent, replaced selection, missing and repeated checks |
| The final consent check moves out of the Chat gate           | Send on an observation that expired while waiting | A test where the wait for the gate uses up the freshness                     |
| A contract copy is shallow                                   | A caller mutates the owner's state                | Tests that change the input after the call and the output after the return   |
| A pinned file changes                                        | Native qualification no longer applies            | The pin check fails the gate                                                 |
| Modules follow different shapes during the move              | A reader finds two conventions                    | The checker blocks a module's rule as soon as that module is clean           |

No step migrates stored data, so an upgrade or a restore of an older profile
reads the same bytes as before.

## True at merge time

This record changes no code. Each later pull request holds alone: it moves one
module or one capability, the old path is deleted in the same change, no alias
or forwarding package remains, and its rules start to block there.

## Order

1. Checker rules in report mode, with a failing fixture for each.
2. In parallel: golden bytes per module, and the text comparisons in Release.
3. Behavior and shared values leave the ports: Release and Task, then Chat and
   Computer.
4. The split by kind, one module at a time. Chat consent is the pilot for
   `ports/capability`.
5. Formats, errors and contracts, module by module.
   A stored tag of Chat lives in `domain/journal/retirement.go`, where no rule
   reports it.

Two packets never touch the same module. One integrator owns `boot`, the checker
and its baseline.

### Checker codes

Each code reports everywhere and blocks in a module once that module is clean.

| Code                   | Reports                                                                                                                       |
| ---------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `GO_PORT_SHAPE`        | A function, method, function literal, test file, or a package variable other than `errors.New("text")` in a port package.     |
| `GO_PORT_IMPORT`       | A port package imports a kind that is not below its own, or another module\'s port.                                           |
| `GO_CAPABILITY_IMPORT` | A service or infrastructure imports a capability.                                                                             |
| `GO_APP_FORMAT`        | The application layer imports `encoding/json` or declares a `json` struct tag.                                                |
| `GO_ERROR_TEXT`        | A comparison or a switch on the text of an error.                                                                             |
| `GO_ERROR_INLINE`      | `errors.New` inside a function.                                                                                               |
| `GO_CONTRACT_SERVICE`  | A contract holds a concrete service or capability, or publishes an app, domain or infra type of its module.                   |
| `GO_PORT_VALUE`        | A `Command`, `Query` or `Result` of an application service reaches a type of a port or a function through its exported parts. |
| `GO_REPO_VALUE`        | A method of a repository port takes more than one value after the context. A function it calls back does not count.           |

The rules read tokens, not types. `GO_ERROR_TEXT` does not see a parenthesized or
concatenated text, or a text stored by an earlier statement. A name that hides
the stored text or the `errors` package, and a tag-shaped string inside the type
of a field, can be reported although the code is correct. Rename the variable then.

`GO_PORT_VALUE` follows a root through fields, embedded types, signatures and the
types of its own package, not into another package. It reads every exported
type but an interface that is called `Command`, `Query` or `Result`, or ends in one; `app/port` of Computer counts as a port.

`GO_CONTRACT_SERVICE` counts a struct as a service or capability when an exported
function of its package builds it, when it is called a `Service`, or when it has
exported methods and nothing hands it out. An exported variable or constant
without a declared type is judged by the first name of its initializer, so a
value that passes through an unexported one is not seen.
