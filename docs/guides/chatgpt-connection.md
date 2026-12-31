# Add Farol to ChatGPT

ChatGPT may call this an **app**, **connector** or **plugin**. In these guides, the ChatGPT app is the connection attached to your Secure MCP Tunnel; it is separate from Farol's Mac app. You need a [configured local connection](../start/first-connection.md) and access to the relevant ChatGPT workspace features.

## Attach the intended tunnel

1. In Farol, open **Setup → Add to ChatGPT** after the **Sign in**, **Workspaces** and **Connect this Mac** checks pass. Choose **Open ChatGPT Apps**.
2. In the intended ChatGPT workspace, open **Plugins → Add → Add custom MCP server**. Reuse a plugin already attached to this tunnel instead of creating a duplicate.
3. If a new plugin is needed, enter **Name: the editable app name shown in Farol**, **Connection: Tunnel**, the same **Tunnel ID**, and **Authentication: No authentication**. Read the risk disclosure and decide whether to accept it before choosing **Create as a plugin**.
4. Review the separate **Connect** dialog, including its data-sharing notice. Choose **Connect** once and wait for the existing result. Find Farol in the plugin list after it connects.
5. To review tool confirmations, use **⋯ → Manage → Permission**. The **Permissions** page offers Always ask, Allow read-only tools, Allow low-risk tools (Default), and Allow all tools (Elevated risk). See [permission choices](best-practices.md#choose-chatgpt-permissions-deliberately). Allow all tools is optional, not a setup requirement.

These external screens were checked against current references from 6 November 2026. Farol's button still says **Open ChatGPT Apps**, while ChatGPT uses Plugins; account-specific labels and availability may differ. Farol may describe No authentication as None or No additional sign-in. If the creation control, Developer mode or Tunnel is unavailable, stop and check workspace availability; a URL alone does not establish eligibility. Do not improvise a public server URL or substitute another environment's tunnel.

[Watch the illustrated plugin flow](../start/setup.md#6-add-farol-to-chatgpt). It shows the permission choices without changing the default or creating any real credential.

## Test the connection

In **Setup → Add to ChatGPT**, choose **Test in ChatGPT** once. It is the same plain message as **Ping** in the ChatGPT toolbar: Farol shows the ChatGPT home page, opens a new ordinary chat, selects the app chosen in Setup, types `farol test` and clicks Send once. It does not wait for the answer or judge it, and it never sends again by itself.

- **Sent. This step completes when ChatGPT calls Farol.** (**Sent. Look at the answer in ChatGPT.** for the toolbar.) The click was made.
- **Not known whether the message was sent.** Look in ChatGPT before you send again.
- **Nothing was sent**, with the reason: for example, the composer already holds a draft, or the app could not be selected.

## After an update of Farol

ChatGPT keeps the tool list that it read when the app was connected. When a new version of Farol adds or changes tools, refresh the app's tools once in its ChatGPT settings. A change of folders, access or **Commands** needs no refresh.

## Recognize completion

Farol marks the app as connected the first time ChatGPT calls it over this tunnel with this key, and the page then shows **✓ Everything works**. A provider answer or app name alone does not establish this. The confirmation stays over restarts, new versions and folder changes; a changed tunnel, key or chosen app ends it. It grants no access. Choose **Start using Farol** when all four Setup steps pass.

Use [Troubleshooting](troubleshooting.md) for a mismatch and [Recovery](recovery.md) for an unknown result. Review [Workspace access](folder-access.md) before asking ChatGPT to read project files.

**Activity** shows requests by default. Select **System** to inspect background connection observations or **All** to see both. A terminal process record displays its exit separately from the fact that the observation was recorded; expand the entry for its details.

[User guides](README.md) · [Documentation](../README.md)
