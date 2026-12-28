import { Client } from "@modelcontextprotocol/client";
import {
  InMemoryTransport,
  McpServer,
  type RegisteredTool,
  type ServerContext,
} from "@modelcontextprotocol/server";
import { afterEach, expect, it, vi } from "vitest";
import { BridgeError } from "../../apps/desktop/bridge/client.ts";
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
it("does not advertise status merely because verification exists", async () => {
  const f = await connect({
    verification: {
      verify: vi.fn(async () => ({ binding })),
      verifyCatalogue: vi.fn(async () => ({ binding })),
    },
  });
  const tools = (await f.client.listTools()).tools;
  expect(tools.some((x) => x.name === "farol_connector_verify")).toBe(true);
  expect(tools.some((x) => x.name === "computer_connection_status")).toBe(
    false,
  );
});
it("registers a read-only status and observes without verification", async () => {
  const observe = vi.fn(async () => ({ binding }));
  const verify = vi.fn(async () => {
    throw new Error("must not verify");
  });
  const f = await connect({
    connectionStatus: { observe },
    verification: {
      verify,
      verifyCatalogue: vi.fn(async () => {
        throw new Error("unexpected catalogue verification");
      }),
    },
  });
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
      attachment: "not_checked",
      newFileOrCommandTests: false,
      capabilities: { shell: "not_registered", tasks: "not_registered" },
    },
  });
  expect(observe).toHaveBeenCalledTimes(1);
  expect(verify).not.toHaveBeenCalled();
  expect(f.request).not.toHaveBeenCalled();
});
it("keeps cached empty inputs passive while advertising an optional diagnostic UUID", async () => {
  const observe = vi.fn(async (_checkId?: string) => ({ binding }));
  const f = await connect({ connectionStatus: { observe } });
  const tools = await f.client.listTools();
  const schema = tools.tools.find(
    (t) => t.name === "computer_connection_status",
  )!.inputSchema;
  expect(Object.keys(schema.properties ?? {})).toEqual(["checkId"]);
  expect(schema.required ?? []).not.toContain("checkId");
  expect(schema.additionalProperties).toBe(false);
  const result = await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(result.isError).not.toBe(true);
  expect(observe.mock.calls).toEqual([[undefined]]);
  expect(result.structuredContent).toMatchObject({
    data: { verification: { binding } },
  });
  expect(
    (result.structuredContent as { data: { verification: object } }).data
      .verification,
  ).not.toHaveProperty("checkId");
  expect(f.request).not.toHaveBeenCalled();
});
it("forwards the supplied diagnostic ID exactly, never inventing one for passive reads", async () => {
  const checkId = "49a0cb44-5c67-4aae-9b56-41db024507d3";
  // Controlled observation port only; Go/socket original-attempt tests are separate.
  const observe = vi.fn(async (id?: string) => ({
    binding,
    ...(id === checkId ? { checkId: id } : {}),
  }));
  const f = await connect({ connectionStatus: { observe } });
  const checked = await f.client.callTool({
    name: "computer_connection_status",
    arguments: { checkId },
  });
  expect(checked.structuredContent).toMatchObject({
    data: { verification: { checkId } },
  });
  await f.client.callTool({
    name: "computer_connection_status",
    arguments: {},
  });
  expect(observe.mock.calls).toEqual([[checkId], [undefined]]);
  expect(f.request).not.toHaveBeenCalled();
});
it.each([
  { checkId: "new-read" },
  { checkId: "" },
  { checkId: null },
  { checkId: "49a0cb44-5c67-4aae-9b56-41db024507d3", unexpected: true },
])(
  "rejects malformed diagnostic input before observation: %j",
  async (arguments_) => {
    const observe = vi.fn(async () => ({ binding }));
    const f = await connect({ connectionStatus: { observe } });
    const result = await f.client.callTool({
      name: "computer_connection_status",
      arguments: arguments_,
    });
    expect(result.isError).toBe(true);
    expect(observe).not.toHaveBeenCalled();
    expect(f.request).not.toHaveBeenCalled();
  },
);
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
// A closing process answers a call it did not see the end of. A verification
// may have been recorded by then, so it is not known; a passive check read
// nothing.
const cut = {
  enterHandler: () => () => {},
  isStopping: async () => false,
  onOverdue: (late: () => void) => {
    setImmediate(late);
    return () => {};
  },
  closing: true,
};
const checkId = "00000000-0000-4000-8000-000000000001";
const challenge = "challenge";
it.each([
  ["farol_connector_verify", { challenge, workspaceId: "w" }, "unknown"],
  ["farol_connector_verify_catalogue", { challenge }, "unknown"],
  ["computer_connection_status", { checkId }, "unknown"],
  ["computer_connection_status", {}, "unavailable"],
])("answers a cut %s %j as %s", async (name, args, status) => {
  const never = () => new Promise<never>(() => {});
  const f = await connect({
    lifecycle: cut,
    verification: { verify: never, verifyCatalogue: never },
    connectionStatus: { observe: never },
  });
  const result = await f.client.callTool({ name, arguments: args });
  expect(result.structuredContent).toMatchObject({
    status,
    code: "COMPUTER_MCP_STOPPING",
  });
});
it("keeps a verification the closing connection lost unknown", async () => {
  const lost = async (): Promise<never> => {
    throw new BridgeError("unknown", "connector_unavailable");
  };
  const f = await connect({
    lifecycle: { ...cut, onOverdue: () => () => {} },
    verification: { verify: lost, verifyCatalogue: lost },
  });
  const result = await f.client.callTool({
    name: "farol_connector_verify_catalogue",
    arguments: { challenge },
  });
  expect(result.structuredContent).toMatchObject({ status: "unknown" });
});
