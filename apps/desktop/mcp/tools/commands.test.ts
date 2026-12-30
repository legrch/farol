import { expect, it, vi } from "vitest";
import { toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { startSchema } from "../answer/inputs.ts";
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

it.each([
  {
    commands: "full",
    stale: start,
    fixed: {
      operationId: "op",
      relativeCwd: ".",
      command: "echo",
      access: "full",
    },
    sent: { relativeCwd: ".", command: "echo", access: "full" },
  },
  {
    commands: "workspace",
    stale: {
      operationId: "op",
      relativeCwd: ".",
      command: "echo",
      access: "full",
    },
    fixed: { ...start, access: "workspace" },
    sent: { workspaceId: "w", relativeCwd: ".", command: "echo", write: false },
  },
] as const)(
  "sends only the corrected start after a switch to $commands",
  async ({ commands, stale, fixed, sent }) => {
    const processes = {
      start: vi.fn(
        async () => ({ status: "ok", data: { handle: "handle" } }) as never,
      ),
      read: vi.fn(),
      cancel: vi.fn(),
    };
    const bench = toolBench({ processes, commands });
    registerCommandTools(bench.context);
    // The SDK gives the handler what the schema makes of the arguments.
    const { validate } = startSchema(commands === "full")["~standard"];
    const call = async (input: object) => {
      const checked = await validate(input);
      if (checked.issues) throw Error("invalid");
      return bench.call("computer_shell_start", checked.value as object);
    };
    expect(await call(stale)).toMatchObject({
      code: "PROCESS_ACCESS_MISMATCH",
      retry: "corrected",
    });
    expect(processes.start).not.toHaveBeenCalled();
    await call(fixed);
    expect(processes.start).toHaveBeenCalledExactlyOnceWith(
      sent,
      "op",
      expect.anything(),
    );
  },
);
