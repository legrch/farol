import { expect, it, vi } from "vitest";
import { toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerCommandTools } from "./commands.ts";

const start = {
  operationId: "op",
  workspaceId: "w",
  relativeCwd: ".",
  command: "echo",
  write: false,
};

it("gives a repeated request the handle of the command it started", async () => {
  const processes = {
    start: vi.fn(
      async () => ({ status: "ok", data: { handle: "handle" } }) as never,
    ),
    read: vi.fn(),
    cancel: vi.fn(),
  };
  const bench = toolBench({ processes });
  registerCommandTools(bench.context);
  expect(bench.names()).toEqual([
    "computer_shell_start",
    "computer_shell_read",
    "computer_shell_cancel",
  ]);
  await bench.call("computer_shell_start", start);
  processes.start.mockResolvedValueOnce({ status: "unknown" } as never);
  expect(await bench.call("computer_shell_start", start)).toMatchObject({
    data: { handle: "handle" },
    message: expect.stringContaining("already started this command"),
  });
});
