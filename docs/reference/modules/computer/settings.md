# Computer settings rules

Pure Go rules over the owner's saved Computer settings. They are values in and
values out: no file, clock, wire or port. They decide every Computer and
connector record change of the desktop; no settings format changed.

- `domain/snapshot` holds the saved values the rules read.
- `domain/approval.Derive` projects them into the approval the owner publishes.
  A folder without a verified identity is left out. Shell needs the root-scoped
  file policy, workspace commands, a reachable Computer with no unknown outcome
  and a folder check of the same generation, build and folder object. Folders
  that are all unbound must not be published as an empty selection.
- `domain/approval.Consent` and `Digest` give the canonical document and digest
  of the owner's choices. The digest is stored in the stop journal, so its bytes
  are frozen.
- `domain/settings` changes folders, machine choices and verification. A rule
  answers with a `Delta` of the changed fields, the zero `Delta` when nothing
  changes, or a `Refusal`. Fresh evidence moves the approval generation only
  when the derived approval changes. Every change withdraws a verification of a
  folder without identity. A folder that is a credential store of the owner's
  home, or inside one, cannot be approved, and neither can a root or restriction
  that is not a canonical path. Drift withdrawal refuses rather than
  drop a connector state that is still unknown.

`tests/unit/computer-approval-rows.test.ts` records the approval rows from
TypeScript. The settings rows in `tests/fixtures/computer-settings-cases.json`
were recorded while TypeScript still decided and are not recorded again; only the
guidance text of an unknown outcome has changed since. The
domain tests replay both, and `tests/contract/settings-policy.test.ts` asks the
settings and connector rows of a real `farol serve`.

## How the desktop asks

`computer.settings.policy` (`desktop/policy`) is a read. The request holds the
revision, the facts of that document and one change of a closed set; the answer
is a patch of the changed fields for that revision, or the rule's refusal. Go
keeps no settings state. `desktop/configuration/product.ts` asks inside its one
serialized writer, applies the patch to the document the facts came from
(`configuration/policy.ts`), then validates, invalidates, bumps the revision and
writes as before. An answer for another revision is not applied.

Without an answer the change is refused with `SETTINGS_UNAVAILABLE` and nothing
is written, with one exception: when a rule alone cannot be asked, an
observation that says `outcome_unknown` for the connector runtime still saves
that runtime record, and one for a file edit its step's `outcomeUnknown` flag.

The limit: when the core itself is lost, nothing can be saved, because the
authority comparison and the delivery fence of the write need it. The caller is
told the outcome is unknown, but a restart reads the earlier record. A record
written before the effect would close this; there is none yet.

The approval derivation and consent digest are not on this wire: they change no
record.

## What the caller still owns

- Parsing: trimming and bounds of names and labels, the shape of IDs, digests,
  times and folder identities, and the limits of the settings document.
- The published approval's limits (32 folders, 32 restrictions, non-zero
  decimal identity), which the wire parser applies and the derivation does not.
- Writing `config.json`, and applying a patch to it.
- After any `Delta`: invalidating stale connector records and refusing a write
  that would clear an unknown connector outcome.
- Task and host evidence that a change makes stale, and admission while an
  agent or connector is running.

## Unknown outcome

`MarkUnknown` records that a write in a folder may have happened. It withdraws
the verification, and Shell stays unavailable while the mark stands; where that
changes the approval, the approval generation moves with it. A successful
verification of a folder and the folder and machine choices clear it, so the
owner is never asked to inspect or compare files. A folder access check, drift
withdrawal, a binding and a reload keep it. The saved mark is one flag that names
neither a folder nor an operation, so one such change clears it for all of them.
No rule runs or repeats the write, and its journal record keeps its phase.

The desktop runs that verification itself, as the first step of the connector
resume: at launch and after the command that recorded the mark has answered
(`apps/desktop/configuration/recheck.ts`, run by
`apps/desktop/connector/automatic.ts`). It is the ordinary
`computer.verify-workspace` command, naming the document revision it looked at,
so a write recorded during the check leaves it unrecorded. It confirms and never
grants: another directory at the path than the one just measured, or other Git
metadata than saved (changed or gone, with or without history approval), records
nothing and is a failed check for the owner.

- While something is busy (a connector task, a file write, an Agent, another
  authority change, a delivered edit not yet taken up, a lost Go core, and with a
  running connector a ChatGPT or Codex host task) it looks again every 30 seconds.
  Waiting costs no attempt.
- A running connector is stopped through the confirmed drain first, and the
  drained runtime is saved as owed. A passed check goes on to the ordinary resume,
  which starts it. The debt is the saved runtime, so it outlives a cleared mark, a
  refused start and a restart of the app.
- The owner's Stop is taken at once: it cancels an automatic start and then ends
  what was started. An unconfirmed stop is not tried again.
- A failed check is tried once more after 30 seconds. After the second failure,
  or when the folder's path holds another directory or cannot be measured, the
  folders lose their access checks, so the window shows the ordinary access
  problem with its ordinary check action. The mark stays.
- A check that lost only to another write of the settings costs no attempt, three
  times. It binds no folder, and a device number that alone moved at a reboot is
  the same folder.
- The window shows what this check says (`folderCheck` of the configuration
  snapshot: checking, waiting, failed or stop-unconfirmed). It is never saved.
- An edit whose outcome is unknown stays unknown and is not offered again. Once
  the window has seen its result delivery recorded, its receipt fences nothing:
  what is left is the mark, which holds everything but the folder check and Stop.
  A receipt without a recorded delivery, or of another unknown outcome, fences as
  before.

## The Go owner of the document (not yet called)

`config.json` has a second, complete writer in Go that nothing calls yet. The
desktop still reads, decides and writes as described above.

- `domain/document` reads and writes the file as the desktop does: the same key
  order, defaults, refusals and bytes.
- `domain/settings` holds every invalidation a write runs
  (`Publication`), the load migrations, the host, observation, progress, delivery
  and stop transforms.
- `infra/repos/settings` is the file: private, at most 256 KiB, replaced through
  a synced sibling.
- `app/services/settings` owns one change: rule, invalidations, refusal,
  withdrawal, write, readback, publication. It answers done, refused or unknown.

`tests/integration/settings-document-cases.test.ts` records every call of the
TypeScript writer with its answer, the order of the serving calls and the digest
of the file; `tests/integration/settings` replays the rows against the Go owner.
The rows are recorded again while TypeScript still writes, and are frozen once it
no longer does.

Kept as the desktop has it, though a reader of this page would not expect it:

- An ordinary change has no durable fence. If the write and its readback both
  fail, the writer keeps the document read before, and a later change writes over
  what the file then holds. Only a credential settlement and the delivery and
  stop writes compare with the file first.
- A delivery replacement runs only the generation, runtime and attachment rules,
  not the other invalidations or the unknown-outcome refusal.
- The published approval leaves an unstated Git history choice out, so stating
  "no" is a change of the approval although it grants nothing.

## The switch

One writer at a time: the switch moves every row below in one change, because
TypeScript and Go must never both write the file.

| Go operation             | Desktop method and caller today                                                                                                                                                                                                                                                                                                                     | Becomes                                                                                                                                                                            |
| ------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Initialize`, `Attach`   | `initialize` (`boot`), `attachComputerAuthority` (`core/settings.ts`)                                                                                                                                                                                                                                                                               | Go composition: `serve` opens the state root, binds authority, comparator, model policy and lease, then loads. The desktop asks for the document.                                  |
| `Snapshot`               | `snapshot()`, about 90 files                                                                                                                                                                                                                                                                                                                        | Stays synchronous in the desktop: the last document Go answered, replaced by every answer and by a change notice.                                                                  |
| `Change` with a `Rule`   | the folder, choice, verification and connector methods (`configuration/computer.ts`, `configuration/connector.ts`, `configuration/recheck.ts`, `connector/*`, `configuration/deep.ts`, `host/executable.ts`, `configuration/drain.ts`, `update/host.ts`, `boot/owners.ts`, `core/launch.ts`)                                                        | One command with the expected revision, the kind, the measured input and the time, decoded by `desktop/policy.Change`.                                                             |
| `Change` with an `Edit`  | `updateGeneral`, `markSetupVisited`, `setSetupJourney` (`configuration/support.ts`, `signin.ts`), `recordChatGptObservation` (`chat/outcome.ts`, `boot/recover.ts`, `configuration/{attachment,conversation,readonly,signin}.ts`), the Codex host, live and Agent records and `clearCodexTaskRoute` (`configuration/host.ts`, `host/executable.ts`) | The same command; `desktop/policy` gains these kinds. The input schemas of `configuration/input.ts` become its parsing, and Task source evidence is read with `document.Evidence`. |
| `Route`                  | `recordCodexTaskRoute`                                                                                                                                                                                                                                                                                                                              | The same command; the route is read and measured by the desktop.                                                                                                                   |
| `Clear`, `Release`       | `clearPendingWorkspaceEdit`, `releaseWorkspaceEditLease` (`configuration/computer.ts`)                                                                                                                                                                                                                                                              | Two commands.                                                                                                                                                                      |
| `Read`, `Replace`, `Cut` | `attachSettingsDeliveryStore` through `core/settings.ts`                                                                                                                                                                                                                                                                                            | Go edit delivery uses the service in process; the desktop keeps only the change notice after a cut.                                                                                |
| `Stop`                   | `commitOriginalStoppedSettings` (`configuration/drain.ts`)                                                                                                                                                                                                                                                                                          | The drain calls it in Go, with the journal intent as `Admit`.                                                                                                                      |

The desktop must map three results: done, refused and unknown, each with the
document to show. A lost connection to Go is unknown.

Deleted by the switch: the writer in `configuration/product.ts` (its reads stay,
over the received document), `configuration/{store,document,legacy,delivery,stop}.ts`,
`withPatch` and `settingsCommand` of `configuration/policy.ts`, the
`settingsRules` and `taskSettingsCompare` dependencies, the wire methods
`computer.settings.policy` and `task.settings.compare` where no other caller
remains, the settings delivery and store exchange between the two processes, and
the settings transforms under `src/pkg/product-settings` and
`src/modules/computer/infra/repo` that only the writer used.

Left to decide in that change:

- The exclusion lease of a guarded edit is a file protocol of the desktop. The
  owner needs a `DocumentLeases` adapter over the same file before it admits an
  edit.
- The record of an unknown outcome when the rules cannot be asked has no
  counterpart: in process they can always be asked, and a lost Go core answers
  unknown to the desktop with nothing saved, which is today's limit.
