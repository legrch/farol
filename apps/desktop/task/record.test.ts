import { describe, expect, it } from "vitest";
import { ProductTaskSchema } from "../../../src/modules/chat/contract/product-task";
import { LIVE_TASK_CAPACITY, liveTaskRecordSchemas } from "./record";

const { record, storedTask } = liveTaskRecordSchemas(ProductTaskSchema);
const task = {
  taskId: "task",
  sessionId: "task",
  turnId: "turn",
  label: "Task",
  provider: "chatgpt",
  requestedModel: null,
  observedModel: null,
  requestedMode: null,
  observedMode: null,
  hasComputer: false,
  pinned: false,
  lifecycle: "idle",
  conversationUrl: null,
};
const stored = (tasks: unknown[]) => ({
  schema: 1,
  revision: 0,
  tasks,
  updatedAt: "2026-10-01T00:00:00.000Z",
});

describe("live task record shape", () => {
  it("accepts a persisted ChatGPT task", () => {
    expect(record.parse(stored([task])).tasks).toEqual([task]);
  });

  it.each([
    { turnInFlight: true },
    { provider: "fixture" },
    { lifecycle: "event_driven" },
    { conversationUrl: "not a url" },
  ])("refuses a stored task with %o", (change) => {
    expect(storedTask.safeParse({ ...task, ...change }).success).toBe(false);
  });

  it("refuses over capacity and a non-canonical time", () => {
    expect(
      record.safeParse(
        stored(Array.from({ length: LIVE_TASK_CAPACITY + 1 }, () => task)),
      ).success,
    ).toBe(false);
    expect(
      record.safeParse({ ...stored([]), updatedAt: "2026-10-01" }).success,
    ).toBe(false);
  });
});
