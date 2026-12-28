# Release Go preparation

Native capabilities of this module are selected by Go-aware desktop builds:

- the [Go slot-binding publisher](slot-binding.md);
- the Go apply and recovery helper entries (`run-closed-release-helper`,
  `run-live-release-helper`), which the desktop runs with no Python fallback.
  The Python helper file stays shipped under the
  [bridge rule](../../../installed-update-helper.md#retiring-the-python-helper-bridge-rule).
- the macOS desktop lifetime root (`run-desktop-launcher`). It starts Electron
  and holds the original helper's lifetime after Electron Quit. It has no
  update, journal or promotion-lease authority. Electron remains the
  predecessor; private metadata/ACK fd7/8 do not replace helper fd3/4/5/6.
- the replacement from outside the app (`apply-closed-release`). A maintainer runs
  it from the package that is to be installed, with Farol open or closed. The order
  of its steps is `domain/updater/closed.go`; what it does and answers is in
  [Prepared external transition](../../../installed-update-runtime.md#prepared-external-transition).
  The JavaScript entry `tooling/supervised-update.mjs` (the supervised route below)
  is still present and leaves after a first real replacement on a Mac.

In the installed app the Go
[state machine](#updater-state-machine) in `domain/update` and its owner,
[the updater service](#updater-service), decide when to check, download, apply
or recover. The desktop asks through the
[`release.update.*` methods](#desktop-methods) and its
[driver](#desktop-driver) performs the effects through the same ports, records,
verifier, helper and lease as before. Without a started core there are no
updates; only the supervised route still lets the TypeScript `app/installed.ts`
decide ([who decides](#who-decides)). Package, installation and release acceptance of
this switch and of the helper switch are still open.

The module began as additive preparation from accepted base
`1eb30bd23df22c9581d277280f8e0699612786b5`, without changes to the installed
application, package identity or resource path. The source-only archive transfer
was leased from frozen `a47c9ccea1a00eb210f675f71a0690fc3be6c857` (that root copy
was removed on 2026-11-13, see below). The
next stage is based on accepted K1 `acb131d9e7d483296d4edac262cf881cddfb91bb`,
including the root module and unchanged archive dependency. Cutting over the
policy needs its own runtime wiring, build closure and fresh source acceptance.

## Module documents

- [First install and adoption boundary](adoption.md)
- [Signed package: contract](signed-package.md)
- [Current-alpha journal persistence](journal.md)
- [Native boundary](native.md)
- [Go installed slot-binding publication](slot-binding.md)
- [Inherited handoff custody preparation](handoff-custody.md)
- [Installed-helper verification preparation](app-verification.md)
- [Predecessor process observation preparation](process-observation.md)
- [Installed application namespace preparation](install-namespace.md)
- [Go installed-helper recovery policy](helper-recovery.md)
- [Source relocation record](relocation.md) (historical; the move was not completed)

`domain/update` owns the pure updater rules and `app/services/update` owns one
lifetime of them. The application performs no native execution, filesystem,
networking or ambient timing. A clock and a timer are injected. The service has
no background discovery/restart loop; `inbound/rpc/update` is its only transport.

`domain/recovery.go` classifies exact measured physical pairs and process evidence.
It does not mutate directories, clear journals, replay apply, or issue launch.
A preparation assessment still requires a durable pre-mutation exit receipt,
preparation-cleanup transition, confirmed cleanup and archive reverification
before Ready. A launch-requested phase stays outcome unknown; a completed phase
only records the launch command returning, not GUI acceptance.

A settled target with its measured predecessor yields `SettledTarget` even
when original-helper exit is unconfirmed, preserving the accepted runtime's
startup observation. An interrupted pair requires confirmed helper exit before
`ExplicitRecovery`. Neither assessment authorizes dispatch.
See `domain/settled` (what a start concludes) and `docs/installed-update-runtime.md`. The paired domain regression
and service admission-refusal test keep observation separate from effect authority;
they do not qualify a native adapter.

## Choice of the update

`domain/selection` holds the rules that choose an update: version order and
channel, the release list and its pages, the exact names, addresses and sizes of
a release's files, the release manifest and its later formats, the published
manifest of the installed release itself, and a ready package that an older Farol
saved. `Search` names one document after another and is given each answer, so it
does no request; `Readmit` judges a record that its reader decoded. The install swap
reads its manifest through the same rules and narrows them.

The app searches with these rules. The supervised route, which runs while the app
is closed and has no core, searches for nothing. The first start of an installed
release looks its own manifest up through
`src/modules/release/app/github-release.ts`, and the desktop reads the saved
manifest of a kept package itself. One
[table of cases](../../../../tests/fixtures/release-selection-cases.json) holds
these rules: Go replays all of it, the desktop the rows it still decides. It is no
evidence of a live GitHub answer or a package.

`services/search` runs a search over `infra/clients/host`, the HTTPS client.
Each document is asked for once, without a proxy, a kept connection or a retry; a
release's file may come by one redirect to GitHub's asset host. Only the system's
certificates are trusted: while `SSL_CERT_FILE` or `SSL_CERT_DIR` is set no request
is made, because Go would take its trust from them. `services/download` writes an
archive through `infra/native/stage` into `github-updates/<uuid>.zip` of a private
directory:

| End                                                                    | What stays                                                                |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| Refused before the first byte of the body                              | no file                                                                   |
| Complete, of the exact size and digest, synced                         | the archive, mode 0600                                                    |
| Cut, cancelled, out of time or room, too large, another size or digest | the file, emptied                                                         |
| The file or its folder was replaced, or could not be emptied or closed | unknown; nothing is removed                                               |
| The process was killed                                                 | the part that was written; it is never continued or taken for the archive |

The engine starts without those two variables (`engineEnvironment` of the desktop's
bridge). The transport replays a
[table of requests](../../../../tests/fixtures/release-transport-cases.json) over
a local TLS server; the desktop's, which reads only the documents of its own
release, replays the rows without an archive.

`services/verify` turns a kept archive into a verified package, through
`infra/native/verification`. The archive
is read to its end and stays open, a private `farol-update-verify-*` folder gets a
`lease.json`, and two processes of the running installation do the work in it. The
reviewed extractor, pinned by its digest, unpacks the archive; the content verifier
measures the bundle. `domain/verification` judges both against the release. Both
stay processes, so that a crash, a hang or an exhausted memory ends there. A child
that was killed and is not known to have ended leaves its folder and an unknown
outcome.

`Cleanup` removes the folders of ended processes by the rules of `domain/lease`.
One goes only if it is a private folder of this user in the update root or in the
folder of a download, its lease holds together, and its owner and every child it
names have ended. One that holds nothing, not even a lease, goes at once. A lease
that announces a child without naming it stays, whatever its age. Everything that stays is reported with its cause, and a cleanup that did
not see everything says so.

The desktop's own verifier serves only the supervised route, which cleans nothing
up. Go replays a
[table of extractions](../../../../tests/fixtures/release-extraction-cases.json):
the text of a lease, what a cleanup does with each folder, and which packages are
taken. The desktop replays the leases and the packages. No real package and no real content verifier runs in it.

## The update from its release to the offer

`services/delivery` is the one owner of an update from the release that was found
to the offer to restart. It composes the search, the archive and the package above
through capability ports and keeps the records of `infra/repos/delivery`:

| Work        | What it does                                                                                                                                           |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `settle`    | the first work of a start: ends what an ended process left of a download, a preparation or a restart, and says what is there now                       |
| `find`      | searches, and keeps what it found for `download`                                                                                                       |
| `download`  | writes `download-pending.json`, makes the private `download-<id>` folder, brings the archive and judges its package; a known failure removes all of it |
| `retain`    | writes `ready.json` and only then removes `download-pending.json`                                                                                      |
| `verify`    | judges a kept archive again, at a start and at Restart                                                                                                 |
| `prepare`   | publishes the preparation for the archive that this engine just verified and returns the digest of the new record                                      |
| `launch`    | hands exactly that preparation to the installer helper, once, and answers `accepted`, `blocked` with the digest of the offer, or `unknown`             |
| `unprepare` | withdraws exactly that preparation on a known refusal before dispatch and returns the digest of the offer                                              |
| `discard`   | removes the unpacked package. One that is not known to be gone leaves `package-cleanup-pending.json`                                                   |
| `reclaim`   | empties a kept archive that the installed release no longer needs                                                                                      |
| `sweep`     | removes at most one image of an earlier version, or says why it stays                                                                                  |

`sweep` is the work of an owner of its own, `services/sweep`, after a settled start:
[what goes and what stays](../../../installed-update-runtime.md#what-a-settled-update-leaves).

`settle` cleans up, clears the marker of a Quit, ends the download of an ended engine
(only if two cleanups saw everything and kept nothing in its folder), gives up a copy
that was being made, and writes how a restart ended. `domain/settled` holds its rules
and `infra/repos/delivery` its writes, in the order and form that the desktop gave them.
Every step may repeat; an outcome that is not proven stays and holds updates back. It
answers `idle`, `ready`, `settled`, `interrupted`, or `source` when its answer needs the
accepted source of the running build, which only the desktop reads; the desktop then
asks again with it, once. The desktop shows the answer and judges no record. A `ready`
answer names the digest of the record it admitted, and `retain` that of the one it wrote:
a Restart writes over no other.
[Its table of folders](../../../../tests/fixtures/update-settle-table.json) is played
by Go and, for the route whose app is closed, by the desktop's own recovery:
`recoverFromRecords` with `startupSettlement` serves nothing else. `decision.ts`
also tells the startup guard, before there is an engine, whether to wait for a helper,
and whether a restart that names none can only be ended by the engine.

The records and folders keep their form, so an older Farol reads what this one
left and the other way round. One record is an exception: while a restart is being
prepared or is under way, `ready.json` has `stagedIdentity`, and an older Farol
refuses that record as a whole. It keeps running, but offers no update until a Farol
that knows the field has settled the record. That can happen after a manual downgrade,
and after a supervised update of an older installation whose controller died, or
whose helper never started, before the installation was replaced. The producer in `download-pending.json` is the
engine. It has ended only when `ps` knows no such process: another engine at work,
even a second one over the same profile, keeps its download.

`services/work` runs the commands of both owners, because a download outlives the
fifteen seconds of a request. It knows which work is on the network, that a `sweep`
runs beside the others, and what the end of the engine stops. `inbound/rpc/delivery` serves it
as `release.delivery.begin`, `wait` and `cancel` under
[its contract](../../../../api/proto/release/v1/delivery.proto). `begin` names one
work and its body and answers its identity; a second work while one runs is refused
`update_delivery_busy`. Only a `sweep` runs beside another work. `wait` answers the state when the work ended, when its
progress moved, or at its deadline, and changes nothing. `cancel` ends the `sweep` if it says so, or else what is on
the network, for good; a package that arrived is judged to its end. A failure says
its code, a reason, and `unknown` where what is on disk was not established.
`apps/desktop/update/delivery.ts` is its one caller. It names the extractor, the
content verifier and Electron in the captured image of the running application, and
Go measures that image again before it starts them. A work whose answer was lost is
never begun again: the engine of the next start judges what it left.

At Restart Go publishes the slot binding and moves the verified bundle beside it. Before that it checks the running build, the verified extraction, its manifest and the exact offered record, and writes `preparation` in `ready.json`. A successful answer identifies those bytes for cancellation. A lost answer keeps admission held and leaves the extraction for recovery.

The Go worker holds an exclusive claim on the profile directory during `prepare`, `launch`, `unprepare` and `settle`, including startup cleanup. A successor refuses a busy profile even after desktop shutdown has stopped waiting. `launch` also owns the dispatch, the helper process and the withdrawal of a proven refusal. The desktop owns the final browser check and Quit. Its admission covers the lifetime of the prepared copy.

## Updater state machine

`domain/update` is the whole TypeScript updater controller as a reducer:
`Reduce(state, clock, input)` returns the next state, an ordered list of effects
(one kind per port of `InstalledUpdaterPorts`) and the commands that input
completed. It has no clock, lock or I/O. Its future owner serializes inputs,
performs the effects in order and answers each one that has an identity; an
effect without one (a notification) is not answered. A publication with an
identity holds the operation until it is answered, and `Lost` is its failure.
A command that the publication itself issues is applied before that answer. An
answer to an effect that is not outstanding, or of another kind, changes nothing
and is reported.

Its acceptance is the shared
[scenario table](../../../../tests/fixtures/release-updater-cases.json), replayed
in Go and in TypeScript. It differs from TypeScript on purpose, always towards
safety: an outcome that may be unknown stays fenced until it is reconciled, and
nothing is sent without present consent.

- An `UNKNOWN` code or unresolved stage code from discovery, download,
  retention, local import, startup recovery, skip or defer requires recovery,
  whether `recoveryRequired` is absent or `false`.
- An unrecognized restart status is unknown instead of staying
  `applying`.
- A lost publication of a result that already requires recovery keeps its view
  and publishes it once more, instead of replacing it.
- A download or install the updater starts on its own checks, after its
  announcement, that the opt-in is still confirmed and enabled (with the
  installing scope for an install) and that no preference write is outstanding.
  Otherwise nothing is sent, the previous view returns and the command completes
  without an error. An explicit download or restart is its own consent.
- The service asks the same question once more as it hands the transfer or apply
  out (the rules' `Leaving` input), because the effect may have waited for the
  desktop. The automatic choice cannot be written while the view is `applying`,
  so under a queued install only the on-quit write can change the answer.

It also publishes the same transfer counts once, where TypeScript publishes each
repeat of the final count.

A refused search or download may name the end of the limit it met (`retryAt`).
Until then no check asks anything, the owner's own included, and the failed view
carries the time. The limit is one lifetime's, like the timer's interval. A ready
view says `installsByItself` while the timer will install it: the choice covers
installing, Later was not chosen in this lifetime, and a block, if any, precedes
installer dispatch. The class no longer says it.

A search answers with facts and no judgement: the release, the build whose
installation ended without success, and the Skip and Later record, or that it
cannot be read. The desktop reads and writes that record; `domain/update/offer.go`
decides what it means:

| The release                                                       | Shown                                   | Downloaded by the timer |
| ----------------------------------------------------------------- | --------------------------------------- | ----------------------- |
| any, or none, while the record cannot be read                     | refused `UPDATE_PREFERENCES_UNREADABLE` | no                      |
| none newer                                                        | nothing new                             | no                      |
| of the skipped version, whatever its build                        | nothing new, and no command reaches it  | no                      |
| of the deferred version, or the declined build                    | postponed                               | no                      |
| any other, a new version after a skip or another build among them | offered                                 | with the opt-in         |

The `download` effect names the build that is shown, and the desktop refuses
another one with `UPDATE_CANDIDATE_CHANGED`. The TypeScript class no longer judges:
its tests give it the findings already decided (`tests/support/decided-ports.ts`).

The Go test also names the rows that belong to a later decoder, because their
values have no Go type. The table is also replayed through the service, with the
same rows and the same differences.

## Updater service

`app/services/update` holds one state of the rules, applies one input at a time
under one gate and calls no port while it holds it. The clock is read once per
input; a failed read is the rules' unreadable clock.

- Effects leave through one ordered outbox. One consumer takes them (`Next`) and
  answers by effect identity (`Answer`, `Progress`). An effect is handed out at
  most once and nothing is sent again. A consumer that gives up while it waits
  has taken nothing; one that vanishes afterwards leaves the effect outstanding.
- A queued observation of a transfer is replaced, where it stands, by a newer
  one while no other publication was queued after it, so a consumer that lags
  holds the newest value only. No other effect moves or merges.
- An answer for an effect that is not outstanding, not yet taken or of another
  kind changes nothing and is returned as refused.
- Answers are typed values. The service passes their codes and package facts on,
  so the adapter that will decode them must admit only closed code spellings and
  verified package facts.
- A command waits for its completion with the caller's context. Giving up does
  not cancel the operation: the completion is dropped and the caller holds its
  own context error, which is neither a result nor a refusal. `Status` shows what
  happened.
- A notice effect (`notice`, `noticeSeen`, `noticeFailureResolved`) has five
  seconds from the hand-out. Then it expires and a later answer is refused. Only
  the service abandons an effect: at this bound or with the channel.
- An abandoned notice or preference write may still land. From then on every
  `Close` is unconfirmed and the hand-off is not safe. A failure the desktop
  reports is over and sets no such mark.
- `Close` follows the rules: it waits for the issued operation, the preference
  write and the notice write, and every caller gets the same answer. Callers of a
  running `Close` or normal Quit share one call of the rules, so those that give
  up leave nothing behind. The consumer ends with `ErrClosed` once the drained
  outbox is empty.
- `Lose` is the end of the desktop channel. It answers every outstanding effect,
  oldest first, and everything those answers issue. New commands are then refused
  as unavailable until a new service is built; `Close` and `Status` still serve.

What `Lose` answers. A taken effect may have happened, so it is `Lost`, or
abandoned when it is a write. A queued one certainly never left, so it gets the
answer of the rules that says it did not happen, with recovery when an earlier
effect of its chain left something that only this one was to finish:

| Effect                  | Left behind for it to finish                                                   | Never handed out                                          | Handed out                                               |
| ----------------------- | ------------------------------------------------------------------------------ | --------------------------------------------------------- | -------------------------------------------------------- |
| `publish`               | nothing; the result it shows stands without it                                 | done, so a confirmed result stays                         | an announcement is abandoned; a result becomes unknown   |
| `recover`               | whatever an earlier lifetime left                                              | refused `UPDATE_RECOVERY_UNAVAILABLE`, recovery           | `UPDATE_RECOVERY_UNAVAILABLE`, recovery                  |
| `discover`              | nothing                                                                        | refused `UPDATE_INTERRUPTED`, no recovery                 | `UPDATE_CHECK_FAILED`, no recovery                       |
| `download`              | nothing; it is the first to write                                              | refused `UPDATE_INTERRUPTED`, no recovery                 | `UPDATE_STAGING_OUTCOME_UNKNOWN`                         |
| `prepareLocal`          | nothing; a replaced package stays admitted                                     | refused `UPDATE_LOCAL_IMPORT_UNAVAILABLE`, no recovery    | `UPDATE_LOCAL_IMPORT_UNKNOWN`                            |
| `retain`                | **the intent and extracted files of the staging**                              | refused `UPDATE_INTERRUPTED`, **recovery**                | `UPDATE_STAGING_OUTCOME_UNKNOWN`                         |
| `skip`, `defer`         | nothing; the first effect of its command                                       | refused `UPDATE_INTERRUPTED`, no recovery                 | `UPDATE_SKIP_`/`LATER_OUTCOME_UNKNOWN`                   |
| `restart`               | nothing; the announcement only shows and the retained package is meant to stay | blocked `UPDATE_HELPER_NOT_STARTED`                       | `UPDATE_HANDOFF_UNKNOWN`                                 |
| `applyOnQuit`           | nothing                                                                        | blocked `UPDATE_QUIT_OWNER_UNAVAILABLE`                   | unknown `UPDATE_HANDOFF_UNKNOWN`                         |
| `notice`                | nothing; the result it labels stands without it                                | notices blocked `UPDATE_INTERRUPTED`                      | `UPDATE_NOTICE_OUTCOME_UNKNOWN`, may still land          |
| `noticeSeen`            | nothing                                                                        | refused `UPDATE_INTERRUPTED`                              | `UPDATE_NOTICE_OUTCOME_UNKNOWN`, may still land          |
| `noticeFailureResolved` | nothing of this chain; an earlier failure's notice stays unresolved            | refused `UPDATE_INTERRUPTED`                              | `UPDATE_NOTICE_OUTCOME_UNKNOWN`, may still land          |
| reading a preference    | nothing                                                                        | blocked `UPDATE_AUTOMATIC_`/`QUIT_PREFERENCE_UNAVAILABLE` | `..._PREFERENCE_UNREADABLE`                              |
| writing a preference    | nothing                                                                        | refused `UPDATE_AUTOMATIC_`/`QUIT_PREFERENCE_UNAVAILABLE` | unknown `..._PREFERENCE_OUTCOME_UNKNOWN`, may still land |

The codes are existing ones. The rules decide what follows: for example a lost
publication of a confirmed retention makes it unknown. The desktop's driver leaves
the same states, except that a search and the reading of a choice leave nothing
unknown there: it then asks for a restart ([lost channel](#driver)).

## Desktop methods

`inbound/rpc/update` serves the updater on the desktop protocol under
[its contract](../../../../api/proto/release/v1/update.proto). It only reads and
spells the wire: `Lifetime` in `app/services/update` keeps the one updater of the
engine. There is one method for each of the service's: `release.update.` followed
by `open` (initialize), `status`, `check`, `manual`, `scheduled`, `download`,
`skip`, `later`, `prepare`, `restart`, `confirm`, `acknowledge`, `automatic`,
`onquit`, `quit`, `close`, `next`, `answer` and `progress`. Bodies and
answers are the closed `ReleaseUpdate*` shapes of the protocol schema. The service
writes nothing itself;
[the update's own records](#the-update-from-its-release-to-the-offer) have another
owner.

**Open.** `open` names the optional ports the desktop has and builds the one
service of the core lifetime; nothing runs before it, and every other method is
refused `update_not_open` (`next` instead waits for it until its deadline). It
then initializes the service and answers the state once that ended. The same
ports again answer the current state, with `initializing` set while it has not
ended. Other ports are refused `update_ports_mismatch`.

**State.** Beside the view, which shows only the choices a port reads,
`heldAutomaticUpdatePreference` and `heldInstallOnQuitPreference` carry what the
service holds of each choice the desktop can write. That is how a write that
ended after its caller gave up is seen. Without a read port a choice is off until
a write says otherwise; an absent field means not known.

**Commands** name a `deadlineMillis` no further than fifteen seconds ahead,
which bounds only the wait for the answer. A command still running then is
unknown `update_command_pending` and goes on; `status` shows what happens.
`automatic` and `onquit` answer the written preference, `quit` the receipt, the
others nothing. `close` and `quit` are joined by asking again. A command that the
service says failed is unknown `update_command_failed`, an unconfirmed close
unknown `update_close_unconfirmed`, never a refusal. `open`, `next` and every
command run beside the pipe reader; a backpressure refusal there ran nothing.
Commands sent without awaiting the earlier answer may be applied in either
order. `status`, `answer` and `progress` run on the reader in the order sent.

**Effects.** `next` hands the oldest effect to one consumer, at most once, or
nothing by its deadline. An effect with an identity is answered by `answer`,
with that identity, its kind and the closed body of the kind; one without is a
notification. An answer for an effect not taken or already answered, of another
kind or of another shape is refused and changes nothing. A desktop answers
`refused` with a code and `recovery` only for a failure it knows had no effect,
and `lost` for anything else. No answer is expired: only the service abandons an
effect. A code outside the closed list of
[the rules](../../../../apps/engine/modules/release/domain/update/refusal.go) is taken as
`lost`, whatever status carried it. Only `restored.blockedBy` of a recovery is
stricter: an unlisted code there makes the whole answer `update_answer_mismatched`,
and the effect can still be answered. The
[shared fixture](../../../../tests/fixtures/release-update-codes.json) holds the
same list: what the desktop's port files give, what the driver says itself, the
rules' own unresolved view codes and what only the scenario table gives. The
driver's test fails when a port file gains a code that is in none of these and is
not excluded there by name. `progress` of a download needs no consumer: the
rules limit how often a value is published.

**Lost channel.** When the pipe ends, or an effect was taken and its reply could
not be delivered, the channel is lost, once. No further service is made in that core
lifetime: `open` is then unavailable.

**Close and retirement.** The core's close ends the channel first and then closes
the service, within five seconds, before the runtime releases its owners. An
abandoned write makes the core's close fail. Retirement's freeze takes no step
for the updater: the desktop may still be answering the restart or the Quit that
freezes the runtime, closing would issue an effect, and the service holds nothing
a successor reads.

## Desktop driver

### Who decides

Go, always: `createInstalledUpdateRuntime` (`apps/desktop/update/runtime.ts`)
gives the effects to the driver and nothing else. There is no second judge and
no flag. The updater is made after startup launched the core and keeps that one
until it is lost. A run without a core (none built, or startup did not reach it)
and a lost core leave updates `unavailable` `UPDATE_RESTART_REQUIRED`
([lost channel](#driver)); the window then names the way out, a restart and after
that the releases page. An engine that refuses to start closes the app before any
window, and that box names the same page.

Once another engine took the lost one's place and works, the updater begins again
over it as at a launch: `open`, then recovery from the records on disk. It asks
nothing again for the lost one and does so only where that one left nothing open.
The driver knows this for certain: every effect runs in the desktop's process,
through its ports, so what Go asked and the driver did not take never ran. Updates
stay off until Farol restarts where, at the loss,

- an effect was held, or answered and not yet seen in a view, a search included:
  its port may still be running;
- a command, a Quit or a close was without its reply;
- a hand-off was accepted, a notice write was abandoned, or the shown view or a
  choice held an unknown outcome;
- Later had been chosen for a ready package, or a final block held it (one that
  `updateBlockRepeats` of the contract does not name, the same set as Go's
  `retryable`). Only the lost core knew either: the timer, or a Quit with consent,
  would hand the package over after all.

What the window then shows, what a command of the owner gets and how a Quit ends:

| Left by the loss                                       | View                                              | Owner's command | Close       |
| ------------------------------------------------------ | ------------------------------------------------- | --------------- | ----------- |
| nothing, a search, or the reading of a choice          | `unavailable` `UPDATE_RESTART_REQUIRED`           | refused         | confirmed   |
| the write of a choice                                  | the same, with the choice unknown                 | refused         | unconfirmed |
| the write of a notice                                  | the release or failure, with the notice unknown   | refused         | unconfirmed |
| a transfer, an import, Skip, Later, recovery, hand-off | `failed` with the code of the "handed out" column | refused         | unconfirmed |
| a hand-off that Go took                                | `applying`                                        | refused         | unconfirmed |

Refused is `UPDATE_RESTART_REQUIRED`, whatever the view: the host answers it with
that `unavailable` view and leaves the published one, so no window settles the
command as applied. The timer's own check is not a command and refuses nothing.

The next lifetime has the same ports, so what they hold as unknown stays unknown.
Go also held the end of a limit in memory. Until that time the driver answers a
search with the refusal GitHub gave and asks no port, so the next core learns the
limit too.
Records, verifier, helper, lease and packaged entries are shared with older
builds.

The supervised route (`createSupervisedInstalledUpdateRuntime`) runs with the app
closed, so it has no core to ask, and alone gives the effects to the class.

**Quit.** Preparation asks the owner while the core lives. In Quit's collection
the core closes only after the updater's close, and its own close first waits
for every updater request that is out (`apps/desktop/bridge/release/channel.ts`). The
core is killed five seconds after its input closes: by then Go has answered and
the desktop has done what Go asked. The updater's close has until the drain
deadline less two waits that follow it: the last flush of the operations log (1
second) and the core's own close at its longest (`CORE_CLOSE_LIMIT_MS`, 23
seconds: the drain or retirement reply, the ACK and the child's end). That is
about 34 seconds after Quit began; the drain already keeps the Quit record's
time apart. Past that the updater is cut off: the channel takes no more
requests, the core's close does not wait for a held poll, and Quit is recorded as
not drained.

### Driver

`apps/desktop/update/driver/driver.ts` is the client of those methods. It offers the
public methods of `InstalledUpdater` and performs the effects through the same
ports, declared in `contract/updater.ts` and held equal to the ones of
`app/installed.ts` by a type test while both exist.

**Effects.** One `open`, then one `next` loop that does not wait for `open`. An
effect identity is performed once and its answer sent once. `publish` and
`cancelPending` are done in the order taken; the other effects run beside each
other. Of a download's progress one request is out at a time, the newest value
waits, and the last is sent before the answer.

**Answers.** A port's known failure is `refused` with its code and recovery; a
port that throws or gives what the wire cannot carry is `lost`. Two answers
keep the words of `installed.ts`: a stored Quit choice of another shape is
blocked `UPDATE_QUIT_PREFERENCE_INVALID`, and a write of it echoed in another
shape is unknown `UPDATE_QUIT_PREFERENCE_ACK_MISMATCH`.

**Lost channel.** A lost pipe, a reply `update_unavailable` or an answer that was
not taken ends the driver. Nothing is sent or performed again, running ports are
left to finish, `cancelPending` is asked once (at the close, where the ports may
still serve a next lifetime), and an effect that was held, or
answered and not yet seen in a view, leaves the unknown state of the "handed
out" column above, except for reads. Never `idle`. A helper's acceptance counts
once Go took the answer: from then on the view stays `applying`, and before that
the hand-off is unknown. A channel lost before Go asked for any effect left
nothing unknown at all. Where no hand-off was accepted and the view holds no
outcome to reconcile, the view becomes `unavailable` `UPDATE_RESTART_REQUIRED`
([table](#who-decides)); where moreover nothing is unknown, a window opened
afterwards binds to it. Every later command is refused with that code.

**Commands** that outlive their request are never sent again: `status` is watched
until nothing is held and Go rests, or the owner is closing. `close` and `quit`
are joined by asking again. A command refused for backpressure is sent again,
five times at most; `next` and `answer` are sent until the channel is lost or the
driver has closed. Downloads, the Skip and Later choices, restart, restore and
the preference writes go out one after another's reply. No wait of a Quit passes
its deadline, and no answer by then is unknown. `close` resolves only on a
confirmed one.

Where it differs from `InstalledUpdater`, besides the rules' own differences:

- the reads show what Go last published or answered, so they follow a command by
  a round trip; only the hand-off is unsafe at once. The host therefore answers
  `notice-seen` with the owner's view rather than the last published one;
- a command behind an ordered one waits for that reply, at most the fifteen
  seconds of its deadline, before it reaches Go;
- a Quit past its deadline, or without a clock, is answered before consent and
  view are looked at;
- `cancelPending` on `close` follows the effect Go asks for;
- any unconfirmed close rejects with `UPDATE_NOTICE_OUTCOME_UNKNOWN`, and a
  command the service says failed rejects.

Its tests replay the scenario table against an exchange that a Go test records
from the real methods (`release-update-wire.json`, written again with `-record`).

## Preserved lifecycle behavior

- Recovery observes retained state; it never downloads or dispatches a helper.
- Ready requires verified bytes and confirmed durable retention. Later changes
  presentation only. Apply stays blocked until an explicit check clears one of
  the active updater's seven known transient admission blockers without another
  download. Unknown and unclassified blockers remain retained. Every subsequent
  apply must reacquire native admission.
- Readiness ACK is not installed success. Accepted/unknown handoff prevents
  further dispatch in that lifetime; malformed results are unknown.
- Uncertain staging, retention or handoff fences additional work. Raw adapter error text must never become a presentation
  error.
- Close cancels only network requests and waits for the issued durable operation.
  A completed verified download still reaches Retain after Close, at Quit only
  if it completes before the updater's [cutoff](#who-decides). Caller wait
  expiry returns uncertainty; it cannot claim cleanup or helper termination.
  Retain owns its original bounded native budget, never a refreshed hop deadline.
- Helper absence requires a fresh observation of the exact recorded PID. A present
  PID never settles, whatever start it shows; absence alone without a recorded
  helper proves nothing. Unknown and permission errors remain blocked.

`domain/testdata/recovery.json` contains symbolic, independent crash vectors;
the tests of `app/services/update` use a scripted desktop. Neither supplies native
filesystem/process, package, GitHub, provider or installed acceptance evidence.
Restore-intent clearing, rejected-target inode receipts, durable journal publication
and current-alpha physical state migration remain native parity work after handoff.

## Leased source additions

The root-module copy of the bounded Go release extractor (`infra/archive`) was
removed on 2026-11-13. It never gained an importer and differed from the shipped
copy only in its package name. The single extractor is the nested module's
`resources/native/go/internal/releasearchive`, built by
`tooling/native-archive-build.mjs`, pinned by digest and packaged as
`update-archive.py`. Moving it into the root module would be a separate packaging
migration with fresh attestation. The transfer and its provenance record remain
in Git history.

`infra/repos/codec` decodes existing current-alpha update journal, retained,
receipt, restore, download and rejected-target records; only the existing helper
journal has an encoder. All 77 independent record vectors agree with the frozen
TS closed schemas plus exact operation binding. Parsing/encoding does not read a
live profile, verify a package, acquire a lease, persist an intent or settle a child.
Malformed UTF-8/unpaired UTF-16 escapes are refused rather than silently replacing
identity bytes, and a key repeated at any depth refuses the record, as in TS.
The existing TS schemas' optional/null and string bounds, counted in code points,
remain explicit. `domain/check` holds these checks for the codecs and for the
installer's own parser in `domain/install`. The codec itself has no physical file access; the journal
writer that publishes its bytes is described in [journal persistence](journal.md).
Promotion and closed-repair receipt records are still later parity work.

The alpha profile relocation (the consuming migration port, the
`app/services/migration` claim owner, `domain/migration` and the leased
`infra/native/migration` adapter) never had a production caller. It was removed
on 2026-11-13: the [identity cutover](../../../identity-cutover.md) replaced
migration with reinstalling earlier betas. Its source remains in Git history.
See the [native boundary](native.md) and [first-install/adoption contract](adoption.md).

## Current parity seams

| Current owner/source                                                | Prepared destination and remaining deletion exit                                                                                                                                                                                                                                                                                                                                                                                                                               |
| ------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `src/modules/release/app/installed.ts`                              | `domain/update` + `app/services/update` decide in the app. The class leaves when the supervised route does, or asks a core too.                                                                                                                                                                                                                                                                                                                                                |
| `apps/desktop/update/runtime.ts`                                    | Search, download, extraction, verification, their records and the settlement of a start moved to `services/delivery`; the recovery here serves the supervised route only; the import of a selected archive stays here for the supervised route. The hand-off, work-admission and crash adapters remain pending. Current ready/download/restore/receipt schemas, durable write windows and same-child evidence must pass physical disposable parity before removing this slice. |
| `resources/native/update_helper.py`                                 | Go install/exchange/restore implementation is selected by the desktop (no Python fallback); this file is no longer dispatched and leaves the package only under the [bridge rule](../../../installed-update-helper.md#retiring-the-python-helper-bridge-rule). Preserve no-follow descriptors, exact accepted pair, lease, normal Quit ACK, atomic swap and one-shot launch journal; native/package parity precedes deletion.                                                  |
| `src/modules/release/app/github-release.ts` + domain release policy | The app uses `domain/selection`; this file looks up the manifest of the running release for its adoption, reads kept manifests and judges a package. It leaves with adoption and the supervised route.                                                                                                                                                                                                                                                                         |

Preparation's policy doubles correspond to existing
`tests/unit/installed-updater.test.ts` intentions; its symbolic crash vectors
retain journal phase names without defining a new persisted record format.
`domain/recovery.go` is a conservative common subset, not full helper/runtime
parity: restore-intent clearing and rejected-target inode evidence remain gated.

## Transitional checks

Core owns the single root `github.com/legrch/farol` module. No private Release
`go.mod`, CLI, protocol or process implementation is introduced. Before K0, preparation tests ran through a disposable GOPATH checkout link:

```sh
release_gopath="$(mktemp -d "${TMPDIR:-/tmp}/farol-release-tests.XXXXXX")"
mkdir -p "$release_gopath/src/github.com/legrch"
ln -s "$PWD" "$release_gopath/src/github.com/legrch/farol"
GO111MODULE=off GOPATH="$release_gopath" GOCACHE="$release_gopath/cache" \
  go test -race github.com/legrch/farol/apps/engine/modules/release/domain \
  github.com/legrch/farol/apps/engine/modules/release/app/services/update
```

The accepted K1 stage now uses `go test -race ./apps/engine/modules/release/...`,
`go vet ./apps/engine/modules/release/...` and `task test:core`. Both root and
`resources/native/go` suites remain explicit until old archive resource retirement.
The existing `task ci:fast` remains required; its pre-K0 execution did not discover
these new Go packages.

## Integration boundaries

`inbound/peers/image` is Release's one published Go contract: it answers whether the
application tree at a path has a given `farol.tree-digest/v2`, read anew on each
call by `infra/native/tree`, with no identity document and no identity policy.
Computer uses it for the [private copy of the installed
image](../computer/authority.md#the-private-copy-of-the-installed-image).

Core/Lead own root module, boot, command routing, generated wire/client, common
build/config/resources and test discovery. Release proposes the exact patches
in `relocation.md`; it does not concurrently edit them. Desktop's native browser
and work admission remain effect-owning ports; an idle UI is never permission.

Distribution's first-install executable binding is pending. Its future narrow
contract must bind operation ID, fixed destination/profile from accepted identity,
full verified package identity and freshly measured installed tree to a baseline
receipt. Outcomes distinguish installed, confirmed pre-effect refusal and
outcome unknown. Observe by the same operation ID; do not repeat or implement a
second copy/swap/verify backend. Manual drag-install is not an accepted baseline
until Release measures and durably binds the installed package. These are contract
requirements, not a currently available command.

Current-alpha native journal persistence and its evidence limits are described in
[journal.md](journal.md). Its borrowed admission is the production writer `JournalAdmission`
(`journalAdmission`, `apps/engine/modules/release/app/services/updater/execution.go`), composed in
both selected Go helper entries.
