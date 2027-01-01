# Updating on Quit

The native macOS launcher starts Electron immediately. In a package that supports updates, the launcher keeps the AppKit event loop on the main thread with activation prohibited. It runs the desktop command alongside that loop. The updater has no window, menu or permission prompt.

## Which packages check

The launcher links Cocoa and loads Sparkle 2.11.2 at runtime from `Contents/Frameworks/Sparkle.framework`. It uses the outer app as both the host and the application. The outer `Info.plist` supplies the feed URL, Ed25519 public key, signed feed and bundle identifier requirements, and verification before extraction. The patched framework itself demands an install request and an atomic swap, whatever the plist says. A signed feed failure expires immediately. The package disables automatic checks, automatic installation, pre-extraction key rotation and system profiling.

The Sparkle delegate always returns the feed from the packaged plist, even if a saved preference names another feed. Before starting AppKit the launcher checks for executable regular files at `Versions/B/Sparkle`, `Versions/B/Autoupdate` and `Versions/B/Updater.app/Contents/MacOS/Updater` inside the framework.

Checks require a writable app and enclosing directory outside App Translocation. A missing framework, key, feed or required policy leaves the ordinary command in charge without starting AppKit or sending status. A configured copy in a read-only or translocated location reports `blocked` and skips checks. Builds without cgo, other operating systems and the unsigned script's `farol-backend run-desktop-launcher` path always use passive supervision.

## While the desktop runs

The supervisor checks in the background one minute after startup and then every 24 hours. A desktop check order starts a check immediately and schedules the next one 24 hours from that start. During a check or after staging, an order repeats the latest status.

The launcher writes status on descriptor 8. EOF or a read error still signals launcher loss. The desktop writes orders and Quit frames on descriptor 7. Each line ends in one newline and fits in 256 bytes. For example:

```jsonl
{"schema":"farol.desktop-update/1","state":"ready","version":"1.0.1"}
{"schema":"farol.desktop-update/1","order":"check"}
{"schema":"farol.desktop-quit/1","drained":true,"restart":true}
```

Only `ready` carries the accepted version. The version is empty for `idle`, `checking`, `current`, `failed` and `blocked`. The desktop waits for a valid status before sending an order or requesting a restart, and sends no order while a check runs or an update is staged. The launcher retains the latest status until startup and drops writes to a full or closed pipe.

An offer must be a fresh download with a strictly higher three-part version and a strictly higher decimal build number. The launcher dismisses informational, resumed and rejected offers without permanently skipping their version. Sparkle verifies the feed and download and prepares the update. The driver holds the ready reply and the supervisor stops checking.

A failed check leaves the desktop running. Update diagnostics contain only the error domain and numeric code. There is no update window or automatic relaunch.

## When the desktop exits

The supervisor cancels an outstanding check. It approves replacement only if an update is staged, the launcher received the exact drained Quit frame and the desktop returned code zero. An unconfirmed Quit, missing frame or nonzero code causes discard. The launcher's exit code follows the desktop even when the update fails.

The desktop confirms and records all work before sending the exact drained Quit frame. It then deliberately sends itself `SIGKILL` to avoid hanging in Electron teardown. The launcher reaps the desktop before deciding and reports code zero for this exit.

The patched installer requires an explicit install request before it can replace the app after host termination. Dismissal, a launcher crash or termination of the launcher before approval leaves the current installation in place. The approved updater asks the launcher to terminate and performs an atomic swap after process exit. Farol stays closed unless the drained Quit frame explicitly requests a restart into a staged update.

A system request to quit before approval sends SIGTERM through the launcher's ordinary forwarding path. The native launcher catches SIGTERM and SIGINT before AppKit starts, forwards queued signals once the desktop runs and ignores signals after reaping it. It waits for the desktop's decision and then ends with the desktop's code, so a log-out is never held up. A check never asks the desktop to quit.
