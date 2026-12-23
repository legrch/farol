# Go Computer catalogue and bootstrap

Status: owned source/native fixture implementation; UNACCEPTED dependencies and
required boundary review remain pending. No public route, installed runtime or
owner/provider acceptance is claimed. The active TS/Python executors remain.

## Composition proposal

Use the existing `execution.Service` and its already admitted immutable `Lease`.
Construct one `workspace.Service` with `NewForExecution(lease, native, clock)` and
one published Computer `workspace.Contract` per parsed composite operation. The
consumer-owned `ExecutionAccessRepository` adds only the lease's pure value
`Binding()` to its existing `AccessRepository`; the binding is correlation, never
positive current admission proof. Capture it once. Catalogue/bootstrap refuse
ordinary `workspace.New` construction or missing/invalid binding. Existing
Read/List/Context constructors and contracts stay compatible.

The trusted route, owned by Task/Chat and Core, must select this operation's
existing admission before calling Computer. It must restore the original seal on
reconnect/restart; request IDs, a startup config and an ambient latest-task lookup
cannot select or create authority. Compare owner/session/task/epoch/participant/
turn with the captured binding. Generation and CallID remain correlation values.
No lifecycle, approval store, consent cache or second authority engine is added.

Reuse the SAME lease for initial snapshot, every context/read, and final composite
publication, including an empty catalogue. No phase remints or extends execution.
Current Task/Computer owners, fixed deadline, cancellation and sealed policy are
checked again before publication. Snapshot qualification precedes Computer ->
Task callback entry; no native IO or owner mutation occurs inside either callback.
Native filesystem IO happens after the admission callbacks return. This proposal
requires real owner bindings and current settings composition before activation;
no root boot, schema, generated binding or method registration changes are made.

## TS parity

Catalogue candidates are only the selected participant's materialized `subtree`
grant scopes, in original order. Approval-only roots and exact-file scopes do not
become candidates. The limit is 32 unique nonempty IDs of at most 120 UTF-16 code
units. Duplicate/bound errors precede native IO. Two complete context passes check
all candidates. A native refusal about one folder (`WORKSPACE_PATH_REFUSED`,
`WORKSPACE_NOT_FOUND`) no longer hides the others: that entry carries an additive
`refusal` (code, source, and the allowlisted path-free stage/reason) and no
`root`/`approvedRoot`, because no root was verified. Any other failure,
or a change between the two passes (including a refusal that appears or
disappears), discards the whole collection. Empty is explicit, with zero native
calls and a final current-owner gate.

A verified root that group or other users can write to (mode bits `0022`) was
accepted by owner decision D49 (2026-11-25), but release 0.5.31 freezes the
native helper at its 0.5.29 bytes for update compatibility, and that helper
refuses such a root again. Until a later release changes the helper, a root
writable by group or others is refused with the path-free `WORKSPACE_PATH_REFUSED`
class. The Go settings route still accepts such a root and keeps the
`writableByOthers: true` marker on its entry, so the two disagree: Go may
approve a folder that the helper then refuses at use. Go behaviour is unchanged.
A root owned by another user stays refused (`root`/`unsafe_root`). Farol's own
private scratch and state directories keep their stricter mode checks.

Bootstrap inspects `AGENTS.md` at the task scope root and each prefix through the
selected directory, with depth 32. It never inspects ancestors outside the scope
or other descendants. Reads are full, never ranged. Missing is `not_found`;
path denial/refusal, oversized, non-file and non-text instruction files are
`unavailable`; other errors abort with no collection. Each pass charges raw read
bytes, including a UTF-8 BOM, against 64 KiB, continues the bounded chain after
exhaustion, and resets the budget only for the second full pass. It retains no
partial text for an over-budget file. Full-read shape requires UTF-8, raw byte
count (text bytes or text bytes + three BOM bytes), lowercase 64-hex hash, and no
Page. The projected instruction (status/text/bytes/code) is compared, matching TS;
SHA is validated but is not compared or recomputed by orchestration. A final
context and current-owner gate precede publication.

Published contracts have independent DTOs and explicit conversion. Instruction
variants are closed: ReadInstruction -> `read`, MissingInstruction -> `not_found`,
UnavailableInstruction -> `unavailable`. Core must explicitly map these to the
existing wire surface; blindly serializing Go app/interface values is unsupported.
Exact coverage, consistency, next and precedence labels are preserved. Instructions
never expand roots, capabilities, task scope or ownership. Neither composite
claims an atomic filesystem snapshot or repeats possible effects.

## Verification limits

Co-located policy vectors cover candidate selection/bounds, two complete passes,
UTF-16 identifiers, depth/canonical directory bounds, byte budget/BOM/per-pass
reset, missing/unavailable/fatal distinctions, malformed full reads, projected
change, crossed correlation, ordinary construction, and final revoke/expiry/cancel.
Disposable native Store/filesystem/published-contract vectors cover narrowed scope,
physical roots, missing and unavailable instructions, concurrent edit, later-phase
revocation/generation/fixed deadline, empty catalogue, outer expiry, fresh symbolic
turn, reconnect and cold restore. Task owner and clock are controlled fixtures;
they are not live ChatGPT turns, owner settings, installed restart or connector
proof. Native cleanup is scoped to TempDir and exact Store.Close/child Wait in the
existing suite. No global process observation, provider call, search/regex, write,
shell/Git or production executor retirement is part of this slice.

The required final boundary review remains PENDING under the existing review
provider quota fence. Lead owns aggregate projection, review choice, root activation,
accepted main, packaging/install and same-chat Brain/code renewal qualification.

## Setup directory inspection

Adding or changing a folder starts its access check automatically. Setup uses
`computer.settings.inspect`, a content-free read under the exact current owner
publication, rather than requiring a stable listing of every child. The native
adapter opens the selected directory through no-follow descriptors, verifies its
physical identity and rechecks the approved root. Child-file churn does not
invalidate that access result. Listing and file operations retain their own
snapshot, scope and identity checks.

The response contains the original publication, workspace ID, relative path and
physical root binding; it contains no child names or file contents. Current
approval, exclusions, withdrawal and cancellation remain authoritative before
dispatch and disclosure. The host records a green folder check only after the
bound result and current configuration agree. A missing inspector fails closed;
it never falls back to listing or grants wider access.

The desktop adapter waits at most twice (100 ms, then 250 ms) for local
publication/read contention or a known undispatched backpressure failure before
trying the pure inspection. Changed generations, genuine refusals, unknown
responses and mutations are never automatically replayed. Persistent failures
remain actionable recovery states rather than successful checks.

## Git metadata discovery

[`infra/filesystem.GitMetadata`](../../../../modules/computer/infra/filesystem/metadata.go)
finds where Git keeps the repository of a measured workspace root. The Settings
inspection of a workspace root (`computer.settings.inspect`) runs it under the
approval's history choice and answers `gitMetadata` with the access result; the
desktop's folder verification records that answer. It reads `.git`, `commondir`
and the `gitdir` backlink and never runs Git. A link, a pipe, a file
over 4 KiB, a folder of another owner or one that group or others can write, and
a path spelled unlike the disk's own are not followed.

Everything is read twice; a difference in the answer or in the objects read
grants nothing (`WORKSPACE_RACE_DETECTED`).

The result is what the owner is asked to approve, not a grant. There is none,
without an error, for a folder with no `.git` entry and for a primary checkout
whose full Git history the owner has not approved. A submodule or any other
unfollowed layout is a refusal and grants nothing either.
`WORKSPACE_ROOT_CHANGED` alone means that the path no longer names the measured
folder, so no evidence about it may be published: the inspection is refused,
while any other refusal of the discovery leaves the access result and names no
metadata. The [golden rows](../../../../tests/fixtures/git-metadata-cases.json)
were recorded from the TypeScript discovery before it was deleted.
