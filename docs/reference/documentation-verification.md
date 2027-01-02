# Documentation audit and verification

The guides describe Farol 0.6.0 as its source makes it. A documentation change performs no app launch, installation, update, signing or publication. What still has to be witnessed is in [the open checks](install-readiness.md).

## Where statements come from

| Documentation claim                          | Source                                                                                                                                                                                                  | Limit                                                               |
| -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------- |
| Update schedule, Quit decision, when blocked | [run.go](../../apps/engine/modules/release/app/services/supervise/run.go), [update.go](../../apps/engine/modules/release/domain/update/update.go)                                                       | Source and fixtures; no update between released versions witnessed. |
| Update labels and menu item                  | [General.tsx](../../apps/desktop/renderer/pages/settings/General.tsx), [menu.ts](../../apps/desktop/shell/menu.ts)                                                                                      | Source inspection.                                                  |
| Install and replace command                  | [install.sh](../../scripts/install.sh)                                                                                                                                                                  | Source and tests; no release installed for this page.               |
| Removal of old versions                      | [place.go](../../apps/engine/modules/release/domain/versions/place.go), [job.go](../../apps/engine/modules/release/inbound/jobs/versions/job.go)                                                        | Native and installed witness pending.                               |
| Setup order and passive navigation           | [sections.ts](../../apps/desktop/renderer/checkpoint/sections.ts), [Setup.tsx](../../apps/desktop/renderer/pages/setup/Setup.tsx), [checklist.ts](../../apps/desktop/renderer/pages/setup/checklist.ts) | Older builds may differ.                                            |
| Add-workspace default, access and removal    | [Folders.tsx](../../apps/desktop/renderer/computer/folder/Folders.tsx), [setup semantics](../setup-connection.md)                                                                                       | Not a fresh native picker or filesystem journey.                    |
| Tunnel and ChatGPT destinations              | [setup links](../setup-links.md)                                                                                                                                                                        | Live ChatGPT entitlement and UI not exercised.                      |
| Credential privacy                           | [custody repository](../../apps/engine/modules/computer/infra/repos/custody/repo.go)                                                                                                                    | Private files, not protection against every same-user process.      |

The [offline checker](../tools/README.md) validates local links, anchors and command references. It does not verify external URLs, release bytes or GUI behavior.

## Remaining screenshots and installed acceptance

No current UI screenshot has been approved for public use, so none is added. The Lead should obtain and approve these installed-release captures after the corresponding journey succeeds:

- Setup Overview with current checked states and optional sign-in.
- Connection showing safe empty credential fields and a non-sensitive status; omit tunnel IDs, keys and account identity.
- A synthetic workspace with Saved access: Read-only and Access checked; omit personal paths.
- Check showing the receipt-confirmed current attachment, with no private transcript or request identity.
- **Settings → General** with a prepared update and **Restart and Update**.

Use a synthetic folder and approved account-safe surfaces. Existing design-lab assets and screenshots from earlier builds are not silently promoted.

[Technical references](README.md) · [Documentation](../README.md)
