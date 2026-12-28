# Architecture decisions

Farol architecture decision records; each names its status. Each record states its scope,
the alternatives it rejected and how existing code migrates. A record governs
Farol only; it does not amend another project's decisions.

| Record                                              | Decision                                                                                                                                                                                                                     |
| --------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [ADR-0001](0001-application-operations.md)          | Application `Command`/`Query` → `Result`, one-word names, services versus capabilities, domain privacy and subject-mapped tests                                                                                              |
| [ADR-0002](0002-uniform-names-tests-composition.md) | One-word package and file names, test pairing, pure composition root, module-owned desktop adapters, shared `pkg` kernel and kits, failure classification, and the per-module enforcement switch; partly supersedes ADR-0001 |
| [ADR-0003](0003-command-adapters.md)                | Module-owned command adapters for the one-shot commands, the exact-match command table of `netgex/command`, the thin-shell rule and the per-command contract                                                                 |
| [ADR-0004](0004-passive-ports-and-capabilities.md)  | Passive ports by kind, capabilities behind ports, formats in adapters, one owner per error                                                                                                                                   |
| [ADR-0005](0005-assembly-container.md)              | An assembly container with one area per file, one root per role and explicit shutdown protocols; supersedes decision 3 of ADR-0002                                                                                           |
| [ADR-0006](0006-owner-stop-after-restart.md)        | Proposed: an owner who must stop a handed off task after an engine restart, with its route gone, does it in Codex; nothing more is stored unless that proves impossible                                                      |
| [ADR-0007](0007-every-entry-through-inbound.md)     | Every entry into a module goes through `inbound`, one adapter for each kind of caller; a neighbor asks `inbound/peers` from its own `infra/peers`                                                                            |

The records name the engine's files from the engine's root, `apps/engine`:
`boot/`, `cmd/farol` and `modules/` stand there, and `pkg/kernel` is
`apps/engine/kernel`.
Records before ADR-0007 keep the older names `rpc/`, `contracts/`, `command/`,
`desktop/` and `infra/peer/`; ADR-0007 has the table.
