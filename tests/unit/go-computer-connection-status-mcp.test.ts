import { Client } from "@modelcontextprotocol/client";
import {
  InMemoryTransport,
  McpServer,
  type RegisteredTool,
  type ServerContext,
} from "@modelcontextprotocol/server";
import { afterEach, expect, it, vi } from "vitest";
import { BridgeError } from "../../apps/desktop/bridge/errors.ts";
import { ComputerBridge } from "../../apps/desktop/mcp/engine/computer.ts";
import { createGoComputerMcpServer } from "../../apps/desktop/mcp/server.ts";
import type { GoComputerMcpOptions } from "../../apps/desktop/mcp/call/options.ts";

// SDK in-memory integration, with a fabricated observation port. No native Go,
// external MCP tunnel or file/command acceptance is inferred from these tests.
const execution = {
  ownerId: "owner",
  sessionId: "session",
  taskId: "task",
  taskEpoch: "1",
  participantId: "participant",
  turnId: "turn",
  generation: "1",
};
const context = { profileId: "profile", backendGeneration: "backend" };
const binding = {
  ...context,
  buildId: "build",
  runtimeId: "runtime",
  connectorGeneration: "1",
};
const connections: { client: Client; server: McpServer }[] = [];
afterEach(async () => {
  for (const pair of connections.splice(0)) {
    await pair.client.close();
    await pair.server.close();
  }
});
async function connect(options: Partial<GoComputerMcpOptions> = {}) {
  const request = vi.fn(async () => {
    throw new Error("unexpected workspace request");
  });
  const registration = vi.spyOn(McpServer.prototype, "registerTool");
  const server = createGoComputerMcpServer(
    new ComputerBridge({ request }),
    execution,
    context,
    options,
  );
  const statusIndex = registration.mock.calls.findIndex(
    ([name]) => name === "computer_connection_status",
  );
  const statusTool =
    statusIndex >= 0
      ? (registration.mock.results[statusIndex]!.value as RegisteredTool)
      : undefined;
  registration.mockRestore();
  const client = new Client({
    name: "connection-status-fixture",
    version: "1.0.0",
  });
  connections.push({ client, server });
  const [ct, st] = InMemoryTransport.createLinkedPair();
  await Promise.all([client.connect(ct), server.connect(st)]);
  return { client, request, statusTool };
}
it("does not advertise status without its observer", async () => {
  const f = await connect();
  const tools = (await f.client.listTools()).tools;
  expect(tools.some((x) => x.name === "computer_connection_status")).toBe(
    false,
  );
});
it("registers a read-only status and observes without a file or command", async () => {
  const observe = vi.fn(async () => ({ binding }));
  const f = await connect({ connectionStatus: { observe } });
  const tool = (await f.client.listTools()).tools.find(
    (x) => x.name === "computer_connection_status",
  );
  expect(tool?.annotations).toMatchObject({
    readOnlyHint: true,
    destructiveHint: false,
    idempotentHint: true,
  });
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(result.structuredContent).toMatchObject({
    status: "ok",
    context,
    data: {
      connection: "responding",
      newFileOrCommandTests: false,
      capabilities: { shell: "not_registered", tasks: "not_registered" },
    },
  });
  expect(observe).toHaveBeenCalledTimes(1);
  expect(f.request).not.toHaveBeenCalled();
});
it("takes no input and returns what Go authorizes", async () => {
  const observe = vi.fn(async () => ({ binding }));
  const f = await connect({ connectionStatus: { observe } });
  const tools = await f.client.listTools();
  const schema = tools.tools.find(
    (t) => t.name === "computer_connection_status",
  )!.inputSchema;
  expect(Object.keys(schema.properties ?? {})).toEqual([]);
  expect(schema.additionalProperties).toBe(false);
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(result.isError).not.toBe(true);
  expect(result.structuredContent).toMatchObject({
    data: { verification: { binding } },
  });
  expect(f.request).not.toHaveBeenCalled();
});
it("answers Go's fence refusal of an observation with its code", async () => {
  const observe = vi.fn(async () => {
    throw new BridgeError("refused", "COMPUTER_SUMMARY_PHASE_ACTIVE");
  });
  const f = await connect({ connectionStatus: { observe } });
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(result.isError).toBe(true);
  expect(result.structuredContent).toMatchObject({
    status: "refused",
    code: "COMPUTER_SUMMARY_PHASE_ACTIVE",
    retry: "never",
  });
  expect(observe).toHaveBeenCalledTimes(1);
});
it("rejects invented status inputs without an observation", async () => {
  const observe = vi.fn(async () => ({ binding }));
  const f = await connect({ connectionStatus: { observe } });
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: { challenge: "must-not-be-used", workspaceId: "foreign" },
  });
  expect(result.isError).toBe(true);
  expect(observe).not.toHaveBeenCalled();
});
it("keeps Go's release failure of an observation unknown", async () => {
  const observe = vi.fn(async () => {
    throw new BridgeError("unknown", "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED");
  });
  const f = await connect({ connectionStatus: { observe } });
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(result.structuredContent).toMatchObject({
    status: "unknown",
    code: "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED",
    retry: "never",
  });
  expect(result.structuredContent).not.toHaveProperty("data");
  expect(observe).toHaveBeenCalledTimes(1);
});
it("keeps an observation failure instead of inventing a healthy result", async () => {
  const observe = vi.fn(async () => {
    throw new BridgeError("unknown", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE");
  });
  const f = await connect({ connectionStatus: { observe } });
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(result.isError).toBe(true);
  expect(result.structuredContent).toMatchObject({
    status: "unknown",
    code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
    retry: "never",
  });
  expect(observe).toHaveBeenCalledTimes(1);
});

it.each(["before", "during", "stop"])(
  "withholds current status across %s cancellation/closure",
  async (mode) => {
    const controller = new AbortController();
    let stopping = false;
    const observe = vi.fn(async () => {
      if (mode === "during") controller.abort();
      if (mode === "stop") stopping = true;
      return { binding };
    });
    const f = await connect({
      connectionStatus: { observe },
      lifecycle: {
        isStopping: async () => stopping,
        enterHandler: () => () => {},
      },
    });
    if (mode === "before") controller.abort();
    const result = await f.statusTool!.executor({}, {
      mcpReq: { id: "outer", signal: controller.signal },
    } as unknown as ServerContext);
    expect(result.structuredContent).toMatchObject({
      status: mode === "before" ? "refused" : "unknown",
      retry: "never",
    });
    expect(result.structuredContent).not.toHaveProperty("data");
    expect(observe).toHaveBeenCalledTimes(mode === "before" ? 0 : 1);
  },
);
// A closing process answers a call it did not see the end of. A passive check
// read nothing.
it("answers a cut status check as unavailable", async () => {
  const never = () => new Promise<never>(() => {});
  const f = await connect({
    lifecycle: {
      enterHandler: () => () => {},
      isStopping: async () => false,
      onOverdue: (late: () => void) => {
        setImmediate(late);
        return () => {};
      },
      closing: true,
    },
    connectionStatus: { observe: never },
  });
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(result.structuredContent).toMatchObject({
    status: "unavailable",
    code: "COMPUTER_MCP_STOPPING",
  });
});
