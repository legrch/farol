import fs, { mkdtemp, readFile, rm, stat } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { runMarkerPath, writeOwnedRunMarker } from "../recovery/marker";
import { createCell } from "../cell";
import { createSequence } from "../startup/sequence";
import { assembleQuit, type QuitPorts } from "./quit";
import { createCleanups } from "./cleanups";

vi.mock("electron", () => ({ BrowserWindow: class {}, screen: {} }));
// The window itself is not under test here: what it is told, and its button.
const panel = vi.hoisted(() => ({
  stages: [] as string[],
  force: null as null | (() => void),
}));
vi.mock("./notice/panel", () => ({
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
    launcherGone: () => false,
    launcherWatched: () => false,
    announce: (drained) => {
      log.push(drained ? "announce" : "announce-unconfirmed");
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
    operationsLog: () => undefined,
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
  return { ports, log, quit, receipt, marked, drained, startup };
}

// Quit writes its files first, which takes over a second on a busy runner.
const ended = (log: string[]) =>
  vi.waitFor(
    () => expect(log.some((entry) => /^(exit|kill):/.test(entry))).toBe(true),
    { timeout: 4_000 },
  );

describe("quit assembly", () => {
  it("ends an overdue Quit once without recording or removing its marker", async () => {
    const f = await fixture();
    vi.useFakeTimers();
    try {
      const endOverdue = assembleQuit(f.ports);
      endOverdue();
      endOverdue();
      f.quit();
      await vi.advanceTimersByTimeAsync(500);
      expect(f.log.filter((event) => event.startsWith("kill:"))).toEqual([
        `kill:${PID}:SIGKILL`,
      ]);
      expect(f.log).not.toContain("claim");
      expect(f.drained.get()).toBe(false);
      expect(await f.marked()).toBe(true);
      await expect(f.receipt()).rejects.toThrow("ENOENT");
    } finally {
      vi.useRealTimers();
    }
  });

  it.each(["succeeds", "fails", "times out"])(
    "waits for the record verdict when marker removal %s",
    async (result) => {
      const f = await fixture({ announce: false });
      vi.useFakeTimers();
      const unlink = fs.unlink.bind(fs);
      let release!: () => void;
      const wait = new Promise<void>((resolve) => {
        release = resolve;
      });
      const block = vi.spyOn(fs, "unlink").mockImplementation(async (name) => {
        if (name === runMarkerPath(f.ports.statePaths().state)) {
          f.log.push("removing");
          await wait;
          if (result !== "succeeds") throw new Error("EIO");
        }
        return unlink(name);
      });
      try {
        const endOverdue = assembleQuit(f.ports);
        f.quit();
        await vi.waitFor(() => expect(f.log).toContain("removing"), {
          timeout: 4_000,
        });
        endOverdue();
        expect(f.log).not.toContain("flush:default");
        if (result === "times out") {
          await vi.advanceTimersByTimeAsync(60_000);
          expect(f.log).toContain("flush:default");
        }
        release();
        await vi.waitFor(() => expect(f.log).toContain("flush:default"));
        await vi.advanceTimersByTimeAsync(500);
        expect(f.log).toContain(`kill:${PID}:SIGKILL`);
        expect(f.log).not.toContain("drained-exit");
        expect(f.log).not.toContain("exit:0");
        expect(await f.marked()).toBe(result !== "succeeds");
      } finally {
        release();
        block.mockRestore();
        vi.useRealTimers();
      }
    },
  );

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
    expect(f.drained.get()).toBe(true);
    const at = (entry: string) => f.log.indexOf(entry);
    expect(at("claim")).toBeGreaterThan(0);
    expect(at("claim")).toBeLessThan(at("stop-runtime"));
    expect(at("dispose-menu")).toBeLessThan(at("announce"));
    expect(f.log).toEqual(
      expect.arrayContaining([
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
    expect(f.log).not.toContain("announce-unconfirmed");
    expect(f.quit()).toBe(true);
  });

  it("keeps the marker and skips the drained observer when the unconfirmed frame fails before EOF", async () => {
    const f = await fixture({ announce: false, previousRunClean: false });
    assembleQuit({ ...f.ports, launcherWatched: () => true });
    f.quit();
    await ended(f.log);
    expect(await f.marked()).toBe(true);
    expect(f.log).toContain("announce-unconfirmed");
    expect(f.log).not.toContain("drained-exit");
    expect(f.log).not.toContain("exit:0");
    expect(f.log.at(-1)).toBe(`kill:${PID}:SIGKILL`);
  });

  it("records an unconfirmed close and keeps the run marker", async () => {
    const f = await fixture({
      closeTaskSaves: async () => {
        throw new Error("still running");
      },
    });
    assembleQuit(f.ports);
    f.quit();
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["live-task-saves"],
    });
    expect(await f.marked()).toBe(true);
    expect(f.drained.get()).toBe(false);
    expect(f.log).not.toContain("announce");
    expect(f.log.slice(-2)).toEqual(["announce-unconfirmed", "exit:0"]);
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
    expect(f.log.at(-1)).toBe("exit:0");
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
      await vi.waitFor(() => expect(removing).toBe(true), { timeout: 4_000 });
      panel.force!();
      release();
      await ended(f.log);
      expect(f.log).toContain("announce");
      expect(f.log).toContain("drained-exit");
      expect(await f.marked()).toBe(false);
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
    await vi.waitFor(() => expect(shutdown).toHaveBeenCalled(), {
      timeout: 4_000,
    });
    panel.force!();
    flushed(true);
    await ended(f.log);
    await vi.waitFor(() => expect(panel.stages).toContain("exit-requested"), {
      timeout: 4_000,
    });
    await expect(f.receipt()).rejects.toThrow("ENOENT");
    expect(await f.marked()).toBe(true);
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
      await vi.waitFor(() => expect(f.log).toContain("stop-runtime"), {
        timeout: 4_000,
      });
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
    await vi.waitFor(() => expect(f.log).toContain("stop-runtime"), {
      timeout: 4_000,
    });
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

  it("stops the task admission in the tick it is claimed", async () => {
    const f = await fixture();
    let prepared!: () => void;
    const preparing = new Promise<void>((resolve) => (prepared = resolve));
    assembleQuit({
      ...f.ports,
      startup: {
        ...f.ports.startup,
        running: () => true,
        settled: () => preparing,
      },
      stopTaskAdmission: () => void f.log.push("stop-admission"),
    });

    expect(f.quit()).toBe(true);
    expect(f.log).toContain("stop-admission");
    expect(f.log).not.toContain("stop-runtime");
    prepared();
    await ended(f.log);
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
  });
});
