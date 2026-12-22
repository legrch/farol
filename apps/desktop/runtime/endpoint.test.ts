import { describe, expect, it, vi } from "vitest";
import type {
  FarolModelCompactionHandler,
  FarolModelTurnHandler,
} from "../../../src/apps/desktop/farol-model-endpoint";
import {
  openModelEndpoint,
  createModelEndpoint,
  startModelEndpoint,
  type ModelEndpointOptions,
} from "./endpoint";

// The endpoint build over scripted handlers: each handler is a tagged fake so
// the test can see which one reached the lifecycle and through which recorder.

const tagged = <T>(tag: string) =>
  Object.assign(() => {}, { tag }) as unknown as T;

function setup(
  over: {
    enabled?: boolean;
    syntheticReply?: string;
    start?: () => Promise<void>;
  } = {},
) {
  const calls: string[] = [];
  const created: ModelEndpointOptions[] = [];
  const lifecycle = {
    start: vi.fn(over.start ?? (async () => {})),
  };
  const ports = {
    enabled: over.enabled ?? true,
    syntheticReply: over.syntheticReply,
    stateRoot: "/state/model",
    model: "model-x",
    createLifecycle: (options: ModelEndpointOptions) => {
      calls.push("create");
      created.push(options);
      return lifecycle;
    },
    recordTurn: (h: FarolModelTurnHandler) => {
      calls.push("recordTurn");
      return Object.assign(() => {}, {
        recorded: h,
      }) as unknown as FarolModelTurnHandler;
    },
    recordCompaction: (h: FarolModelCompactionHandler) => {
      calls.push("recordCompaction");
      return Object.assign(() => {}, {
        recorded: h,
      }) as unknown as FarolModelCompactionHandler;
    },
    syntheticTurn: vi.fn((reply: string) =>
      tagged<FarolModelTurnHandler>(`synthetic:${reply}`),
    ),
    routeBTurn: vi.fn(() => tagged<FarolModelTurnHandler>("routeB")),
    routeBCompaction: vi.fn(() =>
      tagged<FarolModelCompactionHandler>("routeBCompaction"),
    ),
  };
  return { ports, calls, created, lifecycle };
}

const recorded = (h: unknown) =>
  (h as { recorded: { tag: string } }).recorded.tag;

describe("model endpoint startup", () => {
  it("builds and starts nothing when the route is disabled", () => {
    const { ports, calls, lifecycle } = setup({ enabled: false });
    expect(createModelEndpoint(ports)).toBeNull();
    expect(calls).toEqual([]);
    expect(lifecycle.start).not.toHaveBeenCalled();
  });

  it("serves through Route B and builds without starting", () => {
    const { ports, created, lifecycle } = setup();
    expect(createModelEndpoint(ports)).toBe(lifecycle);
    expect(created[0]!.stateRoot).toBe("/state/model");
    expect(created[0]!.model).toBe("model-x");
    expect(recorded(created[0]!.handler)).toBe("routeB");
    expect(recorded(created[0]!.compactionHandler)).toBe("routeBCompaction");
    expect(ports.syntheticTurn).not.toHaveBeenCalled();
    expect(lifecycle.start).not.toHaveBeenCalled();
  });

  it("serves the synthetic reply instead of Route B when one is given", () => {
    const { ports, created } = setup({ syntheticReply: "hello" });
    createModelEndpoint(ports);
    expect(recorded(created[0]!.handler)).toBe("synthetic:hello");
    expect(ports.routeBTurn).not.toHaveBeenCalled();
    expect(recorded(created[0]!.compactionHandler)).toBe("routeBCompaction");
  });

  it("starts the lifecycle once", async () => {
    const { lifecycle } = setup();
    await startModelEndpoint(lifecycle);
    expect(lifecycle.start).toHaveBeenCalledTimes(1);
  });

  it("swallows a start failure", async () => {
    const { lifecycle } = setup({
      start: async () => {
        throw new Error("EADDRINUSE");
      },
    });
    await expect(startModelEndpoint(lifecycle)).resolves.toBeUndefined();
  });

  it("lets the owner publish the lifecycle before the start resolves", async () => {
    let release: () => void = () => {};
    const { ports } = setup({
      start: () => new Promise<void>((resolve) => (release = resolve)),
    });
    let owner: unknown = null;
    const lifecycle = createModelEndpoint(ports);
    owner = lifecycle;
    const started = startModelEndpoint(lifecycle!);
    await Promise.resolve();
    expect(owner).toBe(lifecycle);
    let settled = false;
    void started.then(() => (settled = true));
    await Promise.resolve();
    expect(settled).toBe(false);
    release();
    await started;
    expect(settled).toBe(true);
  });
});

describe("openModelEndpoint", () => {
  function fixture(env: Record<string, string>, enabled = true) {
    const calls: string[] = [];
    const lifecycle = { start: async () => calls.push("start") };
    const ports = {
      enabled,
      env,
      stateRoot: "/state",
      model: "model",
      createLifecycle: () => lifecycle,
      publish: (value: unknown) => calls.push(`publish:${value !== null}`),
      recordTurn: (handler: unknown) => handler,
      recordCompaction: (handler: unknown) => handler,
      syntheticTurn: () => calls.push("synthetic"),
      routeBTurn: () => calls.push("routeB"),
      routeBCompaction: () => "compaction",
    } as never;
    return { calls, ports };
  }

  it("publishes the owner before the start is awaited", async () => {
    const { calls, ports } = fixture({});
    await openModelEndpoint(ports);
    expect(calls).toEqual(["routeB", "publish:true", "start"]);
  });

  it("answers synthetically only with both E2E variables", async () => {
    const reply = { FAROL_MODEL_E2E_SYNTHETIC_REPLY: "ok" };
    const off = fixture(reply);
    await openModelEndpoint(off.ports);
    expect(off.calls).toContain("routeB");
    const on = fixture({ ...reply, FAROL_E2E: "1" });
    await openModelEndpoint(on.ports);
    expect(on.calls).toContain("synthetic");
  });

  it("publishes an absent endpoint and starts nothing when disabled", async () => {
    const { calls, ports } = fixture({}, false);
    await openModelEndpoint(ports);
    expect(calls).toEqual(["publish:false"]);
  });
});
