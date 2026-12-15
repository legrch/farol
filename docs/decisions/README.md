# Architecture decisions

Accepted Farol architecture decision records. Each record states its scope,
the alternatives it rejected and how existing code migrates. A record governs
Farol only; it does not amend another project's decisions.

| Record                                              | Decision                                                                                                                                                                                                                           |
| --------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [ADR-0001](0001-application-operations.md)          | Application `Command`/`Query` → `Result`, one-word names, services versus capabilities, domain privacy and subject-mapped tests                                                                                                    |
| [ADR-0002](0002-uniform-names-tests-composition.md) | One-word package and file names, test pairing, pure composition root, module-owned desktop adapters, shared `pkg` kernel and kits, failure classification, and the per-module enforcement switch; partly supersedes ADR-0001       |
| [ADR-0003](0003-command-adapters.md)                | Module-owned command adapters for the one-shot commands, the exact-match `transport/cli` command table, the thin-shell rule and the per-command contract; replaces ADR-0002's `transport/cli` import sentence for command adapters |
