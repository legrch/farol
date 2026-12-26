// Cooperative single-writer lock for one checkout's Dev outputs. It covers
// stop -> proof -> replacement -> cleanup -> spawn of the new Dev.
import fs from "node:fs";
import path from "node:path";
import { holdFileLock } from "./file-lock.mjs";

let held = null;

export function devLifecycleLockPath(root) {
  return path.join(root, "_output/.dev-lifecycle.lock");
}

export async function acquireDevLifecycleLock(
  root,
  { python = "/usr/bin/python3" } = {},
) {
  if (held) throw Error("DEV_LIFECYCLE_LOCK_ALREADY_HELD");
  const output = path.join(root, "_output");
  fs.mkdirSync(output, { recursive: true, mode: 0o755 });
  const info = fs.lstatSync(output);
  if (!info.isDirectory() || info.uid !== process.getuid())
    throw Error("DEV_LIFECYCLE_LOCK_UNAVAILABLE: _output is not owned");
  const lock = await holdFileLock(devLifecycleLockPath(root), { python });
  if (lock.state !== "locked")
    throw Error(
      lock.state === "busy"
        ? "DEV_LIFECYCLE_BUSY: another task dev in this checkout is preparing or launching Dev. Wait until it has launched, then run task dev again."
        : "DEV_LIFECYCLE_LOCK_UNAVAILABLE",
    );
  held = { release: lock.release };
  return held;
}

// Idempotent; a no-op when this process holds no lock.
export async function releaseDevLifecycleLock() {
  const current = held;
  held = null;
  if (current) await current.release();
}
