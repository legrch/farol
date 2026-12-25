// The two-step Linux lock against every way its tool can end. Linux runs the
// real `flock(1)`; macOS has none, so there a stand-in makes the same
// `flock(2)` call on the same inherited descriptor, which keeps this logic
// covered on both. Neither run is evidence about the shipped macOS lock.
import {
  closeSync,
  constants,
  fstatSync,
  openSync,
  readdirSync,
  statSync,
} from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { flockLock, lockSupported } from "./linux.ts";

const create = constants.O_RDWR | constants.O_CREAT;
const platform = Object.getOwnPropertyDescriptor(process, "platform")!;

// Takes what `flock(1)` takes: `-n -x|-s -E <status> <descriptor>`.
const STAND_IN = `#!/usr/bin/python3
import fcntl, sys
words = sys.argv[1:]
kind = fcntl.LOCK_EX if "-x" in words else fcntl.LOCK_SH
try:
    fcntl.flock(int(words[-1]), kind | fcntl.LOCK_NB)
except BlockingIOError:
    sys.exit(int(words[words.index("-E") + 1]))
`;

let root: string;
let file: string;
let flock: string;

beforeEach(async () => {
  root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-linux-lock-"));
  file = path.join(root, "holder.lock");
  flock =
    process.platform === "linux"
      ? "/usr/bin/flock"
      : await tool("flock", STAND_IN);
});
afterEach(async () => {
  vi.unstubAllEnvs();
  Object.defineProperty(process, "platform", platform);
  await fs.rm(root, { recursive: true, force: true });
});

async function tool(name: string, script: string): Promise<string> {
  const target = path.join(root, name);
  await fs.writeFile(target, script, { mode: 0o700 });
  return target;
}

const lock = (executable = flock, timeoutMs = 5_000) =>
  flockLock({ tool: executable, timeoutMs });

// Descriptors of this process that name `subject`.
function descriptors(subject: string): number {
  const target = statSync(subject);
  return readdirSync("/dev/fd").filter((entry) => {
    try {
      const info = fstatSync(Number(entry));
      return info.dev === target.dev && info.ino === target.ino;
    } catch {
      return false;
    }
  }).length;
}

// Every refusal: the code, the reason, and no descriptor left behind, in both
// the promise and the synchronous form.
async function refused(
  subject: ReturnType<typeof flockLock>,
  code: string,
  reason: string,
  arrange: () => Promise<void> = async () => {},
) {
  const expected = expect.objectContaining({
    code,
    message: `FAROL_LINUX_LOCK_${reason}: ${file}`,
  });
  await arrange();
  await expect(subject.openLock(file, create, "exclusive")).rejects.toEqual(
    expected,
  );
  await arrange();
  expect(() => subject.openLockSync(file, create, "exclusive")).toThrow(
    expected,
  );
}

async function free(): Promise<boolean> {
  try {
    await (await lock().openLock(file, create, "exclusive")).close();
    return true;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "EAGAIN") throw error;
    return false;
  }
}

describe("Linux lock", () => {
  it("answers a descriptor that holds the lock after the tool has exited", async () => {
    const handle = await lock().openLock(file, create, "exclusive", 0o600);
    try {
      expect((await handle.stat()).mode & 0o777).toBe(0o600);
      expect(await free()).toBe(false);
    } finally {
      await handle.close();
    }
    expect(await free()).toBe(true);
  });

  it("says busy, and only busy, when somebody else holds it", async () => {
    const holder = lock().openLockSync(file, create, "exclusive");
    try {
      await refused(lock(), "EAGAIN", "BUSY");
      expect(descriptors(file)).toBe(1);
    } finally {
      closeSync(holder);
    }
  });

  it("shares with shared holders and not with an exclusive one", async () => {
    const first = lock().openLockSync(file, create, "shared");
    const second = lock().openLockSync(file, constants.O_RDONLY, "shared");
    try {
      await refused(lock(), "EAGAIN", "BUSY");
    } finally {
      closeSync(first);
      closeSync(second);
    }
  });

  it("follows no link", async () => {
    await fs.writeFile(`${file}.target`, "");
    await fs.symlink(`${file}.target`, file);
    await expect(
      lock().openLock(file, create, "exclusive"),
    ).rejects.toMatchObject({ code: "ELOOP" });
    expect(() => lock().openLockSync(file, create, "exclusive")).toThrow(
      expect.objectContaining({ code: "ELOOP" }),
    );
  });

  it.each([
    ["replaced", "os.replace(target + '.other', target)"],
    ["removed", "os.unlink(target)"],
    [
      "relinked",
      "os.replace(target, target + '.moved')\nos.symlink(target + '.moved', target)",
    ],
  ])("refuses a path %s between open and lock", async (_name, mutation) => {
    const interfering = await tool(
      "interfering",
      `#!/usr/bin/python3
import os, subprocess, sys
target = ${JSON.stringify(file)}
${mutation}
sys.exit(subprocess.run([${JSON.stringify(flock)}, *sys.argv[1:]], pass_fds=(3,)).returncode)
`,
    );
    await refused(lock(interfering), "ESTALE", "PATH_CHANGED", async () => {
      await fs.rm(file, { force: true });
      await fs.writeFile(`${file}.other`, "");
    });
  });

  it("says the tool is missing instead of that the lock file is", async () => {
    await refused(lock(path.join(root, "absent")), "ENOLCK", "TOOL_MISSING");
    expect(descriptors(file)).toBe(0);
  });

  it("says a tool that cannot be started is not a lock", async () => {
    const plain = path.join(root, "plain");
    await fs.writeFile(plain, "not a program", { mode: 0o600 });
    await refused(lock(plain), "ENOLCK", "TOOL_UNSTARTED");
    expect(descriptors(file)).toBe(0);
  });

  it("gives up on a tool that hangs, and releases what the tool had locked", async () => {
    const hanging = await tool(
      "hanging",
      `#!/usr/bin/python3
import fcntl, os
fcntl.flock(3, fcntl.LOCK_EX)
os.execv("/bin/sleep", ["sleep", "30"])
`,
    );
    const started = Date.now();
    await refused(lock(hanging, 1_000), "ENOLCK", "TOOL_TIMEOUT");
    expect(Date.now() - started).toBeLessThan(20_000);
    expect(descriptors(file)).toBe(0);
    expect(await free()).toBe(true);
  });

  it.each([
    ["another status", "exit 1"],
    ["a signal", "kill -TERM $$"],
  ])("takes %s from the tool as failure", async (_name, end) => {
    const failing = await tool("failing", `#!/bin/sh\n${end}\n`);
    await refused(lock(failing), "ENOLCK", "TOOL_FAILED");
    expect(descriptors(file)).toBe(0);
  });

  it("gives the tool none of the caller's environment", async () => {
    vi.stubEnv("FAROL_LOCK_SENTINEL", "leaked");
    const report = path.join(root, "environment");
    const reporting = await tool(
      "reporting",
      `#!/bin/sh\nenv > ${JSON.stringify(report)}\n`,
    );
    closeSync(lock(reporting).openLockSync(file, create, "exclusive"));
    const seen = await fs.readFile(report, "utf8");
    expect(seen).toContain("LC_ALL=C\n");
    expect(seen).not.toContain("FAROL_LOCK_SENTINEL");
    expect(seen).not.toContain(`HOME=${os.homedir()}`);
  });

  it("locks a descriptor that already has the number of the tool's slot", () => {
    // The next open takes the lowest free number: make that one the slot. A
    // thread of the runner may open or close a file in between; then again.
    let slot = -1;
    let held = -1;
    for (
      let tries = 0;
      tries < 100 && (tries === 0 || held !== slot);
      tries++
    ) {
      if (held !== -1) closeSync(held);
      slot = openSync("/dev/null", "r");
      closeSync(slot);
      held = flockLock({
        tool: flock,
        timeoutMs: 5_000,
        slot,
      }).openLockSync(file, create, "exclusive");
    }
    try {
      expect(held).toBe(slot);
      expect(() => lock().openLockSync(file, create, "shared")).toThrow(
        expect.objectContaining({ code: "EAGAIN" }),
      );
    } finally {
      closeSync(held);
    }
  });

  it.each([
    ["linux", true],
    ["darwin", false],
    ["win32", false],
  ])("is offered on %s: %s", (value, offered) => {
    Object.defineProperty(process, "platform", { ...platform, value });
    expect(lockSupported()).toBe(offered);
  });
});
