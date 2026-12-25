import { describe, expect, it, vi } from "vitest";
import { createAgentRecords } from "./agent";
import type {
  ProductTask,
  ProductTaskAgent,
} from "../../../src/modules/chat/contract/product-task";

const running: ProductTaskAgent = {
  phase: "running",
  workspaceId: "00000000-0000-4000-8000-000000000001",
  assignmentBindingSha256: "a".repeat(64),
  parentDelivery: "not_applicable",
  workspaceEnforcement: "not_applicable",
  resultAvailable: false,
};

function task(taskId: string, agent?: ProductTaskAgent): ProductTask {
  return {
    taskId,
    sessionId: taskId,
    turnId: `turn-${taskId}`,
    label: taskId,
    provider: "chatgpt",
    requestedModel: null,
    observedModel: null,
    requestedMode: null,
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "idle",
    ...(agent ? { agent } : {}),
  };
}

function records(tasks: ProductTask[] | null, status = "done") {
  const observe = vi.fn(async () => ({ status }));
  const publishTasksState = vi.fn();
  const owner = {
    state: tasks ? { revision: 1, tasks } : null,
    observe,
  } as unknown as Parameters<typeof createAgentRecords>[0]["owner"];
  return {
    agent: createAgentRecords({ owner, publishTasksState }),
    observe,
    publishTasksState,
  };
}

const unknown = {
  agent: {
    phase: "outcome_unknown",
    workspaceId: running.workspaceId,
    assignmentBindingSha256: running.assignmentBindingSha256,
    parentDelivery: "not_applicable",
    workspaceEnforcement: "not_applicable",
    resultAvailable: false,
  },
};

describe("what a stored Agent of an earlier version is recorded as", () => {
  it("records unknown with the assignment and workspace kept, then publishes", async () => {
    const value = task("a", running);
    const h = records([value]);
    await h.agent.recordAgentUnknown(value);
    expect(h.observe).toHaveBeenCalledWith(
      { taskId: "a", turnId: "turn-a" },
      unknown,
    );
    expect(h.publishTasksState).toHaveBeenCalledOnce();
  });

  it.each(["refused", "unknown", "unavailable"])(
    "publishes nothing when the registry answers %s",
    async (status) => {
      const value = task("a", running);
      const h = records([value], status);
      await h.agent.recordAgentUnknown(value);
      expect(h.publishTasksState).not.toHaveBeenCalled();
    },
  );

  it("does not throw when the registry does", async () => {
    const value = task("a", running);
    const h = records([value]);
    h.observe.mockRejectedValue(new Error("gone"));
    await expect(h.agent.recordAgentUnknown(value)).resolves.toBeUndefined();
    expect(h.publishTasksState).not.toHaveBeenCalled();
  });

  it("at start records only the Agents that still owe a result", async () => {
    const undelivered: ProductTaskAgent = {
      ...running,
      phase: "completed",
      parentDelivery: "pending",
      resultAvailable: true,
    };
    const h = records([
      task("a", running),
      task("b", { ...running, phase: "cancelled" }),
      task("c"),
      task("d", undelivered),
      task("e", { ...undelivered, parentDelivery: "acknowledged" }),
    ]);
    await h.agent.recoverAgentRecord();
    expect(h.observe.mock.calls).toEqual([
      [{ taskId: "a", turnId: "turn-a" }, unknown],
      [{ taskId: "d", turnId: "turn-d" }, unknown],
    ]);
  });

  it("at start records nothing while the tasks are not open", async () => {
    const h = records(null);
    await h.agent.recoverAgentRecord();
    expect(h.observe).not.toHaveBeenCalled();
    expect(h.agent.agentResultOwed()).toBe(false);
  });

  it.each([
    [running, true],
    [{ ...running, phase: "completed", parentDelivery: "pending" }, true],
    [{ ...running, phase: "completed", parentDelivery: "acknowledged" }, false],
    [{ ...running, phase: "outcome_unknown" }, false],
    [{ ...running, phase: "failed" }, false],
    [{ ...running, phase: "cancelled" }, false],
    [undefined, false],
  ] as const)("owes a result for %o: %s", (agent, owed) => {
    const h = records([task("a", agent as ProductTaskAgent | undefined)]);
    expect(h.agent.agentResultOwed()).toBe(owed);
  });
});
