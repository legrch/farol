// macOS takes the lock inside `open(2)` itself, so opening and locking are
// one system call with no window between them.
import { constants, openSync } from "node:fs";
import fs from "node:fs/promises";

export type Lock = "shared" | "exclusive";

// macOS/BSD `open(2)` lock flags. Node does not export them; libuv passes
// the numeric flags to the kernel unchanged.
const O_SHLOCK = 0x10;
const O_EXLOCK = 0x20;

function flags(access: number, lock: Lock): number {
  return (
    access |
    (constants.O_NOFOLLOW ?? 0) |
    ((constants as typeof constants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0) |
    (constants.O_NONBLOCK ?? 0) |
    (lock === "exclusive" ? O_EXLOCK : O_SHLOCK)
  );
}

export function lockSupported(): boolean {
  return process.platform === "darwin";
}

export function openLock(
  file: string,
  access: number,
  lock: Lock,
  mode?: number,
): Promise<fs.FileHandle> {
  return fs.open(file, flags(access, lock), mode);
}

export function openLockSync(file: string, access: number, lock: Lock): number {
  return openSync(file, flags(access, lock));
}
