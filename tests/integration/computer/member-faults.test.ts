import { afterAll, afterEach, beforeAll, expect, it } from "vitest";
import {
  bundleComputerMcp,
  computerMcp,
  connectorRoot,
} from "../../fixtures/computer-mcp-process.ts";
import {
  serveConnector,
  type Fields,
  type Scripted,
} from "../../fixtures/connector-engine.ts";

// What a caller gets when the process or its engine fails under a call: the
// bundled Computer MCP process over stdio, its real socket client and framing,
// and an engine that answers as the script says. No Go engine, tunnel or app.
let adapter: Awaited<ReturnType<typeof bundleComputerMcp>>;
beforeAll(async () => {
  adapter = await bundleComputerMcp();
}, 60_000);
afterAll(() => adapter.remove());

const cleanup: (() => unknown)[] = [];
afterEach(async () => {
  while (cleanup.length) await cleanup.pop()!();
});

const methods = ["list", "read", "write", "edit", "mutation.read"]
  .map((name) => "computer.workspace." + name)
  .concat(["start", "read", "cancel"].map((n) => "computer.process." + n));

async function chat(answer: (method: string, body: Fields) => Scripted) {
  const { engine, launch } = await connectorRoot(
    cleanup,
    (path, binding, token) =>
      serveConnector(path, binding, token, methods, answer),
  );
  return { engine, model: await computerMcp(cleanup, adapter.bundle, launch) };
}

const file = { workspaceId: "workspace", relativePath: "a.ts" };
const write = {
  ...file,
  operationId: "write-1",
  content: "x",
  expectedSha256: null,
};
const start = {
  operationId: "command-1",
  workspaceId: "workspace",
  relativeCwd: ".",
  command: "true",
  write: false,
};

it.each([
  ["computer_workspace_read", file, "unavailable"],
  ["computer_workspace_write", write, "unknown"],
  ["computer_shell_start", start, "unknown"],
])(
  "answers %s under way when the engine goes away",
  async (name, args, status) => {
    const { model } = await chat(() => "cut");
    expect(await model.call(name, args)).toMatchObject({ status });
    await model.ended;
  },
);

it("answers the calls under way when a Stop closes the process", async () => {
  let arrived = 0;
  const chatting = await chat(() => {
    if (++arrived === 2) setImmediate(() => chatting.engine.stop());
    return "hold";
  });
  const { model } = chatting;
  const [read, written] = await Promise.all([
    model.call("computer_workspace_read", file),
    model.call("computer_workspace_write", write),
  ]);
  const code = "COMPUTER_MCP_STOPPING";
  expect(read).toMatchObject({ status: "unavailable", code });
  expect(written).toMatchObject({ status: "unknown", code });
  await model.ended;
}, 20_000);

it("answers a call whose line is over 10 MiB and serves the next one", async () => {
  const { model } = await chat((_method, body) => ({
    data: { ...body, entries: [], truncated: false },
  }));
  await expect(
    model.call("computer_workspace_write", {
      ...write,
      content: "x".repeat(11 * 1024 * 1024),
    }),
  ).rejects.toThrow("larger than 10 MiB");
  expect(
    await model.call("computer_workspace_list", {
      workspaceId: "workspace",
      relativePath: ".",
    }),
  ).toMatchObject({ status: "ok" });
}, 20_000);
