import { expect, it, vi } from "vitest";
import { toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerCodexTool } from "./codex.ts";

it("reads the selected turn, with its text only when asked", async () => {
  const read = vi.fn(async () => ({}) as never);
  const bench = toolBench({ codexRead: { read } });
  registerCodexTool(bench.context);
  expect(bench.names()).toEqual(["codex_selected_thread_read"]);
  await bench.call("codex_selected_thread_read", {});
  await bench.call("codex_selected_thread_read", { includeResult: true });
  expect(read.mock.calls).toEqual([[{}], [{ includeResult: true }]]);
});
