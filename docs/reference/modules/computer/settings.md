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

`tests/unit/computer-approval-rows.test.ts` records the rows from TypeScript and
the Go tests replay them. Limits that the wire parser applies to a published
approval (32 folders, 32 restrictions, non-zero decimal identity) are not part of
the derivation.
