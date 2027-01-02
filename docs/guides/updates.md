# Install a new version

The public build does not update itself yet. To move to a newer release, replace the application; your data stays in your profile.

A copy that can update itself shows a row about updates under **Version** in **Settings → General**. Where you do not see that row, follow these steps.

1. Finish active work, then quit Farol completely with **Command+Q**. Closing the window leaves it running.
2. Run this command in Terminal. It verifies the release, replaces Farol in Applications and opens it.

   ```sh
   curl -fsSL https://raw.githubusercontent.com/legrch/farol/main/scripts/install.sh | sh -s -- --replace latest
   ```

3. Check **Version** in **Settings → General**.

To update by hand, quit Farol, delete **Farol** from **Applications** in Finder and put the new **Farol.app** from the [latest release](https://github.com/legrch/farol/releases/latest) there. Open it and check **Version**.

Farol does not keep an older version; if you want one, install it by hand from its [release](https://github.com/legrch/farol/releases).

Do not delete the profile folder or the files in it. The public build is unsigned and not notarized; see [macOS security status](../start/installation.md#4-understand-the-macos-security-status).

[User guides](README.md) · [Uninstall safely](uninstall.md)
