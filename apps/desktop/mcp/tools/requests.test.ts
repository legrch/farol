import { expect, it, vi } from "vitest";
import { benchCall, toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerTaskRequestTools } from "./requests.ts";

it("sends each request once as an effect under its operationId", async () => {
  const answer = async () => ({ status: "ok" }) as never;
  const handoff = {
    serves: vi.fn(() => true),
    read: vi.fn(answer),
    effect: vi.fn(answer),
    status: vi.fn(answer),
  };
  const bench = toolBench({ handoff });
  registerTaskRequestTools(bench.context);
  expect(bench.names()).toEqual([
    "coding_task_create",
    "coding_task_message",
    "coding_task_continue",
    "coding_task_stop",
  ]);
  await bench.call("coding_task_stop", { operationId: "op", taskId: "t" });
  expect(handoff.effect).toHaveBeenCalledExactlyOnceWith(
    "task.handoff.stop",
    { taskId: "t" },
    "op",
    benchCall,
  );
  expect(bench.runs[0]!.slice(1)).toEqual(["op", undefined, true]);
});
