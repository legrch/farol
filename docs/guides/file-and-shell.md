# File and Shell operations

Use only capabilities exposed by the connected Farol build. A permission setting, source adapter or native test does not establish that an operation is available through your installed ChatGPT connection. [Current status](../reference/status.md) records that distinction.

## Read files

With a checked workspace and a connected ChatGPT app, ask ChatGPT to list, search or read within the approved folder. Start with [the sample exercise](../start/first-workspace.md). Review the returned scope and any classified error. Unavailable access is not an empty result.

File contents returned through Farol go to ChatGPT. Do not request secrets or approve a broader folder just because a file was refused. Binary files and PDF transfer are not a promised part of the current public File journey.

## Make guarded file changes

In **Setup → Workspaces**, choose **Read & write** in the intended row's **Access** control only when you want changes. ChatGPT manages action confirmations; Farol enforces the saved workspace access. Farol's guarded write/edit path binds the request to an operation identity and, where required, the exact source digest. Review the target and requested change, then inspect the returned result and file.

A refused change, a conflict and an unknown outcome are different results. If Farol cannot confirm whether a change happened, inspect that original operation and the file before any further action. Do not repeat the same change under another operation ID. Recovery may need a retained `.farol-stage-*` directory; do not delete it simply to clear an error.

Installed beta evidence covers catalogue/bootstrap, reads and specific guarded create/edit journeys. It does not qualify every file operation on every later build. [The Computer reference](../computer-parity.md) retains the exact evidence.

## Shell and ordinary Git

A qualified internal installation has completed real ChatGPT → Farol → native Git commits with an unchanged symlinked `commit-msg` hook using an `env`/Python shebang. Controlled fixtures separately verify accepted and rejected commits, normal configuration, system attributes and linked worktrees. Check [the exact installed build and limits](../reference/status.md); the older public download does not inherit this evidence.

Review **Commands** in **Setup → Workspaces** before asking ChatGPT to run anything.

- **Off** blocks new commands and leaves the file tools available under their own permissions.
- **Workspace only** runs restricted commands in checked workspaces without network access. Selecting it approves Git history, hooks and user Git settings across the workspaces. History and linked Git metadata can reveal excluded content. The restricted shell and its executable and interpreter resources require qualification.
- **Full access** runs your login shell without a sandbox. Commands can use the network and change files outside approved folders with your account's permissions. Folder exclusions and read-only settings still apply to file tools but cannot limit Full commands.

Every connection lists the same tools, whatever you choose here. A tool that your choice does not allow does nothing and tells ChatGPT which setting it needs. After a change of **Commands**, a Mac that was connected checks its folders and connects again by itself, and the conversation can go on. If a check fails, choose **Connect** when the folder is in order.

For an authorized repository, begin by asking ChatGPT to run `git status` through Farol. Before a commit, inspect staging again, identify the exact intended paths, and retain the normal hooks and configuration. A hook rejection is a real failure to correct, not permission to bypass the hook. A successful selected Python hook does not authorize arbitrary interpreters or every project's toolchain.

Workspace only cannot fetch, pull or push over the network. Full permits network access, but a permission choice alone does not qualify Git SSH or any particular transport on an installed build.

Choosing Off blocks new commands and asks running commands to stop. Once Off is saved, an earlier request cannot turn commands back on. Detached processes may continue even after the original process exits. Inspect an unconfirmed stop or unknown outcome using the original operation ID. Never repeat an unresolved command.

## Other workflows

Tasks require their own activation and installed/live acceptance. Their source contracts are [technical references](../reference/README.md), not a user procedure for this public beta. Git SSH and PDF/binary preview or transfer are also outside the shipped-capability claim.

[User guides](README.md) · [Folder access](folder-access.md) · [Recovery](recovery.md)
