# Install a new version

The public build does not update itself yet. To move to a newer release, replace the application; your data stays in your profile.

A copy that can update itself shows a row about updates under **Version** in **Settings → General**. Where you do not see that row, follow these steps.

1. Finish active work, then quit Farol completely with **Command+Q**. Closing the window leaves it running.
2. In Finder, delete **Farol** from **Applications**.
3. Put the new **Farol.app** there. Download it from the [latest release](https://github.com/legrch/farol/releases/latest), or run the [install command](../start/installation.md), which checks the published checksum first.
4. Open Farol and check **Version** in **Settings → General**.

Do not delete the profile folder or the files in it. The public build is unsigned and not notarized; see [macOS security status](../start/installation.md#4-understand-the-macos-security-status).

[User guides](README.md) · [Uninstall safely](uninstall.md)
