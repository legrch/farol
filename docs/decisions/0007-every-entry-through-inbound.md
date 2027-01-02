# ADR-0007: Every entry into a module goes through inbound

Status: Accepted. The owner chose it on 2026-12-28.
Date: 2026-12-28
Amends: [ADR-0002](0002-uniform-names-tests-composition.md) decision 5 and
[ADR-0003](0003-command-adapters.md) decision 2 (the places of the adapters).
Their rules on what an adapter may import stay.

## Question

A module had four folders for the ways into it, beside its `domain`, `app` and
`infra`. A reader could not see which folders let a call in and which reach out,
and the same neighbor was a "contract" on one side and a "peer" on the other.

## Decision

Everything that calls a module enters through `inbound`, and every kind of caller
has its own adapter:

```text
apps/engine/modules/<module>/
  domain/
  app/
  inbound/
    rpc/<service>    a method described in api/proto
    cli/<command>    a command of the program (ADR-0003)
    jobs/<topic>     what the engine does by itself on a schedule
    peers/<topic>    what a neighboring module may ask
  infra/             what the module itself asks: repos, clients, peers
```

1. **An adapter translates and decides nothing.** It turns the caller's words into
   a command or a query, calls the use case and turns the result back.
2. **A domain type stays in its module.** `inbound/peers` answers with types it
   owns, so a neighbor never depends on another module's domain.
3. **A neighbor has one door.** It imports only `inbound/peers`, and only from its
   own `infra/peers`. `inbound/peers` is asked, `infra/peers` asks.
4. **What is a call is a described RPC.** A method that the desktop or a connector
   calls is described in `api/proto` and served from `rpc`. A call that proto does
   not describe has no place in a module. The two packages that were left in
   `inbound/desktop`, the connector's session and the Task delegation, are in
   `inbound/rpc`, and that folder is gone.

| Before        | Now              |
| ------------- | ---------------- |
| `rpc/`        | `inbound/rpc/`   |
| `contracts/`  | `inbound/peers/` |
| `command/`    | `inbound/cli/`   |
| `desktop/`    | `inbound/rpc/`   |
| `infra/peer/` | `infra/peers/`   |

A kind of caller that does not exist yet gets its folder with its first adapter
and a change of the checker. A schedule has one, `inbound/jobs`: it imports its
own module's `app` and `domain`, the kernel's and the kits.

## Not taken over yet

In Papersure a use case's command, query and result name no type of an outbound
port. The owner took that over on 2026-12-28 with
[ADR-0004](0004-passive-ports-and-capabilities.md), and `GO_PORT_VALUE` refuses a
new one. What remains is listed in the checker's baseline.

## Rejected

- **Calls between modules through the generated client.** Papersure tried it. Each
  internal question got a message and a second path through the interceptors, and
  a remote protocol between packages of one binary paid for nothing. Calls here
  also hand over live handles, which a message cannot carry.
- **A neighbor calls a use case directly.** It removes adapter code, but nothing
  in the folders shows any more what a neighbor may ask, and domain types begin
  to travel between modules.

## Enforcement

[`tooling/check-go-architecture.mjs`](../../tooling/check-go-architecture.mjs)
admits only the new places. A file in an old one, `inbound/desktop` too, is
`GO_UNCLASSIFIED`. The import rules are the same as before, but for
`GO_DESKTOP_DEPENDENCY` of ADR-0002: it went with the desktop adapters, and
`GO_RPC_DEPENDENCY` holds the packages that were under it. `GO_INBOUND_CALL`
refuses an adapter that makes a request of the envelope kit: what one adapter
asks of another part of its module is a typed function, not a method called
with JSON.

Nothing of `domain` or `app` leaves through an adapter: what an exported function
or method of `inbound/rpc` or `inbound/cli` answers is its own type or the
generated contract's. `GO_INBOUND_VALUE` follows the results, with the exported
fields and methods of what they hold, and names the function in each row. A constructor may be given the services it calls. The
baseline lists what is not moved yet, most of it the composition of the
connector.

## Consequences

- The move changes no behavior, wire format, command or stored data.
- Older records and documents that cite a pinned commit keep the older names.
- The TypeScript under `src/modules` keeps its layers until it is deleted.
