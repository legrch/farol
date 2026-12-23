# Computer module reference

- [Durable access](access.md)
- [Admission](admission.md)
- [Change of the authority](authority.md)
- [Connector contract](connector.md)
- [Context](context.md)
- [Workspace discovery](discovery.md)
- [Execution leases](leases.md)
- [Folder commands](folder.md)
- [Operations log](../../operations-log.md)
- [Migration map](migration.md)
- [Workspace mutation](mutation.md)
- [Search](search.md)
- [Settings rules](settings.md)
- [Process infrastructure](infra/process.md)
- [Mutation repository](infra/repos/mutation.md)

The application names what a digest or a size means and its adapter encodes the
bytes: `desktop/connector` digests the connection check's scope and the
verification proof, `infra/filesystem` binds a read diagnostic and measures a
mutation request. The one exception is the audit entry limit of
`app/services/process`, measured there until the pinned process files are next
qualified.

`contracts/publication` is the one value per root through which a neighbor
checks the current publication: `WithCurrent` runs one inspection under the
root's fence and state gates, and `Identity` names the backend context and owner
the root was built for. It grants nothing. Task reads it through
[its peer](../task/contracts/currentsource.md). `desktop/connector.Holder` keeps
the workspace route that an admission installed, under the same state gate.

The unselected source-bound managed Git push transport (`infra/git`,
`domain/egress` and `app/port/egress`) never had a production composition and
was removed on 2026-11-13. Farol uses the Git installed on the Mac through the
ordinary scoped Shell; the transport source remains in Git history (PR #45).

The operations log has one owner per launch: `domain/audit` holds its admission,
retention and terminal rules, `infra/repos/audit` its files,
`app/services/audit` its use cases and `desktop/audit` its pipe methods and the
observation of process ends. The core's own writes are synchronized before they
are answered; recording never fails the operation it records. No log call waits
longer than ten seconds for its answer, and the core writes its own `hub.stop`:
the start at Desktop's closing flush, the end after its other owners closed.
