import { afterEach, describe, expect, it, vi } from "vitest";

const run = vi.fn(async (_contract: string) => undefined);
vi.mock("./entry", () => ({ runGoComputerMcp: run }));

const argv = process.argv;
afterEach(() => {
  process.argv = argv;
  vi.restoreAllMocks();
  vi.resetModules();
  run.mockClear();
});

async function launch(...args: string[]) {
  const exit = vi
    .spyOn(process, "exit")
    .mockImplementation((() => undefined) as never);
  const write = vi.spyOn(process.stderr, "write").mockReturnValue(true);
  process.argv = ["node", "farol-computer", ...args];
  await import("./main");
  await new Promise((resolve) => setImmediate(resolve));
  return { exit, write };
}

describe("computer MCP entry", () => {
  it("runs exactly the named launch contract", async () => {
    const { exit } = await launch("--launch-contract", "/tmp/contract.json");
    expect(run).toHaveBeenCalledExactlyOnceWith("/tmp/contract.json");
    expect(exit).not.toHaveBeenCalled();
  });

  it.each([
    [[]],
    [["--launch-contract"]],
    [["--other", "/tmp/contract.json"]],
    [["--launch-contract", "/tmp/contract.json", "--extra"]],
  ])("refuses other arguments with a fixed message: %j", async (args) => {
    const { exit, write } = await launch(...args);
    expect(run).not.toHaveBeenCalled();
    expect(write).toHaveBeenCalledWith("Farol Computer MCP failed to start.\n");
    expect(exit).toHaveBeenCalledWith(1);
  });
});
