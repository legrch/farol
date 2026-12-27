# Installed updater lifecycle

The 2026-10-22 unsigned beta update contract automatically settles an interrupted
journal from the installed tree digest and build identity once the original
helper is confirmed ended. Target content completes the update; source content
records `rolled_back` and permits a later update attempt. That
receipt keeps that target deferred for scheduled automatic installation across
restarts; an explicit Download/Restart can retry it. A newer target is unaffected.
Only content matching neither accepted build requires an error. Companion bundles are
evidence until the operation is settled, and are deleted after it. A helper
exit before journal creation clears the pending operation and unfinished copy,
including when `helper.log.jsonl` exists. No recovery view is shown for these
known outcomes. Unknown helper/process or native-effect outcomes remain fenced.
See [helper contract](installed-update-helper.md#unsigned-beta-reliability-contract-2026-10-22).

The supported installed slots are exactly `/Applications/Farol.app` and the
trusted OS-account home followed by `/Applications/Farol.app`. First installation
with `tooling/promote-preview.mjs` defaults to `/Applications/Farol.app`; an explicit
`--destination` accepts either canonical slot. It never overwrites an existing app
or receipt. The native promotion launcher retains a legacy default for existing
maintenance callers.

Ordinary Desktop updates select the slot from the exact attested running
`Contents/Resources/app` directory. They do not probe for another copy, normalize
arbitrary paths, trust `HOME`, or fall back after an observation failure. A trusted
standalone controller can explicitly supply `installedResourcesDirectory`; omission
retains its legacy selection. Native updater requests carry the closed
`installLocation` enum (`shared` or `legacy`); omission remains legacy-compatible.
The helper mutates and relaunches that same slot. Each modern operation has an
immutable private `installed-updates/<operationId>/slot-binding.json` record,
using `farol.installed-operation-slot/1`. Its canonical ASCII JSON bytes bind the
operation ID, `installLocation`, and exact source/target build pair. The engine
creates a fresh private directory and publishes the binding through its held
descriptor before recording preparation. Even a matching directory from an
earlier attempt blocks allocation. The supervised local archive route uses
the standalone Go publisher. Both use atomic no-overwrite placement. Every explicit-slot
helper request verifies it before handoff, journal writes and mutation fences.
Runtime journal/recovery/relaunch readback also verifies the exact slot binding.
Missing, noncanonical, displaced, unsafe or differently bound records stay fenced
from updater recovery, correlated relaunch and mutation. No existing
journal/handoff is opportunistically repaired. An old unbound operation still
requires separately designed maintenance before it can continue; this packet
implements no migration. Ordinary public shared-slot startup alone can use a
historical pending, preparation or settled receipt as an execution baseline
when the retained release/build pair and complete current executable digest
match. It does not create a slot binding, dispatch a helper, change receipts or
admit the old update. Every present binding remains strict, and an unreadable
record is never treated as missing. Pre-dispatch cleanup retains the immutable binding after
removing staged bytes, so a lost final Ready write cannot erase slot authority.
Old helper requests without `installLocation` retain the
legacy-only wire behavior and app/build validation. Receipt and journal schemas remain
unchanged. App content/build digests, user ownership, promotion and updater locks,
atomic swaps, descriptor-bound mutation and unknown-outcome fences still apply.

Ordinary shared-slot startup authenticates the complete executable image from
its independently accepted promotion, settled/pending operation or closed-repair
baseline before Go starts. The Go artifact and Shell support roots come from
this owner-private immutable image, satisfying attestation through the child
lifetime even if the public app pathname is replaced after this trusted startup.

The first installer records its one placement in
`~/Library/Application Support/io.github.legrch.farol-installer/current.json`:
`pending` before it, then `completed`, or `refused` when nothing moved. Every
shared-slot startup reads the record, and a `pending` one refuses the startup
with `UPDATE_INSTALLER_CUSTODY_UNCONFIRMED`. Startup settles one such state
itself: a `farol.bootstrap-install/2` record of this profile and of the running
build, while no installer holds the custody `lock` and the slot's tree is exactly
the recorded digest. It then writes `completed` under that lock, in the same file
and schema. Every other pending or unreadable record stays refused. The notice
names what ends it: moving that folder aside, after which this copy is checked
against the published releases as a manually placed one is. Both readers take at
most 4096 bytes, so a record that would pass that size once `completed` stays
`pending`. A disk with no room for the settled record is its own notice,
`UPDATE_INSTALLER_RECORD_DISK_FULL`: free space and open Farol again.

The installer command writes over a consistent pending record, of either schema,
only when it holds the custody lock and sees the slot empty: no installer is then
left to make that move, and nothing it would have placed is there. So after an
installer that stopped before the move, or after the owner removes the app, the
command can be run again. With anything in the slot it refuses as before, and an
unreadable or inconsistent record is never written over.

Before the move the installer writes the staged tree to the disk, so a power loss
after it cannot leave the slot with empty files. It writes the tree once before
the swap's 45 second limit starts, since a copy just made can take most of it,
and flushes again before the move. That first write has a limit of ten minutes,
checked between files, and either it or a failed write ends the installation with
`INSTALL_SWAP_UNAVAILABLE` before anything has moved or been recorded. A profile that a launch created
is admitted over the empty slot when its `installed-updates` exists and is empty:
every update, repair and adoption writes there, so none ever ran. That also
admits a profile with no `farol-state` and so no promotion lease. One entry is
not evidence: a private `installed-execution` directory, the running app's cache
of its own image, which a first start on a full disk leaves half copied. Anything
else in the directory, or an `installed-updates-quarantine-*` beside it, leaves the
completed-update conditions in force, and a profile that does not meet them is
refused with `INSTALL_FRESH_STATE_UNCONFIRMED`.

The unsigned preview starts from an owner-selected, trusted installation. Its
outer launcher, embedded Electron runtime and first `main.cjs` execute before
Farol can capture the private image. Snapshot authentication covers the resources
selected by that genuine main process and later child launches; it is not a
pre-execution authenticity check for the first program opened from Applications.
A different administrator replacing the public bundle before a Finder, Dock or
LaunchServices open is outside this preview's initial-code trust boundary. The
host's OS and filesystem permissions govern that initial launch. No Developer ID,
notarization or Gatekeeper admission guarantee is implemented by this snapshot.
A new correlated update relaunch opens the verified permanent Applications slot.
Older private `launch-Farol.app` records remain recovery evidence; they are not
created or opened by the current helper. Pathname launch does not atomically bind
the final verification to bytes executed by LaunchServices.
Changing the distribution trust anchor requires a separate owner decision and
its own platform qualification, not another self-attestation inside replaced code.

Shared-slot tool execution is authenticated before any bundled observer or
package verifier starts. The accepted promotion, settled update, correlated
pending operation or closed-repair generation supplies the expected full tree
digest. A private complete image under `installed-updates/installed-execution/`
binds the executable and scripts; physical ASAR copying and hashing use
`original-fs`. Invalid, displaced or incomplete images never fall back to public
slot code. A copy in progress is `.capture-<pid>-<uuid>` beside the images. One
that was not published is never used; the next capture removes it once that
process has ended. A directory that names no process, from an earlier version,
is left alone. A target generation can authenticate from its pending operation
before recovery writes its new settled receipt.

For new shared-slot updates the helper verifies the accepted target tree in
`/Applications/Farol.app`, checks the signed Go and Electron executables there,
rechecks the held and named slot identity, and issues one LaunchServices open of
that same permanent path. The outer bundle remains unsigned; these executable
checks do not prove publisher identity. The existing correlated startup hint and
operation journal remain in use. Historical private launch images are retained
under their original operation owners and never replayed; they go with the other
images [once an update has settled](#what-a-settled-update-leaves).

The reopened app waits for the helper that opened it and then measures the app
itself, under separate bounds. A helper still running is polled for at most its
own 600 seconds. Each observation has 180 seconds for reading and hashing, whole
again after every poll, and the later recheck under the startup lease refuses a
running helper. If either bound runs out the app does not start and says so in a
native notice (`UPDATE_RELAUNCH_TIMEOUT`).

While this lasts, up to the helper's 600 seconds and then 180 for measuring and
the recheck under the startup lease, the reopened app has no main window. The
"Farol is starting" splash is its first window: it opens as soon as Electron is
ready, before the startup lease is asked for, stays through admission and
closes when the main window is shown. A second copy of the same build is told
after 5 seconds that Farol is still starting, and exits without a notice; the
window opens in the running one when it can. A copy that hears nothing for 10
seconds asks for the instance lock again and looks at the startup lease: it
says that Farol is already running only if the lock is still taken and the
lease is free. A copy of another build is answered at once: its notice says
that a different version of Farol is running and must be quit first, unless the
running one is quitting or being updated. A launch that finds the startup lease
held by an update or by maintenance is still refused without a notice, because
it must leave at once. No notice is shown to a background-only, hidden or
non-interactive launch, or by Dev.

Either second-copy notice is modal and keeps its process alive until it is
dismissed. It does not stand in the way of an update: every launch a helper or
the installer makes passes `-n`, so it starts a new process, and the copy showing
the notice holds no instance lock. A startup refused beside an update is the
first instance and holds that lock, which is why it shows no notice. It does show
the splash, from its launch until it is refused, because whether it is refused is
known only once the lease has been asked for.

The shared `/Applications` parent must be canonical, root-owned and not world
writable. Group write is allowed only for the standard macOS administrator group
(GID 80). Neither launcher nor helper changes permissions or elevates. This
exception applies only to that shared parent: app, state and staging ownership
checks remain strict. Parent identity is rechecked before placement/publication
and update mutations. UserData remains the OS-account
`Library/Application Support/io.github.legrch.farol` directory.

The updater is enabled only for the selected installed slot and
its existing owner data directory. Temporary `task run` copies do not update the
installed app. The GitHub channel and package identity are fixed by the release
contract; no source checkout, credentials or local diagnostics are published.

For an idle update, a configured connector is drained without deleting its
saved route. Desktop first reserves configuration/task admission and the promotion
lease. The Computer fence then exclusively excludes file/shell handlers and Codex
dispatch. The existing durable Desktop obligation report runs under those
reservations before any client is stopped; pending edit delivery and unreadable
or changing Desktop journals leave the connector running. The runtime rechecks
the same report after the drain. Pending or unknown mutation records, shell
reservations, dispatch locks and unreadable Desktop or mutation journals block
the update.

A Codex task of an earlier release is not asked whether it is idle, and the contents
of its records are never read. While the grant of the saved route runs, any record
of a task blocks the update. With no route saved, or one whose grant ended less than
12 hours ago, a record blocks while its newest time is younger than 12 hours, the
lifetime of a grant; a time that cannot be read or lies in the future counts as
young, and an unsafe journal folder blocks. Once a saved route has been over for 12
hours, no task blocks, whatever the journal looks like. No client of Farol serves
those tasks then and none can be given one. The journal stays on disk and nothing is
sent again.

After those checks the normal NEW connector/MCP/proxy shutdown must confirm its
owned processes and handlers ended. The external Codex daemon is never stopped.
Workspace grants, task selection, route, credentials and the selected ChatGPT
app remain saved. A failed drain does not launch the updater helper. Later does
not enter this drain at all.

For automatic installation, an open embedded ChatGPT document is admitted only
after a fresh public-DOM observation of an empty usable composer, a visible
enabled Start voice mode
control, and no enabled Send control. Disabled Send alone does not establish
voice readiness; an absent, renamed, disabled or ambiguous voice entry control
leaves admission unknown. Native CSS visibility includes opacity and ancestor
visibility. The entry control must intersect the current viewport and own a
hit at the center of that intersection; clipped or covered controls cannot
supply the positive idle signal. Missing native visibility or hit-test support
also leaves admission unknown. Active
responses, voice sessions, drafts, attachments, popups, pending navigation and
unrecognized controls refuse admission. The observation returns a classification,
never composer or conversation text. Desktop hides the browser views and holds
their native keyboard/mouse input fence while update admission is reserved.
After initial idle proof, the route acquires its own acknowledged debugger pause
and repeats the content-free DOM inspection through `Runtime.evaluate`. A quiet
document receives one inspector `void 0` evaluation so the pending pause has a
statement to stop on; its command reply alone never proves a paused page. The pause
holds ordinary page scripts and their queued timers through asynchronous package
preparation, record writes and helper handoff. An existing debugger or DevTools,
unconfirmed pause, unexpected resume or detach is uncertainty, never idle. No
other debugger session is detached or adopted. Confirmed refusal resumes the
page once before releasing admission; unconfirmed resume keeps admission fenced
until normal Quit and reopen. This returns `UPDATE_BROWSER_RELEASE_UNCONFIRMED`
when no helper is outstanding, not an unknown helper handoff or an offered
recovery operation. Admission and connector restart remain fenced in that
lifetime, with no repeated resume or detach command. An independently unknown
preparation outcome retains its original uncertainty. Ordinary activity probes are not queued into the
paused renderer. The
same document generation and URL are rechecked after package verification and
again after copying, before durable helper dispatch. A failed observation or
late state change attempts to release admission without launching the helper.
Only confirmed release restores normal admission. Standalone
browser windows remain unqualified by this embedded-only path.

If preparation is refused after a confirmed connector drain, Desktop restores
that previously running connector once, after releasing update admission. The
drain revision and runtime binding must still match; changed settings, unknown
stops and previously idle connectors are never repaired implicitly. This uses
the normal connector start, which rechecks executable identity and current
grants, without replaying a task or verification Send. A dispatched or unknown
helper handoff retains admission and does not enter this abort recovery.

A confirmed update drain preserves a previously ready, generation-bound
Computer-only runtime as unreachable with `CONNECTOR_UPDATE_DRAINED`. It removes
live attachment proof. After a confirmed clean shutdown, the production app may
use the existing startup admission to verify the saved executable and start one
new connector generation. Explicit Stop, crash or unknown shutdown, pending
edits, changed grants, unknown connection outcomes and selected Codex routes
continue to exclude automatic resume. Historical completion is not live proof;
fresh readiness must be established. No Send or verification challenge is replayed.

Electron's ASAR filesystem must not reinterpret release bytes. The supervised local archive copy
port uses Electron's `original-fs`, and trusted verifier/readback subprocesses use
`ELECTRON_RUN_AS_NODE=1` plus `ELECTRON_NO_ASAR=1`. The ordinary application keeps
its normal filesystem semantics.

Before discovery and again before update preparation, the measured installed tree
must match durable accepted-package evidence. The first generation uses the normal
installer's private promotion receipt; later generations use the reconciled update
receipt and its exact source/target digest. Version and build labels alone cannot
turn modified installed bytes into an accepted predecessor. Missing, redirected,
malformed or mismatched evidence blocks preparation without launching a helper.

### First-launch adoption (user slot at the first check; shared slot at startup)

A copy that was downloaded and dragged into `~/Applications/Farol.app` has no
private promotion receipt and no update receipt. Instead of refusing every check
with `UPDATE_SOURCE_IDENTITY_UNCONFIRMED`, `discover()` adopts one baseline, and
only when `readAcceptedSource()` fails with exactly `UPDATE_BASELINE_ADOPTION_REQUIRED`.
That error means: no `last-update.json`, no closed-repair receipt or journal, no
`<slot>.receipt.json` and no `adopted-baseline.json`, in the user slot. "No" means
the name does not exist (`ENOENT`). A file that exists but holds JSON `null` is
present, keeps the pre-adoption behaviour for that evidence and is never adopted
over. Writing at the first check belongs to the ordinary desktop runtime in the user
slot only. The shared `/Applications/Farol.app` slot adopts once, at startup (below),
and its runtime only reads a valid record; it never looks up a release or writes one
itself. The supervised runtime neither looks up a release, nor writes, nor
reads `adopted-baseline.json`, and behaves exactly as before adoption existed.

Adoption runs these steps and writes nothing unless all of them pass:

1. The running build must be clean, carry a `buildVersion` and use the
   `github-stable` or `github-owner-beta` channel.
2. `findGithubReleaseManifest` reads the fixed releases catalogue and the single
   non-draft release whose version equals the running version, under the same size
   and provenance checks as discovery. A catalogue with no short page is incomplete; a
   duplicate exact version is invalid; an unpublished version is
   `UPDATE_ADOPTION_RELEASE_NOT_FOUND`.
3. The published manifest must describe the running build: `buildId`,
   `sourceCommit`, `sourceTreeDigest`, `version`, `buildVersion` and channel,
   else `UPDATE_ADOPTION_RELEASE_MISMATCH`.
4. The installed tree is measured with the existing slot helper. Its digest and
   build must equal the manifest's `artifactSha256`, `version` and `buildId`,
   else `UPDATE_ADOPTION_TREE_MISMATCH`.
5. The runtime creates `adopted-baseline.json` next to `last-update.json`
   (`farol.adopted-baseline/1`: `slot`, `userData`, the full manifest and
   `adoptedAt`) through the existing private record writer: one atomic rename
   publish. A crash before the rename leaves only a stray temporary file and no
   record, so the next check adopts normally. The app is single-instance, and a
   concurrent writer can only publish an equally validated record for the same
   running build and slot, so the last writer wins safely. A record that already
   describes the running build is accepted by `readAcceptedSource()` and never
   rewritten.

A network failure is `UPDATE_ADOPTION_NETWORK_FAILURE` and records nothing, so a
later check tries again. After adoption, `readAcceptedSource()` re-validates the
record on every use: the manifest must parse, the slot and profile must match, and
the manifest must still describe the running build. A record that does not parse,
has an invalid manifest, or names another slot or profile is tampered or foreign:
it is `UPDATE_SOURCE_IDENTITY_UNCONFIRMED` and is never adopted over. A valid record
for this slot that describes another published build is superseded, for example
when the recipient installs a newer published build over the slot by hand. The
runtime then raises `UPDATE_BASELINE_ADOPTION_SUPERSEDED` and runs the same
adoption in the user slot: lookup, manifest match and tree digest must all pass
first, and a failure leaves the old record untouched. Only then is the record
replaced atomically, and only if its bytes still equal the superseded record that
was read. A record that changed in between belongs to a concurrent writer and is
validated as found. A record that already describes the running build is never
rewritten. A settled `last-update.json` normally takes precedence over the
adopted record, and an owner promotion receipt takes precedence over adoption.
For the shared slot, a newer manually copied build may instead be adopted after
the previous completed OTA, its operation binding, journal and exited helper
have been confirmed. Pending restore, download, cleanup or repair evidence still
blocks this path. The new build must match its published manifest and full tree.

Adoption is trust on first use. It establishes that this copy equals the build the
GitHub release for its exact version published at the time of the first check. It
detects a corrupt or partial copy, the wrong version, and later drift of the
installed tree. It does not detect a deliberately tampered download, because the
manifest comes from the same account and channel that served the download.

#### Shared slot: adoption at startup

A recipient who drags Farol into `/Applications/Farol.app` has no promotion
receipt, so the ordinary shared-slot startup (`observeSharedSlotStartup`, run
in admission, after Electron is ready and before any backend binary is spawned)
used to find no accepted baseline and exit with `DESKTOP_STARTUP_FAILED`,
showing the user nothing. AttestedCore's immutable-tree contract needs the
baseline before the private resource image is captured, so this slot adopts at
startup, not at the first check.

Ordinary startup enters adoption inside the final branch that reads
`/Applications/Farol.app.receipt.json`, after the `ready.json`, `last-update.json`
and closed-repair branches. It requires a clean build with a `buildVersion` on the
`github-stable` or `github-owner-beta` channel, and every other piece of baseline
evidence to be truly absent (`ENOENT`): the receipt, `last-update.json`, the repair
receipt and the repair journal. A present file, even holding JSON `null`, keeps the
pre-adoption refusal. A `ready.json` that is a genuinely valid retained download with no
operation or preparation (the record the updater itself accepts:
`parseRetainedGithubReleaseManifest` ok, so a valid release manifest and a
non-empty handle) does not block adoption: the recipient may quit between
downloading and installing an update, and that must not strand the copy. A
malformed one refuses startup as before, and a `ready.json` with an operation is
handled by its existing branch. A present adopted record that cannot be read or
decoded (malformed JSON, unknown or missing fields, wrong type) is tampered and
fails with exactly `UPDATE_ACCEPTED_SOURCE_UNCONFIRMED`.

For a newer manual replacement after a completed or rolled-back OTA, startup
may reach this adoption path despite the old receipt and `last-update.json`
after validating the terminal outcome, recorded running build, slot binding,
journal and helper exit. A rolled-back receipt must name the original source
build and have a matching `rolled_back` journal. It retains the old records;
an incomplete or unconfirmed operation still refuses. A plain retained
download may be retired by the updater after the new build is accepted. The
updater uses the accepted adopted baseline for the new build. When a later OTA settles, it
attempts to retain the previous receipt in that operation's
`settled-receipt.json`. The archive is best-effort: a conflicting file or I/O
failure is logged and does not change the independently verified OTA outcome.

1. A valid `adopted-baseline.json` in the private root, with
   `slot === "/Applications/Farol.app"` and the running profile, supplies the
   expectation. The network is not touched. A user-slot record is not valid here,
   and a shared-slot record is not valid for the user slot.
2. A record that does not parse, has an invalid manifest or names another slot or
   profile is tampered: startup fails with `UPDATE_ACCEPTED_SOURCE_UNCONFIRMED`, as
   before, and never adopts over it.
3. With no record, or a valid record that describes another published build
   (superseded, for example by a newer release dragged over the old copy), startup
   builds the transport with `createGithubUpdateTransport` (plain Node https, which
   works before Electron is ready; its package verifier is never used) and runs the
   same lookup and manifest match as above, failing with
   `UPDATE_ADOPTION_NETWORK_FAILURE`, `UPDATE_ADOPTION_RELEASE_NOT_FOUND`,
   `UPDATE_ADOPTION_RELEASE_MISMATCH` or another `UPDATE_ADOPTION_<CODE>`.
   A published manifest of a newer release format than this build parses is reported
   as `UPDATE_ADOPTION_RELEASE_MISMATCH`, never as a match.
4. It measures the installed tree in-process and requires its digest to equal the
   manifest's `artifactSha256`, else `UPDATE_ADOPTION_TREE_MISMATCH`, before any
   capture.
5. The expectation is `{digest: manifest.artifactSha256, version, buildId}`. It
   comes from the manifest, never from the slot being measured. The existing
   `captureInstalledExecutionSnapshot` runs with that `expectedDigest`.
6. Only after the capture succeeds is `adopted-baseline.json` written, with
   `slot: "/Applications/Farol.app"`, through the same atomic private record writer
   into the profile's updater root. Nothing is ever written under `/Applications`.
   A superseded record is replaced only if its bytes are unchanged; a record that
   another writer published meanwhile must describe this build, else startup
   fails. A failed write is the closed failure `UPDATE_ADOPTION_RECORD_UNWRITTEN`.

Any failure writes nothing. Every startup failure is shown natively with its
code, since the process has no main window yet, then the process exits 1; there
is no retry loop. Admission runs after Electron is ready, so its failure is a
message box that does not hold the process: a second launch is still answered,
and the exit follows its dismissal. On macOS the splash closes before the box
opens. Only a failure before Electron is ready is the modal error box. These four (network, release not found, tree mismatch,
release mismatch) and a few others have their own words; any other code gets a
general text, and the developer's remedy stays on stderr. A window that fails to
open after startup is said the same way, with its code, and Farol keeps running. A launch beside a running
update (`STARTUP_PROMOTION_BUSY`, `UPDATE_HELPER_EXIT_UNCONFIRMED`) shows nothing
and leaves at once, so that it does not stand in the way of the new version. A
second launch of the app says why it left, as described above, unless the running
one answered `reopen-failed`.
Either waits for a person, so a non-interactive launch (`FAROL_E2E=1`, a set
`CI`, `FAROL_NONINTERACTIVE=1`, `--owner-background-only` or
`--preview-window-mode=hidden`) gets none and exits at once, with the same stderr
report.
Once the app is running, the shared-slot updater accepts the same valid record in
`readAcceptedSource()` and reports no `UPDATE_SOURCE_IDENTITY_UNCONFIRMED`.

The record lives per user, in `~/Library/Application Support/io.github.legrch.farol/
installed-updates/`. The first launch needs the network; later launches read the
record offline. Adoption is trust on first use, as above. One limitation is
unchanged: a second macOS user cannot launch a shared copy owned by another uid,
because the immutable execution snapshot and the slot ownership checks require the
launching user to own the slot.

A durable ready record binds the verified archive to an operation before helper
dispatch. Only the helper's exact readiness acknowledgment permits normal Quit.
Unknown acknowledgment or completion never permits another apply. The engine
starts the helper of an ordinary update, in one operation (`delivery.launch`),
and holds its child handle while the engine lives, including after a process
metadata readback failure. When the engine ends, the helper goes on: the durable
record names it, and the launcher keeps its life. The engine asks the launcher
whether it can keep a helper before it hands an installation to the desktop, and
again right before the start: a lost launcher is
`UPDATE_HELPER_LIFETIME_UNAVAILABLE`, with nothing released, staged or written.
The actual helper PID is persisted on the spawn
event, before sending the request bytes or waiting for readiness, then
enriched with its start time.
Failure or timeout while recording closes only the unsent pipes; it never sends
a late request or changes an unknown result into permission to relaunch. An
unavailable start time remains null, never invented:
a present PID or failed process observation cannot prove that helper exited.
Only confirmed termination plus an absent journal, unchanged source and exact
staged target (with no predecessor/failed copy) can reconcile a pre-mutation
exit. That restores a deferred ready state without launching another helper.

Before the bundled Go helper allocates ZIP entries, the extractor bounds central-directory
metadata and counts its actual records. This channel accepts single-volume,
non-ZIP64 archives with at most 16 MiB of central-directory metadata and 1 GiB
of expanded content. The app tree's entry/depth bounds also precede extraction
and stay within the installer's limits.

The archive helper is an attested, offline-built native executable. Its resource
filename remains `update-archive.py` for package compatibility; it is executed
directly, not through Python. The package includes its Go and Unicode dependency
notices. The React/Go Dev's external Computer file route now uses Go. The install/swap
helper is the attested Go `farol-backend` too. For an ordinary update the engine
qualifies its own executable in the execution image and spawns
`run-live-release-helper`. Only the maintainer's supervised controller still goes
through the desktop's launcher: `selectUpdateHelper` picks the helper from the
verified execution image and spawns `run-closed-release-helper` under a
transferred promotion lease, or `run-live-release-helper` without one. A build without the compiled Go core refuses
apply and restore with `UPDATE_HELPER_GO_CORE_REQUIRED` before any admission, copy,
binding or process and must be updated by hand; a Go capability that fails to qualify
refuses with the existing not-started outcome. Neither ever falls back to Python, and slot-binding publication has no Python path
either. `update_helper.py` stays in the tree and package under the
[bridge rule](installed-update-helper.md#retiring-the-python-helper-bridge-rule). The
supervised maintainer controller uses the accepted target package's own Go declaration
and build identity exactly as the full package verifier checked the bundled binary
against them, captured once by the resource observation inside its tree-digest
fences (`captureSupervisedUpdateResources().goCore`); every later observation must
verify the same value, and nothing re-reads them from the package path. It refuses
before the predecessor quits when there is none. These source changes do not
replace the installed 0.1.11 app.

A pre-readiness refusal is retryable only after that same helper's classified
terminal exit confirms it never crossed the mutation handoff. The app rechecks
the unchanged slot/journal, preserves the refusal receipt, clears only that
pre-mutation intent and releases admission. Before removing the redundant staged
app it durably changes the dispatch intent into the existing preparation cleanup
phase. The small refusal receipt remains outside the copy directory. Interrupted
cleanup stays blocked in that lifetime; startup can reconcile this proven
pre-mutation preparation without requiring already-removed target bytes.
A missing, timed-out or conflicting
terminal result remains unknown and never permits a substitute helper.

A confirmed `not_started` launcher result is separate from an unknown no-PID
outcome. Only the launcher's pre-spawn preflight result or confirmed terminal
native exec failure can establish that no helper existed. Apply rechecks the source and absent journal, records the refusal,
then durably transitions to preparation cleanup before reclaiming its copy. An
interrupted cleanup is reconciled on startup without dispatch. A lost proof or unknown close
remains blocked; no-PID alone never permits another attempt.

Normal Quit cancels this updater lifetime's HTTPS requests and waits through the
existing bounded quit drain for download cleanup or durable retention. A completed
verified archive is retained even after its UI closes. A missed drain deadline
records the updater as unconfirmed; it never claims cleanup succeeded.

If the ready-record write fails, an observed absent ready record plus the exact
download intent permits reclaiming the already-owned extraction/archive before
clearing the intent. Only confirmed cleanup reports a retryable persistence failure.
A possibly committed ready record or uncertain cleanup retains the recovery fence.

A rejected download releases its extracted stage and archive bytes before the
download intent is cleared. Archive cleanup opens the issued file without
following links, checks its descriptor identity, and truncates that descriptor;
it never unlinks a path after a metadata check. One empty archive slot is reused
within the updater lifetime, preventing rejected checks from accumulating large
archives. A substituted entry stays untouched. Unknown cleanup preserves the
intent and blocks another download.

The ready record is committed before retention disposes the extraction, so a crash at that boundary still identifies the exact archive. For a Restart through the engine, Go records the preparation and the verified bundle's device, inode and birth time in `stagedIdentity` before moving it. The exclusive rename uses the held extraction and operation directories, syncs both parents and measures the staged tree through its pinned descriptor. A conflicting destination, cross-device move or uncertain result never falls back to copying. The archive stays available for a fresh verification after confirmed cancellation.

The desktop receives no extraction path. It reads the exact preparation by digest, preserves the temporary identity through dispatch and confirmed refusal, and omits it from settled receipts. A manual downgrade during an unfinished operation leaves the older reader blocked until this version reconciles the evidence. For supervised local archives the controller calls `place-verified-update`. Go checks the ready digest, binding, extraction lease and staged identity under the update claim, then moves the bundle exclusively between the held directories. Recovery of that preparation requires the installed source, an exact slot binding, no helper identity and no journal. Cancellation during a live restart allows only the binding and an optional `staged.app`. Startup also accepts the helper log. Farol re-verifies the retained archive before offering it again. Dispatch is a separate durable transition. An uncertain dispatch stays fenced.

Desktop captures the private execution image before preparation. A failure at
that step cannot leave a dispatch record waiting for a helper that never ran.

Live cancellation requires the whole saved identity. Startup accepts another
device number when the inode and birth time agree, because macOS may number the
same disk anew at a boot. A preparation without a saved identity can only be
closed when its copy is absent; a present copy stays. Go clears children through the open bundle and checks the binding and remaining
entries again after syncing the parent. A mismatch preserves the ready record
for reconciliation. The final empty-directory removal relies on exclusive
profile ownership because the name check and removal are separate calls.

After the final browser check, the desktop sends one `launch` with the operation
ID, the digest returned by preparation, the private image of the running build,
its own PID and start, whether Farol stays closed, and an absolute deadline.
Everything from there to the answer is one engine operation under the update
lock ([launch.go](../apps/engine/modules/release/app/services/delivery/launch.go)):

1. It checks both builds, the binding, the staged directory and the absence of a
   journal or restore, and changes the preparation to an operation. This starts
   no process.
2. It starts the helper and records the original PID and then its observed start
   time. Each write requires the previous digest, binding and staged directory
   identity.
3. It has the desktop launcher keep the helper alive, looks at the record once
   more and only then sends the request, which carries the prepared device, inode
   and birth time. The helper checks the directory before its first journal write
   and again before exchange.
4. It answers `accepted`, `blocked` or `unknown`.

A failed spawn record prevents the request from being sent. These checks rely on
exclusive profile ownership; they cannot make two filesystem calls atomic
against a separate writer.

`accepted` lets the desktop quit. `blocked` carries the digest of the record that
offers the update again: the helper provably never started, or exited after a
refusal before any change, and the engine recorded the refusal, made the
operation a preparation again and reclaimed the witnessed copy. Only that answer
releases admission. `unknown`, and an answer that never came, keep it; nothing
is launched a second time, and the next start settles what the records say. The
code beside an outcome is for the message and decides nothing. The supervised
importer has no engine and still starts its helper itself.

The supervised importer records the verified bundle identity before calling
the attested Go command `place-verified-update`. Under the profile claim the
command checks the ready digest, binding, extraction lease and bundle, then
moves only the bundle between held directories without replacing a target.
It checks the contents again after the move. A conflict or missing reply
blocks dispatch and preserves evidence. Recovery can clear an absent copy,
but an existing copy requires the original durable identity even at startup.
A helper that provably never started leaves a preparation, not a dispatch, so
the next start can end it without waiting for a reboot.

A ready update keeps only its archive during Later. Successful verification
extractions are released after retention, cold verification and staging in the
helper's operation directory. Explicit Restart re-verifies that same archive.
Unconfirmed extraction cleanup creates a durable obligation and blocks another
verification or helper. At most two abandoned verification directories may be
present before the verifier refuses another allocation; the verifier itself
never deletes a stage to free capacity. Abandoned stages are reclaimed at
startup, by lease, as described under Extraction leases and startup reclaim.

An interrupted unlink of the download intent is reconciled only when its exact
build/checksum matches a durable ready record and fresh package verification
succeeds. A mismatched intent or missing ready record remains blocked. No network
request, task or helper is repeated during that reconciliation.

After the running package and predecessor are reconciled with a settled operation,
the archive is reclaimed through its bounded, checksum-verified descriptor. A
zero-length archive reconciles a completed truncation after interruption. Only
then is archive release recorded in the durable receipt. No
workspace or settings are reclaimed.

At startup the updater reads the same operation journal and measures the
installed application. It does not launch a helper while rendering or silently
download a replacement. Known source or target content settles automatically after
confirmed helper exit, as described above, without a helper or a Quit; profile
data is preserved. The startup guard observes the original helper's completion
before acquiring the startup lease, including an apply that put the source back.
Unknown launch outcomes remain fenced and are never replayed.

Once dispatch intent requires admission to remain held, the runtime retains the
admission handle itself, including its kernel lease, until the process exits.
Returning an unknown result or closing the updater during Quit does not release
that fence. Confirmed pre-mutation refusals still explicitly release admission.
Disposable host tests force garbage collection and verify that a separate process
cannot acquire the real lease after an apply returns or closes.

A rolled-back or cancelled build is not automatically offered again. This
lifecycle never modifies workspaces/settings to make an update admissible.

### What a settled update leaves

Farol keeps no earlier version. The old application stays for as long as an
update can still need it: the helper puts it back when the new one does not match
(`rolled_back`), and an interrupted exchange is settled from what is there. When
the new version has started and its operation is settled, the Go core deletes what
is left, in the background of that start. The desktop asks for it
(`release.delivery.begin`, kind `sweep`) and says only what it alone knows: where the
Codex configuration is, its own build and, if the core asks, the measured digest of
that build. A call handles at most one image. A Restart, or a Quit that installs, ends
the call under way (`release.delivery.cancel`, kind `sweep`), waits for its end and
lets none begin after it: a listing or a reading ends at once, a removal after the
present entry, and the next start does the rest. This comes before anything of the
desktop is let go for the update. The core answers only when no sweep runs, and is not
asked when the last call has already said so. Without an answer the update is refused
(`UPDATE_WORK_PENDING`), the window stays as it is and no helper starts. What goes:

- `previous.app`, `staged.app` and `failed.app` of every operation with a
  finished journal, which includes those that 0.5.24 to 0.5.34 kept;
- captured execution images other than the one this process runs from.

Journals, receipts and logs stay; they are small and say what happened.

Nothing goes while an update, a download, a cleanup or a restore of an earlier
version is open, nor from an operation whose journal is missing, unreadable or
unfinished. An image stays when it is a link, another user's, wholly or partly on
another volume, in use by a process, named by the saved configuration, or on a disk
that does not say when an entry was made.

A name is no permission, and neither is a layout. An image goes only if its whole
content, read again right before, has the digest that Farol recorded for it
(`farol.tree-digest/v2`):

| Image                                           | Its digest is                                                   |
| ----------------------------------------------- | --------------------------------------------------------------- |
| `installed-execution/<digest>`, its `Farol.app` | the name of the folder                                          |
| `<operation>/previous.app`                      | the journal's `source`; its `target` if the update was put back |
| `<operation>/staged.app`                        | the journal's `target`; its `source` if the update completed    |
| `<operation>/failed.app`                        | the journal's `target`                                          |
| `<operation>/launch-Farol.app`                  | the journal's `target`                                          |

This is so in every version since 0.5.24. The second case of `previous.app` and
`staged.app` is a helper that ended between an exchange and the rename after it: the
next start settled the operation by what is installed, and the other application is
still under the name it had. `launch-Farol.app` is from the Python helper only.

Anything else stays, with one line in the log: another file, a missing one, one that
cannot be read. Such an image is measured again at every start. A `.DS_Store` file is
allowed beside `Farol.app` in a capture, where the digest does not reach, and nowhere
else. That keeps for good what the updater itself refused after the exchange: its
`failed.app` does not have the target's content. An interrupted preparation has no journal.
The engine reconciles it separately, using the binding and the recorded
identity of the staged application when present. An image with more
than 10,000 entries stays too. All of this is asked for each image again, right before
it is taken away. A start that finds nothing to remove lists no processes and measures
nothing.

The core opens the folder of updates once and reaches everything from there, by
descriptors and without following a link, and enters nothing that is mounted there: on
Linux the kernel refuses that (`openat2`), on macOS the number of the volume tells.
While the content is measured, every entry is listed by path, kind, inode and birth.
Before the image is renamed to `.spent-<32 hex digits>`, a record of the same name with
`.json` is written beside it, synced and only then given that name
(`farol.image-removal/1`: which folder, which object, both names, and the list). The
rename replaces nothing, and the renamed object is compared with the record: another one
gets its name back.

The removal, fresh or after a crash, takes an entry only if the list has that very one.
A missing entry is fine. An added or exchanged one ends the removal, and all that is
left stays with its record. Before each entry, each rename and the end of the record,
every folder above, up to the folder of updates at its own path, is still where it was
found; one that was moved away takes the rest and the record along. The record itself is
one object: it is published, read, and taken away only while the same file has the same
bytes. An entry that cannot be removed does not keep the others. A whole record of this
folder without a retired image has nothing left to allow and goes; any other doubt, such
as a torn record or a `.spent-` name without one, stays. Something that has the first
name again takes the references to that name only if it is a folder of its own; through a
link they still mean the retired image.

Not defended is a change between the last look at one entry and its `unlink`, and one
that writes into a listed file after it was measured.

A failed deletion shows no error, blocks neither another image nor an update, and is
tried again at the next start.

### Restore records of earlier versions

Versions up to 0.5.34 could go back to the predecessor or ask the helper to
finish an update, and wrote `restore-pending.json` first. Nothing writes that
record any more, but one that was cut short is still read, and settled only by
evidence. If its helper is confirmed ended, the installed content decides as for
any other operation, `restore-exit.json` says when the helper had changed
nothing, and the record is removed. A record that says its helper never started
is removed when journal and installed build are as it recorded them. A helper
that is not named, is alive or cannot be observed, another installed build, or a
record that cannot be read keeps recovery fenced: the update shows as unfinished,
and no new update starts. Nothing is launched to resolve it. A null start time
permits settlement only when the recorded PID is confirmed absent.

### What these tests show

These source tests exercise ports and disposable filesystem state. They are not
proof of a public GitHub download, installed N-to-N+1 upgrade, native relaunch,
or configuration preservation on the owner's live installation. Those require
separate release/update receipts from the accepted packaged candidate.

`tests/integration/update-kills.test.ts` and `update-kills-together.test.ts`, the
second for the kills of both processes, run a whole update on Linux: the
desktop's own startup, updater and Quit as a process of its own, the real Go
engine, the real Go helper over an app in a disposable `~/Applications`, and a
GitHub that is a folder. They kill the app, its engine and the helper, one kill a
machine: at every record the helper writes and every move it makes, at every write
of `ready.json`, and with part of the archive received. A step that the app or its
engine repeats is killed the first two times only, and what a sync or an acknowledgement adds is not tried, since a
killed process loses nothing that it wrote. The owner then does only what the
window offers. Every machine ends on the new release, or on the old one behind an
unknown outcome in three windows: between the first lease being written and being
named (its extraction is given up after a day, see Extraction leases and startup
reclaim), while an extractor is started (see Residual risk
below), and between the dispatch intent in `ready.json` and the first record of
the helper's PID. In the last one the start says `UPDATE_HELPER_EXIT_UNCONFIRMED`
and starts no second helper until the Mac was restarted (see A restart that did not
begin). The suite also gives
the engine an archive with another digest and one that is cut, and starts a second
Farol over a profile whose engine is in the middle of a download. The Go binary is
built with the `farol_linux_desk` tag (`pkg/trace`), which has no effect on a
macOS build and which the product's build refuses; the suite vets the seam and
runs its tests first. Codesign, `open`,
`renamex_np`, LaunchServices and `lsof` are stand-ins or absent there, so none
of them is shown by it.

## Why a check or a download stopped

A check or a download that ends without a result to recover says its cause and
one next step. Nothing was installed by it.

| Code                        | Cause                                               |
| --------------------------- | --------------------------------------------------- |
| `UPDATE_NETWORK_FAILURE`    | GitHub could not be reached or answered an error    |
| `UPDATE_INTERRUPTED`        | the connection stopped before everything arrived    |
| `UPDATE_DOWNLOAD_TIMED_OUT` | the download passed its 15 minute limit             |
| `UPDATE_RATE_LIMITED`       | GitHub's 429, or its 403, limit                     |
| `UPDATE_RELEASE_WITHDRAWN`  | 404 for a release file the catalogue named          |
| `UPDATE_CHECKSUM_MISMATCH`  | the bytes differ from the manifest; removed         |
| `UPDATE_DISK_FULL`          | no room in the transfer, extraction or saved record |
| `UPDATE_STAGE_UNAVAILABLE`  | this Mac's update folder or a record in it failed   |

The limit's end comes from `Retry-After`, or `X-RateLimit-Reset` when nothing
remains; without either it is one minute, and never more than one hour. The
updater asks GitHub nothing before it, for an explicit check too. It is held in
memory: a restarted Farol asks again. The extractor reports only that it could
not read or write and removes what it wrote, so that failure with less free space
than four times the archive is taken for a full disk.

A ready update that a full disk stops at Restart, in its check or in the copy
beside the slot, is kept and says `UPDATE_DISK_FULL`; it is checked again after
Farol is reopened. A startup that a full disk stops shows the full-disk notice
(`DESKTOP_DISK_FULL`), also when it was recording the adopted copy. The window says that Farol installs a
ready update by itself only while the updater's timer will.

## Prepared external transition

A maintainer replaces an installed Farol from outside the app with one command
of the engine that is inside the package to be installed:

```
<package>/…/farol-backend apply-closed-release --input <absolute JSON file> --sha256 <its digest>
```

It has not replaced an installed Farol on a Mac yet. Until it has,
`tooling/supervised-update.mjs` and the controller behind it stay in the tree;
they are described [below](#the-javascript-entry) and are to be removed then.

The command works on macOS, with Farol open or closed, and never starts Farol
afterwards. The build ID compiled into it must be the one of the selected
target. It opens every file by itself: there is no supervisor, list of approvals,
attempt file or inherited descriptor.

**Input.** The file is absolute, regular, with one link, owned by the user, without
rights for others and at most 32 KiB. It is read once and compared with `--sha256`
before it is parsed. Its members are `artifactFile`, `appPath`, `expected`
(`version`, `buildVersion`, `buildId`, `sourceCommit`, `sourceTreeDigest`,
`artifactSha256`), `expectedSource` (`digest`, `version`, `buildId`),
`archivePath`, `manifest` and `recoveryParent`. A duplicate or unknown member is
refused, and so is `replaceReady` (`UPDATE_REPLACE_READY_UNSUPPORTED`): the
command does not replace a ready update yet. The home comes from the account
database, the profile ID from the pinned `profile.json`, and the slot from where
Farol is, `/Applications` or `~/Applications`. Farol in both places is refused.

**Order.** Up to the Quit only the promotion lease and the private copy are made.

1. The package, the artifact file, the archive and the recovery parent (existing,
   0700, owned by the user, below no folder that others can write to) are checked
   and may not overlap each other, the profile
   or the slot. The target is copied into a new private directory below the
   temporary one and verified there.
2. The profile and the installed source are measured. The source must be
   `expectedSource` and older than the target.
3. The promotion lease is taken and held to the end.
4. A pending update, exchange, repair or cleanup, a replacement by maintenance
   (`installed-replacement.pending`, which is neither read nor removed), and saved
   work that needs a running owner, refuse.
5. `prepared` is reported with the recovery ID and location. The archive, the
   records, the source, the recovery parent and that there is only one installation
   are checked again.
6. If `running.json` names a live desktop, its process is measured and confirmed
   and gets **one SIGTERM**. The marker must be of this boot of the machine, and
   the kernel must name an executable inside the selected Farol.app; both are asked
   again just before the signal. It has 120 seconds to exit and to leave a new, drained
   quit receipt. A marker whose process is gone or is another one refuses. Without
   a marker nothing is signalled.
7. The profile's lifetime lock is claimed, again and again only until the end of
   those 120 seconds, because an engine ends just after its desktop. An engine that
   runs without a desktop therefore refuses. A claim won
   after that end is given back. A Farol that was closed already gets one claim.
   The slot, the Computer drain and the delivery claim follow, and the checks of
   step 4 and the search for a second installation are repeated under them.
8. The closed app and profile are preserved, the archive is imported, and the
   original helper is dispatched, joined and compared with the slot, as below.

Every other lock is asked for once. The command holds the profile, the
promotion lease, the slot and the delivery claim until the helper has ended and
the final checks are over, so no desktop can start in between. If the command
itself dies, the helper goes on under its inherited duplicates of the profile
claim, the Computer drain, the lease and the slot.

A command that dies before the dispatch leaves no lock. Before the Quit nothing has
changed, and before the Computer drain the next command finds a closed Farol. The
drain is a directory, `execution-fence-mutation.lock`, and outlives its command:
from then on every closed update is refused with `PROMOTION_DRAIN_REQUIRED`, and
the saved pair stays. Only an ordinary start of Farol reclaims it. Start Farol
once; after that another closed update can proceed. An installation whose outcome
is unknown is never repeated by itself.

From the run marker on, the desktop remembers a SIGTERM that comes before its Quit
is ready, and quits in the ordinary way as soon as it is. An installed Farol from
before this change can still end during its startup without a quit receipt: that
outcome is `unknown`.

**Outcome.** Progress goes to stdout as `farol.closed-update-progress/1` lines
(`prepared`, `quitting`, `installing`), then exactly one
`farol.closed-update-result/2` line with `status`, `code`, `operationId`,
`buildId`, `artifactSha256`, `recoveryId` and `recoveryLocation`.

| `status`          | exit | meaning                                                                                                         |
| ----------------- | ---- | --------------------------------------------------------------------------------------------------------------- |
| `verified_closed` | 0    | the target is in the slot and Farol is closed                                                                   |
| `refused`         | 2    | the installation is unchanged; `code` says why. Farol may have been closed when the refusal came after the Quit |
| `unknown`         | 3    | nobody can say; the command does not retry, repair or clean anything                                            |

A desktop that does not exit or whose closure is not proven is `unknown`. So is
every failure from the first write on, except a refusal that the helper itself
proves. A Computer drain that was not certainly taken or given up is `unknown`
too, whatever follows. A code never carries an error text, a path or file content. If stdout is
closed or not read, the update goes on and the exit code is 3. The private copy is
removed once the command has returned an outcome that is known. The saved pair always stays.
After `UPDATE_HELPER_REFUSED` the prepared update stays too, and another closed update
is refused with `UPDATE_EXISTING_OPERATION_REQUIRES_REVIEW` until an ordinary start of
Farol has settled it. A recovery folder without room for the pair is refused as
`UPDATE_DISK_FULL` before the Quit. If the room is gone only later, the outcome is
`unknown` with that code.

### The JavaScript entry

`tooling/supervised-update.mjs` is the entry that the command replaces. It is
composed with the existing installed updater and has been compiled and exercised
with `--help` outside the checkout only. Its launch adapter for a Go child
(`tooling/supervised-update-launch.mjs`) speaks a descriptor protocol that the
engine no longer has; the controller never used it.

One private, hash-bound selection names the exact source, target, manifest and
local archive. The controller attests resources without executing candidate code,
checks the measured predecessor and existing obligations, acquires the existing
promotion lease, and requests one ordinary Quit. Only the exact predecessor's
confirmed exit and fresh drained receipt permit preservation and staging.
An uncertain Quit, pending update intent or changed identity refuses progression.

The existing controller allows replacement only with explicit `replaceReady`
consent for the observed record digest and build ID. Before Quit it checks the
retained record and canonical archive name, rejects a repeated build, archive
or artifact digest, and verifies the selected local archive again. It reads
and hashes the retained archive in its private directory. Both immediately
before Quit and before preservation it checks the lease, the original offer
and the identity and metadata of that archive.
Go checks the bytes of both archives under the delivery claim at publication.
It holds both folders and files across the exchange, rejects reused download
IDs or handles and verifies the records before retiring the displaced record.

A lost final sync after retirement leaves the outcome unknown. A fresh start
can verify the published candidate and settle its matching pending record
without publishing again. A remaining exchange or retirement witness makes
every ordinary command refuse. Only the engine's startup settlement recovers a
single one that it recognises, and preserves the evidence of any other; see "A
retirement or an exchange that was cut off". `apply-closed-release` requires the
absence of an existing offer.

The preservation adapter copies the closed app and profile into a private root.
It retains file bytes, POSIX modes and literal symlinks under bounded inventory,
identity and readback checks. A capacity estimate precedes copying; it reserves
no disk space. The private `preservation.json` identifies the source build,
closed lifetime and pair digests without an entry inventory or profile contents.
Receipt presence alone proves neither completed capture nor permission to restore.
Partial copies and uncertain writes stay retained. The copy holds the profile's
connector key and model token on purpose, since a restored profile needs them:
nothing changes it later, and a key replaced since then has to be revoked at
OpenAI. ACLs, extended attributes,
timestamps and real installed-profile recovery are not qualified by these tests.

The existing updater imports the selected archive, retains its ready intent and
launches the same helper under the inherited lease. The controller retains the
original child before metadata recording and observes its actual terminal result;
an applying view, exit without protocol completion or lost observation is not
success. Supervised apply selects `relaunch:false`. Only a successful original
helper exit at `verified`, followed by a matching measured target slot, returns
`verified_closed`. The controller also rechecks the original closed lifetime,
absent run marker, state-root identity and unchanged Quit receipt after the swap.
That observation does not prevent a later independent app launch.
`launch_requested` and `completed` are outside this closed
transition and remain unknown to this controller. Ordinary installed updates
retain their existing relaunch behavior.

The target stays closed until recovery and state compatibility are separately
qualified. The CLI does not launch it or automatically roll back an uncertain
operation. This route does not yet implement supervised restore. The preserved
profile cannot be blindly restored over updater journals or the promotion-lease
inode; application startup and external Computer require their own checks.

Reporting failures cannot interrupt the updater's drain. The controller settles
the current step, records reporting loss and stops before the next effect where
possible. Once apply starts, it continues observing the original operation.
Final CLI reporting loss returns exit 3 without changing a known lifecycle
terminal or launching a replacement operation.

## Extraction leases and startup reclaim

A verifier extraction is `farol-update-verify-XXXXXX` in a staging parent: the
update root, or one `download-<32 hex>` directory in it. Its path used to live
only in memory, so an owner that died first (a Quit that ran out of time, a
crash) left it behind, and the cleanup marker `package-cleanup-pending.json`
never named it. The marker's handle names the downloaded archive, not the
extraction.

The engine is the owner in the app (`infra/native/verification`), and the desktop's
own process in the supervised route; both follow this section.

**Lease.** Immediately after `mkdtemp` and before anything is extracted, the
verifier writes `lease.json` (mode 0600) into the extraction. It holds the
schema, the owner pid and its process start, the archive handle, a phase, the
creation time and the time of the last revision, and one entry per extractor child (pid and process
start). The phase is `spawning` before each child is started. The child's pid
is taken from the spawn handle and written to the lease (phase `spawned`)
before anything else is awaited; its process start is read from `ps` and filled
in afterwards. Every revision is a new file renamed over `lease.json`, so a
reader sees a whole lease or none. A process start is stored as `ps` printed it
and as an epoch instant. Liveness compares instants only. `ps` prints local
time, so a text that is not exactly one instant (the repeated or skipped hour
of a clock change) is recorded without an instant and reads as `unknown`.

**Reclaim.** At every launch, before the updater reports its state, the
primary desktop process has its engine reclaim abandoned extractions. The single-instance
lock is taken before the host builds the update runtime, and a supervised
controller never reclaims. The scan covers the update root and each
`download-<32 hex>` directory, each checked by `lstat` as a real directory
owned by the current user. An entry is removed only if all of this holds:

- it is a real directory, not a symlink, owned by us, mode 0700, and a direct
  child of its staging parent;
- its lease parses and holds together: the handle is a normalized absolute
  path inside the update root, creation is not after the last update, the last
  update is not in the future beyond a small clock skew, neither the owner nor
  a child started after the lease was last updated or before its owner (two
  seconds of `ps` resolution aside), `created` lists no child and `spawned` lists at least one;
- the owner and every listed child have ended. A pid that is absent, or that
  now names a process that started later than the recorded one, has ended. A
  pid that still names the recorded process is live. A failed `ps` probe, a
  running pid whose recorded or observed start is not one unambiguous instant
  (including a child recorded without its start), or a start that is not later
  than the recorded one is unknown, and unknown keeps the entry;
- its phase is not `spawning`. A lease left in `spawning` is never removed,
  however old: a child that was started but not yet listed (the owner died
  between spawning it and recording its pid) is not stopped by its own timeout
  once its owner is gone, and a machine that slept proves nothing about it. Only
  a lease that names every child it spawned, each proven ended above, authorizes
  removal. Such an entry stays until its extraction is removed by hand; the
  update stays fenced and, for a stage of an interrupted download, recovery
  reports `UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED`.

**Identity of every directory on the way.** The update root and each
`download-<32 hex>` parent are captured at discovery as a path with its device
and inode, and the path must equal its own `realpath` (no component is a
link). Before every directory read and before every removal step, each
directory from the root down to the extraction is rechecked by `lstat` (links
not followed) against what was captured. The extraction itself is one more link: it is
rechecked right after its lease is read, so the lease is known to belong to the
inspected inode, and again before every removal step. Any change in any of
them abandons the whole parent with reason `parent identity changed`: nothing more is read or
removed beneath it, and the outcome is unknown, so the cleanup marker stays.

An entry that holds nothing at all is what a kill leaves between the `mkdir` and
the first lease, or between the removal of the lease and that of the directory.
The engine takes it with one `rmdir`, whatever its age, once it is checked like
any other: private, ours and unchanged. Only the one owner of the profile
reclaims, so no process is about to write a lease there.

Any other entry with no lease (an older build left it, or a kill before the first
lease had its name) is removed only when it is older than 24 hours and no entry in the same parent is live, unknown,
uninspectable or untrusted. A lease that is present but unreadable (corrupt,
an unknown field or schema, not a regular file, owned by another user) is kept,
reason `lease unreadable`; one that parses but is inconsistent is kept as
`lease untrusted`; neither is ever treated as legacy. Removal also rechecks the
extraction's own device and inode before each step. It removes the contents
first and the lease last, then the directory itself, and then syncs the parent.
A removal that fails keeps the entry. Node has no atomic remove-by-handle, so a
path swapped inside the interval between a check and the single removal call
that follows it is not detected; that interval is one `lstat` and one call.
Each kept entry is logged with its reason: `live owner`, `live child`,
`unknown liveness`, `spawning window`, `lease unreadable`, `lease untrusted`,
`identity mismatch`, `legacy entry too recent`, `live owner in parent`,
`inspection failed` or `removal failed`. The reclaim runs again at the next
launch; it is not retried within a session.

**A partial scan.** One classifier decides every filesystem error the scan meets
(capturing the root or a parent, `realpath`, the chain recheck, opening or
iterating a directory, inspecting an entry). Only ENOENT is benign: the path is
absent, or, in a recheck, changed, exactly as before. A changed identity is also
a change. Any other errno (EIO, EACCES, ENOTDIR on a path that should be a
directory) and a directory too large to enumerate (reported as `TooManyEntries`) are recorded
against what the scan was looking at, and make the pass incomplete. An
unexpected error on one entry (an `lstat` that fails with
EIO after its lease was read, say) does not reject the pass. The entry is kept as
`inspection failed` and shields its leaseless neighbours as an uninspectable
extraction does; an error that belongs to no one entry (a staging parent that
fails as a whole) leaves that parent unscanned. Either way the report records the
error with its entry (`errors`) and is `incomplete`. So is a pass that left any
staging parent unscanned, with or without an error: a parent that was invalid,
or changed or vanished after discovery, was never judged, and what it holds is
unknown. The one exception is an update root that is not there at all, which is
an empty, finished scan; "not there" means only that the root's first `lstat`
found nothing. A root that was seen and is gone by the next step (its
`realpath`) vanished during discovery, which leaves it unscanned. A removal that
cannot be made durable (the parent's open, sync or close fails, ENOENT included)
is an error, recorded even though the extraction may already be gone. So is any
failure that keeps an entry: an `lstat`, open, stat, read or close of its lease
that is not ENOENT (the entry is kept as `lease unreadable`), the listing of the
extraction, a removal step, the chain recheck right before one, or the lookup
that tells whether an extraction a removal step could not find is gone (each
kept as `removal failed`). A lease whose bytes do not parse is a fact about the
lease, not an I/O failure, and is kept without an error. An entry that vanishes after its lease was read is
neither recorded nor kept: there is nothing left of it. Everything judged before and
after the error stays in it, `kept` included, so a kept extraction is never lost
because a later one could not be looked at. An incomplete report is never
`complete`, so the marker stays; it authorizes no stage removal, exactly as a
pass that did not run at all; and it fences Ready recovery like a kept
extraction. A pass that rejects outright (outside a supervised controller) is
treated as an incomplete one with no root and no scanned parent. The fence is
recomputed at every launch, so it falls when a later pass completes.
Reconciling an interrupted download scans again before it removes the stage, and
a second, empty census cannot see that the first one did not finish. The startup
report is therefore passed to that reconciliation, and an incomplete startup
pass keeps the stage and the intent (`UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED`)
whatever the second scan finds. That refusal comes first, before any branch of
the removal: an absent stage and an unbound empty stage (which is only
`rmdir`ed) are refused too, since the caller would otherwise record the
interruption and unlink the intent. A lease whose handle fails to `close` after
a failed read records both errors; the close never replaces the read's.

**Time zone.** `ps` prints start times in the system zone, and Farol does not
pin a `TZ` for it (the launch manifest fixes that command's environment). A
`TZ` override in Farol's own environment changes only how Farol parses that
text, so the same process parses to a shifted instant. A shift can make a
live process look later than its recorded start, which would read as a reused
pid. To keep that from authorizing a removal, the lease records the writing
process's `TZ`, and a later start counts as ended only when the reader runs
under the same one; otherwise it is `unknown`. An equal instant is `live` and
a gone pid is `ended` under any `TZ`.

**Residual risk.** An extractor child that an owner started and then died
before listing its pid leaves its lease in `spawning`, and that lease is never
reclaimed (a machine that slept, or a child that stalls beyond any age, cannot be
told from one that exited). Such an extraction stays on disk and keeps the
update fenced until it is removed by hand. The pid is written from the spawn
handle before anything else is awaited, so the interval is the one lease write
that follows the spawn.

**Startup order.** The engine's `settle` runs, in this order: the extraction reclaim,
once; the existing preparation reconciliation (it removes an unfinished prepared
copy that `ready.json` records and no journal covers, and used to sit
unreachable behind the marker), which receives that report, so an unfinished
pass vetoes its stage removal and it takes no first look of its own; the marker
settlement, from the same report; and only then the existing
`UPDATE_STAGING_OUTCOME_UNKNOWN` refusal, if the marker still stands.

The desktop reads no record for this. It gives the slot and the build that runs,
and, when the engine asks, the accepted source, and shows the answer. Behind a closed
app the standalone supervisor leaves a present staged bundle for engine
recovery. It cannot remove a copy or settle the cleanup marker itself.

**A restart that did not begin.** `ready.json` names an operation, and the helper it
names has ended, the source is in the slot, and the operation's folder holds neither
`journal.json` nor `helper.log.jsonl`, nor anything but the binding and the copy:
nothing was exchanged. The start keeps `<operationId>-refusal.json` with the code
`helper_not_started`, puts the operation back to `preparation`, removes the
copy, drops the preparation and checks the archive again. The update is Ready with
`UPDATE_HELPER_NOT_STARTED`; the owner may confirm it again, neither the timer nor a
Quit does. That holds at every later start too: a refusal with this code whose target is
the ready package is the evidence, and one that cannot be read counts as such. A start
that was cut off in between is ended by the next one.

A record that names no helper is treated the same only if it was written more than ten
minutes before the last start of the Mac, which is room for a step of the clock; both are
instants, so no zone comes into it. Such a helper cannot have begun anything: its request
is sent only once its process id is on the disk. Otherwise the restart stays
`UPDATE_HELPER_EXIT_UNCONFIRMED`. In `/Applications` the desktop checks the running copy
before the engine lives, and admits this one case by the same facts (the source is
installed and runs, no way back is pending, the folder holds the binding and at most the
copy), so that the engine can come up and judge it in full.

**One reading of the ready record.** The engine's answer carries what a Restart needs, and
the digest of the record it admitted. The desktop does not read `ready.json` again for it.
Before the first write of a Restart the record must still have that digest; otherwise the
Restart is refused with `UPDATE_ORIGINAL_READY_CHANGED` and nothing is written.

**Ready recovery and a kept extraction.** Only a normal Quit writes the cleanup
marker, so a manual Restart interrupted after the verifier spawned its
extractor, and before the child's pid was recorded, leaves a `spawning` lease
and no marker. The verifier tolerates one existing extraction, so recovery of a
valid Ready update would otherwise verify again beside an outcome nobody knows.
It does not. When the reclaim of the same startup pass kept any extraction
(whatever the reason: a lease left in `spawning`, a live owner or child,
unknown liveness, an unreadable or untrusted lease), Ready recovery stops before
it verifies the retained package and reports
`UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED` with recovery required. The retained
package is not offered for install, nothing is deleted (the extraction, the
archive and `ready.json` stay) and the outcome is never retryable. The fence
needs no new durable record: it is recomputed at every launch from the lease, so
it falls only when a later reclaim removes the extraction, or by hand as above.
An extraction the reclaim did remove (every named child ended) does not fence.
A pass that an error cut short (`incomplete`, see A partial scan) fences as well,
even when it kept nothing: it may have missed the extraction that matters. A
supervised controller never reclaims and so never raises this fence.

**Marker settlement.** The marker's content is untrusted. It is cleared only
from the reclaim result of the same startup pass, and only after the update
root is confirmed (by `lstat` and `realpath`) to be the directory that pass
scanned, immediately before the unlink. It is cleared only when it has exactly the known keys, its handle (and any operation root) is a
normalized absolute path inside the update root, every `farol-update-verify-*`
entry in every staging parent is absent or was reclaimed (a staging parent that
cannot be scanned counts as unknown), and a named operation root holds no
`staged.app` or is itself gone. A corrupt marker, a handle outside the root, or any extraction
that cannot be proved ended keeps the fence. Marker content never selects what
the reclaim scans. Only a verified absence (ENOENT) is "no marker": a present
file holding JSON `null`, like any unreadable one, is `UPDATE_RECORD_INVALID`,
keeps the fence and is never settled, the same rule as the restore intent. A record that
is a symbolic link is as invalid.
Every update record goes through one decoder (`readRecord`) that decodes as the
repair tool's `strict_json` does: invalid UTF-8, a leading byte-order mark, a
top-level JSON `null` (every writer emits an object, and a present `null` would
be indistinguishable from an absent file) or a duplicate key at any depth makes
a present record invalid (`UPDATE_RECORD_INVALID`), so no reader that
authorizes a cleanup, an unlink or an admission can see a record the repair tool
would refuse. The marker's settlement re-reads it through the same strict reader
immediately before the unlink; a re-read that refuses keeps the marker. A NUL or
other control character in the marker's `handle` or `operationRoot` is invalid
too, which is stricter than the repair tool (it refuses NUL and backslash only).

**Retained-download records.** `download-pending.json` and `ready.json` follow
the same presence rule. Only a verified absence (ENOENT) is "no download" or
"nothing prepared"; a present file holding JSON `null`, like any unreadable one,
is `UPDATE_RECORD_INVALID`, so recovery, startup and the failed-retention
reconciliation keep the fence instead of proceeding as if nothing existed. Both
decode as strictly as the cleanup marker: invalid UTF-8 or a duplicate key at
any depth is `UPDATE_RECORD_INVALID`, not a record the permissive reader
repaired. When the ready write fails and `ready.json` may nonetheless be the
committed record (present, null or unreadable), the retention returns
`UPDATE_READY_COMMIT_UNKNOWN` with recovery required, as itself rather than
through the generic staging code: the archive and the intent are kept, and the
outcome is neither a success nor a retryable failure.

Recovery classifies that refusal as `UPDATE_RECORD_INVALID` whichever record
it came from (the update receipt, an operation journal, the ready record, the
download intent, the restore intent or the cleanup marker), and keeps the fence.
The Updates window shows the recovery outcomes of an interrupted download
(`UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED`, `UPDATE_DOWNLOAD_STAGE_CHANGED`,
`UPDATE_DOWNLOAD_STAGE_DISPLACED`) as unresolved outcomes with their own
guidance, like any `UNKNOWN` code, and the operation view classifies all three
as unknown. One predicate, `updateOutcomeUnresolved` (the release domain's, mirrored by
the contract for the layers above it, with a parity test), decides this everywhere: the updater's
notice acknowledgement, its Quit receipt and its local-preparation refusal, the
runtime's failure notice, and the renderer's acknowledgement, command-reply and
eligibility checks. No layer searches a code for `UNKNOWN` itself, so a
recovery-required stage outcome never gets an acknowledgeable known-failure
notice, a "refused" reply or a "blocked" Quit receipt. Recovery also reports a
refused operation journal as `UPDATE_OPERATION_JOURNAL_INVALID` and a cleanup
marker refused at its settlement re-read as `UPDATE_RECORD_INVALID`, rather than
the generic recovery-unavailable or staging code.

**Interrupted download.** A download intent records a producer (pid and process
start) and a phase, `downloading` and then `verifying` once the native verifier
may run. At startup, with no ready record or beside the plain offer of another
download (see below), an intent whose producer has provably ended has its stage
directory removed, identity-bound, in either phase. A `verifying` stage may hold verifier extractions, so the reclaim runs
first and its report is bound to the directory that is then removed. The
report lists every staging parent it scanned with the identity it captured,
besides those it kept or skipped. The stage is removed only if the root was
scanned, the stage was not skipped, nothing was kept directly inside it, and
the directory found at removal is the scanned one (same device and inode, then
the intent's own identity check). An incomplete pass authorizes no removal at
all, whichever parent the error was in or was left unscanned. A stage the report never listed counts as
absent and is removed only if it is still absent: a directory that is there by
then was not scanned. An extraction kept in another staging parent does not
hold it. Otherwise the stage, the intent and the fence stay.

A path is not an identity, so the validated stage is not removed by name. It is
first renamed, atomically, to a tombstone sibling (`download-<id>.removing`),
the tombstone's own device and inode are compared with the scanned and recorded
identities, and only a match is removed; this covers a `downloading` stage too.
A mismatch is never deleted: it is renamed back if its old path is still free
(`UPDATE_DOWNLOAD_STAGE_CHANGED`), otherwise left in its tombstone
(`UPDATE_DOWNLOAD_STAGE_DISPLACED`). A tombstone left by a crash is just another name for the stage: the reclaim
scans `download-<id>.removing` as a staging parent and judges its extractions
exactly as the stage's, and it is removed on the next launch only if it is the
recorded stage and that scan authorizes it, otherwise it stays with the intent
and the fence. The reasons the stage was kept
are reported as themselves, each an outcome-unknown code:
`UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED` (the reclaim kept an extraction in the
stage or did not cover it), `UPDATE_DOWNLOAD_STAGE_CHANGED` and
`UPDATE_DOWNLOAD_STAGE_DISPLACED`. A live or unobservable producer still reports
`UPDATE_STAGING_OUTCOME_UNKNOWN`.

The engine does all this (`services/delivery`, `Reconcile`). The supervised
controller runs without one and never judges an extraction, so its own
`removeDownloadStage` removes less: a stage that this very lifetime allocated,
after its own known import or verification failure or a failed Ready write whose
absence is confirmed, when no child of that call can still be writing; and an
empty stage whose identity was never recorded. It does the same tombstone rename
and identity comparison. Any other stage, and every leftover tombstone, stays
with its intent for the next ordinary start. The one window left is between the tombstone's last identity comparison and the
removal call on its Farol-private name: a process of the same user that can win
that race can already write the stage itself, so same-user tampering is outside
this design, like the residual path window of the reclaim's own removals.

**A retirement or an exchange that was cut off.** A record is retired by moving it to
a private name, checking it there and only then removing it. The private name says
which record it was: `.retiring-record-download-pending-<id>`,
`.retiring-record-ready-<id>`, `.retiring-record-restore-pending-<id>`,
`.retiring-record-ready-exchange-<id>` or `.retiring-record-retiring-interrupted-<id>`,
where the ID is 32 lowercase hexadecimal digits. The supervised route also uses
`.retiring-interrupted` for the intent of an interrupted download, and
`.ready-exchange` while one offer replaces another. Every command refuses with
`UPDATE_RECOVERY_UNAVAILABLE` while any of these names is there. The claim of the
profile is an exclusive lock, so a name found under a new claim was left by a process
that ended. Only the startup settlement of the engine then recovers it, before its
fence check. It never assumes that the step completed. It restores the state before
the step, and the ordinary settlement decides again:

| What is there                                         | What the start does first                                   |
| ----------------------------------------------------- | ----------------------------------------------------------- |
| a private name                                        | moves the record back to the name it came from              |
| `.retiring-interrupted` with a download intent        | moves it back to `download-pending.json`                    |
| `.ready-exchange` new, `ready.json` the earlier offer | retires the exchange file; the earlier offer stays as it is |
| `.ready-exchange` earlier, `ready.json` the new offer | retires the exchange file; the new offer stays as it is     |

The two states of an exchange are told apart by the download ID of the pending
`verifying` intent and by both offers. A move never replaces a file, and the folder is
synced after it. So `ready.json` and `restore-pending.json` go back only while
nothing has their name and the record can still be read as an offer or a repair. If the recovery is cut off as well, the next start continues it.

Everything else stays fenced and untouched: more than one of these names, a name
without a known origin (older builds wrote `.retiring-record-<id>`), an occupied
origin, a file that is not a private regular file of this user with one link, and an
exchange in any other state. The route without an engine and the supervised
controller recover none of these names.

**An offer beside an unfinished replacement.** Only the supervised controller
downloads while an offer is there: the updater of the window refuses a download
as long as it has an offer or an unresolved recovery. If the controller ends before
it publishes the new offer, the earlier `ready.json` is left beside the intent of
another download. The startup settlement of the engine ends that download by the
proofs above, in every phase, records it in `last-interrupted-download.json`, and
offers the earlier update again. It does so only if:

- the earlier record is a plain offer: no operation, preparation or helper, an
  archive that was not given up, and a handle in the folder of the download it names;
- the intent names a folder, with another download ID than the offer; and
- there is no `restore-pending.json`.

The intent is retired only while `ready.json` still has the content that was
admitted. The folder and the record of the earlier offer are not changed, and no
download is repeated. Otherwise both records stay and the start reports
`UPDATE_STAGING_OUTCOME_UNKNOWN`, or the reason the stage was kept. The live
`Reconcile` command still refuses beside any offer, and so does the route without
an engine.

**Installs that are already fenced.** The fix runs inside the new build, so an
install that is already fenced by an older build cannot receive it through the
updater: it still needs the operator repair tool (see Closed Preview repair),
which accepts both marker shapes.

**Reversibility.** Reverting the code stops future reclaims and leaves leases
in place, ignored. Extractions already deleted were orphaned leftovers and are
not restored, and a marker already cleared stays cleared.

## Physical staging cleanup

Electron treats ASAR archives as virtual directories through its patched Node
filesystem. Main supplies the same physical `original-fs` boundary for package
removal as for copying. The verifier removes only its own bound extraction root;
prepared-copy and reconciled-download cleanup retain their existing ownership
checks. A cleanup failure still writes the unknown-outcome obligation and fences
updates; the fence clears only through the startup settlement above.

The updater package gate includes a disposable Electron ASAR cleanup regression.
Its verifier response is synthetic, so it proves physical removal semantics and
port composition, not an installed GitHub upgrade or package authenticity.

## Closed Preview repair

A first installed generation can have an unresolved cleanup record without the
extraction-root identity needed for safe reclamation. That is not an update to
retry. The explicit closed-Preview repair tool requires the real normal Quit,
unchanged durable work obligations and the same kernel admission lease before
installing a newly accepted candidate. It preserves the existing application,
normal promotion receipt and configuration. The whole old updater directory is
retained intact under the exact operation's quarantine; its unknown result is
preserved rather than declared reconciled or deleted.

Repair writes a separate `farol.closed-repair/1` receipt. The updater accepts
that installed baseline only after checking the fixed slot, exact build/source,
fixed private predecessor location and both physical package identities. The
normal promotion receipt is never rewritten to claim a non-overwriting install,
and no synthetic live-helper or GitHub update receipt is produced. A later real
GitHub upgrade records its own ordinary update journal and installed receipt.

Use the tool only from clean committed accepted candidate bytes, with NEW closed:

Keep NEW closed from its confirmed normal Quit until the repair command has a
terminal result and that result has been read back. The same exclusive owner
window is required for closed rollback. The work-admission lease and repeated
marker checks do not fence concurrent application startup; this one-shot manual
repair does not qualify concurrent launch, including launch of an older bundle.

```sh
node tooling/closed-preview-repair.mjs --expected-predecessor <measured-accepted-digest> --apply
```

The resulting operation ID identifies the preserved predecessor and explicit
closed-Preview rollback. Do not substitute an operation or expected digest after
an unknown result, remove its quarantine or fake a normal Quit. A failed or
interrupted repair remains a recovery obligation until its exact physical pair
and journal can be reconciled by the tool. V0, account state and credentials are
outside this operation. This establishes an installation baseline; it does not
prove the required installed N-to-N+1 GitHub journey.

An unresolved cold-repair journal fences updater admission even when no repair
receipt has been published and the normal installed receipt still matches.
Cold-repair receipt publication is not sufficient for updater admission. The
matching private repair journal must be terminal with the identical receipt.
After interruption between receipt and journal publication, explicit recovery
can reconcile the already-published terminal receipt after a later genuine
normal Quit, only with the same measured installed/predecessor inode/build pair
and quarantine. It performs no second copy or swap. Earlier unresolved phases
retain their original Quit binding.

## Hidden browser idle observation

Retained ChatGPT views receive the current shell viewport before their first
load, including when Settings or Home conceals them. Layout changes keep that
viewport current without attaching, showing or focusing the view. A zero-sized
viewport remains unknown to the idle probe; it is never interpreted as idle.

The exact attachment-entry labels `Add files` and `Add files and more` belong
to one structural control identity. A simultaneous pair is ambiguous, including
a disabled duplicate. Either single native button must remain unexpanded,
unpressed and owned by the composer form. Drafts, attachments, generation,
unknown enabled actions and absent positive voice readiness still block updates.

`node tests/e2e/chatgpt-update-idle.e2e.mjs` checks real Electron hidden and
detached viewport behavior with a disposable public-DOM fixture. It does not
qualify live provider state, installed admission or a completed OTA.

## Confirmed interruption and unified automatic updates

The normal update window has one download-and-install choice. Its new versioned
record carries the explicit scope `download-and-install`; a legacy download-only
boolean does not authorize installation. On the stable UI, legacy choices are
projected OFF without rewriting the historical records. OFF supersedes the old
install-on-quit choice. A durable write fence preserves an unknown preference write across app
lifetimes. The existing independent install-on-quit API remains readable for
compatibility, but is not exposed as a second ordinary setting.

A one-minute readiness tick uses the existing six-hour discovery throttle. With
confirmed unified consent it downloads eligible updates and attempts the normal
idle admission. Known pre-dispatch busy/unknown-browser observations may be
checked on a later tick. Unknown installation, release or package effects remain
retained for recovery and are never repeated. Remind Me Later defers automatic
installation for the current app lifetime.

`restart-confirmed` carries the exact version shown by the confirmation dialog.
It permits closing owned ChatGPT windows without inferring DOM idle, preserves
the conversation address and keeps new input fenced through handoff. A native
close must be observed; a failed close keeps the admission reserved. Internal
programmatic tasks and Computer obligations retain their existing cancellation
and drain owners. Manual consent never turns an unknown operation into success. A prior known
pre-dispatch refusal (`UPDATE_WORK_PENDING`, `UPDATE_CONNECTOR_ACTIVE`,
`UPDATE_TASK_ROUTE_NEEDS_DRAIN` or `UPDATE_RESTORE_NOT_READY`) does not
permanently disable the confirmation button. A fresh version-bound click may acquire the current host admission again;
it still rechecks and drains the same owned work before installer dispatch. A
refused restore fence is read again on each such attempt, so a transient read
error clears, while a restore record that is still present keeps refusing. A
later uncertain drain, package failure or unknown handoff remains fenced. Saved
notice failures retain their original metadata and acknowledgement fence in
Diagnostics; they do not add technical warnings to the ordinary update dialog.

Starting with 0.2.1 the public release version uses ordinary semantic versions
and the stable GitHub channel. Build numbers still increase, while existing
bundle IDs, product identity, process names and profile paths remain compatible.
The old beta readers stay available for the records of earlier versions. The beta
to stable transition requires a qualified closed replacement because older
installed builds discover only the beta feed; subsequent stable updates use OTA.
