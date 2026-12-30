import { expect, it } from "vitest";
import { AgentListSchema, AgentRequestSchema } from "./agents";
const taskId = "t-" + "1".repeat(24);
const release = {
  taskId,
  operationId: "op",
  binding: "a".repeat(64),
  revision: "2",
};
const row = {
  taskId,
  release,
  folder: "/work",
  lifecycle: "outcome_unknown",
  pending: "create",
  cancelRequested: false,
  canStop: false,
};
it("rejects a crossed release, a simultaneous stop and extra authority", () => {
  expect(AgentListSchema.safeParse({ rows: [row] }).success).toBe(true);
  for (const change of [
    { taskId: "t-" + "2".repeat(24) },
    { canStop: true },
    { lifecycle: "running" },
    { pending: "message" },
    { releasedAt: "2026-12-30T12:00:00Z" },
  ]) {
    expect(
      AgentListSchema.safeParse({ rows: [{ ...row, ...change }] }).success,
    ).toBe(false);
  }
  expect(
    AgentRequestSchema.safeParse({
      kind: "release",
      target: release,
      method: "task.owner.stop",
    }).success,
  ).toBe(false);
});
