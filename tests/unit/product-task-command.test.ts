import { describe, expect, it } from "vitest";
import { ProductTaskCommandSchema } from "../../src/modules/chat/contract/product-task";

describe("product task commands", () => {
  it("accepts only bounded explicit Product Agent commands", () => {
    expect(
      ProductTaskCommandSchema.parse({
        kind: "task.start-agent",
        taskId: "task-1",
        workspaceId: "workspace-a",
        objective: "Inspect the approved workspace and summarize the risk.",
        scope: { mode: "workspace", excludedPaths: [] },
      }),
    ).toEqual({
      kind: "task.start-agent",
      taskId: "task-1",
      workspaceId: "workspace-a",
      objective: "Inspect the approved workspace and summarize the risk.",
      scope: { mode: "workspace", excludedPaths: [] },
    });
    expect(
      ProductTaskCommandSchema.parse({
        kind: "task.rejoin-agent",
        taskId: "task-1",
      }),
    ).toEqual({ kind: "task.rejoin-agent", taskId: "task-1" });
    expect(
      ProductTaskCommandSchema.safeParse({
        kind: "task.start-agent",
        taskId: "task-1",
        workspaceId: "workspace-a",
        objective: "\0",
        scope: { mode: "workspace", excludedPaths: [] },
      }).success,
    ).toBe(false);
    expect(
      ProductTaskCommandSchema.safeParse({
        kind: "task.start-agent",
        taskId: "task-1",
        workspaceId: "workspace-a",
        objective: "Inspect one explicitly narrowed subtree.",
        scope: {
          mode: "subtree",
          relativeRoot: "../private",
          excludedPaths: [],
        },
      }).success,
    ).toBe(false);
    expect(
      ProductTaskCommandSchema.safeParse({
        kind: "task.start-agent",
        taskId: "task-1",
        workspaceId: "workspace-a",
        objective: "Inspect exact approved files.",
        scope: {
          mode: "exact",
          relativePaths: ["README.md", "README.md"],
        },
      }).success,
    ).toBe(false);
    expect(
      ProductTaskCommandSchema.safeParse({
        kind: "task.start-agent",
        taskId: "task-1",
        workspaceId: "workspace-a",
        objective: "Inspect exact approved files.",
        scope: {
          mode: "exact",
          relativePaths: ["docs/*.md"],
        },
      }).success,
    ).toBe(false);
  });
});
