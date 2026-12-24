# Computer authority state owner

The new opt-in root-scoped file/compiler implementation and its remaining approval/generation/native integration are described in [Root-scoped access and approvals](../../../../docs/sandbox-approvals.md). Existing constructors retain their legacy defaults; no caller or running profile is silently upgraded by adding the new constructors.

This slice provides the Go owner for one coherent current participant/approval
view. It implements the accepted `repo.AccessRepository.WithSnapshot` without
changing workspace read/list, their published contracts, or the Desktop wire.
It is source and disposable-native implementation evidence, not an activated
production route.

## Ownership and lifetime

`infra/repos/access.Store` is created by trusted profile composition, once per
backend lifetime. Its private directory must already exist, be canonical,
owner-owned, and mode 0700. `Binding` supplies the exact profile, owner and
Computer identities from trusted host state. None comes from a workspace body.

`Create` is an explicit new-state operation: it writes an empty current view and
never replaces a file. It does not fabricate approval or participants. `Open`
restores an existing protected view; missing, unsafe or corrupt state is
unavailable. Do not turn an `Open` failure into a `Create` fallback. A possibly
published creation is observed through `Open`, or through another `Create`, which
accepts a store that is byte for byte the empty first snapshot of the same binding
and refuses every other one. That is what a core that outlived its desktop made
while the next desktop was choosing to create. Where there is no store, `Create`
writes nothing if the lock holds a transition mark, or a journal or a witness of
one stands: only a served profile leaves those.

`Create` writes the first snapshot under the private name
`.computer-access-first.tmp`, syncs it and renames it into place without
replacing, so no part of a store is ever at the store's name: a creation that was
killed or met a full disk published nothing and can be run again.

The desktop asks its core to create until the store is published, and only over a
profile holding no more than what is made before that, all of it the user's own
and private, the lock still empty (`apps/desktop/bridge/storage.ts`). Anything
else there is a former life, and a missing store stays refused. A lock that holds
the transition mark is such a sign. The rest is judged from which files are
there, so a served profile that never journalled a transition, stripped back to
exactly the first files (an interrupted restore, a cleaner), is taken for a new
one and gets an empty store under the same `profileId`. Nothing stored beside
`go-core` tells the two apart: releases before the core wrote the settings
document and the launch root's lifecycle markers. The new store holds nothing;
what is served from then on is what the settings document says, and what only the
lost files restricted is gone with them.

Every other write of the store makes its file under a private name too
(`.computer-access-<hex>.tmp` and its siblings), and a killed one leaves it. The
next opening, alone under the lock, removes the private files of exactly those
names. Anything else stays, for the chat recovery's exact inventory to refuse.
The exception is the first write of the transition journal, which no product code
asks for yet: it is made at the journal's own name, and one that was cut short
refuses the store.

The original Stop ledger and the connection-check history have a permanent
witness of their first presence, and a witness without its journal refuses the
store. Their first write therefore goes in this order: the bytes, synced, under
`.computer-<journal>-first.tmp`; the witness, published whole; the journal's own
name. A kill or a full disk before the witness leaves a journal that was never
there. From the moment the witness may be published the bytes stay: after a kill,
or a failure that the write reports as unknown and after which the store takes
nothing more, the next opening names them. It does so only for bytes it reads as
a whole first journal of this binding, a ledger of one entry, at admission, or a
check history whose last entry is a claim. A Stop named that way restricts until
the next proven fresh start, which may be the one that named it.

0.5.34 neither reads nor removes those bytes, so a witness left without its
journal stays refused there until this release has opened the store. The other
way round: if this release is killed before the witness, and 0.5.34 then makes
that journal itself before this release opens the store again, the old bytes are
still there. Were the journal lost after that with its witness standing, they
would be named in its place, as a Stop at admission or a claimed check, both of
which restrict.

A profile an earlier release already left broken is not repaired: a store cut
short at its own name, or anything the desktop does not know beside a missing
store (a Finder `.DS_Store` included), stays refused.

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

## Closed-profile recovery

Chat's recovery and inspection commands require an exact inventory of a closed
profile's Computer root
([`ComputerNames` and `ComputerExtra`](../../../../apps/engine/modules/chat/domain/recovery/namespace.go)).
Always there: `computer-access.json`, the empty `computer-access.lock` and
`.mutation-writer.lock`, and `mutations/`. There once used: the Stop ledger, the
connection-check history and the predecessor's check journal, each with its
witness; and the private files of this store's writes, which a killed one leaves
until the next opening. Recovery reads none of the second group, but refuses by
name a pair that this store could never open again: a journal without its
witness, or a witness without its journal or, for the Stop ledger and the check
history, the bytes of its first write. Everything else
refuses, the transition journal included: no product code writes it, and its
mark in the lock refuses the root by itself. The previous release requires the
first group alone, so it refuses a used profile as it did before.

[A test](../../../../tests/engine/recovery_test.go) reads the names these stores
spell for their root and fails on one the inventory does not know.

## Trusted ingress

The Go methods below are privileged composition methods, not wire methods:

| Method                                            | Current-state behavior                                                                                                                                                             |
| ------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Status(ctx)`                                     | Observe revision, approval generation and presence.                                                                                                                                |
| `UpdateApproval(ctx, revision, approval)`         | Commit current owner consent under the exact binding. An older generation is refused. Same-generation updates may change expiry only.                                              |
| `Admit(ctx, revision, admission, participant)`    | Derive from the current stored approval through existing domain rules. An existing identical participant is observed without a write; rebinding its identity or policy is refused. |
| `Delegate(ctx, revision, parentID, delegation)`   | Narrow the active parent's existing grant through the same domain rules.                                                                                                           |
| `RevokeApproval(ctx, revision)`                   | Remove approval and retain its last generation. Cached approval at that generation cannot restore it.                                                                              |
| `RevokeParticipant(ctx, revision, participantID)` | Revoke that lineage. Its identities stay saved until a later write needs their room.                                                                                               |

Revisions are optimistic concurrency checks inside native serialization. A stale
revision cannot overwrite a newer revocation. They are not stable operation IDs
or a second journal/claim engine. The approval generation is kept durably, so
startup restore cannot silently resurrect consent. A participant's revocation
lasts while the participant is saved; once it is removed to make room it is
remembered for the current backend lifetime, and later lifetimes rely on freshly
minted participant identities. Reapproval requires a later owner approval
generation; it is an explicit owner update, not renewal.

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

## Who admits a participant

Three services save one, and a shipped window reaches only the first:

| Admits                      | Reached                                                                   | Saves         | Revokes                              |
| --------------------------- | ------------------------------------------------------------------------- | ------------- | ------------------------------------ |
| `app/services/session` open | ChatGPT, through the connector                                            | one an open   | the session's close or the next open |
| `app/services/intent` admit | `chat.readonly.prepare`, sent only from the Chat sheet that nothing opens | one a preview | nobody                               |
| `app/services/relay` bind   | tests alone compose it (`NewChatComputerIngress`)                         | one a turn    | nobody                               |

The connector keeps at most one participant that is not revoked. A close revokes
it, or keeps it for the next open of the same connector generation and
publication, which resumes it; an open that cannot resume it revokes it before
it admits another. A conversation and a tool call of ChatGPT save nothing: a
call derives its execution lease in memory. So a run saves one identity for its
first connection and one more for each connection that follows a Stop or a
change of the key, the tunnel or the approval, at most 32 in ten minutes. All but
the last are revoked, and removed when room is needed: participants in use never
reach the bound.

The read intent and the relay revoke nothing when their preview or turn is over.
Should a window reach either again, its owner has to revoke the participant
then: the Chat read service once a preview is discarded or its turn has ended,
the relay once its turn has ended. The Store cannot tell that from a saved
entry.

## Native persistence and uncertainty

`computer-access.json` and `computer-access.lock` live only in the directory
supplied by trusted composition. These are new Go current-state files; existing
TS owner settings, launch files and mutation journals are neither read nor
replaced by this adapter. The current-view format is a versioned canonical JSON
document. Counters are decimal strings; expiry preserves the existing positive
safe Unix-millisecond representation. Domain and public wire DTOs are unchanged.

Writes are bounded to 1 MiB and 256 retained participant identities, the bounds
of the 0.5.24 reader, so the retained predecessor opens every snapshot this
build writes from one within them. After a rollback from a later release, a
write that adds nothing to a snapshot already above either bound still passes:
one that keeps a count above 256 without growing it, or that adds no
participant and no byte beside the revision number. So revocation and approval
renewal are never blocked; an admission first makes room as below, which brings
the snapshot within the bounds. Reads have no participant count limit, only a
16 MiB corruption guard, so a later release's larger snapshot opens here. The
write bound is lifted in the release after next, once the rollback predecessor
reads larger snapshots. Connector reconnects within one backend lifetime and
connector generation resume one participant, so the bound counts generations,
backend lifetimes and other admissions, not reconnects. Workspace, exclusion
and exact-path bounds retain the existing admission limits.

Participants are kept until an admission, a delegation or an approval would
pass a write bound. A larger approval can do so by itself, and no connection
admits anyone before it is saved. Only then are the ones that are provably gone
removed, in the same commit: a revoked participant, and one that was already
saved when this backend opened the Store. The Store's lock is held for the
backend lifetime, and a backend keeps the participants it works with in memory
only, so none saved by an earlier one can be used again. An unfinished effect
loses nothing: its journal carries its whole binding, and every access check
reads the current caller's participant, not the recorded one. The parents of a
participant that stays, stay with it. Within the backend lifetime a removed
participant answers as a revoked one: it reads as absent, its identity is not
admitted again and a revocation of it succeeds. What the running backend
admitted and did not revoke is never removed; where those alone fill a bound,
the write fails closed before publication. Exclusions are never dropped.
The internal encoding has exactly one form: unknown, duplicate, missing,
differently cased keys, invalid enums/counters and trailing data are refused.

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
// Open the read of apps/engine/modules/computer/rpc/workspace with Core's exact backend context.
// Root lifetime drains work and closes owner once.
```

Proposed shared changes remain with their owners:

- Core/Lead `apps/engine/boot/container/serve.go`: inject the repository/native/live clock into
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
activate that route or claim same-chat renewal. Current settings/launch
migration, public trusted-ingress registration, packaging, installed state and
same-chat Brain/code qualification remain incomplete.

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
