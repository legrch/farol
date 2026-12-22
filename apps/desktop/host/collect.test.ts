import { describe, expect, it, vi } from "vitest";
import type { CollectPorts } from "./collect";
import { createCleanups } from "./cleanups";
import { quitCollect } from "./collect";

const discard = vi.hoisted(() => vi.fn());
vi.mock("../../../src/apps/desktop/chatgpt-attachment-staging", () => ({
  discardChatGptAttachments: discard,
}));

// Quit's collection over recording owners: which closers come out, in what
// order, and that each one-shot slot is taken when the step runs.

function closeable(log: string[], name: string) {
  return { close: () => Promise.resolve(void log.push(name)) };
}

function ports(log: string[], overrides: Partial<CollectPorts> = {}) {
  const owners: CollectPorts = {
    startupConfirmed: () => true,
    stagingCleanups: createCleanups(),
    installedUpdates: closeable(log, "installed-updater"),
    statePaths: () => ({ attachmentStaging: "/state/staging" }),
    takeAttachmentTask: () => null,
    takeAgentCheck: () => null,
    takeProductAgent: () => null,
    takePersistedProductAgentExpiry: () => null,
    hostCheckClients: [],
    secureMcpConnectorRuntime: () => null,
    desktopGoCore: () => null,
    savedBridge: { get: () => null, set: () => undefined },
    connectorStartInFlight: () => null,
    startupConnectionChecking: () => false,
    connectorStartCancellation: () => null,
    connectorStartQuitBudgetMs: 8_000,
    stopAndConfirmComputerMcp: () => Promise.resolve(),
    operationsStore: () => {
      throw new Error("unused");
    },
    takeModelLifecycle: () => null,
    takeRouteB: () => null,
    takeRelay: () => null,
    disposeChatGptRoutes: () => void log.push("dispose-routes"),
    disposeRuntimeTaskViews: () => void log.push("dispose-views"),
    ownedLocalRuntimes: [],
    stopRuntime: () => void log.push("stop-runtime"),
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
    ]);
    await expect(closers[1]!.close()).resolves.toBeUndefined();
    expect(log).toEqual(["dispose-routes", "dispose-views", "stop-runtime"]);
    expect(discard).not.toHaveBeenCalled();
  });

  it("discards a staged attachment and names closers in the original order", () => {
    discard.mockClear();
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
        ownedLocalRuntimes: [[closeable(log, "local-close"), "local-runtime"]],
      }),
    )({ deadlineAt: 5_000 });
    expect(discard).toHaveBeenCalledWith("/state/staging", "op-1");
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "attachment-staging",
      "agent-check",
      "product-agent",
      "host-check",
      "model-endpoint",
      "route-b",
      "caller-relay",
      "local-runtime",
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

  it.each(["rejects", "throws"])(
    "keeps a discard that %s as its own unconfirmed closer",
    async (outcome) => {
      discard.mockReset();
      discard.mockImplementation(() => {
        const failure = new Error("discard failed");
        if (outcome === "throws") throw failure;
        return Promise.reject(failure);
      });
      const log: string[] = [];
      const closers = quitCollect(
        ports(log, {
          takeAttachmentTask: () => ({ operationId: "op-1" }),
          takeRouteB: () => closeable(log, "route-b"),
        }),
      )({ deadlineAt: 5_000 });
      expect(closers.map((closer) => closer.name)).toEqual([
        "installed-updater",
        "attachment-staging",
        "route-b",
      ]);
      const results = await Promise.allSettled(
        closers.map((closer) => closer.close()),
      );
      expect(results.map((result) => result.status)).toEqual([
        "fulfilled",
        "rejected",
        "fulfilled",
      ]);
      discard.mockReset();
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

  it("leaves the attachment closer open until the discard finishes", async () => {
    let finish!: () => void;
    discard.mockReset();
    discard.mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    const closers = quitCollect(
      ports([], { takeAttachmentTask: () => ({ operationId: "op-1" }) }),
    )({ deadlineAt: 5_000 });
    let closed = false;
    const closing = closers[1]!.close().then(() => {
      closed = true;
    });
    for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
    expect(closed).toBe(false);
    finish();
    await closing;
    expect(closed).toBe(true);
    discard.mockReset();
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
        ownedLocalRuntimes: [[closeable(log, "local"), "local-runtime"]],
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
      "local",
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

  it("closes a saved chat alone before the core and clears its cell", async () => {
    const log: string[] = [];
    const saved = {
      close: () => Promise.resolve(void log.push("saved-close")),
    };
    let cell: typeof saved | null = saved;
    const closers = quitCollect(
      ports(log, {
        savedBridge: {
          get: () => cell as never,
          set: (value) => {
            cell = value as never;
            log.push("saved-cleared");
          },
        },
      }),
    )({ deadlineAt: 5_000 });
    expect(cell).toBeNull();
    expect(closers.map((closer) => closer.name)).toEqual([
      "installed-updater",
      "attachment-staging",
      "saved-chat-bridge",
    ]);
    await closers[2]!.close();
    expect(log).toContain("saved-close");
  });

  it("bounds a connector stop by the quit budget, aborts the start and clears the cell afterwards", async () => {
    const log: string[] = [];
    const saved = {
      close: () => Promise.resolve(void log.push("saved-close")),
    };
    let cell: typeof saved | null = saved;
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
        savedBridge: {
          get: () => cell as never,
          set: (value) => {
            cell = value as never;
          },
        },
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
    ]);
    await expect(closers[2]!.close()).rejects.toThrow("unconfirmed");
    expect(stop.mock.calls[0]?.[6]).toBe(5_000);
    expect(log).toContain("saved-close");
    expect(cell).toBeNull();
  });
});
