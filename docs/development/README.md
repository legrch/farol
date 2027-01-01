# Development and contributing

This is the engineering entrypoint. Ordinary users should start with [installation status](../start/installation.md) and [the connection guide](../start/first-connection.md).

- [Source setup](setup.md) — pinned toolchains, declared Go inputs and ordinary Farol Dev.
- [Output retention](output-retention.md) — who removes which disk output, budgets and `task disk:status`.
- [Contributing](contributing.md) — scope, checkpoints and review.
- [Pull request checks, tagged releases and the unstable build](ci.md) — CI status checks, native coverage, the tagged release flow, and the dry unstable build.
- [Standalone build](../standalone-build.md) — compiler and dependency verification.
- [Guest VM smoke](vm-smoke.md) — exact packaged builds, hidden/visible runs and private evidence.
- [VM testing](vm-testing.md) — the `task test` aggregate, qa:* separation, lease and reconcile contracts, rename runbook.
- [Testing policy](../testing.md) — source scopes, native evidence and packaged checks.
- [Computer MCP golden transcripts](mcp-golden.md) — the recorded behaviour of the MCP server and how to hold another server to it.
- [Runtime dependency verification](runtime-dependencies.md) — selected Go owners, remaining interpreter paths and regression checks.
- [Package publication preparation](../release-publication.md) — accepted bytes and offline release assets.
- [Sparkle appcast](appcast.md) — make and check the signed update feed offline.
- [Documentation layout](documentation.md) and [checks](../tools/README.md) — canonical homes, placement exceptions, links, commands and formatting.
- [Architecture and contracts](../reference/README.md) — source ownership and implementation references.
- [Architecture decisions](../decisions/README.md) — accepted records such as application operation shapes and naming.

Follow [AGENTS.md](../../AGENTS.md). A checkpoint preserves verified work; integration, package creation, installation, live use and release each require their applicable gates. Developer promotion is not a supported public first-install mechanism.

[Documentation](../README.md)

- [Cloud source integration](cloud-source-integration.md): portable checks, deferred native evidence and autonomous source merge.
