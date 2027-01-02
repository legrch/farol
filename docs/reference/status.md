# Current capability and distribution status

This page describes Farol 0.6.0. It separates what the source does from what was witnessed on a Mac.

## Distribution

- Releases are on [GitHub](https://github.com/legrch/farol/releases). The package is for Apple Silicon Macs.
- From 0.6.0 releases are signed with the Developer ID of team `86WTRL7VG2` and notarized by Apple. Earlier releases are unsigned.
- From 0.6.0 a signed Farol [updates itself](../guides/updates.md). It keeps no earlier version.
- A clean-Mac macOS matrix is not qualified. Neither are Intel Macs, Windows or Linux.
- The signed release is not yet witnessed on a Mac: see [the open checks](install-readiness.md).

Farol includes Electron's Node runtime, the Go backend and the connection helper. The package also carries `computer-safe-open.py`, which nothing runs ([runtime dependencies](../development/runtime-dependencies.md)).

## User-facing capabilities

The witnesses below are from builds before 0.6.0. They do not qualify the 0.6.0 bytes.

| Capability                          | Confirmed scope and limits                                                                                                                                                                                                                                                                              |
| ----------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Workspace catalogue and File access | Installed connector catalogue and file-read route verified. Existing guarded create/edit witnesses remain scoped to their exact builds and operations. A current workspace grant is required.                                                                                                           |
| Local Shell and ordinary Git        | Real ChatGPT → installed Farol → native Git commit succeeded with the existing symlinked `commit-msg` hook and its `env`/Python interpreter intact. Controlled hook acceptance/rejection, normal Git configuration, system attributes and linked-worktree fixtures passed separately.                   |
| Shell results and lifecycle         | stdout/stderr, exit status, retained result after Quit/relaunch/reconnect, and controlled cancellation were checked. Root exit and drained output do not establish universal descendant cleanup; installed cleanup evidence remains unverified. Installed timeout-specific acceptance is still pending. |
| Arbitrary project hooks             | Not broadly qualified. Selected Python/toolchain paths are pinned; arbitrary Python installations, Go/TypeScript hooks and writable executables are not implicitly authorized.                                                                                                                          |
| Git SSH / remote operations         | Not available through the current generic Shell: network authority is `none` and SSH is not selected. A source push performed by the development host does not qualify Farol transport.                                                                                                                 |
| Task / Agent workflows              | The normal task lifecycle is not available: the task tools refuse. Contracts and fixture tests are not shipping lifecycle controls.                                                                                                                                                                     |
| PDF / image preview and transfer    | Separate implementation remains unaccepted; no installed/live availability claim.                                                                                                                                                                                                                       |
| Models / Chat continuation          | Draft source and account observations do not qualify dynamic model switching or durable provider continuation.                                                                                                                                                                                          |
| Activity history                    | Current React view is bounded and window-local. Durable, authorized cross-origin activity is still product work.                                                                                                                                                                                        |
| Connection receipt                  | Actual successful commands prove their individual route. The Setup attachment receipt was separately `not_checked`; do not label the whole wizard accepted from a command result.                                                                                                                       |
| Sleep / broad network recovery      | Dedicated real-device and current-build qualification remains pending. Injected events do not establish hardware behavior.                                                                                                                                                                              |

A direct conversation does not outlive its engine in the window. After the engine was replaced, the window still shows the old conversation as open and holds a new one off until it is loaded again ([what a lost engine leaves](../desktop-core.md)). Still to build before a shipped build opens the direct conversation: the owner begins a new one without a reload, and the old transcript stays readable, marked as ended.

[Documentation verification](documentation-verification.md) records the sources of the guides; [acceptance history](acceptance-history.md) retains older observations.

[Technical references](README.md) · [Documentation](../README.md)
