import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { InstalledUpdaterPorts } from "../../../src/modules/release/contract/updater";
import { UpdateChannel } from "../bridge/channel";
import { UpdateDriver } from "../bridge/update";
import type { Outcome } from "../bridge/wire";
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
    secureMcpConnectorRuntime: () => null,
    desktopGoCore: () => null,
    connectorStartInFlight: () => null,
    startupConnectionChecking: () => false,
    connectorStartCancellation: () => null,
    connectorStartQuitBudgetMs: 8_000,
    stopAndConfirmComputerMcp: () => Promise.resolve(),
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
    const closers = quitCollect(
      ports([], {
        ...dropping(go),
        desktopGoCore: () => ({ close }) as never,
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
    const closers = quitCollect(
      ports([], {
        stagingCleanups,
        closeTaskSaves: ended,
        commandsEnded: ended,
        desktopGoCore: () => ({ close }) as never,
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

  it("bounds a connector stop by the quit budget and aborts the start", async () => {
    const log: string[] = [];
    const stop = vi.fn((..._args: unknown[]) =>
      Promise.reject(new Error("unconfirmed")),
    );
    const closers = quitCollect(
      ports(log, {
        secureMcpConnectorRuntime: () => ({}) as never,
        startupConnectionChecking: () => true,
        connectorStartCancellation: () => ({
          abort: () => void log.push("abort"),
        }),
        stopAndConfirmComputerMcp: stop as never,
      }),
    )({ deadlineAt: 5_000 });
    expect(log).toEqual([
      "abort",
      "dispose-routes",
      "dispose-views",
      "stop-runtime",
    ]);
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "attachment-staging",
      "connector",
      "live-task-saves",
    ]);
    await expect(closers[2]!.close()).rejects.toThrow("unconfirmed");
    expect(stop.mock.calls[0]?.[5]).toBe(5_000);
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
          desktopGoCore: () =>
            ({
              close: async () => void log.push("core-close"),
            }) as never,
          disposeChatGptRoutes: () => {
            log.push("dispose-routes");
            if (options.routesSave) save();
          },
          // The connector's stop is what closes ahead of the core.
          secureMcpConnectorRuntime: () =>
            (options.dependentSaves ? {} : null) as never,
          stopAndConfirmComputerMcp: async () => {
            await new Promise((resolve) => setImmediate(resolve));
            log.push("dependent-closed");
            save();
          },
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
        desktopGoCore: () =>
          ({ close: async () => void log.push("core-closed") }) as never,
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
    expect(quit.log).not.toContain("core-closed");
    quit.written();
    await quit.run;
    expect(quit.log.filter((entry) => entry.endsWith("closed"))).toStrictEqual([
      "updater-closed",
      "core-closed",
    ]);
    expect(quit.close).toHaveBeenCalledOnce();
  });

  it("closes the core only after the updater, the removal and the log's flush", async () => {
    let removed!: () => void;
    let flushed!: () => void;
    const go = preparedBridge();
    go.cancel.mockReturnValue(
      new Promise(
        (resolve) => (removed = () => resolve(done({ removed: true }))),
      ),
    );
    const flush = vi.fn(
      () => new Promise<void>((resolve) => (flushed = resolve)),
    );
    const quit = harness({ ...dropping(go), flushOperationsLog: flush });
    const turn = () => new Promise((resolve) => setImmediate(resolve));
    await turn();
    removed();
    await turn();
    expect(flush).not.toHaveBeenCalled();
    quit.written();
    await turn();
    expect(flush).toHaveBeenCalledOnce();
    expect(quit.log).not.toContain("core-closed");
    flushed();
    await quit.run;
    expect(quit.log).toContain("core-closed");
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
