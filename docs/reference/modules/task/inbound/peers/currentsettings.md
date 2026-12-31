# Current Task settings comparison

The Go settings writer asks Task, in process, whether a change moves what Task
was authorized for: `apps/engine/modules/computer/infra/peers/settings` over Task's
`inbound/peers/settings` and `app/services/settings`. There is no wire method. This
capability does not open a provider, activate Task lifecycle or register Task
tools.

The writer derives the complete relevant facts from the saved document
(`TaskFacts` in `apps/engine/modules/computer/domain/settings`). Task selects matching
workspaces, preserves negative evidence, orders set-like fields and compares the
resulting values. Device/inode identities and generation/revision correlations
stay decimal strings. No clock, settings store or native authority is owned by
this service. `boot` only composes the services.

Task policy identity comes through a consumer-owned port, which
`app/services/policy.Identities` implements beside the policy service. It answers
the full configured-policy identity, including supported and unsupported harnesses. Missing and invalid policy retain
their distinct existing classes; selecting only a successful Codex model would miss changes elsewhere.

Facts contain parsed/invalid status, full saved route and Codex host provenance,
Computer identity/generation/workspace evidence, and Computer setup verification,
reachability and outcome-unknown state. UI labels and unrelated settings do not
change the comparison. Duplicate/ambiguous JSON, unknown DTO fields, malformed
Unicode and invalid typed facts refuse; an error never becomes equality. Each
raw fact document is bounded to 1 MiB, depth 128 and 65,536 nodes.

The writer asks only when the Computer approval itself does not move, and
withdraws the served authority before the write when Task answers a change. When
Task cannot answer, the change is refused: nothing is withdrawn or written.

Portable evidence is in Go: the comparison over every projected change and the
negative and unavailable policy cases (`app/services/settings`), the facts of a
saved document and the order of the writer's serving calls. It does not establish
packaged/installed Task setup, native authority or provider acceptance. Saved
source eligibility is selected separately through the
[current-source contract](currentsource.md) in the existing Computer
publication. Catalogue selection and legacy drain still need separate cutovers.
