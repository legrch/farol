import { expect, it, vi } from "vitest";
import { benchCall, toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerTaskReadTools } from "./tasks.ts";

const answer = async () => ({ status: "ok" }) as never;

it("offers the reads the core serves and passes only what was asked", async () => {
  const handoff = {
    serves: vi.fn((method: string) => method !== "task.handoff.result"),
    read: vi.fn(answer),
    effect: vi.fn(answer),
    status: vi.fn(answer),
  };
  const bench = toolBench({ handoff });
  registerTaskReadTools(bench.context);
  expect(bench.names()).toEqual([
    "coding_project_list",
    "coding_task_list",
    "coding_task_status",
    "coding_task_operation_read",
  ]);
  expect(bench.described("coding_task_status")).not.toContain("includeResult");
  expect(bench.described("coding_task_list")).toContain("across chats");
  await bench.call("coding_task_list", { limit: 2 });
  await bench.call("coding_task_status", { taskId: "t" });
  expect(handoff.read).toHaveBeenCalledExactlyOnceWith(
    "task.handoff.list",
    { limit: 2 },
    benchCall,
  );
  expect(handoff.status).toHaveBeenCalledExactlyOnceWith(
    { taskId: "t", includeEvidence: false, includeResult: false },
    benchCall,
  );
  expect(handoff.effect).not.toHaveBeenCalled();
});
