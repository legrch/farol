# First-install release blockers

This checklist gates a claim that a new recipient can install Farol and run it. It does not add unrelated work to the Lead's current Computer/Git delivery. Refreshed **15 October 2026** against runtime source `5dc8fbbc940c17f30f2b3364d7e5e119252c648e` and the exact installed/package observations in [current status](status.md). Unchecked items are not acceptance receipts.

## Available artifacts and paths

| Path or mechanism                                   | Audited state                                                                                                                                                                                     |
| --------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Public v0.2.3 ZIP + release manifest + `SHA256SUMS` | GitHub metadata and the existing downloaded ZIP agree on size/digest. Disposable-copy native assessment rejects the unsigned app. The old app was not launched; no public DMG is listed.          |
| `task package` → `task run`                         | Developer candidate build and verified temporary launch. `task run` does not install. Packaging requires exact clean committed source and declared inputs.                                        |
| Replacement / maintenance tools                     | Scoped owner maintenance and recovery, not general first installation, uninstall or a second baseline authority.                                                                                  |
| `/Applications/Farol.app`                           | Actual qualified internal installation, with controlled replacement, relaunch and live Git evidence. A recipient first-install procedure is still absent; internal replacement does not close it. |
| Archived DMG/bootstrap                              | [Frozen nonshipping proposal](../archive/distribution-20261010/README.md). Ends at prepared bytes; does not install or launch.                                                                    |

## Product implementation gates

- [ ] **Core / Identity / Release / Lead:** accept the final identity/profile, fixed destination and native parent ownership/permissions contract. Preserve the verified internal `/Applications/Farol.app` identity and reconcile legacy `~/Applications/Farol.app` explicitly. A recipient installation must not infer authority from a display name.
- [ ] **Desktop / Distribution:** provide the recipient entrypoint and clear results only after the contract is accepted. No proposed installer command should appear in user docs before it exists.

## Distribution and first-run gates

- [ ] **Lead / Distribution:** accept the support matrix, including minimum macOS for the actual bundled Electron/native bytes, Apple Silicon coverage and clean-machine prerequisites. Source and the separate source package now derive `13.0` from authenticated Electron metadata. The installed outer plist still advertises `12.0`; neither is a clean-Mac acceptance result.
- [ ] **Computer / Distribution:** supply and qualify the connection helper installation/discovery path. Electron/Node and Go are bundled. In Go-aware builds Computer file operations run through the bundled Go backend; `safe_open.py` remains packaged for the readonly workspace and explicit legacy/dev paths, with pinned bytes. Ordinary Git uses the first qualified installed direct executable from Command Line Tools, Xcode or Homebrew ([runtime dependencies](../development/runtime-dependencies.md)); it is unavailable when none qualifies. Retire or explicitly qualify the remaining dependencies and the tunnel-helper journey without requiring unrelated developer tools from end users.
- [ ] **Owner / Distribution:** complete the notary credentials before real Developer ID/notary qualification. The Developer ID Application identity of the pinned team is on the owner's Mac since 2 January 2027; no Farol package has been signed or notarized with it. Source work on signed-artifact verification and packaging can proceed independently; do not remove quarantine or disable protections. Public release remains a separate decision.
- [ ] **Desktop:** reconcile stale in-app help. `apps/desktop/renderer/window/ConnectionGuide.tsx` still says the Computer check requires a workspace, while the current Setup/state guide supports an explicit empty-workspace connection. Older `owner-preview.md` descriptions also differ from current picker defaults; user docs now describe the actual **Read & write** default.
- [ ] **Lead / Desktop:** accept exact current labels, native picker, clipboard, helper and live ChatGPT/tunnel attachment on the installed release. Source/renderer fixtures alone do not close this journey.

## Qualified internal progress and remaining distribution work

- The internal app at `/Applications/Farol.app` passed actual relaunch, Go/connector readiness and a normal Git commit with the existing hook. Its predecessor and profile were preserved. This closes that scoped internal delivery, not recipient installation.
- Clean committed packaging of the newer source passed and corrected the advertised runtime floor. That separate package is not installed or signed; its identity differs despite the same app version/build numbers.
- Package/release verification still expects unsigned artifacts. A versioned raw-to-signed derivative contract must bind authenticated vendor inputs, signed native resources, signer and entitlements before signing can be integrated safely.
- The outer launcher is a shell script, and the Python resources are still packaged for explicit legacy/dev paths. Resolve their signature transport/runtime contracts through the existing Release authority before claiming a developer-tool-free app.
- Additive DMG production, accepted notarization/stapling, clean-Mac first launch, unsigned-install migration and installing a new version by hand still need their own exact-byte witnesses. No public assets were replaced.

## Required acceptance matrix

For each case, retain the exact source/package identity, destination measurements, original operation identity and classified final result. Private evidence stays private; only a reviewed summary belongs in public docs.

| Case                                            | Required witness                                                                                                                                                          |
| ----------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Both slots physically absent                    | One first install, normal first launch and matching running build.                                                                                                        |
| Only legacy alpha present                       | Explicit identity/adoption decision before a move; preserve compatible state and old operation fences.                                                                    |
| Both slots present                              | Collision refusal without choosing or modifying a writer implicitly.                                                                                                      |
| Foreign / redirected / unsafe / unreadable slot | Classified refusal or uncertainty, no overwrite and no invented absence.                                                                                                  |
| Collision after preflight                       | No overwrite after another app appears.                                                                                                                                   |
| Crash or lost reply before or after the copy    | No duplicate install.                                                                                                                                                     |
| Native prerequisite or macOS protection failure | Accurate user-facing result and accepted recovery path on a fresh Mac.                                                                                                    |
| First installed connection                      | Restricted tunnel key, matching ChatGPT app, optional embedded sign-in, empty-workspace check and sample read-only workspace verified through the actual installed route. |
| Uninstall / complete erasure / reinstall        | Exact app and owned state identified; unresolved work protected; dedicated external resources revoked deliberately.                                                       |

An install result alone is not LaunchServices, GUI, provider or owner acceptance. After those gates close, replace the installation hold with the tested recipient procedure and update [status](status.md), [first installation](../start/installation.md) and [verification](documentation-verification.md) together.

[Technical references](README.md) · [Release module](modules/release/README.md)
