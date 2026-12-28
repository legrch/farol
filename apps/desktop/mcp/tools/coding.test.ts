import { expect, it } from "vitest";
import { entry, id, taskId } from "./coding.ts";

it("keeps only the kind in the log entry and checks an ID's shape", () => {
  expect(entry("coding_task_list")).toEqual({
    source: "ChatGPT",
    kind: "coding_task_list",
    target: {},
  });
  expect(taskId.safeParse(`t-${"0".repeat(24)}`).success).toBe(true);
  expect(taskId.safeParse("t-0").success).toBe(false);
  expect(id.safeParse("").success).toBe(false);
});
