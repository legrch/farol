import { afterEach, describe, expect, it, vi } from "vitest";
import { remoteOwner } from "../../../tests/support/tasks";
import { createCodexContextController } from "../provider/context";
import { computerConnectorAdmission } from "../recovery/fence";
import { createBridge } from "../runtime/bridge";
import { createContextHost, type ContextHostPorts } from "./context";
import { startEngineContext, startModelRoute } from "./launch";

// What a launch starts, over the real context host and caller relay owner. What
// listens or makes a token is behind the starters, the fence is behind Go's
// launch root and the context store behind the connection to Go: all are fakes
// that only count.

const modelRoute = vi.hoisted(() => ({ on: false }));
vi.mock("../host/features", () => ({
  get FAROL_MODEL_ENABLED() {
    return modelRoute.on;
  },
}));

afterEach(() => {
  modelRoute.on = false;
});

async function launch(
  environment: Record<string, string> = {},
  observed: () => Promise<{ fenced: boolean }> | null = async () => ({
    fenced: false,
  }),
) {
  const observeLaunch = vi.fn(observed);
  const restore = vi.fn(async () => ({
    status: "done",
    value: { views: [], status: "reconciled", unresolved: 0 },
  }));
  const connectContextSession = vi.fn(() => ({
    poll: async () => undefined,
    open: async () => ({
      status: "done",
      value: { maximumCheckpointContentBytes: 1024 },
    }),
    restore,
  }));
  const startRouteBRuntime = vi.fn(async () => ({ owns: () => false }));
  const startCodexCallerRelay = vi.fn(async () => ({}));
  const contextHost = createContextHost({
    contextOwnerId: "owner",
    contextProviderProfileId: "profile",
    contextModel: "model",
    owner: remoteOwner().owner,
    tasksLoaded: () => true,
    writable: () => true,
    liveTaskRoutes: new Map(),
    routeTurnOwner: () => ({}),
    callerRelay: () => null,
    publishTasksState: () => undefined,
    connectContextSession,
    observeLaunch,
    createCodexContextController,
    startRouteBRuntime,
  } as unknown as ContextHostPorts);
  const bridge = createBridge({
    statePaths: () => ({ callerRelay: "/nonexistent/farol-relay" }),
    isolatedE2EHome: undefined,
    startCodexCallerRelay: startCodexCallerRelay as never,
  });
  const proceed = () => undefined;
  await startEngineContext({ contextHost }, environment, proceed);
  await startModelRoute({ contextHost, bridge }, environment, proceed);
  return {
    contextHost,
    connectContextSession,
    observeLaunch,
    restore,
    startCodexCallerRelay,
    startRouteBRuntime,
  };
}

describe("what a launch starts for the model route", () => {
  it("starts nothing for a model route that is off", async () => {
    const started = await launch();

    expect(started.startCodexCallerRelay).not.toHaveBeenCalled();
    expect(started.startRouteBRuntime).not.toHaveBeenCalled();
    // Without the connection Go opens no context store: what an earlier build
    // left there is neither read nor written.
    expect(started.connectContextSession).not.toHaveBeenCalled();
    // No record stands, so the Computer connector may start.
    const recovery = started.contextHost.recovery.get();
    expect(recovery).toEqual({ status: "untouched" });
    expect(computerConnectorAdmission(recovery)).toEqual({ admissible: true });
  });

  it.each([
    ["stands", async () => ({ fenced: true })],
    ["cannot be asked about", () => Promise.reject(new Error("lost"))],
    ["has no core to ask", () => null],
  ])(
    "reconciles a fence whose record %s, and still starts no route",
    async (_name, observed) => {
      const started = await launch({}, observed);

      expect(started.restore).toHaveBeenCalledOnce();
      expect(started.contextHost.recovery.get()).toEqual({
        status: "reconciled",
        unresolved: 0,
      });
      expect(started.startCodexCallerRelay).not.toHaveBeenCalled();
      expect(started.startRouteBRuntime).not.toHaveBeenCalled();
    },
  );

  it("opens a store it left alone once, for the tasks closed later", async () => {
    const started = await launch();

    const answers = await Promise.all([
      started.contextHost.contextOfClosedTask(),
      started.contextHost.contextOfClosedTask(),
    ]);

    expect(answers[0]).not.toBeNull();
    expect(answers[1]).toBe(answers[0]);
    expect(started.connectContextSession).toHaveBeenCalledOnce();
    // Nothing was reconciled: only the closed task's context is touched.
    expect(started.restore).not.toHaveBeenCalled();
  });

  it("opens the store and the relay the E2E lanes drive, never the runtime", async () => {
    const started = await launch({ FAROL_E2E: "1" });

    expect(started.observeLaunch).not.toHaveBeenCalled();
    expect(started.restore).toHaveBeenCalledOnce();
    expect(started.startCodexCallerRelay).toHaveBeenCalledOnce();
    expect(started.startRouteBRuntime).not.toHaveBeenCalled();
  });

  it("reconciles, then starts the relay and the runtime for a route that is on", async () => {
    modelRoute.on = true;

    const started = await launch();

    expect(started.observeLaunch).not.toHaveBeenCalled();
    const order = [
      started.restore,
      started.startCodexCallerRelay,
      started.startRouteBRuntime,
    ].map((step) => step.mock.invocationCallOrder[0]);
    expect(order).not.toContain(undefined);
    expect(order).toEqual([...order].sort((a, b) => a! - b!));
    expect(started.contextHost.recovery.get()).toEqual({
      status: "reconciled",
      unresolved: 0,
    });
  });
});
