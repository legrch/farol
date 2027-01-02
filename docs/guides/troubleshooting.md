# Common connection failures

Begin with the visible state in Farol. Record the version/build and exact error before changing settings. For interrupted or uncertain actions, follow [Recovery](recovery.md).

| Symptom                                     | First check                                                  |
| ------------------------------------------- | ------------------------------------------------------------ |
| Farol will not open                         | [Startup](#farol-will-not-open)                              |
| Farol does not update                       | [Updates](#farol-does-not-update)                            |
| **Connection helper needed**                | [Helper discovery](#connection-helper-needed)                |
| Tunnel or key is refused                    | [Tunnel and credentials](#tunnel-or-credentials-are-refused) |
| Local connection works but ChatGPT does not | [Attachment](#chatgpt-cannot-reach-this-mac)                 |
| Workspace access is refused                 | [Workspace access](#workspace-access-is-refused)             |
| A check stays pending or unknown            | [Observe the original check](#a-check-is-pending-or-unknown) |

## Farol will not open

Releases from 0.6.0 are signed and notarized; earlier ones are not. Retain the macOS warning and do not remove quarantine. Download the [latest release](https://github.com/legrch/farol/releases/latest) again or use the [install command](../start/installation.md). A matching checksum does not resolve a Gatekeeper refusal.

Closing a window leaves Farol running. If changing between already accepted builds, quit the exact running Farol normally with **Command+Q** after settling work. Different or unverifiable builds are refused rather than silently joined. Do not launch parallel copies or replace an occupied app to force startup.

`SETTINGS_CORRUPT` after a downgrade can mean that newer settings were preserved rather than rewritten. Keep the settings and return to the newer compatible build. Ask for scoped help instead of deleting the profile.

## Farol does not update

Read the row under **Version** in **Settings → General**. [What each message means](updates.md#how-farol-updates-itself). Without that row, this copy cannot update itself: [replace it by hand](updates.md#replace-farol-by-hand). If an update was ready but the version did not change after Quit, open Farol again and wait for the next check.

## Connection helper needed

In **Setup → Connect this Mac**, **Connect** discovers and validates the helper before using it. Review the displayed cause and recovery action if it fails. A candidate path or saved setting alone is insufficient. If the result is pending or unknown, observe it through [Recovery](recovery.md) before another connection attempt.

Current source selects the connection helper bundled with Farol. If it cannot
be verified, retain the diagnostic and reinstall the accepted Farol release;
installing another `tunnel-client` outside the app does not repair its resources.
Return to **Connect** only after the earlier attempt has a known result.
Clean-machine and signed-distribution acceptance remain separate readiness gates.

## Tunnel or credentials are refused

Confirm the intended ChatGPT workspace and the tunnel shown by **Open OpenAI Tunnels** in **Setup → Connect this Mac**. The tunnel must be associated with that ChatGPT workspace; an organization-only tunnel may not be selectable there. Use only the restricted runtime key described in [First connection](../start/first-connection.md).

If **Key saved** is shown, the blank key field is intentional. Keep the saved key. If saving or starting was unconfirmed, inspect the original result before replacing a key or choosing **Connect** again. If Developer mode or Tunnel is absent in ChatGPT, check account/workspace availability instead of changing Farol's local permissions.

## ChatGPT cannot reach this Mac

A local ready status does not prove the ChatGPT attachment. Confirm that the conversation uses the app attached to the same tunnel. Reuse that app; its display name does not select Farol versus Farol Dev. Do not move credentials between those environments.

Follow [ChatGPT app connection](chatgpt-connection.md) for the current verification request and matching receipt. A stale cached tool catalogue, visible app chip or ordinary model reply does not prove the current serving build. A current checked attachment needs no resend.

## Workspace access is refused

In **Setup → Workspaces**, review the physical path, the row's **Access** choice, exclusions and current **✓ Works** state. Use **Check access** when offered for a changed or stale scope. Every listed workspace needs a current check before continuing. A connection with no workspace grants no file access.

An approved folder is the folder at its path. After a Mac restart, macOS can give the startup disk a new device number; Farol keeps working with the folder at the same path and resumes the connection normally. `WORKSPACE_ROOT_CHANGED` means the folder or its saved settings changed while one check or operation ran, for example the folder at the path was replaced mid-operation or the Settings generation moved on, so it stopped without continuing against the changed state. Preserve any pending operation first, check the folder in **Setup → Workspaces**, then try again. A folder that is gone at launch has its **✓ Works** check withdrawn. This path-bound behaviour covers the Go connector routes (files, Shell, Codex Tasks and Setup checks); retained legacy routes and preserved Chat, handoff, result and Task-lock history from before a restart can still refuse after a renumber. See [Workspace access](folder-access.md).

Shell/Git or Tasks being unavailable is not a reason to approve broader file access. Check [capability status](../reference/status.md).

## A check is pending or unknown

Choose **Review unresolved actions** in the sidebar to open **Unresolved actions**. The control appears only while something is unresolved. Inspect the listed original operation, then use **Refresh status** to inspect available evidence. Refresh does not replay an action or establish that it succeeded. See [Recovery](recovery.md#observe-an-uncertain-action) for workspace-edit observation and result delivery.

An unknown result may already have taken effect. Keep the same operation and do not repeat the action, replace credentials or delete the journal. Follow [Recovery](recovery.md).

## Share useful diagnostics

Open **Settings → General** to read **Version** and choose **Save support file…**; it also works when the settings cannot be read or Farol's core is not running, and the report then holds no log and no settings. **Setup status** and **Open Setup** lead back to the setup checks. Review **Activity** for available diagnostic events and inspect what you share. Include version/build, the visible symptom, classified code and whether the original action is pending, refused, confirmed or unknown. Keep runtime keys, credentials, browser state, prompts, answers, file contents and personal paths out of public reports. [Technical references](../reference/README.md) are for the maintainer's deeper investigation.

[User guides](README.md) · [Documentation](../README.md)
