# Computer authority state owner

The new opt-in root-scoped file/compiler implementation and its remaining approval/generation/native integration are described in [Root-scoped access and approvals](../../../../docs/sandbox-approvals.md). Existing constructors retain their legacy defaults; no caller or running profile is silently upgraded by adding the new constructors.

This slice provides the Go owner for one coherent current participant/approval
view. It implements the accepted `port.AccessRepository.WithSnapshot` without
changing workspace read/list, their published contracts, or the Desktop wire.
It is source and disposable-native implementation evidence, not an activated
production route.

## Ownership and lifetime

`infra/repos/access.Store` is created by trusted profile composition, once per
backend lifetime. Its private directory must already exist, be canonical,
owner-owned, and mode 0700. `Binding` supplies the exact profile, owner and
Computer identities from trusted host state. None comes from a workspace body.

`Create` is an explicit new-state operation: it writes an empty current view and
never replaces an existing file. It does not fabricate approval or participants.
`Open` restores an existing protected view; missing, unsafe or corrupt state is
unavailable. Do not turn an `Open` failure into a `Create` fallback. A possibly
published creation is observed through `Open`, not repeated.

The owner holds an exclusive native `flock` on its private lock file until
`Close`. A second owner, including another process, cannot acquire this state.
The root assembler drains admitted work, then calls `Close` once. The current
store has no background worker or provider/process execution. This lock protects
this exact private state; it is not a general profile process mutex.

Every approval update, admission, delegation and revocation uses this same owner
and its mutex. `WithSnapshot` verifies durable bytes, obtains independent values,
and calls its synchronous callback exactly once while that mutex remains held.
The callback must perform no repository mutation or reentrant call. Only the
`MutationRequest.WithPublication` callback may run one absent workspace-parent
mkdir or final native file publication/verification/guarded undo under these locks. Preparation, staging and
operation-journal IO remain outside.
Workspace admission and final response construction already use this callback.
Native reads and publication preparation remain outside it. An update completed
before final disclosure
wins; a later update does not retract bytes already admitted by the callback.

`access.New()` remains the explicitly disposable K1 in-memory fixture. It is not
an activation fallback for `Create`/`Open`.

## Trusted ingress

The Go methods below are privileged composition methods, not wire methods:

| Method                                            | Current-state behavior                                                                                                                                                             |
| ------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Status(ctx)`                                     | Observe revision, approval generation and presence.                                                                                                                                |
| `UpdateApproval(ctx, revision, approval)`         | Commit current owner consent under the exact binding. An older generation is refused. Same-generation updates may change expiry only.                                              |
| `Admit(ctx, revision, admission, participant)`    | Derive from the current stored approval through existing domain rules. An existing identical participant is observed without a write; rebinding its identity or policy is refused. |
| `Delegate(ctx, revision, parentID, delegation)`   | Narrow the active parent's existing grant through the same domain rules.                                                                                                           |
| `RevokeApproval(ctx, revision)`                   | Remove approval and retain its last generation. Cached approval at that generation cannot restore it.                                                                              |
| `RevokeParticipant(ctx, revision, participantID)` | Revoke that lineage and retain its identities across restart.                                                                                                                      |

Revisions are optimistic concurrency checks inside native serialization. A stale
revision cannot overwrite a newer revocation. They are not stable operation IDs
or a second journal/claim engine. Tombstones prevent stale admission or startup
restore from silently resurrecting consent. Reapproval requires a later owner
approval generation; it is an explicit owner update, not renewal.

The existing `authority.Derive`, `Create`, `Delegate`, `Narrow` and authorization
rules remain the policy mechanism. Raw participants cannot be put into this
store. Restore validates binding, structural limits, counters, roles, scopes,
lineage and inherited exclusions. Store-generated input/output values do not
alias its current state.

The trusted approval producer must supply current owner-approved, physically
bound workspace identities. The trusted task/participant owner supplies the
admission identity and narrowing. The store validates their relationship; it
does not manufacture UI consent, import a request-supplied launch document, or
claim that UID checks alone prove which peer sent a command.

## Native persistence and uncertainty

`computer-access.json` and `computer-access.lock` live only in the directory
supplied by trusted composition. These are new Go current-state files; existing
TS owner settings, launch files and mutation journals are neither read nor
replaced by this adapter. The current-view format is a versioned canonical JSON
document. Counters are decimal strings; expiry preserves the existing positive
safe Unix-millisecond representation. Domain and public wire DTOs are unchanged.

Writes are bounded to 1 MiB and 256 retained participant identities, the
bounds of the 0.5.24 reader, so the retained predecessor opens every snapshot
this build writes from one within them. After a rollback from a later release,
a snapshot already above 256 may still be rewritten without growing, so
revocation and approval renewal are never blocked; admission is refused while
it is above. Reads have no participant count limit, only a 16 MiB
corruption guard, so a later release's larger snapshot opens here. The write
bound is lifted in the release after next, once the rollback predecessor reads
larger snapshots. Revoked participants are kept until retention drops them
(next paragraph). Connector reconnects within
one backend lifetime and connector generation resume one participant, so the
bound counts generations, backend lifetimes and other admissions, not
reconnects. Workspace,
exclusion and exact-path bounds retain the existing admission limits. Saturation
fails closed before publication; identities or exclusions are never dropped.
The internal encoding has exactly one form: unknown, duplicate, missing,
differently cased keys, invalid enums/counters and trailing data are refused.

`Retain` bounds that history. At every fresh start (with or without Settings
mutations), before the lifetime's first publish or admission, it drops every
whole participant subtree in which every member is revoked and every grant
expired more than 7 days ago, and only while the snapshot holds more than 128
participants. A participant that expired without being revoked is kept: the
execution service reissues a task grant from the current approval, so expiry
alone is not final. Age is the grant expiry, because no revocation time is
stored, so a revoked participant with a later expiry stays until then. The
rewrite is the ordinary protected commit with the same schema, so it advances
the revision by one. It returns how many participants were eligible and how many
it dropped; fewer dropped than eligible means a later start retries.

`Retain` never writes a snapshot the normal writer would refuse, so what it
writes keeps every bound the other writers keep: 256 participants and 1 MiB when
the previous snapshot met them (the 0.5.24 reader needs this), and a snapshot
that already exceeded them is only ever rewritten smaller by the existing
non-growing rule. Builds from 0.5.29 on (0.5.29 and 0.5.30 checked) read any
participant count up to 16 MiB. When no prune fits the writer's bounds it skips
and reports the undone work, instead of writing a snapshot that would block a
later publish or revoke. It is best effort: the ordinary commit poisons the
owner on a failure while staging the temporary snapshot even though nothing was
published, so `Retain` first stages and removes a probe file of the exact size,
and a failure there skips the pass and leaves the Store usable. Startup fails
only when the Store is genuinely unusable (poisoned or cancelled). Nothing is
committed while an unresolved continuity transition or pending original Stop
holds custody.

Pruning a revoked participant is safe for what still names it. The stop ledger,
continuity journal and connection-check journal carry no participant identity.
A mutation record and a chat turn binding persist the identifier, but only as
binding data compared with the live caller; neither is read back to grant. The
one object that authorizes a read is the in-memory read intent that `Admit`
builds in the current lifetime, and a restart never rebuilds it from the
journal. Authorization asks the Store for the live participant, and the Store
already reports a revoked participant as absent, so a pruned participant is
refused exactly as it was. The revision is a compare-and-swap token inside one
lifetime; a journaled continuity receipt that embeds it is stored but never
recomputed. A pruned identifier can be admitted again only by presenting that
same random identifier.

Native checks bind the directory and lock by descriptors and device/inode;
files are regular, single-link, owner-owned, mode 0600 and opened no-follow.
Reads check identity, size, mode, mtime and ctime before/after and against the
named entry. Authority bytes are checked on each snapshot/update. Unexpected
external changes poison the current owner rather than becoming absent consent.
All state writers must cooperate with this owner; these checks are not a sandbox
against arbitrary code running as the owner.

A mutation writes a private unique file, syncs it, rechecks the prior current
bytes, atomically renames, syncs the directory and observes the published bytes
before exposing the new revision. Temporary cleanup is limited to the exact
owned filename. A failure from publication onward is `CommitFailure` with
`OutcomeUnknown(err) == true`, unwrapping to the existing nonretryable
`COMPUTER_AUTHORITY_STORE_UNAVAILABLE` vocabulary. The owner becomes unavailable;
it never serves its previous cached grant after that result.

Reopening after the exact owner is closed begins as an observation of visible
current state. Reading and decoding a file alone never make authority usable.
`Open` must additionally sync the exact protected snapshot FD and its directory,
then recheck the same physical file, binding and bytes. Only that successful
native durability/reconciliation barrier enables the current view. A file-sync,
directory-sync, identity or post-sync observation failure returns no owner and
no authority disclosure. There is no weaker public restore constructor.

This barrier never writes a new snapshot, changes revision, re-derives a grant
or repeats the original update/admission. A published participant can become
observable current authority only after this separate barrier qualifies it;
the original mutation's returned unknown outcome is not rewritten as success.
An unavailable/corrupt view is retained honestly. No automatic mutation retry,
journal deletion, alternate executor or old TS/Python fallback is added.

The tests establish cold restart behavior and native sync acknowledgements for
the exact observed revision. They do not simulate power loss or prove storage
hardware crash durability. In particular, observation before a successful
barrier is not a durable-publication receipt. Unknown operational effects outside
this current authority snapshot remain owned by their existing journals.

## Integration proposals and activation limits

The root owner can construct the existing service chain using the new repository:

```go
// Values come from trusted profile composition, never the read request.
clock := access.Clock{}
owner, err := access.Open(privateComputerStateRoot, trustedBinding, clock)
if err != nil {
    return err // Unavailable; explicit new-state creation is a separate decision.
}
native := filesystem.New(trustedHome)
service := workspacesvc.New(owner, native, clock)
contract := workspacect.New(service)
// Register the existing desktop.ReadMethod with Core's exact backend context.
// Root lifetime drains work and closes owner once.
```

Proposed shared changes remain with their owners:

- Core/Lead `boot/application.go`: inject the repository/native/live clock into
  existing constructors and existing method registration; own drain/teardown.
  No read wire, handwritten socket protocol, or default approval is required.
- Desktop/Lead: transfer current owner approval updates and participant admission
  to this sole owner through the shared trusted ingress chosen with Core. Revoke
  authority before acknowledging a settings revocation. Independently mutating
  TS authority and relying on this Go mutex is not a coherent authority system.
- Core/Lead/Desktop: preserve the distinct meanings of backend incarnation,
  task epoch, Computer approval generation, and read-body correlation. Trusted
  current-turn binding must come from its existing owner before activation.

The accepted-base Go read still uses its original grant expiry behavior. The
separate [reissue and execution-lease slice](leases.md) can supply an explicit
operation-owned repository under trusted current task admission; it does not
activate that route or claim same-chat renewal. Current settings/launch migration,
public trusted-ingress registration, packaging, installed state and same-chat
Brain/code qualification remain incomplete. No active TS/Python executor is removed.

## Evidence

Disposable tests use real native files, protected directories, atomic publication,
filesystem reads and an exact owned child to qualify the lifetime lock. They
cover coherent concurrent mutation/disclosure, generation and lineage revocation,
immutable participant reuse, restart, unsafe files/roots, corrupt restore, bounded
schema, lossless counters, expiry and cancellation. The native read tests execute
`workspacesvc.New(store, filesystem.New(trustedHome), clock)` and refuse revoked
or changed authority before bytes are disclosed.

The clock and the file/directory-sync failures after a real rename or during
restore are controlled fixtures. They do not prove a real disk fault, power-loss durability, a current
owner's consent, installed filesystem/connector behavior or a provider turn.
Darwin/arm64 execution and Linux compilation are separate checks. Required R4
review remains pending under the program's no-Astra rule and current Claude quota
block; no alternative review route is silently selected.
