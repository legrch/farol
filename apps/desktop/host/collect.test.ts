import { createHash } from "node:crypto";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { InstalledUpdaterPorts } from "../../../src/modules/release/contract/updater";
import { UpdateChannel } from "../bridge/channel";
import { UpdateDriver } from "../bridge/update";
import type { Outcome } from "../bridge/wire";
import { createConnectorStops } from "../connector/stops";
import type { CollectPorts } from "./collect";
import { createCleanups } from "./cleanups";
import { createOperationLedger } from "../chat/ledger";
import { createPreparedTasks } from "../chat/prepared";
import { done, preparedBridge } from "../../../tests/support/prepared";
import { quitCollect } from "./collect";
import { recordQuit } from "./record";
import { writeQuitReceipt } from "../quit/store";
import {
  removeRunMarker,
  writeOwnedRunMarker,
} from "../../../src/apps/desktop/run-marker";
import { createQuitDrain, type QuitDrainReceipt } from "../quit/drain";
import { remoteOwner, TestRegistry } from "../../../tests/support/tasks";

// Quit's collection over recording owners: which closers come out, in what
// order, and that each one-shot slot is taken when the step runs.

function closeable(log: string[], name: string) {
  return { close: () => Promise.resolve(void log.push(name)) };
}

// The removal of an earlier run's copies asked of Go before Quit, tracked by the
// cleanups that Quit's closer joins.
function removing(go: ReturnType<typeof preparedBridge>) {
  const stagingCleanups = createCleanups();
  void createPreparedTasks(() => go, stagingCleanups).recover();
  return { stagingCleanups };
}

type Stopped = Readonly<{ status: string; code?: string }>;

/** A core whose connector's owner answers a Stop as scripted. */
function serving(
  stop: (kind: string, deadlineAt: number) => Promise<Stopped>,
  log: string[] = [],
  seen: object | undefined = undefined,
) {
  return (() => ({
    connection: { seen, stop },
    close: async () => void log.push("core-close"),
  })) as unknown as CollectPorts["desktopGoCore"];
}

function ports(log: string[], overrides: Partial<CollectPorts> = {}) {
  const owners: CollectPorts = {
    startupConfirmed: () => true,
    stagingCleanups: createCleanups(),
    installedUpdates: closeable(log, "installed-updater"),
    hostCheckClients: [],
    told: async () => true,
    toldQuitBudgetMs: 50,
    desktopGoCore: () => null,
    connectorStartInFlight: () => null,
    startupConnectionChecking: () => false,
    connectorStartQuitBudgetMs: 8_000,
    settleConnectorStops: () => Promise.resolve(),
    connectorStopsEnded: () => Promise.resolve(),
    flushOperationsLog: () => Promise.resolve(),
    disposeChatGptRoutes: () => void log.push("dispose-routes"),
    disposeRuntimeTaskViews: () => void log.push("dispose-views"),
    stopRuntime: () => void log.push("stop-runtime"),
    closeTaskSaves: () => Promise.resolve(),
    commandsEnded: () => Promise.resolve(),
    taskSaveQuitBudgetMs: 8_000,
    coreCloseReserveMs: 0,
    now: () => 1_000,
    ...overrides,
  };
  return owners;
}

describe("quitCollect", () => {
  it("with nothing owned collects the updater and the cleanup join, then tears down", async () => {
    const log: string[] = [];
    const closers = quitCollect(ports(log))({ deadlineAt: 5_000 });
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "attachment-staging",
      "live-task-saves",
    ]);
    await expect(closers[1]!.close()).resolves.toBeUndefined();
    expect(log).toEqual(["dispose-routes", "dispose-views", "stop-runtime"]);
  });

  it("names closers in the original order", () => {
    const log: string[] = [];
    const closers = quitCollect(
      ports(log, {
        hostCheckClients: [closeable(log, "check-client")],
      }),
    )({ deadlineAt: 5_000 });
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "attachment-staging",
      "host-check",
      "live-task-saves",
    ]);
    expect(log).toEqual(["dispose-routes", "dispose-views", "stop-runtime"]);
  });

  it.each(["rejects", "keeps a copy"])(
    "keeps a removal that %s as its own unconfirmed closer",
    async (outcome) => {
      const go = preparedBridge();
      if (outcome === "rejects")
        go.recover.mockRejectedValue(new Error("lost"));
      else go.recover.mockResolvedValue({ status: "refused", code: "X" });
      const log: string[] = [];
      const closers = quitCollect(
        ports(log, {
          ...removing(go),
          hostCheckClients: [closeable(log, "check-client")],
        }),
      )({ deadlineAt: 5_000 });
      expect(closers.map((closer) => closer.name)).toEqual([
        "installed-updater",
        "attachment-staging",
        "host-check",
        "live-task-saves",
      ]);
      const results = await Promise.allSettled(
        closers.map((closer) => closer.close()),
      );
      expect(results.map((result) => result.status)).toEqual([
        "fulfilled",
        "rejected",
        "fulfilled",
        "fulfilled",
      ]);
      expect(go.recover).toHaveBeenCalledTimes(1);
    },
  );

  it.each(["succeeds", "fails"])(
    "joins a discard whose slot is already cleared and %s",
    async (outcome) => {
      const stagingCleanups = createCleanups();
      let settle!: (failed: boolean) => void;
      void stagingCleanups
        .track(
          () =>
            new Promise<void>((resolve, reject) => {
              settle = (failed) =>
                failed ? reject(new Error("gone")) : resolve();
            }),
        )
        .catch(() => undefined);
      const closers = quitCollect(ports([], { stagingCleanups }))({
        deadlineAt: 5_000,
      });
      const ended = vi.fn();
      void closers[1]!.close().then(
        () => ended("confirmed"),
        () => ended("unconfirmed"),
      );
      await new Promise((resolve) => setImmediate(resolve));
      expect(ended).not.toHaveBeenCalled();
      settle(outcome === "fails");
      await new Promise((resolve) => setImmediate(resolve));
      expect(ended).toHaveBeenCalledWith(
        outcome === "fails" ? "unconfirmed" : "confirmed",
      );
    },
  );

  it("leaves the attachment closer open until the removal finishes", async () => {
    let finish!: () => void;
    const go = preparedBridge();
    go.recover.mockReturnValue(
      new Promise((resolve) => (finish = () => resolve(done({})))),
    );
    const closers = quitCollect(ports([], removing(go)))({
      deadlineAt: 5_000,
    });
    let closed = false;
    const closing = closers[1]!.close().then(() => {
      closed = true;
    });
    for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
    expect(closed).toBe(false);
    finish();
    await closing;
    expect(closed).toBe(true);
  });

  it("closes the core only after Go answered the removal", async () => {
    let finish!: () => void;
    const go = preparedBridge();
    go.recover.mockReturnValue(
      new Promise((resolve) => (finish = () => resolve(done({})))),
    );
    const close = vi.fn(async () => undefined);
    const connection = { stop: async () => ({ status: "done" }) };
    const closers = quitCollect(
      ports([], {
        ...removing(go),
        desktopGoCore: () => ({ connection, close }) as never,
      }),
    )({ deadlineAt: 5_000 });
    const closing = closers
      .find((closer) => closer.name === "go-core")!
      .close();
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(close).not.toHaveBeenCalled();
    finish();
    await closing;
    expect(close).toHaveBeenCalledTimes(1);
  });

  // A Send admitted before Quit removes its copies when it ends, which is after
  // Quit collected: nothing was outstanding then.
  it("waits for the admitted commands before it reads the removals", async () => {
    const stagingCleanups = createCleanups();
    const ledger = createOperationLedger(() => null);
    const ended = (deadlineAt: number) =>
      ledger.ended(deadlineAt, Promise.resolve());
    let end!: () => void;
    const send = ledger.operation(
      async () => {
        await new Promise<void>((resolve) => (end = resolve));
        await stagingCleanups
          .track(() => Promise.reject(new Error("stayed")))
          .catch(() => undefined);
      },
      () => undefined,
    );
    const close = vi.fn(async () => undefined);
    const connection = { stop: async () => ({ status: "done" }) };
    const closers = quitCollect(
      ports([], {
        stagingCleanups,
        closeTaskSaves: ended,
        commandsEnded: ended,
        desktopGoCore: () => ({ connection, close }) as never,
        now: () => Date.now(),
      }),
    )({ deadlineAt: Date.now() + 5_000 });
    const results = Promise.allSettled(closers.map((closer) => closer.close()));
    await new Promise((resolve) => setTimeout(resolve, 10));
    end();
    await send;
    expect(
      (await results).map((result, at) => [closers[at]!.name, result.status]),
    ).toEqual([
      ["installed-updater", "fulfilled"],
      ["attachment-staging", "rejected"],
      ["connector", "fulfilled"],
      ["live-task-saves", "fulfilled"],
      ["go-core", "fulfilled"],
    ]);
    expect(close).toHaveBeenCalledTimes(1);
  });

  it("adds a rejecting closer when startup is not confirmed", async () => {
    const log: string[] = [];
    const closers = quitCollect(
      ports(log, {
        startupConfirmed: () => false,
        hostCheckClients: [closeable(log, "check-client")],
      }),
    )({ deadlineAt: 5_000 });
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "startup",
      "attachment-staging",
      "host-check",
      "live-task-saves",
    ]);
    await expect(closers[1]!.close()).rejects.toThrow(
      "quit_startup_unconfirmed",
    );
  });

  it("keeps every other owner's closer when synchronous teardown throws", async () => {
    const log: string[] = [];
    const fail = (name: string) => () => {
      throw new Error(name);
    };
    const closers = quitCollect(
      ports(log, {
        hostCheckClients: [closeable(log, "check-client")],
        disposeChatGptRoutes: fail("routes"),
        disposeRuntimeTaskViews: fail("views"),
        stopRuntime: fail("stop"),
      }),
    )({ deadlineAt: 5_000 });
    const results = await Promise.allSettled(
      closers.map((closer) => closer.close()),
    );
    expect(log).toEqual(["installed-updater", "check-client"]);
    expect(
      closers
        .filter((_, index) => results[index]?.status === "rejected")
        .map((closer) => closer.name),
    ).toEqual(["chat-routes", "task-views", "runtime-stop"]);
  });

  it.each([
    ["the launch may still start", { startupConnectionChecking: () => true }],
    [
      "this window's start runs",
      { connectorStartInFlight: () => Promise.resolve() },
    ],
    ["Go shows a start", {}],
  ])("bounds the stop by its own budget where %s", async (name, held) => {
    const stop = vi.fn(async () => ({ status: "done" }));
    const closers = quitCollect(
      ports([], {
        ...held,
        connectorStartQuitBudgetMs: 700,
        desktopGoCore: serving(stop, [], {
          starting: name === "Go shows a start",
        }),
      }),
    )({ deadlineAt: 5_000 });
    // The closer is bounded on the real clock, which the scripted one precedes.
    await closers
      .find((closer) => closer.name === "connector")!
      .close()
      .catch(() => undefined);
    expect(stop).toHaveBeenCalledExactlyOnceWith("quit", 1_700);
  });

  it("gives a stop with no start under way the whole Quit", async () => {
    const stop = vi.fn(async () => ({ status: "done" }));
    // The wait behind the stop is bounded on the real clock.
    const deadlineAt = Date.now() + 5_000;
    const closers = quitCollect(ports([], { desktopGoCore: serving(stop) }))({
      deadlineAt,
    });
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "attachment-staging",
      "connector",
      "live-task-saves",
      "go-core",
    ]);
    await closers[2]!.close();
    expect(stop).toHaveBeenCalledExactlyOnceWith("quit", deadlineAt);
  });

  it.each([
    { status: "refused", code: "CONNECTOR_STOP_UNCONFIRMED" },
    { status: "refused", code: "SETTINGS_UNAVAILABLE" },
    { status: "unknown" },
  ])("confirms no stop that Go answers $status $code", async (answer) => {
    const stop = vi.fn(async () => answer);
    const closers = quitCollect(ports([], { desktopGoCore: serving(stop) }))({
      deadlineAt: 5_000,
    });
    await expect(closers[2]!.close()).rejects.toThrow(
      "CONNECTOR_STOP_UNCONFIRMED",
    );
    // Whatever became of it, it is not asked again.
    await closers[2]!.close().catch(() => undefined);
    expect(stop).toHaveBeenCalledOnce();
  });

  // What the owner wanted stopped, and Go never said it was, may still be saved
  // as running: the next start must not take this Quit for a clean one.
  it("confirms no stop while one of the owner's has no answer", async () => {
    const log: string[] = [];
    const closers = quitCollect(
      ports([], {
        desktopGoCore: serving(async () => {
          log.push("stopped");
          return { status: "done" };
        }),
        connectorStopsEnded: async () => {
          log.push("asked");
          throw new Error("CONNECTOR_STOP_UNCONFIRMED");
        },
      }),
    )({ deadlineAt: Date.now() + 5_000 });
    await expect(closers[2]!.close()).rejects.toThrow(
      "CONNECTOR_STOP_UNCONFIRMED",
    );
    expect(log).toEqual(["stopped", "asked"]);
  });
});

describe("quitCollect and a Stop the owner still waits for", () => {
  const ENDING = "CONNECTOR_EARLIER_CLIENT_ENDING";
  const quits = async (answers: readonly Stopped[]) => {
    const asked: string[] = [];
    const left = [...answers];
    const stops = createConnectorStops(
      () => false,
      () => null,
    );
    // The client of an earlier run held it up.
    await stops.around({ kind: "connector.stop" }, async () => ({
      ok: false,
      error: ENDING,
      snapshot: { status: "error" } as never,
    }));
    const closers = quitCollect(
      ports([], {
        desktopGoCore: serving(async (kind, at) => {
          asked.push(`${kind}:${at === deadlineAt}`);
          return kind === "renewed" ? left.shift()! : { status: "done" };
        }),
        settleConnectorStops: stops.settle as never,
        connectorStopsEnded: stops.ended,
      }),
    )({ deadlineAt });
    const closed = closers[2]!.close();
    return { asked, closed };
  };
  const deadlineAt = Date.now() + 60_000;

  it("asks for it once more, and is clean where the client is gone", async () => {
    const h = await quits([{ status: "done" }]);
    await expect(h.closed).resolves.toBeUndefined();
    expect(h.asked).toEqual(["renewed:true", "quit:true"]);
  });

  it.each([{ status: "unknown", code: ENDING }, { status: "unknown" }])(
    "stays unconfirmed where Go answers %j",
    async (answer) => {
      const h = await quits([answer]);
      await expect(h.closed).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
      expect(h.asked).toEqual(["renewed:true", "quit:true"]);
    },
  );
});

describe("quitCollect and what Go is told", () => {
  const run = async (told: () => Promise<boolean>) => {
    const log: string[] = [];
    const closers = quitCollect(
      ports(log, {
        now: () => Date.now(),
        told,
        desktopGoCore: serving(async () => {
          log.push("stop");
          return { status: "done" };
        }),
      }),
    )({ deadlineAt: Date.now() + 5_000 });
    const close = closers.find((closer) => closer.name === "connector")!;
    return { log, closed: close.close() };
  };

  it("stops the connector only once Go admits nothing more", async () => {
    let answer!: (value: boolean) => void;
    const h = await run(() => new Promise((resolve) => (answer = resolve)));
    await Promise.resolve();
    expect(h.log).not.toContain("stop");
    answer(true);
    await h.closed;
    expect(h.log).toContain("stop");
  });

  it.each([
    ["never answers", () => new Promise<boolean>(() => {})],
    ["fails", () => Promise.reject(new Error("gone"))],
    ["is not proven told", async () => false],
  ])("stops it all the same where Go %s", async (_name, told) => {
    const h = await run(told);
    await h.closed;
    expect(h.log).toContain("stop");
  });
});

// The live tasks' saves in the real collection and drain, over the real task
// owner and a store whose saves end when the test says.
describe("quitCollect and the live task saves", () => {
  function deferred() {
    let resolve!: () => void;
    let reject!: (error: Error) => void;
    const promise = new Promise<void>((yes, no) => {
      resolve = yes;
      reject = no;
    });
    return { promise, resolve, reject };
  }

  async function harness(
    options: Readonly<{
      routesSave?: boolean;
      dependentSaves?: boolean;
      budgetMs?: number;
      flushFails?: boolean;
      /** The disk takes nothing: the first save fails when the test says so. */
      diskFails?: boolean;
    }> = {},
  ) {
    const log: string[] = [];
    const saves: ReturnType<typeof deferred>[] = [];
    const registry = new TestRegistry(5);
    registry.admit({
      taskId: "task",
      sessionId: "task",
      turnId: "turn",
      label: "Task",
      provider: "chatgpt",
      requestedModel: null,
      observedModel: null,
      requestedMode: null,
      observedMode: null,
      hasComputer: false,
      pinned: false,
      lifecycle: "idle",
    });
    const { owner, go } = remoteOwner({
      registry,
      save: () => {
        const save = deferred();
        const index = saves.push(save);
        log.push(`save-begin:${index}`);
        // What the failed one left owed is asked again before the drain.
        if (options.diskFails && index > 1) save.reject(new Error("disk"));
        return save.promise.finally(() => log.push(`save-end:${index}`));
      },
    });
    // One change of a task per call: the page starts and ends in turn.
    let page: "running" | "idle" = "idle";
    const save = () => {
      page = page === "idle" ? "running" : "idle";
      void owner.observe(owner.ref("task")!, { activity: page });
    };
    let receipt: QuitDrainReceipt | null = null;
    const quit = vi.fn(() => void log.push("quit"));
    const drain = createQuitDrain({
      deadlineMs: 2_000,
      // As Quit's claim does, before anything is collected.
      onClaim: [
        {
          name: "task-admission",
          run: () => void log.push("admission-stopped"),
        },
      ],
      collect: quitCollect(
        ports(log, {
          closeTaskSaves: (deadlineAt) => owner.seal(deadlineAt),
          taskSaveQuitBudgetMs: options.budgetMs ?? 1_000,
          now: () => Date.now(),
          flushOperationsLog: async () => {
            log.push("log-flush");
            if (options.flushFails) throw new Error("flush");
          },
          disposeChatGptRoutes: () => {
            log.push("dispose-routes");
            if (options.routesSave) save();
          },
          // The connector's stop is what closes ahead of the core.
          desktopGoCore: serving(async () => {
            if (options.dependentSaves) {
              await new Promise((resolve) => setImmediate(resolve));
              log.push("dependent-closed");
              save();
            }
            return { status: "done" };
          }, log),
        }),
      ),
      record: async (value) => {
        receipt = value;
      },
      quit,
    });
    const beforeQuit = () => drain.onBeforeQuit({ preventDefault: () => {} });
    const finished = () => vi.waitFor(() => expect(quit).toHaveBeenCalled());
    return {
      log,
      saves,
      // Each command the owner sent to the registry, in order.
      sent: go.sent,
      save,
      beforeQuit,
      finished,
      quit,
      receipt: () => receipt,
    };
  }

  const before = (log: string[], first: string, second: string) => {
    expect(log).toContain(first);
    expect(log).toContain(second);
    expect(log.indexOf(first)).toBeLessThan(log.indexOf(second));
  };

  it("waits for the saves the disposed routes queued, then closes the core", async () => {
    const h = await harness({ routesSave: true });
    h.beforeQuit();
    await vi.waitFor(() => expect(h.saves).toHaveLength(1));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(h.log).not.toContain("core-close");
    expect(h.quit).not.toHaveBeenCalled();
    h.saves[0]!.resolve();
    await h.finished();
    before(h.log, "admission-stopped", "dispose-routes");
    before(h.log, "dispose-routes", "save-end:1");
    before(h.log, "save-end:1", "core-close");
    before(h.log, "log-flush", "core-close");
    expect(h.receipt()).toEqual({ drained: true, unconfirmed: [] });
  });

  it("closes the core when the operations log flush fails", async () => {
    const h = await harness({ flushFails: true });
    h.beforeQuit();
    await h.finished();
    before(h.log, "log-flush", "core-close");
    expect(h.receipt()).toEqual({ drained: true, unconfirmed: [] });
  });

  it("waits out the dependent's drain, so a save it causes is kept", async () => {
    const h = await harness({ dependentSaves: true });
    h.beforeQuit();
    await vi.waitFor(() => expect(h.saves).toHaveLength(1));
    expect(h.log).not.toContain("core-close");
    h.saves[0]!.resolve();
    await h.finished();
    before(h.log, "dependent-closed", "save-begin:1");
    before(h.log, "save-end:1", "core-close");
    expect(h.receipt()).toEqual({ drained: true, unconfirmed: [] });
  });

  it("finishes a save through a second Quit, and writes nothing after", async () => {
    const h = await harness();
    h.save();
    await vi.waitFor(() => expect(h.saves).toHaveLength(1));
    h.beforeQuit();
    h.beforeQuit();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(h.quit).not.toHaveBeenCalled();
    h.saves[0]!.resolve();
    await h.finished();
    expect(h.quit).toHaveBeenCalledOnce();
    expect(h.receipt()).toEqual({ drained: true, unconfirmed: [] });
    // Nothing is sent after the drain.
    h.save();
    await new Promise((resolve) => setImmediate(resolve));
    expect(h.sent.at(-1)).toBe("drain");
    expect(h.saves).toHaveLength(1);
  });

  it("records a failed save as unconfirmed and still closes the core", async () => {
    const h = await harness({ routesSave: true, diskFails: true });
    h.beforeQuit();
    await vi.waitFor(() => expect(h.saves).toHaveLength(1));
    h.saves[0]!.reject(new Error("disk"));
    await h.finished();
    before(h.log, "save-end:1", "core-close");
    expect(h.receipt()).toEqual({
      drained: false,
      unconfirmed: ["live-task-saves"],
    });
  });

  it("gives a hanging save its budget only, records it and still closes the core", async () => {
    const h = await harness({ routesSave: true, budgetMs: 30 });
    h.beforeQuit();
    await h.finished();
    before(h.log, "core-close", "quit");
    expect(h.receipt()).toEqual({
      drained: false,
      unconfirmed: ["live-task-saves"],
    });
  });
});

describe("quitCollect and the installed updater", () => {
  function harness(overrides: Partial<CollectPorts> = {}) {
    const log: string[] = [];
    let written!: () => void;
    const close = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          written = () => {
            log.push("updater-closed");
            resolve();
          };
        }),
    );
    const closers = quitCollect(
      ports(log, {
        installedUpdates: { close },
        desktopGoCore: serving(async () => ({ status: "done" }), log),
        now: () => Date.now(),
        ...overrides,
      }),
    )({ deadlineAt: Date.now() + 60_000 });
    const run = Promise.allSettled(closers.map((closer) => closer.close()));
    return { log, close, run, written: () => written() };
  }

  it("closes the core only once the updater closed, so Go's choices are written", async () => {
    const quit = harness();
    await new Promise((resolve) => setImmediate(resolve));
    expect(quit.log).not.toContain("core-close");
    quit.written();
    await quit.run;
    expect(quit.log.filter((entry) => /-closed?$/.test(entry))).toStrictEqual([
      "updater-closed",
      "core-close",
    ]);
    expect(quit.close).toHaveBeenCalledOnce();
  });

  it("closes the core only after the updater, the removal and the log's flush", async () => {
    let removed!: () => void;
    let flushed!: () => void;
    const go = preparedBridge();
    go.recover.mockReturnValue(
      new Promise((resolve) => (removed = () => resolve(done({})))),
    );
    const flush = vi.fn(
      () => new Promise<void>((resolve) => (flushed = resolve)),
    );
    const quit = harness({ ...removing(go), flushOperationsLog: flush });
    const turn = () => new Promise((resolve) => setImmediate(resolve));
    await turn();
    removed();
    await turn();
    expect(flush).not.toHaveBeenCalled();
    quit.written();
    await turn();
    expect(flush).toHaveBeenCalledOnce();
    expect(quit.log).not.toContain("core-close");
    flushed();
    await quit.run;
    expect(quit.log).toContain("core-close");
  });
});

// The real driver and channel under Quit's real drain, on a fake clock. Go is
// scripted: it asks for a download, then for the retention, and confirms a
// close only once both were answered.
describe("quitCollect with the update driver and its channel", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const update = {
    handle: "stage-a",
    manifest: {
      version: "2.0.0",
      buildId: "a".repeat(64),
      archiveSha256: "b".repeat(64),
      artifactSha256: "c".repeat(64),
    },
  };

  async function harness() {
    const log: [number, string][] = [];
    let startedAt = 0;
    const note = (entry: string) =>
      void log.push([Date.now() - startedAt, entry]);
    const reply = (value: object) =>
      ({
        requestId: "request",
        context: { profileId: "profile", backendGeneration: "1" },
        ...value,
      }) as unknown as Outcome;
    const ok = (data: object = {}) => reply({ status: "ok", data });
    const effects: object[] = [];
    let held: ((value: Outcome) => void) | undefined;
    let retained = false;
    const hand = (effect: object) => {
      if (held) held(ok({ effect }));
      else effects.push(effect);
      held = undefined;
    };
    const channel = new UpdateChannel({
      request: async (method, body) => {
        const input = body as { kind?: string; body?: { package?: object } };
        if (method === "release.update.next") {
          const effect = effects.shift();
          if (effect) return ok({ effect });
          return new Promise<Outcome>((resolve) => {
            held = resolve;
          });
        }
        if (method === "release.update.answer") {
          note(`answered ${input.kind}`);
          if (input.kind === "download")
            hand({ effect: "2", kind: "retain", package: input.body!.package });
          if (input.kind === "retain") retained = true;
          return ok();
        }
        if (method === "release.update.close") {
          if (!retained)
            return reply({
              status: "unknown",
              code: "update_command_pending",
            });
          held?.(reply({ status: "unavailable", code: "update_closed" }));
          return ok();
        }
        return ok({
          initializing: false,
          view: { phase: "idle" },
          quit: { status: "idle" },
          handoffSafe: true,
          pending: 0,
          lost: false,
        });
      },
    });
    let verified!: () => void;
    const driver = new UpdateDriver(channel, {
      now: () => Date.now(),
      publish: () => {},
      cancelPending: () => {},
      download: () =>
        new Promise((resolve) => {
          verified = () => resolve({ ok: true, update });
        }),
      retain: async () => undefined,
    } as unknown as InstalledUpdaterPorts);
    await driver.initialize();
    hand({ effect: "1", kind: "download" });
    await vi.advanceTimersByTimeAsync(0);
    let receipt: QuitDrainReceipt | undefined;
    const drain = createQuitDrain({
      deadlineMs: 60_000,
      recordReserveMs: 2_000,
      collect: quitCollect(
        ports([], {
          installedUpdates: driver,
          desktopGoCore: () =>
            ({
              connection: { stop: async () => ({ status: "done" }) },
              updates: channel,
              // As DesktopGoCore does before it touches its pipe.
              close: async () => {
                await channel.end();
                note("core closed");
              },
            }) as never,
          now: () => Date.now(),
          coreCloseReserveMs: 19_000,
        }),
      ),
      record: async (value) => void (receipt = value),
      quit: () => note("quit"),
    });
    startedAt = Date.now();
    drain.onBeforeQuit({ preventDefault() {} });
    return {
      log,
      channel,
      verified: () => verified(),
      receipt: () => receipt,
    };
  }

  it("retains a download whose verification outlasts eight seconds", async () => {
    const quit = await harness();
    await vi.advanceTimersByTimeAsync(20_000);
    expect(quit.log).toStrictEqual([]);
    quit.verified();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(quit.log.map(([, entry]) => entry)).toStrictEqual([
      "answered download",
      "answered retain",
      "core closed",
      "quit",
    ]);
    expect(quit.receipt()).toStrictEqual({ drained: true, unconfirmed: [] });
  });

  // 60 s of Quit, less 2 s for its record and 19 s for the core's own close.
  it("closes the core in time when verification never ends", async () => {
    const quit = await harness();
    await vi.advanceTimersByTimeAsync(38_999);
    expect(quit.log).toStrictEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    expect(quit.log).toStrictEqual([
      [39_000, "core closed"],
      [39_000, "quit"],
    ]);
    expect(quit.receipt()).toStrictEqual({
      drained: false,
      unconfirmed: ["installed-updater"],
    });
    await expect(
      quit.channel.request("release.update.status", {}),
    ).rejects.toMatchObject({ code: "backend_unavailable" });
  });
});

// The real collector, drain, record step and durable writer with disposable state.
describe("quitCollect connector stop and durable closed proof", () => {
  it.each(["unconfirmed", "unknown", "rejects", "confirmed"] as const)(
    "records %s without admitting a false closed proof",
    async (result) => {
      const root = await mkdtemp(path.join(os.tmpdir(), "farol-quit-chain-"));
      try {
        const input = {
          pid: 42,
          now: Date.parse("2026-10-15T11:00:00.000Z"),
          bootTime: null,
          processStart: "Thu Oct 15 11:00:00 2026",
        };
        const prior = await writeOwnedRunMarker(root, input);
        await writeQuitReceipt(
          root,
          { drained: true, unconfirmed: [] },
          "2026-10-15T11:00:01.000Z",
          prior.witness,
        );
        expect(
          (await removeRunMarker(root, input.pid, prior.witness)).removed,
        ).toBe(true);
        const oldClosed = await readFile(
          path.join(root, "last-closed.json"),
          "utf8",
        );
        const current = await writeOwnedRunMarker(root, {
          ...input,
          now: Date.parse("2026-10-15T12:00:00.000Z"),
          processStart: "Thu Oct 15 12:00:00 2026",
        });
        const marker = await readFile(path.join(root, "running.json"), "utf8");
        const stop = vi.fn(async () => {
          if (result === "rejects") throw new Error("lost stop response");
          if (result === "unknown") return { status: "unknown" };
          if (result === "unconfirmed")
            return { status: "refused", code: "CONNECTOR_STOP_UNCONFIRMED" };
          return { status: "done" };
        });
        const quit = vi.fn();
        const drain = createQuitDrain({
          deadlineMs: 5_000,
          collect: quitCollect(
            ports([], { desktopGoCore: serving(stop), now: () => Date.now() }),
          ),
          record: recordQuit({
            operationsLog: () => undefined,
            recordReserveMs: 1_000,
            warn: () => {},
            recordQuitReceipt: (receipt) =>
              writeQuitReceipt(
                root,
                receipt,
                "2026-10-15T12:00:01.000Z",
                current.witness,
              ),
            forced: () => false,
            setQuitDrained: () => {},
            setQuitRecorded: () => {},
            removeMarker: () =>
              removeRunMarker(root, input.pid, current.witness),
            quitTrace: () => null,
          }),
          quit,
        });
        drain.onBeforeQuit({ preventDefault() {} });
        await vi.waitFor(() => expect(quit).toHaveBeenCalledOnce());
        expect(stop).toHaveBeenCalledOnce();
        const receiptBytes = await readFile(
          path.join(root, "last-quit.json"),
          "utf8",
        );
        const receipt = JSON.parse(receiptBytes);
        const closedBytes = await readFile(
          path.join(root, "last-closed.json"),
          "utf8",
        );
        if (result === "confirmed") {
          // Same marker and receipt bytes as TestOfflineClosure/stable-copy.
          expect(marker).toBe(
            '{"schema":1,"pid":42,"startedAt":"2026-10-15T12:00:00.000Z","bootTime":null,"processStart":"Thu Oct 15 12:00:00 2026"}\n',
          );
          expect(receiptBytes).toBe(
            '{"schema":1,"at":"2026-10-15T12:00:01.000Z","drained":true,"unconfirmed":[]}\n',
          );
          expect(receipt.drained).toBe(true);
          expect(receipt.unconfirmed).toEqual([]);
          const closed = JSON.parse(closedBytes);
          expect(closed.marker).toBe(current.witness.marker);
          expect(closed.lastQuitSha256).toBe(
            createHash("sha256").update(receiptBytes).digest("hex"),
          );
          await expect(
            readFile(path.join(root, "running.json")),
          ).rejects.toMatchObject({ code: "ENOENT" });
        } else {
          expect(receipt.drained).toBe(false);
          expect(receipt.unconfirmed).toContain("connector");
          expect(await readFile(path.join(root, "running.json"), "utf8")).toBe(
            marker,
          );
          expect(closedBytes).toBe(oldClosed);
          expect(JSON.parse(closedBytes).lastQuitSha256).not.toBe(
            createHash("sha256").update(receiptBytes).digest("hex"),
          );
        }
      } finally {
        await rm(root, { recursive: true, force: true });
      }
    },
  );
});
