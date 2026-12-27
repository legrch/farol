import {
  chmod,
  mkdtemp,
  readdir,
  readFile,
  realpath,
  rm,
  writeFile,
  stat,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { writeRunMarker } from "../../../src/apps/desktop/run-marker";
import { createStartup, type StartupPorts } from "./startup";

// Startup admission over scripted owners and a disposable state root. Main's
// `let`s are fields the ports read afresh; the lease and the update relaunch
// are recorders. The run-marker writer is the real one, so a marker on disk is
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
    installedUpdates: { resourcesOrigin: undefined },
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
  await writeRunMarker(root, {
    pid: process.pid,
    now: Date.now(),
    bootTime: 1_000,
    processStart: null,
  });
}

const lease = {} as Parameters<ReturnType<typeof createStartup>["admit"]>[2];
const marker = (root: string) => path.join(root, "running.json");

describe("startup admission", () => {
  it("admits a clean fresh Go start and writes the run marker last", async () => {
    const root = await stateRoot();
    const log: string[] = [];
    const recheck = vi.fn(async () => {});
    const origin = { execution: { directory: "/origin" } };
    const owner = ports(root, {}, log);
    const host = createStartup(owner);
    await expect(
      host.admit(
        { resourcesOrigin: origin, recheck } as never,
        async () => true,
        lease,
      ),
    ).resolves.toBe(true);
    expect(host.runWitness().marker).toBe(await readFile(marker(root), "utf8"));
    expect(host.runWitness().fileInode).toBe(
      String((await stat(marker(root), { bigint: true })).ino),
    );
    expect(owner.installedUpdates.resourcesOrigin).toBe(origin);
    expect(recheck).toHaveBeenCalled();
    expect(host.freshStartup()).toBe(true);
    expect(log).toEqual([
      "stage:before-ready",
      "ready",
      "stage:ready",
      "stage:run-marker",
    ]);
    await expect(stat(marker(root))).resolves.toBeTruthy();
  });

  // A recheck measures the whole installed package.
  it.each([
    ["observed in this lease", true, false, 1],
    ["observed before the lease", false, false, 2],
    ["observed in this lease, after an unclean run", true, true, 4],
  ])(
    "rechecks the package before each effect, %s",
    async (_name, observedInLease, unclean, rechecks) => {
      const root = await stateRoot();
      if (unclean) await crashed(root);
      const log: string[] = [];
      const recheck = vi.fn(async () => {
        log.push("recheck");
      });
      const host = createStartup(ports(root, {}, log));
      await host.admit(
        { resourcesOrigin: {}, recheck } as never,
        async () => true,
        lease,
        observedInLease,
      );
      expect(recheck).toHaveBeenCalledTimes(rechecks);
      // The last one stands right before the run marker.
      expect(log.slice(-2)).toEqual(["recheck", "stage:run-marker"]);
    },
  );

  it("without a compiled core admits a clean predecessor as an ordinary start", async () => {
    const root = await stateRoot();
    const log: string[] = [];
    const host = createStartup(ports(root, { compiledGoCore: null }, log));
    await expect(
      host.admit(undefined as never, async () => true, lease),
    ).resolves.toBe(true);
    expect(host.freshStartup()).toBe(false);
    expect(log.at(-1)).toBe("stage:run-marker");
  });

  it("refuses a lost lease before writing the run marker", async () => {
    const root = await stateRoot();
    const log: string[] = [];
    const host = createStartup(ports(root, {}, log));
    await expect(
      host.admit(undefined as never, async () => false, lease),
    ).rejects.toThrow("STARTUP_PROMOTION_LEASE_LOST");
    expect(log).not.toContain("stage:run-marker");
    await expect(stat(marker(root))).rejects.toMatchObject({ code: "ENOENT" });
  });

  it("goes on after an unclean predecessor that left no document", async () => {
    const root = await stateRoot();
    await crashed(root);
    const log: string[] = [];
    const host = createStartup(ports(root, {}, log));

    await expect(
      host.admit(undefined as never, async () => true, lease),
    ).resolves.toBe(false);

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
    await expect(
      first.admit(undefined as never, async () => true, lease),
    ).resolves.toBe(true);
    // The core failed, so nothing wrote a document, and the app ended without
    // confirming its drain.
    await crashed(root);

    const next = createStartup(ports(root));
    await expect(
      next.admit(undefined as never, async () => true, lease),
    ).resolves.toBe(false);
    expect(next.freshStartup()).toBe(true);
  });

  it.each([
    ["corrupt", "{", 0o600, "SETTINGS_CORRUPT"],
    ["of another shape", '{"schema":2}', 0o600, "SETTINGS_CORRUPT"],
    ["readable by others", "{}", 0o644, "SETTINGS_UNSAFE"],
  ])(
    "refuses an unclean predecessor whose document is %s",
    async (_name, text, mode, error) => {
      const root = await stateRoot();
      await crashed(root);
      const left = await readFile(marker(root), "utf8");
      await writeFile(path.join(root, "config.json"), text, { mode });
      await chmod(path.join(root, "config.json"), mode);
      const log: string[] = [];
      const host = createStartup(ports(root, {}, log));

      await expect(
        host.admit(undefined as never, async () => true, lease),
      ).rejects.toThrow(error);

      // No history move and no new marker.
      expect(log).toEqual(["stage:before-ready", "ready", "stage:ready"]);
      await expect(readFile(marker(root), "utf8")).resolves.toBe(left);
    },
  );
});
