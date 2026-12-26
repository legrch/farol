# Update an existing Farol installation

This guide is for an installation with an **accepted update baseline**. A manually copied ZIP app may lack that evidence. If you are installing for the first time, start with [installation status](../start/installation.md); an update check cannot manufacture a trusted baseline.

## Review and install an update

1. In **Settings → General**, review **Version** and choose **Check for updates**. Review the installed version, offered version and release notes.
2. If offered, choose **Download Update**. Wait through download and verification; a completed download alone does not mean installation has begun.
3. Finish active work and review open ChatGPT sessions. When the update is ready, choose **Install and Relaunch** once. Farol closes sessions and restarts as part of this action.
4. After relaunch, confirm the displayed version and connection status. Saved access and credentials are intended to remain; review any request for a new current check rather than assuming old attachment proof is still current.

These labels are verified against the audited source. Older builds can have different wording. An installation can be newer than the latest public release; that does not call for a downgrade.

**Remind Me Later** postpones an available or ready update. **Skip This Version** is offered for an available update. **Install updates automatically** is a separate preference in **Settings → General**; review it intentionally. The update dialog also offers **Automatically install updates**. **Continue working** or **Done** closes the relevant ordinary dialog when offered.

## When an update is blocked

Pending or unknown file changes, commands, tasks, an active browser session or inconsistent installation evidence can block an update. Follow the visible reason and settle the original work through its own status. Deleting settings, journals or the app is not a remedy for an unresolved update.

If a check finished with a known pre-installation blocker, a later manual check can reassess current conditions. A pending or unknown helper/apply result must remain attached to its original operation; do not click install again or copy a different app over the slot.

## Recovery

Open **Settings → General → Update recovery…** to see what is known about an update that did not finish. Farol settles it at its next start from what is installed: either the new version is there, or the earlier one is and the update can be tried again. Keep the files of an unfinished update until then.

## Going back to an earlier version

Farol keeps no copy of an earlier version. After the new version has started, the old application is deleted. To use an earlier version, install [its release](https://github.com/legrch/farol/releases) yourself. The install command refuses a release older than the one your profile was last updated to; see [installation status](../start/installation.md).

See [Recovery](recovery.md) and the developer [installed updater contract](../installed-update-runtime.md).

The current internal installation was restored and verified through a controlled replacement, including Quit/relaunch and connector reconnection. That is separate from an OTA successor update. The retained older OTA observations establish their specific transitions only; a separate native Updates window is still planned. See [current status](../reference/status.md) for exact identities and coverage.

[User guides](README.md) · [Current status](../reference/status.md)
