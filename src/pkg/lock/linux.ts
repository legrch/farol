// The Linux twin of `darwin.ts`, for tests and a later Linux development
// build. It is never part of the macOS application: the build policy refuses
// a bundle that carries its `FAROL_LINUX_LOCK` marker.
//
// Linux has no lock flags on `open(2)`, so this opens without following
// links and then has `flock(1)` lock the inherited descriptor. The lock
// belongs to the open file description, which the parent keeps after the
// tool exits, and the kernel drops it on the last close or on process death.
//
// Open and lock are therefore two steps, and another process can change the
// path between them. Afterwards the path must still name the locked inode.
// That check is enough because no lock holder ever unlinks or renames its
// lock file: two openers of one path get one inode, and `flock` decides
// between them in whichever order they arrive. A file replaced from outside
// is caught here or, later, by the holder's own identity fence.
//
// Callers only ever lock a descriptor they have just opened, so no lock is
// converted between shared and exclusive (which `flock` does not do
// atomically).
import { spawnSync } from "node:child_process";
import { closeSync, fstatSync, lstatSync, openSync, constants } from "node:fs";
import fs from "node:fs/promises";

import type { Lock } from "./darwin.ts";

export type { Lock };

// The status that means only "somebody else holds it".
const BUSY = 201;

// `slot` is where the descriptor lands in the tool; only a test moves it, to
// meet a descriptor that already has that number.
export function flockLock(
  options: Readonly<{ tool: string; timeoutMs: number; slot?: number }>,
) {
  const slot = options.slot ?? 3;

  function refusal(code: string, reason: string, file: string): Error {
    return Object.assign(new Error(`FAROL_LINUX_LOCK_${reason}: ${file}`), {
      code,
    });
  }

  // Returns only on proven success. ENOENT is never an answer from here: a
  // probe reads it as "no lock file, so nobody holds it".
  function take(fd: number, file: string, lock: Lock): void {
    const tool = spawnSync(
      options.tool,
      [
        "-n",
        lock === "exclusive" ? "-x" : "-s",
        "-E",
        String(BUSY),
        String(slot),
      ],
      {
        env: { LC_ALL: "C" },
        stdio: [...Array<"ignore">(slot).fill("ignore"), fd],
        timeout: options.timeoutMs,
        killSignal: "SIGKILL",
      },
    );
    if (tool.error) {
      const code = (tool.error as NodeJS.ErrnoException).code;
      const reason =
        code === "ENOENT"
          ? "TOOL_MISSING"
          : code === "ETIMEDOUT"
            ? "TOOL_TIMEOUT"
            : "TOOL_UNSTARTED";
      throw refusal("ENOLCK", reason, file);
    }
    if (tool.status === BUSY) throw refusal("EAGAIN", "BUSY", file);
    if (tool.status !== 0 || tool.signal !== null) {
      throw refusal("ENOLCK", "TOOL_FAILED", file);
    }
    let same = false;
    try {
      const opened = fstatSync(fd, { bigint: true });
      const named = lstatSync(file, { bigint: true });
      same = named.dev === opened.dev && named.ino === opened.ino;
    } catch {
      // A path that cannot be read again no longer names the locked file.
    }
    if (!same) throw refusal("ESTALE", "PATH_CHANGED", file);
  }

  const flags = (access: number) =>
    access | constants.O_NOFOLLOW | constants.O_NONBLOCK;

  return Object.freeze({
    async openLock(
      file: string,
      access: number,
      lock: Lock,
      mode?: number,
    ): Promise<fs.FileHandle> {
      const handle = await fs.open(file, flags(access), mode);
      try {
        take(handle.fd, file, lock);
      } catch (error) {
        await handle.close();
        throw error;
      }
      return handle;
    },
    openLockSync(file: string, access: number, lock: Lock): number {
      const fd = openSync(file, flags(access));
      try {
        take(fd, file, lock);
      } catch (error) {
        closeSync(fd);
        throw error;
      }
      return fd;
    },
  });
}

export function lockSupported(): boolean {
  return process.platform === "linux";
}

export const { openLock, openLockSync } = flockLock({
  tool: "/usr/bin/flock",
  timeoutMs: 5_000,
});
