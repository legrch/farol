# Release

The release module supervises the packaged desktop. A native macOS package with the update framework can [update on a drained Quit](update.md). Other packages are [updated by hand](../../../guides/updates.md).

The [native launcher](signed-package.md) stays at `Contents/MacOS/Farol` for the desktop's lifetime. It runs the release command in its own process through `boot/launcher`. The default unsigned script and existing installations still enter the same command through `farol-backend run-desktop-launcher`.

The inbound adapter, `inbound/cli/launcher`, passes the standard streams and arguments through and returns the desktop launcher's exit code. It exits 78 without output when the executable is unknown or a stream is not a file.

`infra/clients/desktop` starts the desktop as a child of the LaunchServices root and owns that lifetime only. A desktop that announced its exit (after a drained Quit, or after one that is not confirmed) and then hangs in its exit teardown is ended after a bounded grace. Only a drained Quit ended that way counts as a clean exit.

The desktop writes Quit frames on descriptor 7, and [update orders](update.md) once it knows that updates are possible. It reads a second pipe on descriptor 8 when the launcher sets both `FAROL_DESKTOP_LIFETIME=1` and `FAROL_DESKTOP_LIFELINE=1`. The desktop consumes the second flag before starting children. Only the launcher holds the write end. It writes nothing there but the [update status](update.md), and only in a package that can update. EOF or a read error asks for the same Quit as SIGTERM, even during startup.

Launcher loss starts a 90-second deadline. If admission is still pending when it expires, the desktop ends immediately and leaves the run marker for recovery. Once Quit is armed, the deadline shares the record gate with Force Quit. A failed Quit frame on a watched launch also signals launcher loss. After loss the desktop skips Electron teardown and reports a clean end only for a fully recorded drain.

## Old versions

A profile folder can hold whole copies of other versions of Farol in `installed-updates`. Nothing reads them. The engine removes that folder without a question and without a copy, two minutes after it has started, through the job in `inbound/jobs/versions`.

- There is a job only when the state directory of the launch is exactly `farol-state` in `Library/Application Support/io.github.legrch.farol` of the launch's home (`domain/versions`). Dev, Owner Preview and an engine run over another directory have none.
- `infra/repos/versions` opens, lists and changes nothing else in the profile folder and follows no link. A link, a file or a folder of another account under that name is left as it is.
- The folder goes entry by entry, and the folder of each version by itself, so the end of the engine waits for one version at most. The next start goes on with what is left.
- A failure is not shown and is not retried in the same run. It does not end or fail the engine.

## Module documents

- [Updates](update.md) covers the optional Sparkle client, the check schedule and the decision at Quit.
- [Signed package](signed-package.md): what a Developer ID build is, in which order it is made and what every reader checks.
