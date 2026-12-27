import fs, { mkdtemp, readFile, rm, stat } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  runMarkerPath,
  writeOwnedRunMarker,
} from "../../../src/apps/desktop/run-marker";
import { createCell } from "./cell";
import { createSequence } from "./sequence";
import { assembleQuit, type QuitPorts } from "./quit";
import { createCleanups } from "./cleanups";

vi.mock("electron", () => ({ BrowserWindow: class {}, screen: {} }));
// The window itself is not under test here: what it is told, and its button.
const panel = vi.hoisted(() => ({
  stages: [] as string[],
  force: null as null | (() => void),
}));
vi.mock("../quit/panel", () => ({
  QUIT_PANEL_SIZE: { width: 380, height: 270 },
  createQuitProgressWindow: (options: { onForce: () => void }) => {
    panel.stages = [];
    panel.force = options.onForce;
    return {
      observe: (stage: { stage: string }) =>
        void panel.stages.push(stage.stage),
      dispose: () => {},
    };
  },
}));

// The assembly over recording owners and a real private state root: the drain,
// the claim, collect and record steps and the exit are the production ones.
// Electron, the launcher and the process are fakes; no window is shown and
// nothing is killed.

const PID = 4_242;
const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots.splice(0).map((root) => rm(root, { recursive: true, force: true })),
  );
});

async function fixture(
  options: Readonly<{
    announce?: boolean;
    updaterClose?: () => Promise<void>;
    /** False for a previous run that left its marker behind. */
    previousRunClean?: boolean;
    compiledGoCore?: unknown;
    closeTaskSaves?: (deadlineAt: number) => Promise<void>;
  }> = {},
) {
  const root = await mkdtemp(path.join(os.tmpdir(), "farol-quit-"));
  roots.push(root);
  const { witness } = await writeOwnedRunMarker(root, {
    pid: PID,
    now: 0,
    bootTime: null,
    processStart: "Thu Jan  1 00:00:00 1970",
  });
  const log: string[] = [];
  let listener: ((event: { preventDefault(): void }) => void) | undefined;
  const mark = (name: string) => () => void log.push(name);
  const flushable = (name: string) =>
    ({
      flushStorageData: mark(`flush:${name}`),
      cookies: { flushStore: async () => {} },
    }) as never;
  const drained = createCell(false);
  const stagingCleanups = createCleanups();
  let quitting = false;
  const startup = createSequence(() => quitting);
  const ports: QuitPorts = {
    app: {
      on: (event, value) => {
        log.push(`on:${event}`);
        listener = value;
      },
      exit: (code) => void log.push(`exit:${code}`),
    },
    process: {
      pid: PID,
      kill: (pid, signal) => {
        log.push(`kill:${pid}:${String(signal)}`);
        return true;
      },
      removeAllListeners: () => process,
    },
    session: {
      defaultSession: flushable("default"),
      fromPartition: (partition) => flushable(partition),
    },
    activeDesktopIdentity: {
      chatGptPartition: "chatgpt",
      runtimePartition: "runtime",
    },
    statePaths: () => ({ state: root }),
    windowMode: "hidden",
    selectedVisibleTestPlacement: () => {
      throw new Error("no window in a hidden run");
    },
    trace: () => null,
    drained,
    announce: () => {
      log.push("announce");
      return options.announce ?? true;
    },
    drainedExit: mark("drained-exit"),
    disposeMenuBar: mark("dispose-menu"),
    startup,
    runWitness: witness,
    previousHostAdmissionReady: options.previousRunClean ?? true,
    compiledGoCore:
      options.compiledGoCore === undefined ? {} : options.compiledGoCore,
    stagingCleanups,
    desktopAdmission: {
      beginQuit: () => {
        quitting = true;
        log.push("claim");
      },
      told: async () => true,
    },
    cancelConnectorResume: mark("cancel-resume"),
    connectorTransportWatch: { current: null },
    connectorTransportTimer: { current: null },
    connectorConnection: { close: mark("close:connection") },
    isolatedE2EHome: undefined,
    connectorStatusTimer: { current: null },
    installedUpdates: {
      close:
        options.updaterClose ?? (async () => void log.push("close:updater")),
      stopTimer: mark("stop-update-timer"),
      quitPreparation: { prepare: async () => ({ status: "skipped" }) },
    },
    operationsLog: () => undefined,
    hostCheckClients: [],
    desktopGoCore: () => null,
    stopTaskAdmission: () => {},
    closeTaskSaves: options.closeTaskSaves ?? (async () => {}),
    commandsEnded: async () => {},
    connectorStartInFlight: () => null,
    startupConnectionChecking: () => false,
    settleConnectorStops: async () => {},
    connectorStopsEnded: async () => {},
    disposeChatGptRoutes: mark("dispose-routes"),
    disposeRuntimeTaskViews: mark("dispose-views"),
    stopRuntime: mark("stop-runtime"),
  };
  const quit = () => {
    let prevented = false;
    listener!({
      preventDefault: () => {
        prevented = true;
      },
    });
    return prevented;
  };
  const receipt = async () =>
    JSON.parse(await readFile(path.join(root, "last-quit.json"), "utf8"));
  const marked = () =>
    stat(runMarkerPath(root)).then(
      () => true,
      () => false,
    );
  const companion = async () =>
    JSON.parse(await readFile(path.join(root, "last-closed.json"), "utf8"));
  return { ports, log, quit, receipt, marked, drained, startup, companion };
}

// Quit writes its files first, which takes over a second on a busy runner.
const ended = (log: string[]) =>
  vi.waitFor(
    () => expect(log.some((entry) => /^(exit|kill):/.test(entry))).toBe(true),
    { timeout: 4_000 },
  );

describe("quit assembly", () => {
  it("only listens when built", async () => {
    const f = await fixture();
    assembleQuit(f.ports);
    expect(f.log).toEqual(["on:before-quit"]);
  });

  it("drains, records and ends a fully recorded Quit through the terminal", async () => {
    const f = await fixture();
    assembleQuit(f.ports);
    expect(f.quit()).toBe(true);
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(await f.marked()).toBe(false);
    expect(await f.companion()).toMatchObject({
      schema: 1,
      marker: f.ports.runWitness.marker,
    });
    expect(f.drained.get()).toBe(true);
    const at = (entry: string) => f.log.indexOf(entry);
    expect(at("claim")).toBeGreaterThan(0);
    expect(at("claim")).toBeLessThan(at("stop-runtime"));
    expect(at("dispose-menu")).toBeLessThan(at("announce"));
    expect(f.log).toEqual(
      expect.arrayContaining([
        "close:updater",
        "flush:default",
        "flush:chatgpt",
        "flush:runtime",
        "drained-exit",
      ]),
    );
    expect(f.log.at(-1)).toBe(`kill:${PID}:SIGKILL`);
    expect(f.log).not.toContain("exit:0");
    // The terminal started: a further Quit is held, not torn down beside it.
    expect(f.quit()).toBe(true);
  });

  it("keeps the graceful exit when the launcher was not told", async () => {
    const f = await fixture({ announce: false });
    assembleQuit(f.ports);
    f.quit();
    await ended(f.log);
    expect(f.log.at(-1)).toBe("exit:0");
    expect(f.log).not.toContain("drained-exit");
    expect(f.quit()).toBe(true);
  });

  it("records an unconfirmed close and keeps the run marker", async () => {
    const f = await fixture({
      updaterClose: async () => {
        throw new Error("still running");
      },
    });
    assembleQuit(f.ports);
    f.quit();
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["installed-updater"],
    });
    expect(await f.marked()).toBe(true);
    await expect(f.companion()).rejects.toMatchObject({ code: "ENOENT" });
    expect(f.drained.get()).toBe(false);
    expect(f.log).not.toContain("announce");
    expect(f.log.at(-1)).toBe("exit:0");
  });

  // 60 s of Quit, less 2 s for its record, 23 s for the core's own close and
  // 1 s for the log's flush before it.
  it("cuts an updater that never closes while the flush and the core have time", async () => {
    const f = await fixture();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    try {
      let startedAt = 0;
      let cutAt = 0;
      const close = vi.fn(() => new Promise<void>(() => {}));
      const core = {
        connection: { stop: async () => ({ status: "done" }) },
        updates: { cut: () => void (cutAt = Date.now() - startedAt) },
        close: async () => void f.log.push("close:core"),
      };
      assembleQuit({
        ...f.ports,
        installedUpdates: { ...f.ports.installedUpdates, close },
        desktopGoCore: () => core as never,
      });
      startedAt = Date.now();
      f.quit();
      await vi.waitFor(() => expect(close).toHaveBeenCalled());
      await vi.advanceTimersByTimeAsync(60_000);
      expect(cutAt).toBe(34_000);
      expect(f.log).toContain("close:core");
      await ended(f.log);
    } finally {
      vi.useRealTimers();
    }
    // The clock ran ahead of the disk: the receipt may still be written.
    await vi.waitFor(() => f.receipt(), { timeout: 10_000 });
  });

  it("collects only after the startup step in flight settled", async () => {
    const f = await fixture();
    assembleQuit(f.ports);
    let finish!: () => void;
    const run = f.startup.run(async () => {
      await new Promise<void>((resolve) => {
        finish = resolve;
      });
      f.startup.proceed();
      f.log.push("opened");
    });
    expect(f.quit()).toBe(true);
    await new Promise((resolve) => setImmediate(resolve));
    expect(f.log).not.toContain("stop-runtime");
    finish();
    await run;
    await ended(f.log);
    expect(f.log).not.toContain("opened");
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(await f.marked()).toBe(false);
  });

  it("records a failed startup step as unconfirmed and keeps the marker", async () => {
    const f = await fixture();
    assembleQuit(f.ports);
    let fail!: (error: Error) => void;
    const run = f.startup.run(
      () =>
        new Promise<void>((_, reject) => {
          fail = reject;
        }),
    );
    void run.catch(() => undefined);
    f.quit();
    fail(new Error("step failed"));
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["startup"],
    });
    expect(await f.marked()).toBe(true);
    await expect(f.companion()).rejects.toMatchObject({ code: "ENOENT" });
    expect(f.log.at(-1)).toBe("exit:0");
  });

  it("announces the update step only after the startup step settled", async () => {
    const f = await fixture();
    assembleQuit(f.ports);
    let finish!: () => void;
    const run = f.startup.run(
      () => new Promise<void>((resolve) => (finish = resolve)),
    );
    f.quit();
    await new Promise((resolve) => setImmediate(resolve));
    expect(panel.stages).toContain("preparation-begin");
    expect(panel.stages).not.toContain("update-preparation-begin");
    finish();
    await run;
    await ended(f.log);
    expect(panel.stages.indexOf("update-preparation-begin")).toBeLessThan(
      panel.stages.indexOf("preparation-end"),
    );
    expect(panel.stages).toContain("update-preparation-begin");
  });

  it("gives a committed marker removal priority over a late Force Quit", async () => {
    const f = await fixture();
    const unlink = fs.unlink.bind(fs);
    let release!: () => void;
    const wait = new Promise<void>((resolve) => {
      release = resolve;
    });
    let removing = false;
    const block = vi.spyOn(fs, "unlink").mockImplementation(async (name) => {
      if (name === runMarkerPath(f.ports.statePaths().state)) {
        removing = true;
        await wait;
      }
      return unlink(name);
    });
    try {
      assembleQuit(f.ports);
      f.quit();
      await vi.waitFor(() => expect(removing).toBe(true));
      panel.force!();
      release();
      await ended(f.log);
      expect(f.log).toContain("announce");
      expect(f.log).toContain("drained-exit");
      expect(await f.marked()).toBe(false);
      expect(await f.companion()).toMatchObject({
        marker: f.ports.runWitness.marker,
      });
    } finally {
      release();
      block.mockRestore();
    }
  });

  it("writes nothing more once Force Quit is pressed during the record step", async () => {
    const f = await fixture();
    let flushed!: (value: boolean) => void;
    const shutdown = vi.fn(
      () => new Promise<boolean>((resolve) => (flushed = resolve)),
    );
    assembleQuit({ ...f.ports, operationsLog: () => ({ shutdown }) });
    f.quit();
    await vi.waitFor(() => expect(shutdown).toHaveBeenCalled());
    panel.force!();
    flushed(true);
    await ended(f.log);
    await vi.waitFor(() => expect(panel.stages).toContain("exit-requested"));
    await expect(f.receipt()).rejects.toThrow("ENOENT");
    expect(await f.marked()).toBe(true);
    await expect(f.companion()).rejects.toMatchObject({ code: "ENOENT" });
    expect(f.log.filter((entry) => /^(exit|kill):/.test(entry))).toEqual([
      `kill:${PID}:SIGKILL`,
    ]);
  });

  it("keeps the marker of an unclean previous run while no core has started", async () => {
    const f = await fixture({ previousRunClean: false });
    assembleQuit(f.ports);
    f.quit();
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["startup"],
    });
    expect(await f.marked()).toBe(true);
    await expect(f.companion()).rejects.toMatchObject({ code: "ENOENT" });
  });

  it.each(["a core started before collection", "a build without a core"])(
    "confirms after an unclean previous run with %s",
    async (proof) => {
      const coreless = proof === "a build without a core";
      const f = await fixture({
        previousRunClean: false,
        compiledGoCore: coreless ? null : {},
      });
      let core: unknown = null;
      assembleQuit({
        ...f.ports,
        desktopGoCore: () => core as never,
        operationsLog: () => ({
          shutdown: async () => {
            f.log.push("log-flush");
            return true;
          },
        }),
      });
      // Read at collection, not when Quit was assembled.
      if (!coreless)
        core = {
          connection: { stop: async () => ({ status: "done" }) },
          close: async () => void f.log.push("core-close"),
        };
      f.quit();
      await ended(f.log);
      expect(await f.receipt()).toMatchObject({
        drained: true,
        unconfirmed: [],
      });
      expect(await f.marked()).toBe(false);
      // The log is flushed while the core can still take it.
      if (!coreless)
        expect(f.log.indexOf("log-flush")).toBeLessThan(
          f.log.indexOf("core-close"),
        );
    },
  );

  it.each(["succeeds", "fails"])(
    "waits for a discard whose slot is already cleared and %s",
    async (outcome) => {
      const f = await fixture();
      let settle!: () => void;
      void f.ports.stagingCleanups
        .track(
          () =>
            new Promise<void>((resolve, reject) => {
              settle =
                outcome === "fails" ? () => reject(new Error("gone")) : resolve;
            }),
        )
        .catch(() => undefined);
      assembleQuit(f.ports);
      f.quit();
      await vi.waitFor(() => expect(f.log).toContain("stop-runtime"));
      expect(f.log).not.toContain("announce");
      settle();
      await ended(f.log);
      expect(await f.receipt()).toMatchObject({
        drained: outcome === "succeeds",
        unconfirmed: outcome === "fails" ? ["attachment-staging"] : [],
      });
      expect(await f.marked()).toBe(outcome === "fails");
    },
  );

  it("holds a Quit for the task saves, within their budget, through a second Quit", async () => {
    let finish!: () => void;
    const closeTaskSaves = vi.fn(
      (_deadlineAt: number) =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    const f = await fixture({ closeTaskSaves });
    assembleQuit(f.ports);
    const startedAt = Date.now();
    f.quit();
    await vi.waitFor(() => expect(f.log).toContain("stop-runtime"));
    expect(f.quit()).toBe(true);
    expect(f.log).not.toContain("announce");
    expect(closeTaskSaves).toHaveBeenCalledOnce();
    const deadlineAt = closeTaskSaves.mock.calls[0]![0];
    expect(deadlineAt).toBeGreaterThanOrEqual(startedAt + 8_000);
    expect(deadlineAt).toBeLessThanOrEqual(Date.now() + 8_000);
    finish();
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
  });

  // The update preparation waits between the claim and the collection: no command
  // may begin meanwhile.
  it("stops the task admission in the tick it is claimed", async () => {
    const f = await fixture();
    let prepared!: () => void;
    const preparing = new Promise<void>((resolve) => (prepared = resolve));
    assembleQuit({
      ...f.ports,
      stopTaskAdmission: () => void f.log.push("stop-admission"),
      installedUpdates: {
        ...f.ports.installedUpdates,
        quitPreparation: {
          prepare: async () => {
            await preparing;
            return { status: "skipped" };
          },
        },
      },
    });

    expect(f.quit()).toBe(true);
    expect(f.log).toContain("stop-admission");
    expect(f.log).not.toContain("stop-runtime");
    prepared();
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
  });
});
