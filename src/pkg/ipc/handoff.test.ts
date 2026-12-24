import { describe, expect, it } from "vitest";
import { handoffTask } from "../../../tests/fixtures/handoff-port";
import { HandoffCommandSchema, HandoffViewSchema } from "./handoff";

const workspaceId = "22222222-2222-4222-8222-222222222222";

describe("the coding-task window's contract", () => {
  it("takes the four commands and nothing beside them", () => {
    const task = handoffTask(1);
    for (const command of [
      { kind: "read" },
      { kind: "allow", workspaceId },
      { kind: "revoke" },
      { kind: "stop", taskId: task.taskId, dispatchId: task.dispatchId },
    ])
      expect(HandoffCommandSchema.safeParse(command).success).toBe(true);
    for (const command of [
      { kind: "allow", workspaceId, hours: 24 },
      { kind: "allow", workspaceId: "../elsewhere" },
      { kind: "revoke", workspaceId },
      { kind: "stop", taskId: task.taskId },
      { kind: "create", prompt: "x" },
    ])
      expect(HandoffCommandSchema.safeParse(command).success).toBe(false);
  });

  it("carries no task text to the window", () => {
    const view = { allowed: null, tasks: [handoffTask(1)] };
    expect(HandoffViewSchema.safeParse(view).success).toBe(true);
    for (const extra of ["prompt", "answer", "history"])
      expect(
        HandoffViewSchema.safeParse({
          ...view,
          tasks: [{ ...handoffTask(1), [extra]: "text" }],
        }).success,
      ).toBe(false);
  });
});
