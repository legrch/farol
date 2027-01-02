# Privacy and security

Farol makes selected local resources available to a connected ChatGPT app. Folder approval is a disclosure decision as well as an access decision: requested file contents and tool results can be returned to ChatGPT. Review what you share under your ChatGPT account/workspace policies.

## Folder and command boundaries

Farol's file tools can use only the workspaces you approve, with the read or write access you save. With no workspaces they have no file access. ChatGPT manages action confirmations separately.

Use a narrow project folder and review exclusions. Approved roots may contain sensitive material; Farol does not promise to identify every secret by filename. Path containment is not object-level confidentiality: hardlink aliases and Git history can expose content beyond what a current-file view suggests. Read-only limits allowed changes, not disclosure of readable data.

The **Commands** selector applies across this Mac.

- **Off** blocks new commands and cancels earlier requests for command access that have yet to save. File tools keep their own permissions.
- **Workspace only** limits commands to approved workspaces and blocks network access. Git history can expose older versions of excluded files. Hooks and your Git settings can affect what runs.
- **Full access** runs commands as you, without a sandbox. They can use the network and read or change files outside approved folders. Folder exclusions and read-only settings do not constrain these commands.

These are source permissions. See [installed and live qualification](file-and-shell.md) for what has been tested. Git SSH is outside the shipped capability claim.

## Credentials and browser state

Use a Restricted runtime key scoped to **Tunnels Read and Use**. The audited implementation stores it in a local file restricted to the current user, under a private directory; it does not use Keychain for this store. The submitted key is not read back into the settings field. Local-owner access remains a trust boundary; file permissions are not protection from every process running as you.

Signing in inside Farol creates a dedicated browser session. Keep credentials, cookies, browser profiles and session state private. Removing the app alone does not erase that state or revoke a runtime key. See [Safe uninstall](uninstall.md).

## Diagnostics and uncertain operations

Activity and the support export use allowlisted, content-free fields rather than prompts, answers, file contents, private paths or bearer values. This statement applies to those diagnostic surfaces; it is not a claim that every local state record is content-free. Inspect anything you intend to share and avoid raw profile uploads.

Durable operation identities preserve uncertainty when a reply is lost. An unknown outcome is not permission to repeat a file change, provider Send, command or update. [Recovery](recovery.md) keeps that evidence intact.

## Distribution trust

Releases from 0.6.0 are signed with an Apple Developer ID and notarized by Apple. Earlier releases are not. A SHA-256 check only compares downloaded bytes with the published checksum. See [installation](../start/installation.md#4-understand-the-macos-security-status).

A signed Farol asks GitHub for its update feed one minute after it starts, then daily, and when you ask it to check. It downloads a newer version from the GitHub release. It sends no system profile. It accepts only a feed and a download signed with Farol's update key.

Farol Dev and the installed app use separate profiles and connections. Keep their grants, tunnels and keys separate. The historical owner guard is a protected-path fingerprint, not a filesystem sandbox or a general guarantee of isolation.

[User guides](README.md) · [Technical access policy](../sandbox-approvals.md)
