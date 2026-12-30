import { expect, it, vi } from "vitest";
import { toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import {
  registerDiscoveryTools,
  registerReadTools,
  registerSearchTool,
} from "./reads.ts";

it("asks Go once under the call's identity, with a window only when asked", async () => {
  const read = vi.fn(async () => ({ status: "ok" }) as never);
  const bench = toolBench({}, { read });
  registerDiscoveryTools(bench.context);
  registerReadTools(bench.context);
  registerSearchTool(bench.context);
  expect(bench.names()).toEqual([
    "computer_workspace_catalogue",
    "computer_workspace_bootstrap",
    "computer_workspace_list",
    "computer_workspace_read",
    "computer_workspace_search",
  ]);
  expect(bench.described("computer_workspace_catalogue")).toContain(
    "writes are unavailable. Shell tools are unavailable. Task tools are unavailable.",
  );
  const input = { workspaceId: "w", relativePath: "x" };
  await bench.call("computer_workspace_read", input);
  await bench.call("computer_workspace_read", { ...input, offset: 4 });
  expect(read.mock.calls.map((call) => call.at(0))).toEqual([
    expect.not.objectContaining({ range: expect.anything() }),
    expect.objectContaining({
      callId: "request",
      range: { offset: "4", length: 65536 },
    }),
  ]);
});

it("describes the launch notice only for a withheld shell", () => {
  const bench = toolBench({ shellRefusal: "executable_integrity" });
  registerDiscoveryTools(bench.context);
  expect(bench.described("computer_workspace_catalogue")).toContain(
    "It reports when Commands are on but unavailable.",
  );
});
