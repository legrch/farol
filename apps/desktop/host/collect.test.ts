import { describe, expect, it, vi } from "vitest";
import { createConnectorStops } from "../connector/stops";
import { admitted, scriptedLink, started } from "../../../tests/support/link";
import type { CollectPorts } from "./collect";
import { createCleanups } from "./cleanups";
import { createOperationLedger } from "../chat/ledger";
import { createPreparedTasks } from "../chat/prepared";
import { done, preparedBridge } from "../../../tests/support/prepared";
import { quitCollect } from "./collect";
import { createQuitDrain, type QuitDrainReceipt } from "../quit/drain";
import { createRouteTurns } from "../task/turns";
import { remoteOwner, TestRegistry } from "../../../tests/support/tasks";

const drop = vi.fn();

// Quit's collection over recording owners: which closers come out, in what
// order, and that each one-shot slot is taken when the step runs.

function closeable(log: string[], name: string) {
  return { close: () => Promise.resolve(void log.push(name)) };
}

// The desktop's side of the prepared task over a scripted Go, joined by the
// same cleanups as Quit's closer.
function dropping(go: ReturnType<typeof preparedBridge>) {
  const stagingCleanups = createCleanups();
  return {
    stagingCleanups,
    preparedTasks: createPreparedTasks(
      () => go,
      createOperationLedger(() => null),
      stagingCleanups,
    ),
    takeAttachmentTask: () => ({ operationId: "op-1" }),
  };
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
    preparedTasks: { drop },
    takeAttachmentTask: () => null,
    takeAgentCheck: () => null,
    takeProductAgent: () => null,
    takePersistedProductAgentExpiry: () => null,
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
    takeModelLifecycle: () => null,
    takeRouteB: () => null,
    takeRelay: () => null,
    disposeChatGptRoutes: () => void log.push("dispose-routes"),
    disposeRuntimeTaskViews: () => void log.push("dispose-views"),
    stopRuntime: () => void log.push("stop-runtime"),
    closeTaskSaves: () => Promise.resolve(),
    commandsEnded: () => Promise.resolve(),
    taskSaveQuitBudgetMs: 8_000,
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
    expect(drop).not.toHaveBeenCalled();
  });

  it("discards a staged attachment and names closers in the original order", () => {
    drop.mockClear();
    const log: string[] = [];
    const timer = setTimeout(() => undefined, 60_000);
    const expiry = setTimeout(() => undefined, 60_000);
    const closers = quitCollect(
      ports(log, {
        takeAttachmentTask: () => ({ operationId: "op-1" }),
        takeAgentCheck: () => ({
          host: { dispose: () => void log.push("agent-host") },
          client: closeable(log, "agent-client"),
        }),
        takeProductAgent: () => ({
          expiryTimer: timer,
          host: { dispose: () => void log.push("product-host") },
          client: closeable(log, "product-client"),
        }),
        takePersistedProductAgentExpiry: () => ({ timer: expiry }),
        hostCheckClients: [closeable(log, "check-client")],
        takeModelLifecycle: () => ({
          stop: () => Promise.resolve(void log.push("model-stop")),
        }),
        takeRouteB: () => closeable(log, "route-b-close"),
        takeRelay: () => closeable(log, "relay-close"),
      }),
    )({ deadlineAt: 5_000 });
    expect(drop).toHaveBeenCalledExactlyOnceWith("op-1");
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "attachment-staging",
      "agent-check",
      "product-agent",
      "host-check",
      "live-task-saves",
      "model-endpoint",
      "route-b",
      "caller-relay",
    ]);
    expect(log).toEqual([
      "agent-host",
      "product-host",
      "dispose-routes",
      "dispose-views",
      "stop-runtime",
    ]);
    clearTimeout(timer);
    clearTimeout(expiry);
  });

  it.each(["rejects", "keeps a copy"])(
    "keeps a removal that %s as its own unconfirmed closer",
    async (outcome) => {
      const go = preparedBridge();
      if (outcome === "rejects") go.cancel.mockRejectedValue(new Error("lost"));
      else go.cancel.mockResolvedValue(done({ removed: false }));
      const log: string[] = [];
      const closers = quitCollect(
        ports(log, {
          ...dropping(go),
          takeRouteB: () => closeable(log, "route-b"),
        }),
      )({ deadlineAt: 5_000 });
      expect(closers.map((closer) => closer.name)).toEqual([
        "installed-updater",
        "attachment-staging",
        "live-task-saves",
        "route-b",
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
      expect(go.cancel).toHaveBeenCalledExactlyOnceWith("op-1", true);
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
    go.cancel.mockReturnValue(
      new Promise(
        (resolve) => (finish = () => resolve(done({ removed: true }))),
      ),
    );
    const closers = quitCollect(ports([], dropping(go)))({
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
    go.cancel.mockReturnValue(
      new Promise(
        (resolve) => (finish = () => resolve(done({ removed: true }))),
      ),
    );
    const close = vi.fn(async () => undefined);
    const connection = { stop: async () => ({ status: "done" }) };
    const closers = quitCollect(
      ports([], {
        ...dropping(go),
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
        takeRouteB: () => closeable(log, "route-b"),
      }),
    )({ deadlineAt: 5_000 });
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "startup",
      "attachment-staging",
      "live-task-saves",
      "route-b",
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
        takeAgentCheck: () => ({
          host: { dispose: fail("agent") },
          client: closeable(log, "agent-client"),
        }),
        takeProductAgent: () => ({
          host: { dispose: fail("product") },
          client: closeable(log, "product-client"),
        }),
        takeRouteB: () => closeable(log, "route-b"),
        takeRelay: () => closeable(log, "relay"),
        disposeChatGptRoutes: fail("routes"),
        disposeRuntimeTaskViews: fail("views"),
        stopRuntime: fail("stop"),
      }),
    )({ deadlineAt: 5_000 });
    const results = await Promise.allSettled(
      closers.map((closer) => closer.close()),
    );
    expect(log).toEqual([
      "installed-updater",
      "agent-client",
      "product-client",
      "route-b",
      "relay",
    ]);
    expect(
      closers
        .filter((_, index) => results[index]?.status === "rejected")
        .map((closer) => closer.name),
    ).toEqual([
      "agent-check-host",
      "product-agent-host",
      "chat-routes",
      "task-views",
      "runtime-stop",
    ]);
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
      // A Route B turn admitted before Quit, which only the test ends.
      turn?: boolean;
      budgetMs?: number;
      flushFails?: boolean;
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
        return save.promise.finally(() => log.push(`save-end:${index}`));
      },
    });
    // One change of a task per call: the page starts and ends in turn.
    let page: "running" | "idle" = "idle";
    const save = () => {
      page = page === "idle" ? "running" : "idle";
      void owner.observe(owner.ref("task")!, { activity: page });
    };
    // The real tracker over Go's turns, which write their tasks in Go.
    const link = scriptedLink();
    const turns = createRouteTurns({
      connect: () => link.link,
      closeUnderWay: () => null,
      leftSummary: () => false,
      desktop: {
        stop: async () => "cancelled",
        tasksChanged: () => undefined,
      },
    });
    const turnsOwner = turns.owner();
    let receipt: QuitDrainReceipt | null = null;
    const quit = vi.fn(() => void log.push("quit"));
    const drain = createQuitDrain({
      deadlineMs: 2_000,
      // As Quit's claim does, before anything is collected.
      onClaim: [
        {
          name: "task-admission",
          run: () => {
            log.push("admission-stopped");
            void turns.close();
          },
        },
      ],
      collect: quitCollect(
        ports(log, {
          closeTaskSaves: (deadlineAt) => owner.seal(deadlineAt, turns.close()),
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
    // A turn whose page runs; `endTurn` reports its page to Go.
    const running = options.turn ? await started(turnsOwner) : null;
    const endTurn = async () => {
      log.push("turn-ended");
      await turnsOwner.settle(running!, {
        state: "completed",
        code: null,
        matches: true,
      });
    };
    return {
      log,
      saves,
      // Each command the owner sent to the registry, in order.
      sent: go.sent,
      link,
      turnsOwner,
      endTurn,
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
    const h = await harness({ routesSave: true });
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

  it("holds the drain for a claimed turn until Go answered its end, then closes the core", async () => {
    const h = await harness({ turn: true });
    const answer = h.link.hold("settle");
    h.beforeQuit();
    const ending = h.endTurn();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(h.sent).not.toContain("drain");
    expect(h.log).not.toContain("core-close");
    expect(h.quit).not.toHaveBeenCalled();
    answer();
    await ending;
    await h.finished();
    expect(h.sent.at(-1)).toBe("drain");
    before(h.log, "turn-ended", "core-close");
    expect(h.receipt()).toEqual({ drained: true, unconfirmed: [] });
  });

  it("records a turn that never ends as unconfirmed in time, and writes nothing for it later", async () => {
    const h = await harness({ turn: true, budgetMs: 30 });
    h.beforeQuit();
    await h.finished();
    before(h.log, "core-close", "quit");
    expect(h.receipt()).toEqual({
      drained: false,
      unconfirmed: ["live-task-saves"],
    });
    const sent = [...h.sent];
    await h.endTurn();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(h.sent).toEqual(sent);
    expect(h.saves).toHaveLength(0);
  });

  it("claims no turn once Quit is claimed, before any route is disposed", async () => {
    const h = await harness();
    const late = await admitted(h.turnsOwner, "late");
    h.beforeQuit();
    await h.finished();
    before(h.log, "admission-stopped", "dispose-routes");
    await expect(h.turnsOwner.claim(late)).resolves.toEqual({
      kind: "refused",
      code: "TASK_ROUTE_UNAVAILABLE",
    });
    expect(h.link.sent).not.toContain("begin");
  });
});
