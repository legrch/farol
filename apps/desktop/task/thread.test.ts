import { describe, expect, it, vi } from "vitest";
import { TaskMutationGate } from "../../../src/apps/desktop/task-mutation-gate";
import { agentCells, taskCells } from "../host/state";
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
  const thread = assembleTaskThread({
    statePaths: () => {
      throw new Error("UNEXPECTED_PATHS");
    },
    contextOwnerId: "owner",
    contextProviderProfileId: "profile",
    contextModel: "model",
    taskMutations: new TaskMutationGate(),
    liveTaskRegistry: { get: () => null },
    liveTaskRoutes: new Map([["task", route]]),
    liveTaskConversationUrls: new Map(),
    taskState: taskCells(),
    agent: agentCells(),
    callerRelay,
  } as unknown as ThreadAssemblyPorts);
  return { thread, callerRelay };
}

describe("task thread assembly", () => {
  it("builds with no runtime, controller or relay read", () => {
    const { thread, callerRelay } = fixture();
    expect(thread.contextHost.routeB.get()).toBeNull();
    expect(thread.contextHost.controller.get()).toBeNull();
    expect(thread.contextHost.binding("task")).toMatchObject({
      ownerId: "owner",
      providerProfileId: "profile",
      taskId: "task",
    });
    expect(callerRelay).not.toHaveBeenCalled();
  });

  it("leaves Route B unstarted without a context controller", async () => {
    const { thread, callerRelay } = fixture();
    await thread.contextHost.initializeRouteBRuntime();
    expect(thread.contextHost.routeB.get()).toBeNull();
    expect(callerRelay).not.toHaveBeenCalled();
  });
});
