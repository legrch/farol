# ADR-0005: Assembly container

Status: Accepted
Date: 2026-12-22
Accepted: 2026-12-24
Supersedes: decision 3 of
[ADR-0002](0002-uniform-names-tests-composition.md) (composition root).
Goes with [ADR-0004](0004-passive-ports-and-capabilities.md).

## Question

How does the composition root build each role so that a reader finds where a
component is made, each component is made once, a command opens only what it
uses, and shutdown keeps its present guarantees?

The owner asked for a container on 2026-12-22. Success is measured by: one place
of construction per component, a role test that names what each command opens,
the same start and stop order as before, and no test file in `boot`.

## Facts

Read on `e08982934`.

- `boot` has five files and 1,443 lines. One struct, `NativeRuntime`, holds
  every owner of `serve`, and `compose*` methods fill it in order.
- `commandTable` constructs the graph of every command on each start. The chat
  recovery graph is built seven times and the inspection graph three times. They
  open nothing until called.
- Start is not only wiring. It verifies the launch, qualifies the profile, opens
  stores and journals, claims a fresh session, checks the roots again and starts
  the connector.
- `boot` also holds behavior: `ComputerIngress` renews approval and keeps the
  publication claim, and `TaskProfile` opens and closes a child journal. (That
  type is gone: the lifetime of a profile is a capability of Task.)
- Shutdown has two protocols, and neither is the reverse of the start order.
- 146 test files and `testdata` live in `boot`; most reach unexported fields.

## Options

**A. Keep the five files.** No churn. The runtime struct keeps growing with each
feature, and the tests stay tied to its fields.

**B. A container whose graph closes resources in reverse order of opening.** The
usual form, with little code. Rejected for `serve`: the reverse order would close
stores before work that still writes to them is joined, and it has no place for
errors, for a stop that is separate from its join, or for retirement.

**C. A container with memoized getters and explicit shutdown protocols.**
Recommended. Construction gets the clear form of B, and shutdown stays written
out where it can be read and tested.

C can be reverted per area until the last packet, which deletes the old struct.

## Decision

### 1. Files and names

```text
cmd/farol/main.go            process arguments, streams and exit code
boot/app.go                  build identity and the application: New, Run
boot/commands.go             command table and the decoding of the Shell launch
boot/server.go               the pipe server of serve
boot/container/container.go  what every module shares, and required parts
boot/container/chat.go       Chat's owners and constructors
boot/container/computer.go   Computer's owners and constructors
boot/container/<module>ingress.go  the calls that one serve of Chat or Computer opens
boot/container/task.go       Task's owners and constructors
boot/container/<subject>.go  authority, connector, connectorcalls, conversation, operations, profile, settings, workspace
boot/container/shared.go     shared components and bindings
boot/container/serve.go      the serve root: start order
boot/container/close.go      names the owners; Chat's drain capability owns the order
boot/container/commands.go   the one-shot roots
pkg/assembly/                Once, Lazy, Require and Complete
```

`main` builds the application with `boot.New` and runs it. It adds no signal
handling, logger or configuration. An application that cannot be built writes the
cause to the diagnostics and ends with exit code 1 (amended 2026-12-31: before, the
usage line hid the cause). The application owns nothing, so it has no Close; each
command closes what it opens.

The composed serve is one struct, `container`. It holds what every module shares
and one struct of owners for each module, reached by `chat`, `computer` and
`task`. They cannot fail. A subject file may hold the wiring type of its subject.

`boot.BuildID` keeps its name, because the build and other packages refer to it.
(Amended 2026-12-31: `boot.NewNativeRuntime` was deleted, no program reached it.) The limits of ADR-0002 stay for both packages: no
`switch`, `for`, `select` or `go`, `if` only for `err != nil`, at most 400 lines
per file, no `testdata` and, outside `boot/container` (section 7), no tests. A file in `boot/container` may declare more
than one unexported struct.

`pkg/assembly` is exempt from the rule of two consumers: only a composition root
may import it.

The container passes the `Deps` of an owner through `complete`, which is
`assembly.Complete`: an interface, function, pointer, map or slice left nil stops
the start with the path of the owner and the names of what is missing. Services
and capabilities do not check again what they were given; they check values. A
part that a launch does without is a value beside the real one that answers for
its absence, so every owner is wrapped.

### 2. Areas and getters

An area is an unexported struct with one typed getter per component. `Once` keeps
a component that cannot fail; `Lazy` keeps a component or its first failure. A
component that needs itself while it is built is a programming error and is
reported with its type.

- A getter wires values. It never opens a resource, starts work, verifies state
  or makes a decision.
- Getters run during start, on one goroutine. No getter, area or container is
  stored in a component or called by a request, a callback or cleanup.
- A component that is meant to be made on each use, such as the reader of a
  child journal, stays a factory and is passed as one.
- There is no lookup by name or reflection, and no package-level instance.

### 3. Roles

Each command has a root that asks only for what it uses, and builds it when the
command runs. The command table holds names and roots, not built graphs. `serve`
is one more role.

### 4. The start of `serve`

The root runs three kinds of step, in the present order: open, wire, start. A
step that opens a resource records its owner immediately, before the next step
that can fail. The handoff store, for example, belongs to the runtime before it
is opened.

Late connections between Chat, Computer and Task stay explicit assignments in
the root and are not hidden in getters. Each is assigned at the step where both
sides exist: the Stop and connection check owners and the Chat join after the
connector, the Settings mutations and the Shell processes at the end of the
Settings step, and the Codex read in its own step.

### 5. Shutdown

The order of both is owned by Chat's capability `app/capabilities/drain`. The
container names the owners of the run to it and orders nothing (amended
2026-12-31). The two are different on purpose.

|                 | Close                                     | Retirement freeze                                             |
| --------------- | ----------------------------------------- | ------------------------------------------------------------- |
| New work        | refused before the first step             | refused step by step                                          |
| A failed step   | the later steps still run                 | ends the sequence                                             |
| Result          | all failures, in step order               | the Chat retirement, only when every later step succeeded too |
| Another caller  | waits for the one run and gets its result | is refused: the attempt is claimed once                       |
| Synchronization | its own, in the lifetime                  | its own, in the retirement owner                              |

The two never share an attempt gate, so Close does not wait for a retirement as
such: it finishes while a freeze is blocked in settings delivery, and releasing
that freeze afterwards publishes nothing and starts no second attempt. Close
still waits for an operation in flight on a resource it releases. While Chat
retirement replaces the journal, Close cannot release that journal; it waits for
the replacement to end.

The freeze runs: Task reads, Computer ingress, history, settings delivery, drain
of processes, mutations, admission to Chat, retirement of Chat, browser polling,
settings polling.

A retirement has five separate facts, and none stands for another:

| Fact               | What it means                                         | When a later step fails                                                                           |
| ------------------ | ----------------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| Journal retired    | the retirement is durable in the Chat journal         | it stays; the journal is not reopened                                                             |
| Freeze succeeded   | every step passed, settings polling included          | no handoff is published; another prepare and any acknowledgement are refused; recovery takes over |
| Handoff published  | the handoff record is stored                          | a lost reply is unknown: the attempt is fenced and never repeated                                 |
| Acknowledged       | the exact published handoff was confirmed             | refused for a handoff that was not known to be published                                          |
| Successor admitted | the next generation consumed the acknowledged handoff | decided by the handoff owner, not by this root                                                    |

A fresh session claims its close once. It verifies its claim before the drain
and again after it, runs the same drain, and reports `unconfirmed` when either
check or the drain fails. It publishes no handoff.

Cleanup reads only recorded owners. It never calls a getter, because that could
build what start did not reach. An operation with an unknown outcome is not
repeated.

### 6. Behavior leaves boot

`ComputerIngress` and `TaskProfile` are not moved whole: each holds types of
the other module, which ADR-0002 forbids in a module. They are divided first.
(`TaskProfile` is since gone: the lifetime of a profile is the Task capability
`app/capabilities/lifetime`.)

- **Computer** owns the publication, its renewal, its gates and the live check
  of read authority, behind a published contract.
- **Task** owns the opening of the profile, the lifetime of its journal and the
  selection. It reaches Computer through its own `infra/peer`.
- **The root** constructs both and binds them. The qualified opener of the
  journal is passed as a factory for each use.

The check that a publication belongs to the same backend and owner stays, and so
does the live callback. A stored "published" flag never replaces them. Tests
cover a crossed owner, a replaced publication and a withdrawal during a read.

### 7. Tests

Nothing below `boot` holds a test. The container only configures and assembles:
what a test there would assert is a rule of a module, or wiring that shows from
outside, over the public commands and pipes. The owner decided so on
2026-12-31 and withdrew an exception for the container's own protocols made
earlier that day.

- Tests that use only the exported surface, or nothing of `boot`, move to
  `tests/integration/<area>` first.
- A test of behavior that belongs to a module moves to that module with it.
- A test of a whole role builds the role through its public constructor. That
  constructor may accept replacements for outside boundaries: clock, native
  process starter, provider and browser transport. It accepts no lock, claim,
  authority, store or half-built runtime.
- No field or method is exported for a test. A test that cannot move under these
  rules is listed, and the owner decides about it.

The tests of a lost publication, of a close during a blocked freeze and of a
claim lost during the drain are assigned a new place before the runtime fixture
they use is removed.

Every moved test keeps its name, its platform tags and its cases. The count of
executed tests per platform is compared before and after.

### 8. Checks

The checker refuses:

- `pkg/assembly` imported by anything but `boot`, and `boot/container` imported
  by `cmd`;
- `boot/launcher` importing anything but the release launcher, its supervisor and
  clients, `pkg/assembly`, the clock and the command table
  ([ADR-0002](0002-uniform-names-tests-composition.md), decision 3);
- in `boot`, a `Deps` literal that is not the argument of `complete`
  (`GO_UNCHECKED_PARTS`);
- in `boot/container`, a type that is not an unexported struct, except the five
  wiring structs that integration tests build, each in its own file;
- in `boot/container`, a struct that declares a field of an area or of
  `pkg/assembly` without being an area, which its name `...Area` says, and a
  method of `container` other than `start` that names an area;
- the statement, condition and line limits of ADR-0002.

A getter is a method of an unexported struct, so only the container can call it.
No rule sees an opened resource without a recorded owner, or a component made
twice. The start traces of `tests/integration/startup` protect against the first:
they fail a start at its steps and compare the released owners with the opened
ones. The second is left to `Once` and to review. Traces are tests, not checker
rules.

## What can go wrong

| Failure                                        | Result without protection                                                      | Protection                                                                                                                                                                              |
| ---------------------------------------------- | ------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Start fails after any opening step             | A claim or descriptor leaks                                                    | A test fails each step and compares the closed owners with the opened                                                                                                                   |
| Cleanup calls a getter                         | A new resource opens while closing                                             | Cleanup reads recorded owners; the runtime keeps no area, and the checker refuses one there                                                                                             |
| The order of start changes                     | A lock order reverses, or a check runs late                                    | A trace of the old start, recorded before the move and compared after                                                                                                                   |
| A Close step fails                             | Later owners stay open                                                         | Every step runs once; a test fails each position                                                                                                                                        |
| A retirement step fails, even the last         | A handoff claims a clean stop                                                  | A test fails each position and checks three things apart: the durable journal, the answer to the caller, the admission of a successor                                                   |
| The reply of a handoff publication is lost     | The publication is repeated                                                    | One publication, a fence, and refusal of a second prepare and of the acknowledgement                                                                                                    |
| Close meets a retirement in progress           | Close waits for a stalled attempt, or releases a journal that is being written | Separate attempt gates, shared resource locks. The blocked-freeze test keeps its cases; a new one blocks the journal replacement and checks the journal, the retirement and the handoff |
| A fresh session loses its claim while draining | A false clean close                                                            | The check after the drain, with its test                                                                                                                                                |
| Behavior moves whole into one module           | A forbidden import, or authority kept as a flag                                | The division in decision 6                                                                                                                                                              |
| Two callers close at once                      | A double release                                                               | One run; the second caller waits and gets the same result                                                                                                                               |
| Two sessions or profiles share a component     | State or authority crosses                                                     | A container per run, no package-level instance; a test with two roles                                                                                                                   |
| A one-shot command builds `serve` parts        | It opens a claim it must not hold                                              | A test of what each command opens                                                                                                                                                       |

Stored data does not change, so an upgrade or a restore needs no migration.

## True at merge time

This record changes no code. Each later packet moves one area with its getters,
removes the old construction in the same change and keeps the five old files
working for the areas that have not moved. The checker admits
`boot/container` in the first packet. The old struct is deleted only when
`serve` builds through the container and the traces match.

## Order

1. The start and stop traces, and the tests that can already move.
2. `pkg/assembly`, the checker rules, and the Release and recovery roles.
3. Computer behavior and Task behavior out of `boot`.
4. Storage, Chat, Computer, settings and Task areas, one after another: they
   share the start sequence.
5. The serve root, then removal of the old struct and the last boot tests
   (the tests are gone since 2026-12-31, section 7).

Native retirement and recovery lanes run on an exact committed build before the
last step is accepted.
