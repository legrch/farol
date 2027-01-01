import { describe, expect, expectTypeOf, it } from "vitest";
import type { TaskRegistryBridge } from "../../engine/bridge/chat/registry";
import { taskOf, tasksOf, type TaskOwner } from "./owner";

describe("the task owner's interface", () => {
  // Checked by the typecheck: the Go registry's client can take the local
  // owner's place, answer by answer.
  it("is satisfied by the Go registry's client", () => {
    expectTypeOf<TaskRegistryBridge>().toExtend<TaskOwner>();
  });

  it("reads no tasks from an owner that holds none", () => {
    expect(tasksOf({ state: null })).toEqual({ revision: 0, tasks: [] });
    expect(taskOf({ state: null }, "task")).toBeNull();
  });

  it("finds a published task by its ID", () => {
    const task = { taskId: "task" } as never;
    const owner = { state: { revision: 3, tasks: [task] } };
    expect(tasksOf(owner)).toBe(owner.state);
    expect(taskOf(owner, "task")).toBe(task);
    expect(taskOf(owner, "other")).toBeNull();
  });
});
