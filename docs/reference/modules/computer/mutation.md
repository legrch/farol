# Go Computer write/edit source

Status: source-only implementation in the `computer-write` writer based on full
`829bb0fb368734daa14566b4cc3b1f25019a9036` (unaccepted dependency). No root
registration, common schema/generated change, durable journal implementation,
package, installation or live qualification is included. Lead owns canonical
native/race/aggregate checks, cumulative review, commit and integration.
Existing refused/unknown operations remain frozen.

## Where the operations live

Under `apps/engine/modules/computer`, `app/services/mutation` holds the two
operations of a connector, `Mutate` and `Observe`, and nothing else.
`app/capabilities/write` owns their attempts on the root's operation ledger and
is the home of the connector's session: the root's identity, its ledger and what
it composes. `app/capabilities/mutation` is the engine of one edit, and its
`Dependencies` are what the composing root supplies the mutation owner.

## Selected execution and durable intent

`mutation.New` captures one trusted operation ID,
consumer-owned Execution lease, injected clock/gate, journal, digester and native
producer. Body owner/session/task/epoch/participant/turn must equal the selected
binding. Turn Generation and CallID are correlation, not Computer generation or
permission. The same immutable ordinary deadline is captured once; construction
rejects a lease beyond 15 seconds. No outer TaskGrant renewal or admission owner
is added. Root composition must supply the existing current-owner serialized lease
for every phase, including revoke/generation/restart fences.

Execute validates/clones the operation and fingerprints its exact payload. Its
journal identity is operation/owner/session/task/epoch/participant; workspace and
digest bind that identity. Atomic Admit must publish the exact Prepared record
**durably before effects**. A malformed/lost admission ACK is unknown and the
service never admits/dispatches again. Same-key payload/workspace changes conflict.
An Existing record grants no execution, including Prepared. A Prepared observer
reports unknown without saving a guessed interrupt over a still-active peer; the
connector and owner observers can later show that SAME key's terminal result. Root journal owns cross-service
coalescing/incarnation tracking, result retention and client ACK; the module adds
no acknowledgement/deletion owner.

A connector operation sent again after a restart has another binding, so Admit
answers Existing and the send is a conflict, answered to its caller as an unknown
outcome. That attempt admitted and ran nothing: its ledger entry is settled, so it
does not keep the run from retiring, and Observe answers from the journal's record
with its original origin, as if this run had not sent it. The ledger still admits
the operation only once per run.

Current authorization is rechecked after Admit, at the native pre-effect boundary,
and during final disclosure. Both grant and current approval exclusions narrow
the native descriptor. Preparation/staging and journal IO remain outside owner
callbacks. `MutationRequest.WithPublication` rechecks the same current selected
authority and exact descriptor under its existing locks, then invokes one
workspace-parent mkdir or final file publication callback synchronously without
releasing those locks. Each callback is a distinct required effect of the same
admitted operation, never a retry of a previous directory or file effect. Local
pending calls report in_progress; they cannot become another Mutate. Only one
native Mutate attempt is admitted, and only one terminal Save is attempted. Lost
terminal publication acknowledgement retains the known completed/failed/unknown
fact in the same service as `memory_only`, without another Save. Restart sees the
durable record (possibly Prepared/unknown), never execution permission. Known
completion survives denied disclosure; a fresh selected reader may re-deliver it
under current owners. An observer never Admit/Save/Mutate and exposes no ACK method.

Root/Core must map these independent in-process DTOs into the accepted wire
contract, including local pending/not_found states. They are not advertised public
methods. The final publication syscall now executes inside the synchronous
current-owner callback. Source and pure tests do not qualify production activation fencing,
actual native locks/filesystem behavior or adversarial confinement.

## Operation and fingerprint parity

Write's nullable expected SHA256 is create-only when null; a string must match the
entire original bytes. Edit requires a lowercase expected hash and 1..256 ordered
old/new pairs. Missing edit is not_found, stale/different preimage is conflict.
Requests retain the existing 8 MiB UTF-16-unit limit and native 8 MiB UTF-8/aggregate
ceiling; paths and hashes retain the pure domain bounds. Native component parsing
also retains the existing filesystem byte/component limits.

`filesystem.Digester` emits the exact JS JSON.stringify array for valid UTF-8
values: workspace, `workspace.write/edit`, path, nullable expected hash, content or
ordered edit pairs. It excludes outer identity/turn/generation/call. It preserves
raw HTML, Unicode, U+2028/U+2029 and JS control escaping. Go domain cannot represent
unpaired UTF-16 surrogates: the future wire parser must refuse them before lossy
replacement rather than claim legacy fingerprint parity for such strings.

The connector's 512 KiB request limit counts other bytes: the digester's
`RequestSize` measures the request's Go JSON encoding, HTML escapes included.

Native edits match simultaneously in the original LF-normalized view; each old
text must be unique, including overlapping occurrences, and original spans must
not overlap. CRLF matching, untouched bytes, BOM and replacement-local line endings
are preserved. Result bytes are bounded. The app validates receipt kind/path,
preimage hash, replacement bounds and SHA shapes; the native producer computes the
actual pre/post digest and final observation.

A file that is not UTF-8 or holds a NUL byte is not text: an edit refuses it as
`WORKSPACE_NOT_TEXT`, as a read does, so that nothing is changed that could not be
read. That covers UTF-16 with and without a byte-order mark.

A file over 256 KiB cannot be read whole. A window read of a file that can still be
edited, up to 8 MiB, names the digest of the whole file as `fileSha256`, taken from
the same read the window is cut from; `sha256` stays the name of the digest of bytes
that were all shown. The engine does not ask which of the two a write was given.

A write stores exactly its content, while a read's text leaves out a leading
byte-order mark. The read answer ChatGPT gets says `byteOrderMark: true` for such a
file, and the tool description says that content beginning with U+FEFF keeps it.

## Native publication and ownership limits

The native producer uses descriptor-relative no-follow traversal. The saved
device/inode pair of a workspace is a diagnostic only; the live identities of the
root and each parent are pinned for one operation, and the names, modes and owners
are rechecked before effects. The root must belong to the current user and may be
writable by others. Symlinks, hardlinks, FIFO/nonregular files,
credential exclusions, Git metadata and write-denied paths are refused. There is
no plain-rename fallback on any platform.

Darwin is the product platform. Linux is a
[test target](../../../development/ci.md#linux-go-adapters): the file producer and
the [mutation repository](infra/repos/mutation.md) are built for it so their tests
run in hosted Linux, and nothing ships from that build. Other platforms refuse.
The producers share their code except where this table says otherwise.

| Platform row              | Darwin                                                                | Linux (tests only)                                                                                 |
| ------------------------- | --------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| Move without replacement  | `RenameatxNp` with `RENAME_EXCL` and `RENAME_NOFOLLOW_ANY`            | `renameat2` with `RENAME_NOREPLACE`, only one-component names against pinned directory descriptors |
| Exchange                  | `RenameatxNp` with `RENAME_SWAP`                                      | `renameat2` with `RENAME_EXCHANGE`, same names rule                                                |
| Kernel or volume lacks it | The existing errno classification                                     | `ENOSYS`, `EINVAL` or `EOPNOTSUPP` is a refusal with no rename effect; never two renames           |
| Boot session              | `kern.bootsessionuuid`                                                | `/proc/sys/kernel/random/boot_id`                                                                  |
| Alias spellings           | `.git` and other spellings refused; tests see a case-insensitive disk | Same rules, but no evidence for a case-insensitive disk                                            |
| Change then undone        | Nanosecond file times expose it to a recheck                          | Coarse file times can hide one made within the same kernel tick                                    |

A green Linux run says nothing about the Darwin rename calls or about APFS
aliases; a change to these adapters still needs their tests on a Mac.

Writes may create absent parents. Each visible workspace-parent mkdir uses the
same request owner gate as final file publication: current authority and pinned
parent checks plus exact absence are rechecked with the owner locks held through
the one mkdir attempt. Directory fsync and no-follow open occur after release;
a successful parent creation is already a possible effect, so any later failure
or cancellation is unknown. Private sibling staging is mode 0700; its candidate is
exclusive/no-follow, written, chmod'd and fsync'd. An existing target keeps its mode
and [the rest of what the owner has on it](#what-a-replacement-keeps).
Traversal, content preparation, private staging and candidate fsync remain outside
the owner gates. The final callback repeats current owner/generation/lease/policy/descriptor validation,
cancellation and pinned-directory/name checks with the existing access owner
held through Linkat or RenameatxNp. Settings lock order is access Store -> root
activation -> root state. Connector lock order is access Store -> connector owner
-> host guard -> root activation -> root state. No publication callback reenters
these owners or the operation journal; no new authority registry/store is added.
Create publishes with one Linkat that cannot overwrite. Replace publishes with
one Darwin RenameatxNp(RENAME_SWAP), then verifies the displaced original inode
and expected digest through a descriptor.

**One effect means one admitted native Mutate attempt.** A displaced-preimage
mismatch permits at most one guarded internal undo while the target still holds
the owned candidate, before reporting any outcome. A newer target prevents undo.
Swap verification and any one guarded internal undo remain inside that same
owner gate. Successful disposal, directory fsync and final readback occur outside
it. A failed/lost undo ACK, a changed recovered candidate or a newer object moved to
staging is unknown: retain stage/displaced objects, no additional undo/cleanup
attempt and no executor retry. Unsupported swap refuses without weak rename.

Cleanup deletes only an immediately verified owned staging candidate or checked
original, removes only the same empty stage directory by rmdir, and never recurses.
A default access list on the folder can take from the owner part of the mode the
stage was created with: the stage is given it again, its special bits kept, among
them the group a new file takes. A stage its owner cannot even open holds
nothing, is removed by rmdir, and the edit is refused.
Uncertain cleanup retains the stage and reports unknown. After the last workspace
mutation, parent fsync and final descriptor readback require the candidate's inode,
single link, mode/owner, size, modification time and exact digest. Failure/cancel
then is unknown. A later writer after the final observation is a separate write.

Single-file removal moves the named entry once into a private sibling stage with
Darwin no-replace rename, then checks the moved inode and digest before disposal.
A replacement moved at the syscall boundary or an uncertain move acknowledgement
is retained in that stage and reported as unknown; it is never retried or silently
deleted. A successful removal syncs and removes the empty stage. This reduces
the ordinary target-name replacement race but does not provide atomic hash/delete
against a writer with access to the staged inode or directory.

This is the existing bounded swap/verify/guarded-undo algorithm, **not adversarial
same-user isolation or atomic hash CAS**. Residuals include an already-open original
written after its digest check, an already-open candidate changed after undo
verification, a save between the pre-undo identity check and swap (retained in
staging), deliberately replaced/written staging entries, and parent rename in the
check-to-syscall interval.
Approval, execution and configured host-fence withdrawal through the existing
owners is serialized through each visible parent mkdir and final link/swap
publication. A parent created before withdrawal remains a possible effect: a
later guard refusal prevents later mkdir/file publication and preserves the
operation's existing unknown classification without directory rollback or retry.
This correction does not extend owner locks across traversal, private staging or
sync/open IO, or provide isolation from arbitrary external filesystem changes.
Descriptor pinning detects substitutions at observations but cannot prevent every intervening same-user/root action. No
stronger confinement/ownership claim follows from the injected tests. Missing,
skipped, repeated or late publication callbacks never add another syscall; a
lost/swallowed guard acknowledgement after an attempted publication remains
unknown, retaining staging evidence without retry or cleanup.

## What a replacement keeps

A replacement is a new file, so before the exchange it is given what the owner
had on the old one. The old file is read before anything is staged. An edit that
would lose something that restricts or grants access is refused with
`WORKSPACE_METADATA_NOT_KEPT`: the target is not touched and the private stage
is removed. A new file is given nothing, and nothing is written into the old one.

| On the old file                                                                                       | Decision                                                                                                                                                                                                                        |
| ----------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Mode                                                                                                  | Kept, set-ID and sticky bits included                                                                                                                                                                                           |
| Group                                                                                                 | Set. Where it cannot be, the edit is refused if the group decides something: its bits differ from those for others, the file is set-group-ID, or a POSIX access list names the owning group                                     |
| Owner                                                                                                 | Set only where the account may give a file away; otherwise the account owns the new file                                                                                                                                        |
| POSIX access list, macOS access list                                                                  | Kept as it is, or the edit is refused. A list that the directory would add to the new file is taken off                                                                                                                         |
| A macOS entry that denies delete                                                                      | Refused: a replacement removes the file                                                                                                                                                                                         |
| Immutable or append-only, and macOS `SF_NOUNLINK`, `SF_RESTRICTED`, `UF_DATAVAULT`                    | Refused                                                                                                                                                                                                                         |
| `com.apple.quarantine`, `com.apple.rootless`; Linux `security.*`, `trusted.*`, `system.*`             | Kept, or the edit is refused                                                                                                                                                                                                    |
| Every other extended attribute: tags, comments, Finder information, the resource fork, Linux `user.*` | Kept; left out only where the new file cannot hold it                                                                                                                                                                           |
| `com.apple.macl`, `com.apple.provenance`, `com.apple.decmpfs`, `security.ima`, `security.evm`         | Not copied. The system writes them for itself, and refuses a copy or derives them from the old content. `com.apple.macl`, the grant macOS gives an app whose user chose the file, is given again when the user chooses it again |
| macOS hidden, no-dump, opaque and tracked flags                                                       | Kept where the volume takes them                                                                                                                                                                                                |
| macOS creation date                                                                                   | Kept where the volume takes it. Linux cannot set one                                                                                                                                                                            |
| Modification time                                                                                     | New, as the content is                                                                                                                                                                                                          |

A macOS folder passes its inheritable entries to what is created in it, the
private stage included, and they grant whatever the stage's mode says. For a
replacement the stage's list is taken off and read back before anything is
written there, or the edit is refused and the stage removed: no other account can
open the new content while it waits for the exchange, and the folder cannot
forbid the attributes being copied. A new file is staged under the folder's
entries, as the file it becomes has them: whoever they admit can read its content
before it is published, also when publication is then refused. On Linux the
stage's mode keeps others out in both cases. For a replacement the folder's
default list is taken off the stage too, so that the candidate is made with its
own mode and can be given its attributes. A folder whose default list takes from
the owner the right to read what is made in it is refused.

A file with more than 64 extended attributes, or more than 1 MiB of values, is
refused. A change of any of this after it was read changes the old file's status
time, which the recheck before the exchange reports as a conflict.

The release before this one does not know `WORKSPACE_METADATA_NOT_KEPT` and
refuses to start over a journal record that holds it, so this release reads the
code and never stores it in the journal: the journal gets
`WORKSPACE_PATH_REFUSED`, which that release reads. The answer to the edit keeps
the exact code; an observation or a replay from the record shows the stored one
until the next release stores the code itself. The first record format, the task
one, never holds it. Only the journal is mapped. The operations log records the
exact code, and the release before this one reads such a row as a corrupt line:
it counts it and leaves it out, and while the line is there it records no
terminal fact of a command (`unavailable`).

macOS has no interface for access lists without cgo, so the adapter reads and
writes the `ATTR_CMN_EXTENDED_SECURITY` attribute through
`fgetattrlist`/`fsetattrlist`, reads the list back and refuses on any
difference. The macOS rows are proven only by the `preserve_darwin_test.go` tests on
a Mac; hosted Linux compiles them and does not run them.

## Verification boundary

App/contracts tests inject owners, clock, journal, native receipts and gate. New
filesystem tests inject a private in-memory inode/FD/syscall model; digest/edit
vectors use synthetic text. They cover expiry/revoke after durable admission,
one attempt, uncertain admission/save, restart Prepared, pending peer observation,
retained disclosure, Settings/connector withdrawal at the modeled syscall
boundary for create/replace/edit, visible parent mkdir withdrawal and partial
directory effects, changed generations/owners/policy during staging,
malformed/late guard callbacks, create-only/hash/conflict, safe undo/newer saves,
uncertain cleanup/cancel, parent identity, BOM/mixed endings and exact fingerprints.

These tests never execute the native filesystem producer on real files and do not
prove durable persistence, Darwin syscall/filesystem behavior, fixed-lease native
cancellation/confinement, race safety, common route export, installed same-chat
Brain/code renewal, shell/Git, native providers or production acceptance. Native,
race, full CI, review, commit and activation remain in Lead's canonical lane.
