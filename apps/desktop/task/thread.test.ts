import { describe, expect, it, vi } from "vitest";
import { TaskMutationGate } from "./gate";
import { agentCells } from "../host/state";
import { assembleTaskThread, type ThreadAssemblyPorts } from "./thread";

// The thread side over fake owners: building it starts nothing, and each
// owner answers through the others.

function fixture() {
  const route = {
    admitRouteBTurn: vi.fn(),
    pageTurnEpoch: () => 1,
    dispose: vi.fn(),
  };
  const callerRelay = vi.fn(() => null);
  const connectRouteTurns = vi.fn(() => null);
  const thread = assembleTaskThread({
    contextOwnerId: "owner",
    contextProviderProfileId: "profile",
    contextModel: "model",
    taskMutations: new TaskMutationGate(),
    liveTaskRegistry: { get: () => null },
    liveTaskRoutes: new Map([["task", route]]),
    liveTaskConversationUrls: new Map(),
    agent: agentCells(),
    callerRelay,
    connectRouteTurns,
  } as unknown as ThreadAssemblyPorts);
  return { thread, callerRelay, connectRouteTurns };
}

describe("task thread assembly", () => {
  it("builds with no runtime, controller or relay read", () => {
    const { thread, callerRelay } = fixture();
    expect(thread.contextHost.routeB.get()).toBeNull();
    expect(thread.contextHost.controller.get()).toBeNull();
    expect(callerRelay).not.toHaveBeenCalled();
  });

  it("leaves Route B unstarted without a context controller", async () => {
    const { thread, callerRelay } = fixture();
    await thread.contextHost.initializeRouteBRuntime();
    expect(thread.contextHost.routeB.get()).toBeNull();
    expect(callerRelay).not.toHaveBeenCalled();
  });

  it("moves the turns to another Go core through the context host", () => {
    const { thread, connectRouteTurns } = fixture();
    const owner = thread.routeTurns.owner();
    thread.contextHost.replaceRouteTurns();
    expect(connectRouteTurns).toHaveBeenCalledTimes(2);
    expect(thread.routeTurns.owner()).toBe(owner);
  });
});
