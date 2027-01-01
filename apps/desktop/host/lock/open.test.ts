// What every holder relies on, over real files and processes: macOS runs the
// shipped lock here, Linux its substitute.
import { spawn, type ChildProcess } from "node:child_process";
import {
  constants,
  fstatSync,
  readdirSync,
  statSync,
  closeSync,
} from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { lockSupported, openLock, openLockSync } from "./open.ts";

const hook = new URL("../../../../tests/support/linuxlock.mjs", import.meta.url)
  .href;
const seam = new URL("./open.ts", import.meta.url).href;
const create = constants.O_RDWR | constants.O_CREAT;

const roots: string[] = [];
const handles: fs.FileHandle[] = [];
const children: ChildProcess[] = [];

afterEach(async () => {
  await Promise.all(handles.splice(0).map((handle) => handle.close()));
  await Promise.all(children.splice(0).map(stop));
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

async function lockFile(): Promise<string> {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-lock-"));
  roots.push(root);
  return path.join(root, "holder.lock");
}

async function take(file: string, lock: "shared" | "exclusive") {
  const handle = await openLock(file, create, lock, 0o600);
  handles.push(handle);
  return handle;
}

// A child this process is just starting holds copies of its descriptors until it
// executes, so a lock whose last holder closed can look taken for some
// milliseconds more. Only a take after a release waits for that.
async function takeReleased(file: string, lock: "shared" | "exclusive") {
  await vi.waitFor(() => take(file, lock), { timeout: 2_000, interval: 5 });
}

// Descriptors of this process that name the lock file.
function descriptors(file: string): number {
  const target = statSync(file);
  return readdirSync("/dev/fd").filter((entry) => {
    try {
      const info = fstatSync(Number(entry));
      return info.dev === target.dev && info.ino === target.ino;
    } catch {
      return false;
    }
  }).length;
}

async function stop(child: ChildProcess): Promise<void> {
  if (child.exitCode !== null || child.signalCode !== null) return;
  const closed = new Promise((resolve) => child.once("close", resolve));
  child.kill("SIGKILL");
  await closed;
}

async function holdElsewhere(file: string): Promise<ChildProcess> {
  const child = spawn(
    process.execPath,
    [
      "--import",
      hook,
      "--input-type=module",
      "-e",
      `const { openLockSync } = await import(${JSON.stringify(seam)});
openLockSync(process.argv[1], ${create}, "exclusive");
process.stdout.write("held\\n");
setInterval(() => {}, 60_000);`,
      file,
    ],
    { stdio: ["ignore", "pipe", "pipe"] },
  );
  children.push(child);
  await new Promise<void>((resolve, reject) => {
    child.stdout!.once("data", () => resolve());
    child.once("error", reject);
    child.once("close", () => reject(new Error("holder ended")));
  });
  return child;
}

describe("kernel lock", () => {
  it("is offered on the hosts the tests run on", () => {
    expect(lockSupported()).toBe(true);
  });

  it.each([
    ["exclusive", "exclusive"],
    ["exclusive", "shared"],
    ["shared", "exclusive"],
  ] as const)(
    "refuses at once while a %s holder keeps out a %s one, leaving nothing open",
    async (first, second) => {
      const file = await lockFile();
      const holder = await take(file, first);
      await expect(openLock(file, create, second)).rejects.toMatchObject({
        code: "EAGAIN",
      });
      expect(() => openLockSync(file, constants.O_RDONLY, second)).toThrow(
        expect.objectContaining({ code: "EAGAIN" }),
      );
      expect(descriptors(file)).toBe(1);
      await holder.close();
      handles.splice(0);
      await takeReleased(file, second);
    },
  );

  it("lets shared holders in together until the last one closes", async () => {
    const file = await lockFile();
    const first = await take(file, "shared");
    const second = openLockSync(file, constants.O_RDONLY, "shared");
    try {
      await first.close();
      handles.splice(0);
      await expect(openLock(file, create, "exclusive")).rejects.toMatchObject({
        code: "EAGAIN",
      });
    } finally {
      closeSync(second);
    }
    await takeReleased(file, "exclusive");
  });

  it("holds across processes until the holder is killed", async () => {
    const file = await lockFile();
    const holder = await holdElsewhere(file);
    await expect(openLock(file, create, "exclusive")).rejects.toMatchObject({
      code: "EAGAIN",
    });
    await stop(holder);
    await takeReleased(file, "exclusive");
  });

  it("refuses a symbolic link and leaves its target unlocked", async () => {
    const file = await lockFile();
    const target = `${file}.target`;
    await fs.writeFile(target, "", { mode: 0o600 });
    await fs.symlink(target, file);
    await expect(openLock(file, create, "exclusive")).rejects.toMatchObject({
      code: "ELOOP",
    });
    expect(() => openLockSync(file, constants.O_RDONLY, "shared")).toThrow(
      expect.objectContaining({ code: "ELOOP" }),
    );
    await take(target, "exclusive");
  });

  it("reports a missing lock file as missing when asked not to create it", async () => {
    const file = await lockFile();
    expect(() => openLockSync(file, constants.O_RDONLY, "shared")).toThrow(
      expect.objectContaining({ code: "ENOENT" }),
    );
  });
});
