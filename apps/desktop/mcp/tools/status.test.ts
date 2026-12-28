import { expect, it, vi } from "vitest";
import { toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerStatusTool } from "./status.ts";

it("offers the status only with its port and counts a check as a change", async () => {
  const none = toolBench({});
  registerStatusTool(none.context);
  expect(none.names()).toEqual([]);

  const observe = vi.fn(async () => {
    throw new Error("unobserved");
  });
  const bench = toolBench({ connectionStatus: { observe } });
  registerStatusTool(bench.context);
  expect(bench.names()).toEqual(["computer_connection_status"]);
  await expect(
    bench.call("computer_connection_status", { checkId: "check" }),
  ).rejects.toThrow("unobserved");
  expect(bench.runs[0]!.at(-1)).toBe(true);
});
