import { expect, it, vi } from "vitest";
import { toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerDiagnosticTool } from "./diagnostic.ts";

it("looks a receipt up only where the engine can", async () => {
  const none = toolBench({});
  registerDiagnosticTool(none.context);
  expect(none.names()).toEqual([]);

  const diagnosticLookup = vi.fn(async () => ({
    status: "not_retained" as const,
  }));
  const bench = toolBench({ diagnosticLookup });
  registerDiagnosticTool(bench.context);
  expect(
    await bench.call("computer_workspace_diagnostic_read", {
      requestId: "r",
      workspaceId: "w",
      relativePath: "x",
    }),
  ).toMatchObject({ status: "ok", data: { lookup: "not_retained" } });
  expect(diagnosticLookup).toHaveBeenCalledExactlyOnceWith("r", "w", "x");
});
