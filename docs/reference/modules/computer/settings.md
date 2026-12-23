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
the verification, and Shell stays unavailable while the mark stands. A successful
verification of a folder and the folder and machine choices clear it, so the
owner is never asked to inspect or compare files. A folder access check, drift
withdrawal, a binding and a reload keep it. The saved mark is one flag that names
neither a folder nor an operation, so one such change clears it for all of them.
No rule runs or repeats the write, and its journal record keeps its phase.

The desktop runs that verification itself
(`apps/desktop/configuration/recheck.ts`): after the command that recorded the
mark has answered, and at start when a saved mark is found. It is the ordinary
`computer.verify-workspace` command, naming the document revision it looked at,
so a write recorded during the check leaves it unrecorded.

- It waits while a file write, a connector start or task, another authority
  change or an Agent is running, while a delivered edit is not yet taken up, and
  after Quit or an update has closed admission.
- It does not check a folder whose path now holds another directory or cannot be
  measured, or once the owner has changed the saved access. It binds no folder.
  A device number that alone moved at a reboot is the same folder.
- A running connector is stopped through the confirmed drain first and started
  again only after a passed check. The owner's Stop wins. An unconfirmed stop is
  not tried again.
- A failed check is tried once more after 30 seconds. After the second failure
  the folders lose their access checks, so the window shows the ordinary access
  problem with its ordinary check action. The mark stays.
