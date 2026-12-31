# Release

The release module is the desktop launcher. Farol has no in-app update: a new version is [installed by hand](../../../guides/updates.md).

`run-desktop-launcher` is the command the signed launcher of the bundle runs ([signed package](signed-package.md)). Its inbound adapter, `inbound/cli/launcher`, hands the real standard streams to the launcher and returns its exit code unchanged; it exits 78 without output when the executable is unknown or a stream is not a file.

`infra/clients/desktop` starts the desktop as a child of the LaunchServices root and owns that lifetime only. A desktop that announced a drained Quit and then hangs in its exit teardown is ended after a bounded grace.

## Module documents

- [Signed package](signed-package.md): what a Developer ID build is, in which order it is made and what every reader checks.
