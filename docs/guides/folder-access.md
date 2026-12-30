# Choose workspace access

A workspace is a local folder you explicitly make available to Farol. Start with [a sample workspace](../start/first-workspace.md) before using real project material.

## Add or change a workspace

In **Setup → Workspaces**, use **+ Add workspace** and review the selected physical path. Adding a workspace saves **Read only** and checks access immediately. Review the saved result; an existing workspace may have a different grant.

Use each row's **Access** control to choose:

| Saved access     | Meaning                                                                                                                                     |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------- |
| **Read only**    | Allows supported listing, search and reads in the approved scope.                                                                           |
| **Read & write** | Allows supported guarded file changes. ChatGPT confirmations depend on its permissions; this does not grant unrestricted command execution. |

When ChatGPT uses a guarded file tool to change a file in a **Read only** workspace, nothing is written and the refusal names that workspace and this control. Only you can switch it to **Read & write**; Farol never widens access on its own, and the refused change is not repeated. Other refusals, such as an excluded path, a hard-linked file or an unknown result, have their own reasons and are not fixed by this setting.

A changed choice saves and checks access immediately; wait for the confirmed result. There is no separate save or cancel action for this control. Navigating away does not undo an already submitted or uncertain change.

**✓ Works** must apply to the current saved scope and build. Use **Check access** when offered. Changing access can invalidate other rows' checks; check those rows before continuing. A returning, current workspace can simply continue. The guided flow requires at least one workspace and current checks for every listed workspace.

ChatGPT's plugin permissions govern its tool confirmations separately from Farol's saved access. See [Best practices](best-practices.md#choose-chatgpt-permissions-deliberately) before choosing a more permissive setting.

## Keep the scope understandable

Review exclusions and avoid granting a home directory or broad shared root when a project workspace is sufficient. Read-only prevents permitted file changes; it does not make readable content private from ChatGPT. An approved root may contain sensitive files. Path restrictions are not a guarantee against every alias to the same data.

One **Commands** selector applies to all workspaces. Choose the narrowest level that fits the task.

- **Off** blocks new commands. You can still use the file tools within each row's saved access.
- **Workspace only** checks the approved workspaces and allows restricted commands without network access. It includes Git history, hooks and user Git settings. History can contain excluded files.
- **Full access** lets commands run as you without a sandbox, use the network and change files outside approved folders. Read-only settings and exclusions still govern file tools, but they do not restrict Full commands.

Changing a folder or removing the last workspace does not revoke Full. If a change is unconfirmed, choose Off even if commands were already off. Once saved, Off supersedes any earlier request for command access. If the connection stays stopped after a change, use **Connect** separately. See [Shell and Git qualification](file-and-shell.md) for installed build limits.

## Narrow or remove access

To narrow access, select **Read only** and inspect the confirmed result. To remove a grant, choose **Remove [workspace name]** beside that workspace and wait for the confirmed result. Removing access keeps the files on disk.

An admitted workspace change settles the configured connection through the existing stop/access/check operations. Wait for the original result; a separate manual stop or second submission is not part of this ordinary flow. Finish the Workspaces step before reconnecting under **Connect this Mac**. Removing the last workspace leaves no workspace access and blocks continuing the guided flow until a workspace is added and checked.

Pending work or an unknown result may pause permission changes. Choose **Review unresolved actions** in the sidebar to open **Unresolved actions**. This control appears only while something is unresolved. Inspect the original action and use **Refresh status** to observe available evidence. Do not widen access or remove the workspace to erase an uncertain effect. See [Recovery](recovery.md).

[User guides](README.md) · [Detailed setup semantics](../setup-connection.md)
