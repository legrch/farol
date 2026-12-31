import {
  mkdtemp,
  readdir,
  readFile,
  realpath,
  rm,
  stat,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { leaveRunMarker } from "../../../../tests/support/marker";
import { createStartup, type StartupPorts } from "./startup";

// Startup admission over scripted owners and a disposable state root. Main's
// `let`s are fields the ports read afresh; the lease is scripted. The run-marker writer is the real one, so a marker on disk is
// the evidence that admission completed. These cases cover the fresh, no-core,
// lost-lease and unclean-predecessor paths.

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(
    roots.splice(0).map((root) => rm(root, { recursive: true, force: true })),
  );
});

async function stateRoot(): Promise<string> {
  const root = await realpath(
    await mkdtemp(path.join(os.tmpdir(), "farol-startup-")),
  );
  roots.push(root);
  return root;
}

function ports(
  root: string,
  overrides: Partial<StartupPorts> = {},
  log: string[] = [],
): StartupPorts {
  return {
    app: {
      whenReady: async () => {
        log.push("ready");
      },
      hasSingleInstanceLock: () => true,
    },
    stateRoot: root,
    compiledGoCore: {},
    checkSettings: async () => {},
    desktopAdmission: { quitInProgress: false },
    primaryInstanceLock: () => true,
    runtimeStopping: () => false,
    startupStage: (stage) => log.push(`stage:${stage}`),
    ...overrides,
  };
}

/** The marker of a predecessor that ended in another boot. */
async function crashed(root: string): Promise<void> {
  await rm(path.join(root, "running.json"), { force: true });
  await leaveRunMarker(root, {
    pid: process.pid,
    now: Date.now(),
    bootTime: 1_000,
    processStart: null,
  });
}

const marker = (root: string) => path.join(root, "running.json");

describe("startup admission", () => {
  it("admits a clean fresh Go start and writes the run marker last", async () => {
    const root = await stateRoot();
    const log: string[] = [];
    const owner = ports(root, {}, log);
    const host = createStartup(owner);
    await expect(host.admit(async () => true)).resolves.toBe(true);
    expect(host.runWitness().marker).toBe(await readFile(marker(root), "utf8"));
    expect(host.runWitness().fileInode).toBe(
      String((await stat(marker(root), { bigint: true })).ino),
    );
    expect(host.freshStartup()).toBe(true);
    expect(log).toEqual([
      "stage:before-ready",
      "ready",
      "stage:ready",
      "stage:run-marker",
    ]);
    await expect(stat(marker(root))).resolves.toBeTruthy();
  });

  it("without a compiled core admits a clean predecessor as an ordinary start", async () => {
    const root = await stateRoot();
    const log: string[] = [];
    const host = createStartup(ports(root, { compiledGoCore: null }, log));
    await expect(host.admit(async () => true)).resolves.toBe(true);
    expect(host.freshStartup()).toBe(false);
    expect(log.at(-1)).toBe("stage:run-marker");
  });

  it("refuses a lost lease before writing the run marker", async () => {
    const root = await stateRoot();
    const log: string[] = [];
    const host = createStartup(ports(root, {}, log));
    await expect(host.admit(async () => false)).rejects.toThrow(
      "STARTUP_PROMOTION_LEASE_LOST",
    );
    expect(log).not.toContain("stage:run-marker");
    await expect(stat(marker(root))).rejects.toMatchObject({ code: "ENOENT" });
  });

  it("goes on after an unclean predecessor that left no document", async () => {
    const root = await stateRoot();
    await crashed(root);
    const log: string[] = [];
    const host = createStartup(ports(root, {}, log));

    await expect(host.admit(async () => true)).resolves.toBe(false);

    // The interrupted first run is preserved like any other, and Go writes
    // the document this run.
    await expect(readdir(path.join(root, "run-history"))).resolves.toHaveLength(
      1,
    );
    expect(log.at(-1)).toBe("stage:run-marker");
  });

  it("lets a relaunch through after a first run whose core never started", async () => {
    const root = await stateRoot();
    const first = createStartup(ports(root));
    await expect(first.admit(async () => true)).resolves.toBe(true);
    // The core failed, so nothing wrote a document, and the app ended without
    // confirming its drain.
    await crashed(root);

    const next = createStartup(ports(root));
    await expect(next.admit(async () => true)).resolves.toBe(false);
    expect(next.freshStartup()).toBe(true);
  });

  it("keeps the previous history and marker when Go refuses the settings", async () => {
    const root = await stateRoot();
    await crashed(root);
    const left = await readFile(marker(root), "utf8");
    const log: string[] = [];
    const host = createStartup(
      ports(
        root,
        {
          checkSettings: async () => {
            throw new Error("SETTINGS_CORRUPT");
          },
        },
        log,
      ),
    );
    await expect(host.admit(async () => true)).rejects.toThrow(
      "SETTINGS_CORRUPT",
    );
    expect(log).toEqual(["stage:before-ready", "ready", "stage:ready"]);
    await expect(readFile(marker(root), "utf8")).resolves.toBe(left);
  });
});
