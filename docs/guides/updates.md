# Install a new version

From 0.6.0, a signed Farol updates itself. Your data stays in your profile.

## Come from 0.5.34 or older

Those versions cannot update to 0.6.0 by themselves. Install 0.6.0 once by hand, with the [command or the download](#replace-farol-by-hand) below. Your profile, settings and sign-in stay.

## How Farol updates itself

Farol checks for a new version one minute after it starts and then once a day. It downloads and prepares a new version in the background. It replaces the app only after you quit:

- Quit Farol with **Command+Q**. Farol installs the new version and stays closed.
- Or choose **Restart and Update** in **Settings → General**. Farol quits, installs the new version and opens again.

Farol replaces the app only when the Quit is confirmed, that is, when it has finished and recorded its work. After an unconfirmed Quit or a crash the app stays as it was, and Farol checks again after the next start. The same holds for a **Force Quit**, unless Farol had already confirmed its Quit.

To check now, choose **Farol → Check for Updates…**. Farol opens **Settings → General** and shows the result under **Version**:

| What you read                                                                     | What it means                                         |
| --------------------------------------------------------------------------------- | ----------------------------------------------------- |
| “Farol checks for updates every day.”                                             | No check has run since this start.                    |
| “Checking for updates…”                                                           | A check or a download is running.                     |
| “Farol is up to date.”                                                            | There is no newer version that Farol accepts.         |
| “Farol `<version>` is ready. It will install when you quit.”                      | The new version is prepared.                          |
| “Farol couldn't check for updates. It will try again later.”                      | The check or the download failed. Check your network. |
| “Farol can't update from this folder. Move it to Applications and open it there.” | Farol cannot replace this copy. See below.            |

Farol cannot replace a copy when your account cannot write to the app or to its folder, or when macOS runs it from a temporary location. The latter happens to an app opened where it was downloaded. Quit Farol, move it to **Applications** in Finder and open it there.

A copy that has no updater shows neither the row nor the menu item. An unsigned build is such a copy. Replace it by hand.

## Replace Farol by hand

1. Finish active work, then quit Farol completely with **Command+Q**. Closing the window leaves it running.
2. Run this command in Terminal. It verifies the release, replaces Farol in Applications and opens it.

   ```sh
   curl -fsSL https://raw.githubusercontent.com/legrch/farol/main/scripts/install.sh | sh -s -- --replace latest
   ```

3. Check **Version** in **Settings → General**.

If the new Farol stops right after it starts, the command puts the earlier one back and says so. If it cannot tell whether the new one runs, it changes nothing more and says so. It refuses a release with a lower version or build number, and an unsigned release over a signed app.

Without Terminal, quit Farol, delete **Farol** from **Applications** in Finder and move the new **Farol.app** from the [latest release](https://github.com/legrch/farol/releases/latest) there. Open it and check **Version**.

## Earlier versions

Farol keeps no earlier version on your Mac. Earlier releases could keep copies in the `installed-updates` folder of the profile. Farol 0.6.0 deletes that folder for good. It begins two minutes after its engine has started, does not ask and makes no backup. If it is interrupted or cannot delete a file, it tries again after the next start.

If you want an older version, install it by hand from its [release](https://github.com/legrch/farol/releases): quit Farol, delete it from **Applications** and move the older **Farol.app** there. An older version may refuse newer settings, see [troubleshooting](troubleshooting.md#farol-will-not-open). An older signed version offers the newest one again.

Do not delete the profile folder or the other files in it.

[User guides](README.md) · [Uninstall safely](uninstall.md)
