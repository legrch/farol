# Install Farol on your Mac

[← What Farol does](overview.md) · **Installation** · [Next: connect ChatGPT →](setup.md)

Start here to check what you need, find the public download, and choose the right next step. Installation puts Farol on your Mac; [setup](setup.md) connects a running app to ChatGPT. They are separate steps.

> **Current installation status:** the install command verifies the release and can install a first copy or replace an existing one with `--replace`. Clean-Mac prerequisites and unsigned-app behavior still need separate qualification. See [install a new version](../guides/updates.md) for manual installation.

If your copy supports updates, choose **Farol → Check for Updates…** to see its status in **Settings → General**. When a new version is ready, quit Farol to install it and stay closed, or choose **Restart and Update** to reopen it. If Farol says it can’t update from this folder, move it to Applications and open it there.

## 1. Check what you need

| You need                                       | Details                                                                                                                                                     |
| ---------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **An Apple Silicon Mac**                       | The public package targets `darwin/arm64`. Intel Macs, Windows and Linux do not have a qualified package.                                                   |
| **The required ChatGPT features**              | Your ChatGPT account/workspace must offer Developer mode and Tunnel connections. Check availability before starting; account and organization options vary. |
| **A small sample folder**                      | Use non-sensitive files for the first connection. New Farol workspaces start with Read only access.                                                         |
| **A compatible runtime and connection helper** | A clean-Mac macOS/prerequisite matrix and helper distribution still need qualification. Do not infer compatibility from a successful download.              |

Electron includes its Node runtime and the Go backend is packaged; end users do not need a separate Node, npm or Go installation. Ordinary Git and user Git hooks may still depend on Command Line Tools or their own toolchains. The [source development toolchain](../development/setup.md) is for contributors, not an end-user installation prerequisite list.

## 2. Choose your starting point

| Your situation                         | Next action                                                                                                                                          |
| -------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| **I am installing for the first time** | Review the requirements and macOS security notes, then use the bounded install command below on an Apple Silicon Mac with an empty application slot. |
| **Farol already works on this Mac**    | Keep it. Open it and continue to [the visual setup guide](setup.md), or [install a new version](../guides/updates.md).                               |
| **I want to build Farol from source**  | Use the [development guide](../development/setup.md). Source builds are a separate workflow.                                                         |

## 3. Find the public download

**[Open the latest public release →](https://github.com/legrch/farol/releases/latest)**

On the release page, expand **Assets**. The Apple Silicon archive is named `Farol-<version>-darwin-arm64.zip`; the same release also provides `farol-release.json` and `SHA256SUMS`. GitHub's **Source code** archives are for developers, not the Mac app.

The release page shows the current Latest version. Its label is a catalogue selection, not evidence that installation and connection succeeded on your Mac.

If you inspect a download, save all three assets from the same release in one directory and check the ZIP there:

```sh
shasum -a 256 -c SHA256SUMS
```

The archive should report `OK`. This checks agreement with the published checksum; it does not establish developer identity, notarization or a completed installation. Keep the matching metadata if you need to report a problem.

### Install into an empty slot

```sh
curl -fsSL https://raw.githubusercontent.com/legrch/farol/main/scripts/install.sh | sh -s -- latest
```

The installer downloads and verifies the selected release, checks that no Farol process is running, copies the app into `/Applications/Farol.app` without overwriting another app and asks macOS to open it. It waits up to 30 seconds for Farol to start and checks again three seconds later.

If macOS refuses to open Farol, the installer says it did not open. If the installer cannot find Farol, loses sight of it or cannot read the process list, it says the start could not be confirmed. In either case, **Farol is installed**. If Farol is not open, open it from Applications. If it still does not open, quit Farol if it is running, delete it from Applications and run the command again.

If `/Applications/Farol.app` already exists, quit Farol and [run the command with `--replace latest`](../guides/updates.md).

The [first-install readiness checklist](../reference/install-readiness.md) tracks the remaining work. The [capability status reference](../reference/status.md) contains dated build-specific evidence; its older release inventory is historical, not the current download catalogue.

## 4. Understand the macOS security status

The currently published download is **unsigned and not notarized**. Native assessment of an earlier assessed public artifact rejected it because it had no usable signature; the exact Finder warning was not reproduced. That older observation is not a new assessment of every subsequent release.

If macOS refuses the app, retain the warning and follow the maintainer's accepted distribution path. Removing quarantine or disabling Gatekeeper is not an installation step. A checksum supplies neither a verified developer identity nor Apple's notarization assessment.

<a id="installation-paths-and-adoption"></a>

## 5. Where Farol is installed

The location is **`/Applications/Farol.app`**. Open that outer app from **Applications**. Its nested **Electron Runtime.app** is an internal runtime; do not launch it separately or add it to the Dock.

Older alpha installations used `~/Applications/Farol.app`. Quit such a copy and delete it before you use the one in `/Applications`; the data stays in your profile.

Developers have a separate controlled [source-build](../development/setup.md) path. End users should not run build commands.

## 6. Connect ChatGPT and try a file

Once an accepted installation is running, follow **[Connect Farol to ChatGPT →](setup.md)**. The guide walks through sign-in, folder access, the tunnel, the ChatGPT plugin and the connection test, with written instructions, static images and eight optional animations.

Then try **[your first workspace →](first-workspace.md)**: read a sample file before granting more access. Review [best practices](../guides/best-practices.md) when you are ready for edits or commands.

[← Farol home](../../README.md) · [Connection troubleshooting](../guides/troubleshooting.md) · [Install a new version](../guides/updates.md)
