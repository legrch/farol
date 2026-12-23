# Computer settings rules

Pure Go rules over the owner's saved Computer settings. They are values in and
values out: no file, clock, wire or port. **The desktop does not use them yet**;
the TypeScript originals still decide, and no settings format changed.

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

`tests/unit/computer-approval-rows.test.ts` and
`tests/unit/computer-settings-rows.test.ts` record the rows from TypeScript and
the Go tests replay them.

## What the caller still owns

- Parsing: trimming and bounds of names and labels, the shape of IDs, digests,
  times and folder identities, and the limits of the settings document.
- The published approval's limits (32 folders, 32 restrictions, non-zero
  decimal identity), which the wire parser applies and the derivation does not.
- Writing `config.json`, and applying a `Delta` to it.
- After any `Delta`: invalidating stale connector records and refusing a write
  that would clear an unknown connector outcome.
- Task and host evidence that a change makes stale, and admission while an
  agent or connector is running.

A new owner choice (rename, folders, access, commands, file policy) clears the
Computer step's unknown file effect, as the desktop does today. That is carried
over unchanged, not endorsed.
