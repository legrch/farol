# Install Farol on your Mac

[← What Farol does](overview.md) · **Installation** · [Next: connect ChatGPT →](setup.md)

Start here to check what you need, find the public download, and choose the right next step. Installation puts Farol on your Mac; [setup](setup.md) connects a running app to ChatGPT. They are separate steps.

From 0.6.0, Farol is signed with an Apple Developer ID and notarized by Apple. It then [updates itself](../guides/updates.md), so you install it by hand once.

## 1. Check what you need

| You need                          | Details                                                                                                                                                     |
| --------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **An Apple Silicon Mac**          | The public package targets `darwin/arm64`. Intel Macs, Windows and Linux do not have a qualified package.                                                   |
| **The required ChatGPT features** | Your ChatGPT account/workspace must offer Developer mode and Tunnel connections. Check availability before starting; account and organization options vary. |
| **A small sample folder**         | Use non-sensitive files for the first connection. New Farol workspaces start with Read only access.                                                         |
| **A recent macOS**                | A clean-Mac macOS matrix is still being qualified. Do not infer compatibility from a successful download.                                                   |

Farol includes the connection helper. Electron includes its Node runtime and the Go backend is packaged; end users do not need a separate Node, npm or Go installation. Ordinary Git and user Git hooks may still depend on Command Line Tools or their own toolchains. The [source development toolchain](../development/setup.md) is for contributors, not an end-user installation prerequisite list.

## 2. Choose your starting point

| Your situation                         | Next action                                                                                                 |
| -------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| **I am installing for the first time** | [Download the app](#3-find-the-public-download), or run the [install command](#install-into-an-empty-slot). |
| **I have Farol 0.5.34 or older**       | [Install 0.6.0 once by hand](../guides/updates.md#come-from-0534-or-older). Your data stays.                |
| **I have Farol 0.6.0 or newer**        | Keep it. It [updates itself](../guides/updates.md). Continue to [the visual setup guide](setup.md).         |
| **I want to build Farol from source**  | Use the [development guide](../development/setup.md). A source build is unsigned and does not update.       |

## 3. Find the public download

**[Open the latest public release →](https://github.com/legrch/farol/releases/latest)**

On the release page, expand **Assets**. The Apple Silicon archive is named `Farol-<version>-darwin-arm64.zip`; the same release also provides `farol-release.json`, `SHA256SUMS` and, for updates, `appcast.xml`. GitHub's **Source code** archives are for developers, not the Mac app.

The release page shows the current Latest version. Its label is a catalogue selection, not evidence that installation and connection succeeded on your Mac.

To install by hand, unzip the archive and move **Farol.app** to **Applications** in Finder. Open it there. Do not run it from **Downloads**: a copy that macOS runs from a temporary location cannot update itself. macOS may ask you to confirm that you want to open a downloaded app.

To check a download, save the archive and `SHA256SUMS` from the same release in one directory and run:

```sh
shasum -a 256 -c SHA256SUMS
```

The archive should report `OK`. This checks agreement with the published checksum only. It does not check the signature or notarization.

### Install into an empty slot

```sh
curl -fsSL https://raw.githubusercontent.com/legrch/farol/main/scripts/install.sh | sh -s -- latest
```

The command needs Apple's Command Line Tools. Without them it stops, changes nothing and says so: run `xcode-select --install`, or download the app by hand.

The installer downloads the release and checks its files, its Developer ID signature and Apple's notarization. The notarization check needs a network connection. The installer checks that no Farol process is running, copies the app into `/Applications/Farol.app` without overwriting another app and asks macOS to open it. It waits up to 30 seconds for Farol to start and checks again three seconds later.

If macOS refuses to open Farol, the installer says it did not open. If the installer cannot find Farol, loses sight of it or cannot read the process list, it says the start could not be confirmed. In either case, **Farol is installed**. If Farol is not open, open it from Applications. If it still does not open, quit Farol if it is running, delete it from Applications and run the command again.

If `/Applications/Farol.app` already exists, quit Farol and [run the command with `--replace latest`](../guides/updates.md#replace-farol-by-hand).

The [capability status reference](../reference/status.md) says what works.

## 4. Understand the macOS security status

Releases from 0.6.0 are signed with the Developer ID of team `86WTRL7VG2` and notarized by Apple. The installer refuses a signed release of any other team.

Releases up to 0.5.34 are **unsigned and not notarized**. macOS can refuse such an app when you download it by hand.

If macOS refuses Farol, retain the warning. Removing quarantine or disabling Gatekeeper is not an installation step. Download the latest release again.

<a id="installation-paths-and-adoption"></a>

## 5. Where Farol is installed

The location is **`/Applications/Farol.app`**. Open that outer app from **Applications**. Its nested **Electron Runtime.app** is an internal runtime; do not launch it separately or add it to the Dock.

Older alpha installations used `~/Applications/Farol.app`. Quit such a copy and delete it before you use the one in `/Applications`; the data stays in your profile.

Developers have a separate controlled [source-build](../development/setup.md) path. End users should not run build commands.

## 6. Connect ChatGPT and try a file

Once Farol is running, follow **[Connect Farol to ChatGPT →](setup.md)**. The guide walks through sign-in, folder access, the tunnel, the ChatGPT plugin and the connection test, with written instructions, static images and eight optional animations.

Then try **[your first workspace →](first-workspace.md)**: read a sample file before granting more access. Review [best practices](../guides/best-practices.md) when you are ready for edits or commands.

[← Farol home](../../README.md) · [Connection troubleshooting](../guides/troubleshooting.md) · [Install a new version](../guides/updates.md)
