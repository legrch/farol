import { expect, it, vi } from "vitest";
import { benchCall, toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerEditTools } from "./edits.ts";

const answer = async () => ({ status: "ok" }) as never;
const input = { workspaceId: "w", relativePath: "x" };

it("offers removal only beside the other edits", () => {
  const removal = { remove: vi.fn(answer) };
  const without = toolBench({ removal });
  registerEditTools(without.context);
  expect(without.names()).toEqual([]);
});

it("maps the public preimage once and sends each effect under its operationId", async () => {
  const mutations = {
    write: vi.fn(answer),
    edit: vi.fn(answer),
    read: vi.fn(answer),
  };
  const removal = { remove: vi.fn(answer) };
  const bench = toolBench({ mutations, removal });
  registerEditTools(bench.context);
  expect(bench.names()).toEqual([
    "computer_workspace_write",
    "computer_workspace_edit",
    "computer_mutation_read",
    "computer_workspace_remove",
  ]);
  await bench.call("computer_workspace_write", {
    ...input,
    operationId: "op",
    content: "text",
    expectedSha256: null,
  });
  await bench.call("computer_workspace_remove", {
    ...input,
    operationId: "op",
    expectedSha256: "hash",
  });
  expect(mutations.write).toHaveBeenCalledExactlyOnceWith(
    { ...input, content: "text" },
    "op",
    benchCall,
  );
  expect(removal.remove).toHaveBeenCalledExactlyOnceWith(
    { ...input, expectedSHA256: "hash" },
    "op",
    benchCall,
  );
  // operationId, cancelOperationId, effect
  expect(bench.runs.map((run) => run.slice(1))).toEqual([
    ["op", undefined, true],
    ["op", undefined, true],
  ]);
});
