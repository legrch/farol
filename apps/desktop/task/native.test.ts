import { describe, expect, it, vi } from "vitest";
import { LiveTaskRegistry } from "../../../src/apps/desktop/live-task-registry";
import { agentCells } from "../host/state";
import { assembleProductAgent, type NativeAssemblyPorts } from "./native";

// Whether a Codex agent operation holds the desktop: a check, a session, or a
// task whose agent runs or waits for the parent to take its result.

function fixture() {
  const agent = agentCells();
  const tasks: unknown[] = [];
  const liveTaskRegistry = new LiveTaskRegistry(5);
  vi.spyOn(liveTaskRegistry, "snapshot").mockImplementation(
    () => ({ tasks }) as never,
  );
  const authorityTransitions = vi.fn();
  const native = assembleProductAgent({
    agent,
    liveTaskRegistry,
    authorityTransitions,
  } as unknown as NativeAssemblyPorts);
  return { agent, tasks, native, authorityTransitions };
}

describe("product agent assembly", () => {
  it("is idle with no check, session or pending agent task", () => {
    const { tasks, native, authorityTransitions } = fixture();
    tasks.push(
      { taskId: "plain" },
      {
        taskId: "done",
        agent: { phase: "completed", parentDelivery: "acknowledged" },
      },
      { taskId: "failed", agent: { phase: "failed" } },
    );
    expect(native.pendingProductAgentTaskId()).toBeNull();
    expect(native.codexAgentOperationActive()).toBe(false);
    expect(authorityTransitions).not.toHaveBeenCalled();
  });

  it.each([
    { phase: "running" },
    { phase: "completed", parentDelivery: "pending" },
  ])("holds for a task whose agent is $phase", (state) => {
    const { tasks, native } = fixture();
    tasks.push({ taskId: "held", agent: state });
    expect(native.pendingProductAgentTaskId()).toBe("held");
    expect(native.codexAgentOperationActive()).toBe(true);
  });

  it.each(["check", "session"] as const)("holds while a %s is open", (slot) => {
    const { agent, native } = fixture();
    agent[slot].set({} as never);
    expect(native.codexAgentOperationActive()).toBe(true);
    agent[slot].take();
    expect(native.codexAgentOperationActive()).toBe(false);
  });
});
