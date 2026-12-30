import { OperationsStore } from "../../apps/desktop/operations/store";
import { fakeOperationsLog } from "../support/operations-log";
import { ConnectorProcessBridge } from "../../apps/desktop/mcp/engine/process";
import { Client } from "@modelcontextprotocol/client";
import {
  InMemoryTransport,
  McpServer,
  type CallToolResult,
  type RegisteredTool,
  type ServerContext,
} from "@modelcontextprotocol/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import { OperationEntrySchema } from "../../apps/desktop/ipc/operations/row";
import { type OperationMetadata } from "../../apps/desktop/operations/recorder";
import { createTotalOperationsRecorder } from "../../apps/desktop/operations/recorder";
import { BridgeError } from "../../apps/desktop/bridge/errors.ts";
import { ComputerBridge } from "../../apps/desktop/mcp/engine/computer.ts";
import { createGoComputerMcpServer } from "../../apps/desktop/mcp/server.ts";
import type { GoComputerMcpLifecycle } from "../../apps/desktop/mcp/call/lifecycle.ts";
import type { GoComputerMcpOptions } from "../../apps/desktop/mcp/call/options.ts";
import {
  validate,
  type ComputerConnectorExecution,
  type Context,
  type Json,
  type Outcome,
} from "../../apps/desktop/bridge/wire.ts";

// SDK in-memory transport and fabricated wire replies only. No Go backend,
// authority, native filesystem, process, socket, app or provider qualification.
const binding: ComputerConnectorExecution = {
  ownerId: "owner",
  sessionId: "session",
  taskId: "task",
  taskEpoch: "9007199254740993",
  participantId: "participant",
  turnId: "turn",
  generation: "18446744073709551615",
};
const context: Context = { profileId: "profile", backendGeneration: "backend" };
const root = { path: "/approved", device: "1", inode: "2" };
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}
const connections: { client: Client; server: McpServer }[] = [];
afterEach(async () => {
  for (const { client, server } of connections.splice(0)) {
    await client.close();
    await server.close();
  }
  vi.restoreAllMocks();
});

function dataFor(method: string): Record<string, unknown> {
  switch (method) {
    case "computer.workspace.catalogue":
      return {
        workspaces: [
          { workspaceId: "workspace", root: root.path, approvedRoot: root },
        ],
        consistency: "per-operation",
        next: "use-exact-workspace-id",
      };
    case "computer.workspace.bootstrap":
      return {
        root: root.path,
        approvedRoot: root,
        scope: "subtree",
        complete: false,
        instructions: [
          {
            status: "read",
            relativePath: "AGENTS.md",
            text: "Rule",
            bytes: "4",
          },
          { status: "not_found", relativePath: "src/AGENTS.md" },
          {
            status: "unavailable",
            relativePath: "src/sub/AGENTS.md",
            code: "AUTHORITY_PATH_DENIED",
          },
        ],
        coverage: "root-to-directory",
        consistency: "per-operation",
        precedence: "root-to-directory",
      };
    case "computer.workspace.list":
      return { entries: ["AGENTS.md", "folder/"], truncated: true };
    case "computer.workspace.search":
      return {
        matches: [
          { path: "日本語.md", line: "1", text: "🌊\ttext", truncated: false },
        ],
        resultLimited: false,
        scanLimited: true,
      };
    default:
      return { text: "text", bytes: "4", sha256: "a".repeat(64) };
  }
}

function wireReply(method: string, params: Json, id: string) {
  const body = { ...(params as object) } as Record<string, unknown>;
  delete body.range;
  return {
    status: "ok" as const,
    requestId: id,
    context,
    data: { ...body, ...dataFor(method) } as Record<string, Json>,
  };
}

async function setup(
  options: {
    operations?: GoComputerMcpOptions["operations"];
    executionOrigin?: GoComputerMcpOptions["executionOrigin"];
    connectionStatus?: GoComputerMcpOptions["connectionStatus"];
    codexRead?: GoComputerMcpOptions["codexRead"];
    diagnosticLookup?: GoComputerMcpOptions["diagnosticLookup"];
    binding?: ComputerConnectorExecution;
    context?: Context;
    lifecycle?: GoComputerMcpLifecycle;
    mutations?: GoComputerMcpOptions["mutations"];
    removal?: GoComputerMcpOptions["removal"];
    commands?: GoComputerMcpOptions["commands"];
    processes?: GoComputerMcpOptions["processes"];
    workspaceLabel?: GoComputerMcpOptions["workspaceLabel"];
    refreshWorkspaceLabels?: GoComputerMcpOptions["refreshWorkspaceLabels"];
    onEffectUnknown?: () => void;
    respond?: (method: string, params: Json, id: string) => unknown;
  } = {},
) {
  const request = vi.fn(
    async (
      method: string,
      params: Json,
      call?: { id?: string; timeoutMs?: number },
    ) =>
      // Fixtures intentionally include malformed boundary replies; the real
      // ComputerBridge must validate them even though Client has a DTO type.
      (await (options.respond ?? wireReply)(
        method,
        params,
        call?.id ?? "missing",
      )) as Outcome,
  );
  const registration = vi.spyOn(McpServer.prototype, "registerTool");
  const server = createGoComputerMcpServer(
    new ComputerBridge({ request }),
    options.binding ?? binding,
    options.context ?? context,
    {
      ...(options.operations ? { operations: options.operations } : {}),
      ...(options.executionOrigin
        ? { executionOrigin: options.executionOrigin }
        : {}),
      ...(options.connectionStatus
        ? { connectionStatus: options.connectionStatus }
        : {}),
      ...(options.codexRead ? { codexRead: options.codexRead } : {}),
      ...(options.diagnosticLookup
        ? { diagnosticLookup: options.diagnosticLookup }
        : {}),
      ...(options.lifecycle ? { lifecycle: options.lifecycle } : {}),
      ...(options.mutations ? { mutations: options.mutations } : {}),
      ...(options.removal ? { removal: options.removal } : {}),
      ...(options.commands ? { commands: options.commands } : {}),
      ...(options.processes ? { processes: options.processes } : {}),
      ...(options.workspaceLabel
        ? { workspaceLabel: options.workspaceLabel }
        : {}),
      ...(options.refreshWorkspaceLabels
        ? { refreshWorkspaceLabels: options.refreshWorkspaceLabels }
        : {}),
      ...(options.onEffectUnknown
        ? { onEffectUnknown: options.onEffectUnknown }
        : {}),
    },
  );
  const tools = new Map<string, RegisteredTool>();
  registration.mock.calls.forEach(([name], index) => {
    const result = registration.mock.results[index];
    if (result?.type === "return")
      tools.set(name, result.value as RegisteredTool);
  });
  registration.mockRestore();
  const client = new Client({
    name: "go-computer-pure-test",
    version: "1.0.0",
  });
  connections.push({ client, server });
  const [clientTransport, serverTransport] =
    InMemoryTransport.createLinkedPair();
  await Promise.all([
    client.connect(clientTransport),
    server.connect(serverTransport),
  ]);
  return { request, client, tools };
}

function handlerContext(signal: AbortSignal): ServerContext {
  // Pure callback fixture: this codec consumes only the SDK's abort signal.
  return {
    mcpReq: { id: "caller-chosen-id", signal },
  } as unknown as ServerContext;
}

it("leaves the deadline of a Go socket call to the connector stream", async () => {
  // This tests the actual McpServer → ComputerBridge → Client.request option
  // propagation, not Go IO. The stream's budget is in mcp/engine/connector.test.ts.
  const { tools, request } = await setup();
  const ctx = handlerContext(new AbortController().signal);
  const catalogue = await tools
    .get("computer_workspace_catalogue")!
    .executor({}, ctx);
  const listed = await tools
    .get("computer_workspace_list")!
    .executor({ workspaceId: "workspace", relativePath: "." }, ctx);
  expect(catalogue.structuredContent).toMatchObject({ status: "ok" });
  expect(listed.structuredContent).toMatchObject({ status: "ok" });
  expect(request.mock.calls).toHaveLength(2);
  expect(request.mock.calls[0]?.[0]).toBe("computer.workspace.catalogue");
  expect(request.mock.calls[0]?.[2]).toEqual({ id: expect.any(String) });
  expect(request.mock.calls[1]?.[0]).toBe("computer.workspace.list");
  expect(request.mock.calls[1]?.[2]).toEqual({ id: expect.any(String) });
});

it("withholds a previously dispatched catalogue across a controlled stop without replay", async () => {
  const entered = deferred<void>();
  const releaseReply = deferred<void>();
  const handlerReleased = vi.fn();
  let stopping = false;
  const { tools, request } = await setup({
    lifecycle: {
      enterHandler: () => handlerReleased,
      isStopping: async () => stopping,
    },
    respond: (method, params, id) => {
      entered.resolve();
      return releaseReply.promise.then(() => wireReply(method, params, id));
    },
  });
  const pending = tools
    .get("computer_workspace_catalogue")!
    .executor({}, handlerContext(new AbortController().signal));
  await entered.promise;
  expect(request).toHaveBeenCalledTimes(1);
  stopping = true; // authority transition has withdrawn the old MCP owner
  releaseReply.resolve();
  const result = await pending;
  expect(result.structuredContent).toMatchObject({
    status: "unknown",
    code: "COMPUTER_MCP_STOPPING",
    retry: "never",
  });
  expect(result.structuredContent).not.toHaveProperty("data");
  expect(handlerReleased).toHaveBeenCalledTimes(1);
  expect(request).toHaveBeenCalledTimes(1);
});

it.each([
  ["COMPUTER_MCP_STOPPING", "refused"],
  ["AUTHORITY_EXPIRED", "unknown"],
])(
  "answers a search refused with %s across a Stop as %s",
  async (code, status) => {
    const entered = deferred<void>();
    const releaseReply = deferred<void>();
    let stopping = false;
    const { tools } = await setup({
      lifecycle: {
        enterHandler: () => () => {},
        isStopping: async () => stopping,
      },
      respond: (_method, _params, id) => {
        entered.resolve();
        return releaseReply.promise.then(() => ({
          status: "refused",
          requestId: id,
          context,
          code,
        }));
      },
    });
    const pending = tools
      .get("computer_workspace_search")!
      .executor(
        { workspaceId: "workspace", relativePath: ".", pattern: "needle" },
        handlerContext(new AbortController().signal),
      );
    await entered.promise;
    stopping = true;
    releaseReply.resolve();
    expect((await pending).structuredContent).toMatchObject({
      status,
      code: "COMPUTER_MCP_STOPPING",
      retry: "never",
    });
  },
);

it("offers a bounded diagnostic lookup without dispatching a file read", async () => {
  const diagnosticLookup = vi.fn(async (requestId: string) => ({
    status: "found" as const,
    requestId,
    diagnostic: {
      stage: "target" as const,
      reason: "link_not_supported" as const,
    },
  }));
  const { client, request } = await setup({ diagnosticLookup });
  const original = "07f13182-1414-4e08-b579-f468c6fa2e64";
  const result = await client.callTool({
    name: "computer_workspace_diagnostic_read",
    arguments: {
      requestId: original,
      workspaceId: "workspace",
      relativePath: "note.md",
    },
  });
  expect(result.structuredContent).toMatchObject({
    status: "ok",
    data: {
      lookup: "found",
      subjectRequestId: original,
      diagnostic: { stage: "target", reason: "link_not_supported" },
    },
  });
  expect(diagnosticLookup).toHaveBeenCalledOnce();
  expect(request).not.toHaveBeenCalled();
});

it("validates a read refusal's correlation and diagnostic binding", async () => {
  const body = {
    ...binding,
    callId: "diagnostic",
    workspaceId: "workspace",
    relativePath: "note.md",
  };
  const refusal = (params: Json, diagnosticBinding: string) => ({
    status: "refused" as const,
    requestId: "diagnostic",
    context,
    code: "WORKSPACE_PATH_REFUSED",
    data: {
      request: params,
      code: "WORKSPACE_PATH_REFUSED",
      source: "native-workspace",
      retry: "never",
      stage: "policy",
      reason: "policy_denied",
      diagnosticBinding,
    },
  });
  const request = vi.fn(async (_method: string, params: Json) =>
    refusal(params, "a".repeat(64)),
  );
  const bridge = new ComputerBridge({ request });
  const read = () => bridge.read(body, { requestId: "diagnostic", context });
  expect(await read()).toMatchObject({
    status: "refused",
    refusal: { diagnosticBinding: "a".repeat(64) },
  });
  request.mockImplementationOnce(async (_method, params) =>
    refusal(params, "X".repeat(64)),
  );
  expect(await read()).toMatchObject({ status: "unknown", retry: "never" });
  request.mockImplementationOnce(async (_method, params) =>
    refusal(
      { ...(params as Record<string, Json>), relativePath: "other.md" },
      "a".repeat(64),
    ),
  );
  expect(await read()).toMatchObject({ status: "unknown", retry: "never" });
});

describe("selected Go process MCP projection", () => {
  type Processes = NonNullable<GoComputerMcpOptions["processes"]>;
  const target = { operationId: "original-process", handle: "original-handle" };
  const startInput = {
    operationId: target.operationId,
    workspaceId: "workspace",
    relativeCwd: ".",
    command: "synthetic command",
    write: false,
  };
  const ports = () =>
    ({
      start: vi.fn(
        async (
          ...[_input, operationId, call]: Parameters<Processes["start"]>
        ) => ({
          status: "unknown" as const,
          operationId,
          requestId: call.requestId,
          context: call.context,
          code: "fixture_only",
          retry: "never" as const,
        }),
      ),
      read: vi.fn(async (...[input, call]: Parameters<Processes["read"]>) => ({
        status: "unknown" as const,
        operationId: input.operationId,
        requestId: call.requestId,
        context: call.context,
        code: "fixture_only",
        retry: "never" as const,
      })),
      cancel: vi.fn(
        async (
          ...[input, cancelOperationId, call]: Parameters<Processes["cancel"]>
        ) => ({
          status: "unknown" as const,
          operationId: input.operationId,
          cancelOperationId,
          requestId: call.requestId,
          context: call.context,
          code: "fixture_only",
          retry: "never" as const,
        }),
      ),
    }) satisfies Processes;

  it.each(["full", "workspace"] as const)(
    "lists and dispatches the sealed %s command contract",
    async (commands) => {
      const processes = ports();
      const { client } = await setup({ processes, commands });
      const name = "computer_shell_start";
      const tool = (await client.listTools()).tools.find(
        (item) => item.name === name,
      )!;
      const full = commands === "full";
      const args = {
        operationId: "original",
        command: "true",
        relativeCwd: ".",
        access: "full",
      };
      const ask = (input: Record<string, unknown>) =>
        client.callTool({ name, arguments: input });
      expect(tool.annotations?.openWorldHint).toBe(full);
      if (full) {
        for (const term of [
          "login shell",
          "login environment",
          "writes anywhere",
          "network",
          "12 hours",
        ])
          expect(tool.description).toContain(term);
        expect(tool.description).not.toContain("write=false");
        expect(tool.inputSchema.properties).not.toHaveProperty("write");
        expect(tool.inputSchema.properties?.access).toMatchObject({
          const: "full",
        });
        expect(tool.inputSchema.required).toContain("access");
        expect(tool.inputSchema.required).not.toContain("workspaceId");
      } else {
        expect(tool.description).toContain("write=false");
        expect(tool.inputSchema.required).toEqual(
          expect.arrayContaining(["workspaceId", "write"]),
        );
        expect(tool.inputSchema.properties).not.toHaveProperty("access");
      }
      const stale = full
        ? [
            { ...startInput, operationId: "original" },
            { ...args, write: false },
            { ...args, write: true },
            { operationId: "original", command: "true", relativeCwd: "." },
          ]
        : [args];
      for (const input of stale) {
        const result = await ask(input);
        expect(result.structuredContent).toMatchObject({
          status: "refused",
          code: "PROCESS_ACCESS_MISMATCH",
          retry: "never",
          message: expect.stringContaining("Refresh the tools"),
        });
      }
      for (const relativeCwd of full
        ? ["", "bad\0path", "é".repeat(2049), "\ud800"]
        : ["/tmp", "../outside"]) {
        expect(
          (await ask({ ...(full ? args : startInput), relativeCwd })).isError,
        ).toBe(true);
      }
      if (!full)
        expect(
          (
            await ask({
              operationId: "original",
              relativeCwd: ".",
              command: "true",
              write: false,
            })
          ).isError,
        ).toBe(true);
      expect(processes.start).not.toHaveBeenCalled();
      const valid = full
        ? [
            args,
            { ...args, relativeCwd: "/tmp", operationId: "absolute" },
            { ...args, relativeCwd: "../outside", operationId: "outside" },
            {
              ...args,
              workspaceId: "work",
              relativeCwd: "link/../dest",
              operationId: "folder",
            },
          ]
        : [{ ...startInput, operationId: "original" }];
      for (const [i, request] of valid.entries()) {
        await ask(request);
        const { operationId, ...input } = request;
        expect(processes.start.mock.calls[i]?.[0]).toStrictEqual(input);
        expect(processes.start.mock.calls[i]?.[1]).toBe(operationId);
      }
      expect(processes.start).toHaveBeenCalledTimes(valid.length);
    },
  );

  it("records distinct start and cancel identities without command data", async () => {
    const beginExecution = vi.fn((_metadata, _references) => vi.fn());
    const selected = await setup({
      processes: ports(),
      executionOrigin: {
        buildId: "build",
        runtimeId: "runtime",
        backendGeneration: "backend",
      },
      operations: { beginExecution, record: vi.fn() },
    });
    await selected.client.callTool({
      name: "computer_shell_start",
      arguments: startInput,
    });
    await selected.client.callTool({
      name: "computer_shell_read",
      arguments: target,
    });
    await selected.client.callTool({
      name: "computer_shell_cancel",
      arguments: { ...target, cancelOperationId: "cancel-effect" },
    });
    expect(beginExecution).toHaveBeenCalledTimes(3);
    expect(beginExecution.mock.calls[0]?.[1]).toMatchObject({
      operationRef: {
        operationId: "original-process",
        binding: "requested",
        buildId: "build",
        runtimeId: "runtime",
        backendGeneration: "backend",
      },
      subjectRef: null,
    });
    expect(beginExecution.mock.calls[1]?.[1]).toMatchObject({
      operationRef: null,
      subjectRef: { operationId: "original-process" },
    });
    expect(beginExecution.mock.calls[2]?.[1]).toMatchObject({
      operationRef: { operationId: "cancel-effect" },
      subjectRef: { operationId: "original-process" },
    });
    expect(JSON.stringify(beginExecution.mock.calls)).not.toContain(
      "synthetic command",
    );
  });

  it("exposes the complete slice only for the selected Go port", async () => {
    const unavailable = await setup();
    expect(
      (await unavailable.client.listTools()).tools.some((tool) =>
        tool.name.startsWith("computer_shell_"),
      ),
    ).toBe(false);
    const processes = ports();
    const selected = await setup({ processes });
    const shell = (await selected.client.listTools()).tools.filter((tool) =>
      tool.name.startsWith("computer_shell_"),
    );
    expect(shell.map((tool) => tool.name).sort()).toEqual([
      "computer_shell_cancel",
      "computer_shell_read",
      "computer_shell_start",
    ]);
    expect(
      shell.find((tool) => tool.name === "computer_shell_read")?.annotations,
    ).toMatchObject({ readOnlyHint: true, idempotentHint: true });
    for (const name of ["computer_shell_start", "computer_shell_cancel"])
      expect(
        shell.find((tool) => tool.name === name)?.annotations,
      ).toMatchObject({ readOnlyHint: false, idempotentHint: false });
    await selected.client.callTool({
      name: "computer_shell_start",
      arguments: startInput,
    });
    expect(processes.start).toHaveBeenCalledExactlyOnceWith(
      {
        workspaceId: "workspace",
        relativeCwd: ".",
        command: "synthetic command",
        write: false,
      },
      target.operationId,
      expect.objectContaining({ context }),
    );
    const read = await selected.client.callTool({
      name: "computer_shell_read",
      arguments: target,
    });
    expect(read.structuredContent).toMatchObject({
      status: "unknown",
      operationId: target.operationId,
      retry: "never",
    });
    expect(processes.read).toHaveBeenCalledExactlyOnceWith(
      { ...target, stdoutOffset: "0", stderrOffset: "0" },
      expect.objectContaining({ context }),
    );
    const cancel = await selected.client.callTool({
      name: "computer_shell_cancel",
      arguments: { ...target, cancelOperationId: "cancel-effect" },
    });
    expect(cancel.structuredContent).toMatchObject({
      status: "unknown",
      operationId: target.operationId,
      cancelOperationId: "cancel-effect",
      retry: "never",
    });
    expect(processes.cancel).toHaveBeenCalledExactlyOnceWith(
      target,
      "cancel-effect",
      expect.objectContaining({ context }),
    );
    expect(selected.request).not.toHaveBeenCalled();
  });

  it.each([
    ["computer_shell_start", { ...startInput, command: "\0" }],
    ["computer_shell_start", { ...startInput, command: "🌊".repeat(16385) }],
    ["computer_shell_start", { ...startInput, relativeCwd: "../outside" }],
    ["computer_shell_start", { ...startInput, environment: ["PATH=/other"] }],
    ["computer_shell_read", { ...target, stdoutOffset: 4194305 }],
    [
      "computer_shell_cancel",
      { ...target, cancelOperationId: target.operationId },
    ],
  ])("refuses malformed %s before any Go call", async (name, input) => {
    const processes = ports();
    const { client } = await setup({ processes });
    const result = await client.callTool({ name, arguments: input });
    expect(result.isError).toBe(true);
    expect(processes.start).not.toHaveBeenCalled();
    expect(processes.read).not.toHaveBeenCalled();
    expect(processes.cancel).not.toHaveBeenCalled();
  });

  it("records the same request ID and safe reason returned by a refused read", async () => {
    const record = vi.fn();
    const recorder = createTotalOperationsRecorder({ record });
    const { client } = await setup({
      operations: recorder,
      respond: (_method, params, id) => ({
        status: "refused",
        requestId: id,
        context,
        code: "WORKSPACE_PATH_REFUSED",
        data: {
          request: params,
          code: "WORKSPACE_PATH_REFUSED",
          source: "native-workspace",
          retry: "never",
          stage: "policy",
          reason: "policy_denied",
          diagnosticBinding: "a".repeat(64),
        },
      }),
    });
    const reply = await client.callTool({
      name: "computer_workspace_read",
      arguments: { workspaceId: "workspace", relativePath: "note.md" },
    });
    expect(record).toHaveBeenCalledTimes(1);
    expect(record.mock.calls[0]![0]).toMatchObject({
      requestId: (reply.structuredContent as { requestId: string }).requestId,
      readDiagnostic: { stage: "policy", reason: "policy_denied" },
    });
    expect(record.mock.calls[0]!.slice(1, 3)).toEqual([
      {
        answered: {
          value: { status: "refused", code: "WORKSPACE_PATH_REFUSED" },
        },
      },
      null,
    ]);
  });

  it("keeps stopping and lost-fence outcomes distinct without a second process call", async () => {
    const processes = ports();
    const stopping = await setup({
      processes,
      lifecycle: { isStopping: async () => true, enterHandler: () => () => {} },
    });
    expect(
      (
        await stopping.client.callTool({
          name: "computer_shell_start",
          arguments: startInput,
        })
      ).structuredContent,
    ).toMatchObject({ status: "refused", operationId: target.operationId });
    expect(processes.start).not.toHaveBeenCalled();
    // Go admits the effect and gives the admission up; what it says of a
    // release that failed is what the tool answers.
    processes.start.mockResolvedValue({
      status: "unknown",
      operationId: target.operationId,
      code: "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED",
      retry: "never",
    } as never);
    const lost = await setup({ processes });
    expect(
      (
        await lost.client.callTool({
          name: "computer_shell_start",
          arguments: startInput,
        })
      ).structuredContent,
    ).toMatchObject({
      status: "unknown",
      operationId: target.operationId,
      code: "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED",
    });
    expect(processes.start).toHaveBeenCalledTimes(1);
  });
});

describe("Go Computer Search MCP (pure/in-memory only)", () => {
  const name = "computer_workspace_search";
  const input = {
    workspaceId: "workspace",
    relativePath: ".",
    pattern: "日本語|🌊",
  };

  it("publishes the legacy input shape with conservative RE2 and partial-result limits", async () => {
    const { client, request, tools } = await setup();
    const advertised = (await client.listTools()).tools.find(
      (tool) => tool.name === name,
    )!;
    expect(Object.keys(advertised.inputSchema.properties ?? {})).toEqual([
      "workspaceId",
      "relativePath",
      "pattern",
    ]);
    expect(advertised.inputSchema.required).toEqual([
      "workspaceId",
      "relativePath",
      "pattern",
    ]);
    expect(advertised.inputSchema.additionalProperties).toBe(false);
    for (const limitation of [
      "conservative RE2",
      "Python",
      "4096 UTF-8 bytes",
      "resultLimited",
      "scanLimited",
      "truncated",
      "no fallback",
    ])
      expect(advertised.description).toContain(limitation);
    const result = await client.callTool({ name, arguments: input });
    expect(result.structuredContent).toMatchObject({
      status: "ok",
      data: { pattern: input.pattern, ...dataFor("computer.workspace.search") },
    });
    const ctx = handlerContext(new AbortController().signal);
    await Promise.all([
      tools.get(name)!.executor(input, ctx),
      tools.get(name)!.executor(input, ctx),
    ]);
    expect(request).toHaveBeenCalledTimes(3);
    const ids = request.mock.calls.map(([method, params, call]) => {
      expect(method).toBe("computer.workspace.search");
      expect(params).toEqual({ ...binding, ...input, callId: call?.id });
      return call?.id;
    });
    expect(new Set(ids).size).toBe(3);
    expect(ids).not.toContain("caller-chosen-id");
  });

  it.each([
    [false, false],
    [true, false],
    [false, true],
    [true, true],
  ])(
    "preserves empty SDK results and independent limits %s/%s",
    async (resultLimited, scanLimited) => {
      const { client, request } = await setup({
        respond: (method, params, id) => {
          const raw = wireReply(method, params, id);
          raw.data = { ...raw.data, matches: [], resultLimited, scanLimited };
          return raw;
        },
      });
      const result = await client.callTool({ name, arguments: input });
      expect(result.structuredContent).toMatchObject({
        status: "ok",
        data: { matches: [], resultLimited, scanLimited },
      });
      expect(request).toHaveBeenCalledTimes(1);
    },
  );

  it.each([
    { pattern: "" },
    { pattern: "🌊".repeat(1025) },
    { pattern: "\ud800" },
    { pattern: "bad\npattern" },
    { pattern: "bad\tpattern" },
    { relativePath: "../file" },
    { relativePath: "src\\file" },
    { callId: "injected" },
    { ownerId: "injected" },
    { context },
    { authority: "allow" },
  ])(
    "rejects invalid public Search input without dispatch %#",
    async (extra) => {
      const { client, request } = await setup();
      expect(
        (await client.callTool({ name, arguments: { ...input, ...extra } }))
          .isError,
      ).toBe(true);
      expect(request).not.toHaveBeenCalled();
    },
  );
  it("dispatches unsupported regex syntax once to the Go owner without choosing another engine", async () => {
    const { client, request } = await setup({
      respond: (_method, _params, id) => ({
        status: "refused",
        requestId: id,
        context,
        code: "WORKSPACE_INVALID_REQUEST",
      }),
    });
    const result = await client.callTool({
      name,
      arguments: { ...input, pattern: "\\w+" },
    });
    expect(result.structuredContent).toMatchObject({
      status: "refused",
      code: "WORKSPACE_INVALID_REQUEST",
      retry: "never",
    });
    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.calls[0]?.[0]).toBe("computer.workspace.search");
  });
  it.each([
    { pattern: "crossed" },
    { ownerId: "crossed" },
    {
      matches: [
        { path: "../private", line: "1", text: "private", truncated: false },
      ],
    },
    {
      matches: [{ path: "file", line: "0", text: "private", truncated: false }],
    },
    {
      matches: [
        { path: "file", line: "1", text: "a".repeat(501), truncated: false },
      ],
    },
  ])(
    "withholds crossed or malformed Search replies at the SDK boundary %#",
    async (extra) => {
      const { client, request } = await setup({
        respond: (method, params, id) => {
          const raw = wireReply(method, params, id);
          raw.data = { ...raw.data, ...extra };
          return raw;
        },
      });
      const result = await client.callTool({ name, arguments: input });
      expect(result.structuredContent).toMatchObject({
        status: "unknown",
        retry: "never",
      });
      expect(result.structuredContent).not.toHaveProperty("data");
      expect(request).toHaveBeenCalledTimes(1);
    },
  );
  it.each([
    new BridgeError("unavailable", "go_owner_unavailable"),
    new BridgeError("unknown", "go_outcome_unknown"),
  ])(
    "preserves selected-backend failure with one call and no fallback %#",
    async (error) => {
      const { client, request } = await setup({
        respond: () => {
          throw error;
        },
      });
      const result = await client.callTool({ name, arguments: input });
      expect(result.structuredContent).toMatchObject({
        status: error.state,
        code: error.code,
        retry: "never",
      });
      expect(request).toHaveBeenCalledTimes(1);
    },
  );
  it.each([
    "COMPUTER_SUMMARY_PHASE_ACTIVE",
    "COMPUTER_EXECUTION_FENCE_UNREADABLE",
    "COMPUTER_MCP_STOPPING",
  ])("answers Go's refusal of Search with its code: %s", async (code) => {
    const { client, request } = await setup({
      respond: (_method, _params, id) => ({
        status: "refused",
        code,
        requestId: id,
        context,
      }),
    });
    expect(
      (await client.callTool({ name, arguments: input })).structuredContent,
    ).toMatchObject({ status: "refused", code, retry: "never" });
    expect(request).toHaveBeenCalledTimes(1);
  });
  it.each(["before", "during"])(
    "keeps Search abort suppression: %s",
    async (mode) => {
      const entered = deferred<void>();
      const gate = deferred<void>();
      const { tools, request } = await setup({
        respond: async (method, params, id) => {
          if (mode === "during") {
            entered.resolve();
            await gate.promise;
          }
          return wireReply(method, params, id);
        },
      });
      const controller = new AbortController();
      if (mode === "before") controller.abort();
      const pending = tools
        .get(name)!
        .executor(input, handlerContext(controller.signal));
      if (mode === "during") {
        await entered.promise;
        controller.abort();
        gate.resolve();
      }
      const result = await pending;
      expect(result.structuredContent).toMatchObject({
        status: mode === "before" ? "refused" : "unknown",
        retry: "never",
      });
      expect(result.structuredContent).not.toHaveProperty("data");
      expect(request).toHaveBeenCalledTimes(mode === "before" ? 0 : 1);
    },
  );
});

describe("Go Computer MCP codec (pure/in-memory only)", () => {
  it.each([
    ["computer_workspace_catalogue", {}],
    [
      "computer_workspace_bootstrap",
      { workspaceId: "workspace", relativeDirectory: "." },
    ],
    [
      "computer_workspace_list",
      { workspaceId: "workspace", relativePath: "." },
    ],
    [
      "computer_workspace_read",
      { workspaceId: "workspace", relativePath: "file" },
    ],
    [
      "computer_workspace_search",
      { workspaceId: "workspace", relativePath: ".", pattern: "🌊" },
    ],
  ])(
    "runs a Go operation inside the handler drain for %s",
    async (name, input) => {
      const order: string[] = [];
      const { client } = await setup({
        lifecycle: {
          enterHandler: () => {
            order.push("enter");
            return () => {
              order.push("leave");
            };
          },
          isStopping: async () => {
            order.push("stopping");
            return false;
          },
        },
        respond: (method, params, id) => {
          order.push("Go operation");
          return wireReply(method, params, id);
        },
      });
      const result = await client.callTool({ name, arguments: input });
      expect(result.isError).toBeUndefined();
      expect(order).toEqual([
        "enter",
        "stopping",
        "Go operation",
        "stopping",
        "leave",
      ]);
    },
  );

  it.each(["abort", "stop"])(
    "sends nothing after %s during the stopping check",
    async (mode) => {
      const gate = deferred<void>();
      const entered = deferred<void>();
      const release = vi.fn();
      const { tools, request } = await setup({
        lifecycle: {
          enterHandler: () => release,
          isStopping: async () => {
            entered.resolve();
            await gate.promise;
            return mode === "stop";
          },
        },
      });
      const controller = new AbortController();
      const pending = tools
        .get("computer_workspace_catalogue")!
        .executor({}, handlerContext(controller.signal));
      await entered.promise;
      if (mode === "abort") controller.abort();
      gate.resolve();
      expect(await pending).toMatchObject({
        isError: true,
        structuredContent: { status: "refused", retry: "never" },
      });
      expect(request).not.toHaveBeenCalled();
      expect(release).toHaveBeenCalledTimes(1);
    },
  );

  it("uses unique wire IDs even when concurrent SDK handlers have the same caller ID", async () => {
    const { tools, request } = await setup();
    const ctx = handlerContext(new AbortController().signal);
    const tool = tools.get("computer_workspace_catalogue")!;
    await Promise.all([tool.executor({}, ctx), tool.executor({}, ctx)]);
    expect(request).toHaveBeenCalledTimes(2);
    const ids = request.mock.calls.map(([, , call]) => call?.id);
    expect(new Set(ids).size).toBe(2);
    expect(ids).not.toContain("caller-chosen-id");
  });
  it("advertises exactly five public tools, preserves strict schemas and dispatches each Go operation once", async () => {
    const { client, request } = await setup();
    const { tools } = await client.listTools();
    expect(tools.map((tool) => tool.name)).toEqual([
      "computer_workspace_catalogue",
      "computer_workspace_bootstrap",
      "computer_workspace_list",
      "computer_workspace_read",
      "computer_workspace_search",
    ]);
    for (const tool of tools) {
      expect(tool.inputSchema.additionalProperties).toBe(false);
      expect(tool.annotations).toEqual({
        readOnlyHint: true,
        destructiveHint: false,
        idempotentHint: true,
        openWorldHint: false,
      });
      expect(tool.description?.length).toBeGreaterThan(50);
    }
    const inputs = [
      {},
      { workspaceId: "workspace", relativeDirectory: "src/sub" },
      { workspaceId: "workspace", relativePath: "." },
      { workspaceId: "workspace", relativePath: "file.md" },
      { workspaceId: "workspace", relativePath: ".", pattern: "🌊" },
    ];
    for (const [index, tool] of tools.entries()) {
      const result = await client.callTool({
        name: tool.name,
        arguments: inputs[index],
      });
      expect(result.isError).toBeUndefined();
      expect(result.structuredContent).toMatchObject({ status: "ok", context });
      expect(request).toHaveBeenCalledTimes(index + 1);
      expect(JSON.parse((result.content[0] as { text: string }).text)).toEqual(
        result.structuredContent,
      );
    }
    const ids = request.mock.calls.map(([method, params, call]) => {
      expect(method).toMatch(
        /^computer\.workspace\.(catalogue|bootstrap|list|read|search)$/u,
      );
      expect(params).toMatchObject(binding);
      expect(params).toHaveProperty("callId", call?.id);
      expect(validate("id", call?.id)).toBe(true);
      expect(call?.id).not.toBe("caller-chosen-id");
      return call?.id;
    });
    expect(new Set(ids).size).toBe(5);
  });

  it("retains bootstrap completeness, catalogue provenance, list truncation and read page metadata", async () => {
    const { client } = await setup({
      respond: (method, params, id) => {
        const reply = wireReply(method, params, id);
        if (method === "computer.workspace.read")
          reply.data = {
            ...reply.data,
            text: "text",
            bytes: "4",
            sha256: "",
            page: {
              offset: "9007199254740991",
              size: "18446744073709551615",
              nextOffset: "9007199254740995",
            },
          };
        return reply;
      },
    });
    const catalogue = await client.callTool({
      name: "computer_workspace_catalogue",
      arguments: {},
    });
    expect(catalogue.structuredContent).toMatchObject({
      data: dataFor("computer.workspace.catalogue"),
    });
    const bootstrap = await client.callTool({
      name: "computer_workspace_bootstrap",
      arguments: { workspaceId: "workspace", relativeDirectory: "src/sub" },
    });
    expect(bootstrap.structuredContent).toMatchObject({
      data: dataFor("computer.workspace.bootstrap"),
    });
    expect(bootstrap.isError).toBeUndefined();
    const list = await client.callTool({
      name: "computer_workspace_list",
      arguments: { workspaceId: "workspace", relativePath: "." },
    });
    expect(list.structuredContent).toMatchObject({
      data: { truncated: true, entries: ["AGENTS.md", "folder/"] },
    });
    const read = await client.callTool({
      name: "computer_workspace_read",
      arguments: {
        workspaceId: "workspace",
        relativePath: "file",
        offset: Number.MAX_SAFE_INTEGER,
        length: 4,
      },
    });
    expect(read.structuredContent).toMatchObject({
      data: {
        sha256: "",
        bytes: "4",
        page: {
          offset: "9007199254740991",
          size: "18446744073709551615",
          nextOffset: "9007199254740995",
        },
      },
    });
  });

  it.each([
    [{}, undefined],
    [{ offset: 0 }, { offset: "0", length: 65536 }],
    [{ length: 4 }, { offset: "0", length: 4 }],
    [
      { offset: Number.MAX_SAFE_INTEGER, length: 262144 },
      { offset: "9007199254740991", length: 262144 },
    ],
  ])(
    "maps window defaults and exact current wire types %#",
    async (window, range) => {
      const { client, request } = await setup();
      await client.callTool({
        name: "computer_workspace_read",
        arguments: {
          workspaceId: "workspace",
          relativePath: "file",
          ...window,
        },
      });
      const params = request.mock.calls[0]?.[1] as Record<string, unknown>;
      expect(params.range).toEqual(range);
      if (range === undefined)
        expect(Object.hasOwn(params, "range")).toBe(false);
    },
  );

  it("snapshots trusted identity and context before later caller mutation", async () => {
    const mutableBinding = { ...binding };
    const mutableContext = { ...context };
    const { client, request } = await setup({
      binding: mutableBinding,
      context: mutableContext,
    });
    mutableBinding.ownerId = "other";
    mutableBinding.generation = "0";
    mutableContext.profileId = "other";
    const result = await client.callTool({
      name: "computer_workspace_catalogue",
      arguments: {},
    });
    expect(request.mock.calls[0]?.[1]).toMatchObject(binding);
    expect(result.structuredContent).toMatchObject({ status: "ok", context });
  });

  it.each([
    { ...binding, generation: 1 },
    { ...binding, taskEpoch: "18446744073709551616" },
    { ...binding, ownerId: "bad owner" },
    { ...binding, authority: "allow" },
    { ...binding, participantId: undefined },
  ])(
    "rejects malformed trusted execution before registration %#",
    (invalid) => {
      const request = vi.fn();
      expect(() =>
        createGoComputerMcpServer(
          new ComputerBridge({ request }),
          invalid as unknown as ComputerConnectorExecution,
          context,
          {},
        ),
      ).toThrow("invalid_computer_mcp_binding");
      expect(request).not.toHaveBeenCalled();
    },
  );

  it("rejects trusted context extras and accessors without invoking them", () => {
    const request = vi.fn();
    const getter = vi.fn(() => "owner");
    const invalid = { ...binding };
    Object.defineProperty(invalid, "ownerId", {
      enumerable: true,
      get: getter,
    });
    expect(() =>
      createGoComputerMcpServer(
        new ComputerBridge({ request }),
        invalid,
        context,
        {},
      ),
    ).toThrow("invalid_computer_mcp_binding");
    expect(getter).not.toHaveBeenCalled();
    expect(() =>
      createGoComputerMcpServer(
        new ComputerBridge({ request }),
        binding,
        { ...context, authority: "allow" } as Context,
        {},
      ),
    ).toThrow("invalid_computer_mcp_binding");
    expect(() =>
      createGoComputerMcpServer(
        new ComputerBridge({ request }),
        binding,
        { ...context, profileId: "" },
        {},
      ),
    ).toThrow("invalid_computer_mcp_binding");
    expect(request).not.toHaveBeenCalled();
  });

  it.each([
    { ownerId: "other" },
    { context },
    { authority: "allow" },
    { callId: "caller" },
    { offset: -1 },
    { offset: 0.5 },
    { offset: Number.MAX_SAFE_INTEGER + 1 },
    { offset: "0" },
    { length: 3 },
    { length: 262145 },
    { length: "4" },
    { relativePath: "." },
    { relativePath: "../file" },
    { relativePath: "/file" },
    { relativePath: "dir//file" },
    { relativePath: "dir\\file" },
    { relativePath: "bad\nfile" },
  ])(
    "rejects public authority injection and invalid read input without dispatch %#",
    async (extra) => {
      const { client, request } = await setup();
      const result = await client.callTool({
        name: "computer_workspace_read",
        arguments: { workspaceId: "workspace", relativePath: "file", ...extra },
      });
      expect(result.isError).toBe(true);
      expect(request).not.toHaveBeenCalled();
    },
  );

  it.each(["refused", "unknown", "unavailable", "unsupported"] as const)(
    "preserves %s and never retries",
    async (status) => {
      const { client, request } = await setup({
        respond: (_method, _params, id) => ({
          status,
          requestId: id,
          context,
          code: "EXACT_CODE",
        }),
      });
      const result = await client.callTool({
        name: "computer_workspace_catalogue",
        arguments: {},
      });
      expect(result.isError).toBe(true);
      expect(result.structuredContent).toMatchObject({
        status,
        code: "EXACT_CODE",
        retry: "never",
      });
      expect(request).toHaveBeenCalledTimes(1);
    },
  );

  it("preserves classified refusal source and withholds crossed response data", async () => {
    const { client, request } = await setup({
      respond: (_method, params, id) => ({
        status: "refused",
        requestId: id,
        context,
        code: "AUTHORITY_PATH_DENIED",
        data: {
          request: params,
          code: "AUTHORITY_PATH_DENIED",
          source: "task-grant",
          retry: "never",
        },
      }),
    });
    const result = await client.callTool({
      name: "computer_workspace_list",
      arguments: { workspaceId: "workspace", relativePath: "." },
    });
    expect(result.structuredContent).toMatchObject({
      status: "refused",
      refusal: { source: "task-grant", code: "AUTHORITY_PATH_DENIED" },
    });
    request.mockImplementation(async (method, params, call) => ({
      ...wireReply(method, params, call?.id ?? "missing"),
      context: { ...context, profileId: "crossed" },
    }));
    const crossed = await client.callTool({
      name: "computer_workspace_catalogue",
      arguments: {},
    });
    expect(crossed.structuredContent).toMatchObject({
      status: "unknown",
      code: "crossed_computer_response",
      retry: "never",
    });
    expect(crossed.structuredContent).not.toHaveProperty("data");
    expect(request).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["policy", "policy_denied", "refused"],
    ["target", "os_permission_denied", "refused"],
    ["policy", "unsafe_root", "unknown"],
  ])(
    "projects a bounded read diagnostic %s/%s",
    async (stage, reason, status) => {
      const { client, request } = await setup({
        respond: (_method, params, id) => ({
          status: "refused",
          requestId: id,
          context,
          code: "WORKSPACE_PATH_REFUSED",
          data: {
            request: params,
            code: "WORKSPACE_PATH_REFUSED",
            source: "native-workspace",
            retry: "never",
            stage,
            reason,
            diagnosticBinding: "a".repeat(64),
          },
        }),
      });
      const result = await client.callTool({
        name: "computer_workspace_read",
        arguments: { workspaceId: "workspace", relativePath: "note.md" },
      });
      expect(result.structuredContent).toMatchObject({
        status,
        retry: "never",
        ...(status === "refused" ? { refusal: { stage, reason } } : {}),
      });
      expect(request).toHaveBeenCalledTimes(1);
    },
  );

  it.each([true, "reject", "no-handler"])(
    "fails closed on lifecycle admission %#",
    async (mode) => {
      const release = vi.fn();
      const { client, request } = await setup({
        lifecycle: {
          enterHandler: () => (mode === "no-handler" ? null : release),
          isStopping: async () => {
            if (mode === "reject") throw Error("private detail");
            return true;
          },
        },
      });
      const result = await client.callTool({
        name: "computer_workspace_catalogue",
        arguments: {},
      });
      expect(result.structuredContent).toMatchObject({
        status: "refused",
        code: "COMPUTER_MCP_STOPPING",
        message: expect.stringMatching(/^Farol is stopping /u),
      });
      expect(request).not.toHaveBeenCalled();
      expect(release).toHaveBeenCalledTimes(mode === "no-handler" ? 0 : 1);
    },
  );

  it("does not dispatch an already aborted handler", async () => {
    const { tools, request } = await setup();
    const controller = new AbortController();
    controller.abort();
    const result = await tools
      .get("computer_workspace_catalogue")!
      .executor({}, handlerContext(controller.signal));
    expect(result).toMatchObject({
      isError: true,
      structuredContent: {
        status: "refused",
        code: "computer_mcp_aborted_before_dispatch",
      },
    });
    expect(request).not.toHaveBeenCalled();
  });

  it("checks abort again after asynchronous lifecycle admission", async () => {
    const gate = deferred<boolean>();
    const entered = deferred<void>();
    const release = vi.fn();
    const { tools, request } = await setup({
      lifecycle: {
        enterHandler: () => release,
        isStopping: () => {
          entered.resolve();
          return gate.promise;
        },
      },
    });
    const controller = new AbortController();
    const pending = tools
      .get("computer_workspace_catalogue")!
      .executor({}, handlerContext(controller.signal));
    await entered.promise;
    controller.abort();
    gate.resolve(false);
    expect(await pending).toMatchObject({
      structuredContent: {
        status: "refused",
        code: "computer_mcp_aborted_before_dispatch",
      },
    });
    expect(request).not.toHaveBeenCalled();
    expect(release).toHaveBeenCalledTimes(1);
  });

  it.each(["abort", "stop", "release-fails"])(
    "suppresses data after dispatch on %s, without a second call",
    async (mode) => {
      const gate = deferred<void>();
      const entered = deferred<void>();
      let stopping = false;
      const release = vi.fn(() => {
        if (mode === "release-fails") throw Error("private detail");
      });
      const { tools, request } = await setup({
        lifecycle: {
          enterHandler: () => release,
          isStopping: async () => stopping,
        },
      });
      request.mockImplementation(async (method, params, call) => {
        entered.resolve();
        await gate.promise;
        return wireReply(method, params, call?.id ?? "missing");
      });
      const controller = new AbortController();
      const pending = tools
        .get("computer_workspace_read")!
        .executor(
          { workspaceId: "workspace", relativePath: "file" },
          handlerContext(controller.signal),
        );
      await entered.promise;
      if (mode === "abort") controller.abort();
      if (mode === "stop") stopping = true;
      gate.resolve();
      const result = await pending;
      expect(result).toMatchObject({
        isError: true,
        structuredContent: { status: "unknown", retry: "never" },
      });
      expect(result.structuredContent).not.toHaveProperty("data");
      expect(JSON.stringify(result)).not.toContain("private detail");
      expect(request).toHaveBeenCalledTimes(1);
      expect(release).toHaveBeenCalledTimes(1);
    },
  );

  it("does not expose transport exception text or invent retry authority", async () => {
    const { client, request } = await setup({
      respond: () => {
        throw Error("private detail");
      },
    });
    const result = await client.callTool({
      name: "computer_workspace_catalogue",
      arguments: {},
    });
    expect(result.structuredContent).toMatchObject({
      status: "unknown",
      code: "computer_transport_failed",
      retry: "never",
    });
    expect(JSON.stringify(result)).not.toContain("private detail");
    request.mockRejectedValueOnce(
      new BridgeError("unsupported", "EXACT_UNSUPPORTED"),
    );
    expect(
      (
        await client.callTool({
          name: "computer_workspace_catalogue",
          arguments: {},
        })
      ).structuredContent,
    ).toMatchObject({
      status: "unsupported",
      code: "EXACT_UNSUPPORTED",
      retry: "never",
    });
    expect(request).toHaveBeenCalledTimes(2);
  });
});

describe("Go Computer mutation MCP (pure/in-memory only)", () => {
  const target = {
    workspaceId: "workspace",
    relativePath: "note.md",
    operationId: "caller-operation",
  };
  const writeInput = { ...target, content: "text", expectedSha256: null };
  const editInput = {
    ...target,
    expectedSha256: "a".repeat(64),
    edits: [{ oldText: "old", newText: "new" }],
  };
  const mutations = () =>
    ({
      write: vi.fn(async (_input, operationId, call) => ({
        status: "unknown" as const,
        operationId,
        requestId: call.requestId,
        context: call.context,
        code: "response_timeout",
        retry: "never" as const,
      })),
      edit: vi.fn(async (_input, operationId, call) => ({
        status: "unknown" as const,
        operationId,
        requestId: call.requestId,
        context: call.context,
        code: "response_timeout",
        retry: "never" as const,
      })),
      read: vi.fn(async (input, call) => ({
        status: "refused" as const,
        operationId: input.operationId,
        requestId: call.requestId,
        context: call.context,
        code: "COMPUTER_MUTATION_NOT_FOUND",
        retry: "never" as const,
      })),
    }) satisfies NonNullable<GoComputerMcpOptions["mutations"]>;

  it("submits one exact removal and retains UNKNOWN for original-ID observation", async () => {
    const selected = mutations();
    const remove = vi.fn(
      async (
        ...[_input, operationId, call]: Parameters<
          NonNullable<GoComputerMcpOptions["removal"]>["remove"]
        >
      ) => ({
        status: "unknown" as const,
        operationId,
        requestId: call.requestId,
        context: call.context,
        code: "response_timeout",
        retry: "never" as const,
      }),
    );
    const onEffectUnknown = vi.fn();
    const { client } = await setup({
      mutations: selected,
      removal: { remove },
      onEffectUnknown,
    });
    const result = await client.callTool({
      name: "computer_workspace_remove",
      arguments: { ...target, expectedSha256: "a".repeat(64) },
    });
    expect(result.structuredContent).toMatchObject({
      status: "unknown",
      operationId: target.operationId,
      retry: "never",
    });
    expect(remove).toHaveBeenCalledExactlyOnceWith(
      {
        workspaceId: "workspace",
        relativePath: "note.md",
        expectedSHA256: "a".repeat(64),
      },
      target.operationId,
      expect.objectContaining({ context }),
    );
    expect(onEffectUnknown).toHaveBeenCalledOnce();
    await client.callTool({
      name: "computer_mutation_read",
      arguments: target,
    });
    expect(selected.read).toHaveBeenCalledOnce();
    expect(remove).toHaveBeenCalledOnce();
  });

  it("advertises effects only when the host supplies mutations and requires operationId", async () => {
    const absent = await setup();
    expect(
      (await absent.client.listTools()).tools.map((tool) => tool.name),
    ).not.toContain("computer_workspace_write");
    const selected = mutations();
    const { client } = await setup({ mutations: selected });
    const tools = (await client.listTools()).tools;
    for (const name of [
      "computer_workspace_write",
      "computer_workspace_edit",
      "computer_mutation_read",
    ]) {
      const tool = tools.find((entry) => entry.name === name)!;
      expect(tool.inputSchema.required).toContain("operationId");
      expect(tool.inputSchema.additionalProperties).toBe(false);
      expect(tool.annotations?.readOnlyHint).toBe(
        name === "computer_mutation_read",
      );
      if (name !== "computer_mutation_read")
        expect(tool.annotations?.idempotentHint).toBe(false);
    }
    expect(
      tools.find((tool) => tool.name === "computer_workspace_catalogue")
        ?.description,
    ).toContain("bounded mutations");
    const { operationId: _operationId, ...missing } = writeInput;
    expect(
      (
        await client.callTool({
          name: "computer_workspace_write",
          arguments: missing,
        })
      ).isError,
    ).toBe(true);
    expect(selected.write).not.toHaveBeenCalled();
  });
  it("forwards caller IDs once per call and returns them on UNKNOWN", async () => {
    const selected = mutations();
    const { client, request } = await setup({ mutations: selected });
    for (const [name, input] of [
      ["computer_workspace_write", writeInput],
      ["computer_workspace_edit", editInput],
      ["computer_mutation_read", target],
    ] as const) {
      const out = await client.callTool({ name, arguments: input });
      expect(out.isError).toBe(true);
      expect(out.structuredContent).toMatchObject({
        operationId: target.operationId,
        retry: "never",
      });
    }
    expect(selected.write).toHaveBeenCalledExactlyOnceWith(
      {
        workspaceId: target.workspaceId,
        relativePath: target.relativePath,
        content: "text",
      },
      target.operationId,
      expect.objectContaining({ requestId: expect.any(String), context }),
    );
    expect(selected.edit).toHaveBeenCalledTimes(1);
    expect(selected.read).toHaveBeenCalledExactlyOnceWith(
      target,
      expect.objectContaining({ context }),
    );
    expect(request).not.toHaveBeenCalled();
  });
  it("preserves published connector mutation names and maps public preimage spelling once", async () => {
    const selected = mutations();
    const { client } = await setup({ mutations: selected });
    const names = (await client.listTools()).tools.map((tool) => tool.name);
    expect(names).toContain("computer_workspace_search");
    for (const alias of [
      "computer_write",
      "computer_edit",
      "farol_computer_search",
    ])
      expect(names).not.toContain(alias);
    const expectedSha256 = "b".repeat(64);
    await client.callTool({
      name: "computer_workspace_write",
      arguments: { ...writeInput, expectedSha256 },
    });
    expect(selected.write).toHaveBeenCalledExactlyOnceWith(
      {
        workspaceId: target.workspaceId,
        relativePath: target.relativePath,
        content: "text",
        expectedSHA256: expectedSha256,
      },
      target.operationId,
      expect.objectContaining({ context }),
    );
    await client.callTool({
      name: "computer_workspace_edit",
      arguments: editInput,
    });
    expect(selected.edit).toHaveBeenCalledExactlyOnceWith(
      {
        workspaceId: target.workspaceId,
        relativePath: target.relativePath,
        edits: editInput.edits,
        expectedSHA256: editInput.expectedSha256,
      },
      target.operationId,
      expect.objectContaining({ context }),
    );
  });
  it("refuses missing or misspelled public preimages before invoking mutations", async () => {
    const selected = mutations();
    const { client } = await setup({ mutations: selected });
    const { expectedSha256: _createOnly, ...withoutWriteHash } = writeInput;
    const { expectedSha256: _editHash, ...withoutEditHash } = editInput;
    for (const [name, input] of [
      ["computer_workspace_write", withoutWriteHash],
      [
        "computer_workspace_write",
        { ...withoutWriteHash, expectedSHA256: "b".repeat(64) },
      ],
      [
        "computer_workspace_write",
        { ...writeInput, expectedSHA256: "b".repeat(64) },
      ],
      [
        "computer_workspace_edit",
        { ...withoutEditHash, expectedSHA256: "b".repeat(64) },
      ],
      ["computer_workspace_edit", { ...editInput, expectedSha256: null }],
    ] as const)
      expect((await client.callTool({ name, arguments: input })).isError).toBe(
        true,
      );
    expect(selected.write).not.toHaveBeenCalled();
    expect(selected.edit).not.toHaveBeenCalled();
  });
  it("preserves the operation ID when abort or a release failure makes the outcome unknown", async () => {
    const selected = mutations();
    const controller = new AbortController();
    selected.write.mockImplementationOnce(async (_input, operationId, call) => {
      controller.abort();
      return {
        status: "unknown",
        operationId,
        requestId: call.requestId,
        context: call.context,
        code: "response_timeout",
        retry: "never",
      };
    });
    const { tools } = await setup({ mutations: selected });
    const out = await tools
      .get("computer_workspace_write")!
      .executor(writeInput, handlerContext(controller.signal));
    expect(out.structuredContent).toMatchObject({
      status: "unknown",
      operationId: target.operationId,
      code: "computer_mcp_aborted_after_dispatch",
    });
    const failed = mutations();
    failed.edit.mockImplementationOnce(async (_input, operationId, call) => ({
      status: "unknown",
      operationId,
      requestId: call.requestId,
      context: call.context,
      code: "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED",
      retry: "never",
    }));
    const broken = await setup({ mutations: failed });
    const response = await broken.client.callTool({
      name: "computer_workspace_edit",
      arguments: editInput,
    });
    expect(response.structuredContent).toMatchObject({
      status: "unknown",
      operationId: target.operationId,
      code: "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED",
    });
  });
  it("retains an effect aborted during the final stopping await before releasing its handler", async () => {
    const controller = new AbortController();
    const finalCheck = deferred<boolean>();
    const enteredFinalCheck = deferred<void>();
    const events: string[] = [];
    let checks = 0;
    const write = vi.fn<
      NonNullable<GoComputerMcpOptions["mutations"]>["write"]
    >(async (_input, operationId, call) => ({
      status: "ok",
      operationId,
      requestId: call.requestId,
      context: call.context,
    }));
    const { tools } = await setup({
      mutations: { ...mutations(), write },
      lifecycle: {
        enterHandler: () => () => events.push("leave"),
        isStopping: async () => {
          if (++checks !== 2) return false;
          enteredFinalCheck.resolve();
          return finalCheck.promise;
        },
      },
      onEffectUnknown: () => events.push("unknown"),
    });
    const pending = tools
      .get("computer_workspace_write")!
      .executor(writeInput, handlerContext(controller.signal));
    await enteredFinalCheck.promise;
    controller.abort();
    finalCheck.resolve(false);
    expect((await pending).structuredContent).toMatchObject({
      status: "unknown",
      operationId: target.operationId,
      code: "computer_mcp_aborted_after_dispatch",
      retry: "never",
    });
    expect(write).toHaveBeenCalledTimes(1);
    expect(events).toEqual(["unknown", "leave"]);
  });
  it("answers Go's refusal and blocks a stopping effect without replay or dropping the caller ID", async () => {
    const selected = mutations();
    selected.write.mockImplementationOnce(
      async (_input, operationId, call) => ({
        status: "refused" as never,
        operationId,
        requestId: call.requestId,
        context: call.context,
        code: "COMPUTER_SUMMARY_PHASE_ACTIVE",
        retry: "never",
      }),
    );
    const { client } = await setup({ mutations: selected });
    expect(
      (
        await client.callTool({
          name: "computer_workspace_write",
          arguments: writeInput,
        })
      ).structuredContent,
    ).toMatchObject({
      status: "refused",
      operationId: target.operationId,
      code: "COMPUTER_SUMMARY_PHASE_ACTIVE",
    });
    expect(selected.write).toHaveBeenCalledTimes(1);
    const stopping = await setup({
      mutations: selected,
      lifecycle: { isStopping: async () => true, enterHandler: () => () => {} },
    });
    expect(
      (
        await stopping.client.callTool({
          name: "computer_workspace_edit",
          arguments: editInput,
        })
      ).structuredContent,
    ).toMatchObject({
      status: "refused",
      operationId: target.operationId,
      code: "COMPUTER_MCP_STOPPING",
    });
    expect(selected.edit).not.toHaveBeenCalled();
  });
});

const shellLogStart = {
  operationId: "op",
  workspaceId: "workspace",
  relativeCwd: "src",
  command: "echo PRIVATE-CANARY",
  stdin: "PRIVATE-STDIN",
  write: false,
};
const shellLogTarget = {
  workspace: "workspace",
  relativePath: "src",
  command: "echo",
};
const unknownLogTarget = { handle: "handle", start: "unknown" } as const;
const recordedToolCases: {
  name: string;
  input: Record<string, unknown>;
  target: OperationMetadata["target"];
  start?: "known" | "unknown" | "repeated" | "refused" | "evicted";
}[] = [
  { name: "computer_connection_status", input: {}, target: {} },
  { name: "computer_workspace_catalogue", input: {}, target: {} },
  {
    name: "computer_workspace_bootstrap",
    input: { workspaceId: "workspace", relativeDirectory: "src" },
    target: { workspace: "workspace", relativePath: "src" },
  },
  {
    name: "computer_workspace_list",
    input: { workspaceId: "workspace", relativePath: "." },
    target: { workspace: "workspace", relativePath: "." },
  },
  {
    name: "computer_workspace_read",
    input: { workspaceId: "workspace", relativePath: "README.md" },
    target: { workspace: "workspace", relativePath: "README.md" },
  },
  {
    name: "computer_workspace_search",
    input: {
      workspaceId: "workspace",
      relativePath: ".",
      pattern: "PRIVATE-CANARY",
    },
    target: { workspace: "workspace", relativePath: "." },
  },
  {
    name: "computer_workspace_write",
    input: {
      operationId: "op",
      workspaceId: "workspace",
      relativePath: "x",
      expectedSha256: null,
      content: "PRIVATE-CANARY",
    },
    target: { workspace: "workspace", relativePath: "x" },
  },
  {
    name: "computer_workspace_edit",
    input: {
      operationId: "op",
      workspaceId: "workspace",
      relativePath: "x",
      expectedSha256: "a".repeat(64),
      edits: [{ oldText: "PRIVATE-CANARY", newText: "secret" }],
    },
    target: { workspace: "workspace", relativePath: "x" },
  },
  {
    name: "computer_mutation_read",
    input: { operationId: "op", workspaceId: "workspace", relativePath: "x" },
    target: { workspace: "workspace", relativePath: "x" },
  },
  {
    name: "computer_shell_start",
    input: shellLogStart,
    target: shellLogTarget,
  },
  ...(["computer_shell_read", "computer_shell_cancel"] as const).flatMap(
    (name) => {
      const input = {
        operationId: "op",
        handle: "handle",
        ...(name === "computer_shell_cancel"
          ? { cancelOperationId: "cancel" }
          : {}),
      };
      return [
        { name, input, target: unknownLogTarget },
        { name, input, target: shellLogTarget, start: "known" as const },
        { name, input, target: shellLogTarget, start: "unknown" as const },
        { name, input, target: shellLogTarget, start: "repeated" as const },
        { name, input, target: unknownLogTarget, start: "refused" as const },
        { name, input, target: unknownLogTarget, start: "evicted" as const },
        {
          name,
          input: { ...input, handle: "different-handle" },
          target: { handle: "different-handle", start: "unknown" as const },
          start: "known" as const,
        },
        {
          name,
          input: { ...input, operationId: "different-op" },
          target: unknownLogTarget,
          start: "known" as const,
        },
      ];
    },
  ),
  {
    name: "codex_selected_thread_read",
    input: { includeResult: true },
    target: {},
  },
];
it.each([
  "a+b.txt",
  "资料/Проект/notes [v1] #1,=~.md",
  "Release notes/a b.md",
  "nested/".repeat(30) + "[file]+.txt",
  "x".repeat(4096),
])(
  "records tool-valid unusual paths through MCP: case %#",
  async (relativePath) => {
    const record = vi.fn();
    const recorder = createTotalOperationsRecorder({ record });
    const { client, request } = await setup({
      operations: recorder,
      respond: async () => {
        throw new BridgeError("refused", "OPERATION_REFUSED");
      },
    });
    const result = await client.callTool({
      name: "computer_workspace_read",
      arguments: { workspaceId: "workspace", relativePath },
    });
    expect(request).toHaveBeenCalledOnce();
    expect(record).toHaveBeenCalledOnce();
    expect(record.mock.calls[0]![0]).toEqual({
      source: "ChatGPT",
      kind: "computer_workspace_read",
      requestId: (result.structuredContent as { requestId: string }).requestId,
      // The log owner names the workspace from this ID as it stores the entry.
      target: { workspace: "workspace", relativePath },
    });
    expect(record.mock.calls[0]![1]).toMatchObject({
      answered: { value: { status: "refused" } },
    });
  },
);

it("hands over an unlisted MCP refusal code as no word of the vocabulary without changing the reply", async () => {
  const record = vi.fn();
  const recorder = createTotalOperationsRecorder({ record });
  const { client, request } = await setup({
    operations: recorder,
    respond: async () => {
      throw new BridgeError("refused", "FUTURE_MCP_CODE");
    },
  });
  const reply = await client.callTool({
    name: "computer_workspace_read",
    arguments: { workspaceId: "workspace", relativePath: "README.md" },
  });
  expect(reply.structuredContent).toMatchObject({
    status: "refused",
    code: "FUTURE_MCP_CODE",
  });
  expect(request).toHaveBeenCalledOnce();
  expect(record.mock.calls[0]!.slice(1, 3)).toEqual([
    { answered: { value: { status: "refused", code: "?" } } },
    null,
  ]);
});

it.each(
  recordedToolCases.flatMap((test) =>
    ["workspace", "My private sentence about the owner", "Owner Docs"].map(
      (workspaceId) => ({ ...test, workspaceId }),
    ),
  ),
)(
  "resolves the target for $name (start: $start, workspace: $workspaceId)",
  async ({ name, input: originalInput, target, start, workspaceId }) => {
    const input = {
      ...originalInput,
      ...("workspaceId" in originalInput ? { workspaceId } : {}),
    };
    const record = vi.fn();
    const refused = async (): Promise<never> => {
      throw new BridgeError("refused", "OPERATION_REFUSED");
    };
    // Fabricated start/result only; no command or provider is executed.
    const processes: NonNullable<GoComputerMcpOptions["processes"]> = {
      start: async (_input, operationId, call) => {
        if (start === "refused") return refused();
        if (start === "unknown")
          return {
            status: "unknown",
            operationId,
            requestId: call.requestId,
            context: call.context,
            code: "FIXTURE_UNKNOWN",
            retry: "never",
          };
        return {
          status: "ok",
          operationId,
          requestId: call.requestId,
          context: call.context,
          data: {
            execution: binding,
            callId: call.requestId,
            operationId,
            handle: "handle",
          },
        };
      },
      read: async (input, call) => ({
        status: "refused",
        operationId: input.operationId,
        requestId: call.requestId,
        context: call.context,
        code: "OPERATION_REFUSED",
        stdout: "PRIVATE-OUTPUT",
        stderr: "PRIVATE-OUTPUT",
      }),
      cancel: refused,
    };
    const recorder = createTotalOperationsRecorder({ record });
    const { client, tools } = await setup({
      operations: recorder,
      respond: refused,
      connectionStatus: { observe: refused },
      mutations: { write: refused, edit: refused, read: refused },
      processes,
      codexRead: { read: refused },
    });
    // Any newly registered kind must receive an explicit target expectation.
    expect([...tools.keys()].sort()).toEqual(
      [...new Set(recordedToolCases.map(({ name }) => name))].sort(),
    );
    if (start) {
      await client.callTool({
        name: "computer_shell_start",
        arguments: { ...shellLogStart, workspaceId },
      });
      if (start === "repeated")
        await client.callTool({
          name: "computer_shell_start",
          arguments: {
            ...shellLogStart,
            workspaceId: "other",
            command: "other secret",
          },
        });
      if (start === "evicted")
        for (let i = 0; i < 1024; i++)
          await tools
            .get("computer_shell_start")!
            .executor(
              { ...shellLogStart, operationId: `other-${i}` },
              handlerContext(new AbortController().signal),
            );
      record.mockClear();
    }
    const reply = await client.callTool({ name, arguments: input });
    expect(record).toHaveBeenCalledOnce();
    const [metadata, outcome, code, durationMs] = record.mock.calls[0]!;
    const { workspace, relativePath, ...rest } = target;
    // The ID goes to the log owner as given; only that owner names it, and it
    // drops the path under a workspace it does not know.
    const safeTarget = {
      ...rest,
      ...(workspace === undefined ? {} : { workspace: workspaceId }),
      ...(relativePath === undefined ? {} : { relativePath }),
      ...(target.command === undefined
        ? {}
        : { command: target.command === "git" ? "git" : "other" }),
      ...(target.handle === undefined ? {} : { handle: "unrecognized" }),
    };
    expect(metadata).toEqual({
      kind: name,
      source: name === "codex_selected_thread_read" ? "Codex" : "ChatGPT",
      target: safeTarget,
      ...(name === "computer_workspace_read"
        ? {
            requestId: (reply.structuredContent as { requestId: string })
              .requestId,
          }
        : {}),
    });
    // The answer the client got, as far as the log owner reads it.
    const replied = (reply.structuredContent ?? {}) as Record<string, unknown>;
    expect(outcome).toMatchObject({
      answered: {
        value: {
          status: name === "computer_shell_start" ? "ok" : "refused",
          ...(replied.code === undefined ? {} : { code: replied.code }),
        },
      },
    });
    expect(code).toBeNull();
    expect(durationMs).toEqual(expect.any(Number));
    const entry = OperationEntrySchema.parse({
      ...metadata,
      outcome: "done",
      code,
      durationMs: Math.round(durationMs),
      id: "00000000-0000-4000-8000-000000000000",
      at: 0,
    });
    expect(entry.target).toEqual(safeTarget);
    // The ID itself is sent, never stored; nothing else of the call may follow.
    expect(
      JSON.stringify(record.mock.calls).replaceAll(
        JSON.stringify(workspaceId),
        '""',
      ),
    ).not.toMatch(
      /My private sentence|PRIVATE-CANARY|PRIVATE-STDIN|PRIVATE-OUTPUT|secret|"(?:content|text|stdin|stdout|stderr|arguments|edits|pattern)":/,
    );
  },
);

it.each(["computer_shell_read", "computer_shell_cancel"] as const)(
  "hands over the completed %s handler without promoting process state",
  async (name) => {
    const record = vi.fn();
    const processes: NonNullable<GoComputerMcpOptions["processes"]> = {
      start: async () => {
        throw Error("unused fixture start");
      },
      read: async (input, call) => ({
        status: "ok",
        requestId: call.requestId,
        context: call.context,
        operationId: input.operationId,
        data: {
          execution: binding,
          callId: call.requestId,
          operationId: input.operationId,
          handle: input.handle,
          state: "running",
          rootState: "running",
          rootWaited: false,
          supervisorState: "running",
          exitSignal: 0,
          groupCleanup: "pending",
          descendantCleanup: "pending",
          stdoutBase64: "",
          stderrBase64: "",
          stdoutOffset: "0",
          stderrOffset: "0",
          stdoutNext: "0",
          stderrNext: "0",
          // A page waits to be read: the answer does not wait for more.
          stdoutBytes: "65536",
          stderrBytes: "0",
          outputLimitReached: false,
          outputDrained: false,
          cancelRequested: false,
          timedOut: false,
          authorityLost: false,
        },
      }),
      cancel: async (input, cancelOperationId, call) => ({
        status: "ok",
        requestId: call.requestId,
        context: call.context,
        operationId: input.operationId,
        cancelOperationId,
        data: {
          execution: binding,
          callId: call.requestId,
          operationId: input.operationId,
          handle: input.handle,
          cancelOperationId,
          status: "requested",
        },
      }),
    };
    const { client } = await setup({ processes, operations: { record } });
    const result = await client.callTool({
      name,
      arguments: {
        operationId: "process-operation",
        handle: "original-handle",
        ...(name === "computer_shell_cancel"
          ? { cancelOperationId: "cancel-operation" }
          : {}),
      },
    });
    expect(record).toHaveBeenCalledTimes(1);
    expect(record.mock.calls[0]?.[1]).toMatchObject({
      answered: {
        value: {
          status: "ok",
          data:
            name === "computer_shell_read"
              ? { state: "running", rootState: "running" }
              : { status: "requested" },
        },
      },
    });
    expect(result.structuredContent).toMatchObject({
      status: "ok",
      data:
        name === "computer_shell_read"
          ? { state: "running" }
          : { status: "requested" },
    });
  },
);

it.each([
  "runtime_integrity",
  "future_reason",
  "/outside token=PRIVATE-CANARY",
])(
  "carries a native refusal through MCP to the durable journal: %s",
  async (reason) => {
    const log = fakeOperationsLog();
    const store = new OperationsStore(() => log.link);
    try {
      const processRequest = vi.fn(
        async (
          _method: string,
          _body: Json,
          call?: { id?: string; operationId?: string },
        ) =>
          ({
            status: "refused",
            requestId: call!.id!,
            context,
            operationId: call!.operationId!,
            code: "PROCESS_NATIVE_REFUSED",
            nativeRefusalReason: reason,
          }) as Outcome,
      );
      const processes = new ConnectorProcessBridge(
        { request: processRequest },
        {
          endpoint: {
            binding: {
              ...context,
              buildId: "build",
              runtimeId: "runtime",
              connectorGeneration: "1",
            },
            socketPath: "/fixture/socket",
            token: "a".repeat(64),
          },
          execution: binding,
          admissionOperationId: "admission",
          commands: "workspace" as const,
        },
        context,
      );
      const { client } = await setup({
        operations: store,
        processes,
        executionOrigin: { buildId: "build", runtimeId: "runtime" },
      });
      const result = await client.callTool({
        name: "computer_shell_start",
        arguments: {
          operationId: "native-refusal-operation",
          workspaceId: "workspace",
          relativeCwd: ".",
          command: "git status -- PRIVATE-CANARY",
          write: false,
        },
      });
      expect(result.isError).toBe(true);
      expect(result.structuredContent).toMatchObject({
        status: "refused",
        code: "PROCESS_NATIVE_REFUSED",
        retry: "never",
        nativeRefusalReason:
          reason === "runtime_integrity" ? reason : "unclassified",
      });
      expect(processRequest).toHaveBeenCalledOnce();
      await store.flush(5000);
      expect(log.sent().map(({ event }) => event)).toMatchObject([
        { lifecycle: { phase: "started" }, execution: {} },
        {
          lifecycle: { phase: "observed" },
          execution: {},
          answered: {
            value: { status: "refused", code: "PROCESS_NATIVE_REFUSED" },
          },
          reason: reason === "runtime_integrity" ? reason : "unclassified",
        },
      ]);
      expect(JSON.stringify(log.calls)).not.toContain("PRIVATE-CANARY");
      expect((await store.snapshot(5000)).writeFailures).toBe(0);
    } finally {
      await store.shutdown(5000);
    }
  },
);

// A read's content must not be with ChatGPT while nothing of the call has left
// this process: an engine that dies then would leave no trace of it.
it("sends a call's start to the log while the engine still has the call", async () => {
  const log = fakeOperationsLog();
  const operations = new OperationsStore(() => log.link);
  const held = deferred<void>();
  const { client } = await setup({
    operations,
    respond: async (method, params, id) => {
      await held.promise;
      return wireReply(method, params, id);
    },
  });
  const pending = client.callTool({
    name: "computer_workspace_read",
    arguments: { workspaceId: "workspace", relativePath: "note.md" },
  });
  await vi.waitFor(() =>
    expect(log.sent().map(({ event }) => event.lifecycle?.phase)).toEqual([
      "started",
    ]),
  );
  held.resolve();
  await pending;
  await operations.shutdown(5000);
});

describe("Read only write refusal (pure/in-memory only)", () => {
  const target = {
    workspaceId: "workspace",
    relativePath: "note.md",
    operationId: "caller-operation",
  };
  const refusal =
    (code: string, refusalReason?: "workspace_read_only") =>
    async (
      _input: unknown,
      operationId: string,
      call: { requestId: string; context: Context },
    ) => ({
      status: "refused" as const,
      operationId,
      requestId: call.requestId,
      context: call.context,
      code,
      retry: "never" as const,
      ...(refusalReason ? { refusalReason } : {}),
    });
  const selected = (code: string, reason?: "workspace_read_only") => ({
    write: vi.fn(refusal(code, reason)),
    edit: vi.fn(refusal(code, reason)),
    read: vi.fn(),
  });
  it("names the Read only workspace and its owner remedy without retrying", async () => {
    const mutations = selected(
      "AUTHORITY_CAPABILITY_DENIED",
      "workspace_read_only",
    );
    const removal = {
      remove: vi.fn(refusal("AUTHORITY_PATH_DENIED", "workspace_read_only")),
    };
    // The names are asked for by the refusal that needs one.
    let named: string | undefined;
    const refreshWorkspaceLabels = vi.fn(async () => {
      named = "brain";
    });
    const { client } = await setup({
      mutations,
      removal,
      refreshWorkspaceLabels,
      workspaceLabel: (id) => (id === "workspace" ? named : undefined),
    });
    for (const [name, args, effect] of [
      [
        "computer_workspace_write",
        { ...target, content: "text", expectedSha256: null },
        "written",
      ],
      [
        "computer_workspace_edit",
        {
          ...target,
          expectedSha256: "a".repeat(64),
          edits: [{ oldText: "a", newText: "b" }],
        },
        "written",
      ],
      [
        "computer_workspace_remove",
        { ...target, expectedSha256: "a".repeat(64) },
        "removed",
      ],
    ] as const) {
      const out = await client.callTool({ name, arguments: args });
      expect(out.isError).toBe(true);
      expect(out.structuredContent).toMatchObject({
        status: "refused",
        refusalReason: "workspace_read_only",
        operationId: target.operationId,
        retry: "never",
        message: `This call ${effect === "removed" ? "removed" : "wrote"} nothing. Workspace brain is Read only. If writing is needed, the owner can enable Setup → Workspaces → brain → Access → Read & write. Do not repeat this operation; after the owner changes access, use a new operationId.`,
      });
    }
    expect(mutations.write).toHaveBeenCalledTimes(1);
    expect(mutations.edit).toHaveBeenCalledTimes(1);
    expect(removal.remove).toHaveBeenCalledTimes(1);
    expect(refreshWorkspaceLabels).toHaveBeenCalledTimes(3);
  });
  it("keeps a proven refusal when a Stop comes while the names are asked", async () => {
    let stopping = false;
    const onEffectUnknown = vi.fn();
    const { client } = await setup({
      mutations: selected("AUTHORITY_CAPABILITY_DENIED", "workspace_read_only"),
      lifecycle: {
        enterHandler: () => () => {},
        isStopping: async () => stopping,
      },
      refreshWorkspaceLabels: async () => {
        stopping = true;
      },
      onEffectUnknown,
    });
    const out = await client.callTool({
      name: "computer_workspace_write",
      arguments: { ...target, content: "text", expectedSha256: null },
    });
    expect(stopping).toBe(true);
    expect(out.structuredContent).toMatchObject({
      status: "refused",
      refusalReason: "workspace_read_only",
    });
    expect(onEffectUnknown).not.toHaveBeenCalled();
  });
  // The words speak of an earlier send only where one may have had its effect.
  it("speaks of an earlier call only for an operationId that reached the engine", async () => {
    const refusing = selected("AUTHORITY_CAPABILITY_DENIED");
    const { client } = await setup({ mutations: refusing });
    const send = async () => {
      const out = await client.callTool({
        name: "computer_workspace_write",
        arguments: { ...target, content: "text", expectedSha256: null },
      });
      return (out.structuredContent as { message: string }).message;
    };
    // Refused both times: nothing earlier can have happened.
    expect(await send()).not.toContain("earlier");
    expect(await send()).not.toContain("earlier");
    const written = refusing.write.getMockImplementation()!;
    refusing.write.mockImplementationOnce(
      async (...args) =>
        ({
          ...(await written(...args)),
          status: "unknown",
        }) as unknown as Awaited<ReturnType<typeof written>>,
    );
    await send();
    expect(await send()).toContain(
      "An earlier call with this operationId may have made the change",
    );
    // And a refused repeat forgets nothing.
    expect(await send()).toContain("An earlier call");
  });
  // Two calls with one ID are under way together, and one of them is refused.
  it.each(["first", "second"] as const)(
    "keeps the mark of the call that took effect when the %s of two is refused",
    async (refused) => {
      const mutations = selected("COMPUTER_MUTATION_IN_PROGRESS");
      const refuse = mutations.write.getMockImplementation()!;
      const ends = [deferred<void>(), deferred<void>()] as const;
      const refusedAt = refused === "first" ? 0 : 1;
      for (const at of [0, 1] as const)
        mutations.write.mockImplementationOnce(async (...args) => {
          await ends[at].promise;
          const answer = await refuse(...args);
          return at === refusedAt
            ? answer
            : ({ ...answer, status: "unknown" } as unknown as typeof answer);
        });
      const { client } = await setup({ mutations });
      const send = async () => {
        const out = await client.callTool({
          name: "computer_workspace_write",
          arguments: { ...target, content: "text", expectedSha256: null },
        });
        return out.structuredContent as { status: string; message: string };
      };
      const calls = [send(), send()] as const;
      await vi.waitFor(() => expect(mutations.write).toHaveBeenCalledTimes(2));
      // The one that took effect ends first, the refused one after it.
      ends[1 - refusedAt]!.resolve();
      expect((await calls[1 - refusedAt]!).status).toBe("unknown");
      ends[refusedAt]!.resolve();
      const answer = await calls[refusedAt]!;
      expect(answer.status).toBe("refused");
      // Only the second was sent after another one.
      if (refused === "second")
        expect(answer.message).toContain("An earlier call");
      else expect(answer.message).not.toContain("earlier");
      expect((await send()).message).toContain("An earlier call");
    },
  );
  it("forgets an operationId once both of two overlapping calls are refused", async () => {
    const mutations = selected("COMPUTER_MUTATION_IN_PROGRESS");
    const refuse = mutations.write.getMockImplementation()!;
    const end = deferred<void>();
    for (let call = 0; call < 2; call++)
      mutations.write.mockImplementationOnce(async (...args) => {
        await end.promise;
        return refuse(...args);
      });
    const { client } = await setup({ mutations });
    const send = async () => {
      const out = await client.callTool({
        name: "computer_workspace_write",
        arguments: { ...target, content: "text", expectedSha256: null },
      });
      return (out.structuredContent as { message: string }).message;
    };
    const calls = [send(), send()];
    await vi.waitFor(() => expect(mutations.write).toHaveBeenCalledTimes(2));
    end.resolve();
    await Promise.all(calls);
    expect(await send()).not.toContain("earlier");
  });
  it("tells a refused command nothing of a change or a cancel with its operationId", async () => {
    const mutations = selected("AUTHORITY_CAPABILITY_DENIED");
    const refuse = mutations.write.getMockImplementation()!;
    // Neither the change nor the cancel is refused.
    const unknown = async (
      operationId: string,
      call: { requestId: string; context: Context },
    ) =>
      ({
        ...(await refuse({}, operationId, call)),
        status: "unknown",
      }) as never;
    mutations.write.mockImplementation((_input, operationId, call) =>
      unknown(operationId, call),
    );
    const processes = {
      start: vi.fn(refusal("PROCESS_PREPARATION_SCOPE_REFUSED")),
      read: vi.fn(),
      cancel: vi.fn(
        (
          _input: unknown,
          cancelOperationId: string,
          call: { requestId: string; context: Context },
        ) => unknown(cancelOperationId, call),
      ),
    };
    const { client } = await setup({
      mutations,
      processes: processes as unknown as GoComputerMcpOptions["processes"],
    });
    const { workspaceId, operationId } = target;
    const call = async (name: string, args: Record<string, unknown>) => {
      const out = await client.callTool({ name, arguments: args });
      return out.structuredContent as { status: string; message: string };
    };
    const start = () =>
      call("computer_shell_start", {
        operationId,
        workspaceId,
        relativeCwd: ".",
        command: "true",
        write: false,
      });
    const written = await call("computer_workspace_write", {
      ...target,
      content: "text",
      expectedSha256: null,
    });
    expect(written.status).toBe("unknown");
    expect((await start()).message).not.toContain("earlier");
    const cancelled = await call("computer_shell_cancel", {
      operationId,
      handle: "handle-1",
      cancelOperationId: "cancel-1",
    });
    expect(processes.cancel).toHaveBeenCalledTimes(1);
    expect(cancelled.status).toBe("unknown");
    expect((await start()).message).not.toContain("earlier");
    expect(processes.start).toHaveBeenCalledTimes(2);
  });
  it("falls back to the workspace ID when no owner label is known", async () => {
    const { client } = await setup({
      mutations: selected("AUTHORITY_CAPABILITY_DENIED", "workspace_read_only"),
    });
    const out = await client.callTool({
      name: "computer_workspace_write",
      arguments: { ...target, content: "text", expectedSha256: null },
    });
    expect(out.structuredContent).toMatchObject({
      message: expect.stringContaining("Workspace workspace is Read only"),
    });
  });
  it("gives no Read & write advice for path, hardlink or other refusals", async () => {
    for (const code of [
      "AUTHORITY_PATH_DENIED",
      "AUTHORITY_CAPABILITY_DENIED",
      "WORKSPACE_PATH_REFUSED",
      "AUTHORITY_MUTATION_OWNERSHIP_DENIED",
    ]) {
      const { client } = await setup({ mutations: selected(code) });
      const out = await client.callTool({
        name: "computer_workspace_write",
        arguments: { ...target, content: "text", expectedSha256: null },
      });
      expect(out.structuredContent).toMatchObject({
        status: "refused",
        code,
        retry: "never",
      });
      expect(JSON.stringify(out)).not.toContain("Read & write");
      // What is true of every refused write, then what the code says.
      expect(out.structuredContent).toMatchObject({
        message: expect.stringMatching(
          /^This call changed nothing\. .+ (?:A new attempt needs|After they change it, use) a new operationId\.$/u,
        ),
      });
    }
  });
});

type Processes = NonNullable<GoComputerMcpOptions["processes"]>;

// One read of a command that runs, on a clock the test moves. `look` says what
// each look at the command finds.
async function reading(
  look: (number: number) => { bytes?: number; status?: "unavailable" },
  options: { stopping?: () => boolean; signal?: AbortSignal } = {},
) {
  vi.useFakeTimers({ toFake: ["setTimeout", "performance"] });
  let looks = 0;
  const processes = {
    read: vi.fn(async (...[input, call]: Parameters<Processes["read"]>) => {
      const found = look(++looks);
      return {
        status: found.status ?? ("ok" as const),
        requestId: call.requestId,
        context: call.context,
        operationId: input.operationId,
        ...(found.status
          ? { code: "connector_unavailable", retry: "never" as const }
          : {
              data: {
                handle: input.handle,
                state: "running",
                stdoutOffset: "0",
                stderrOffset: "0",
                stdoutNext: "0",
                stderrNext: "0",
                stdoutBytes: String(found.bytes ?? 0),
                stderrBytes: "0",
                stdoutBase64: "",
                stderrBase64: "",
              },
            }),
      };
    }),
  } as unknown as Processes;
  const { tools } = await setup({
    processes,
    lifecycle: {
      enterHandler: () => () => {},
      isStopping: async () => options.stopping?.() ?? false,
    },
  });
  let answered: CallToolResult | undefined;
  void tools
    .get("computer_shell_read")!
    .executor(
      { operationId: "command", handle: "handle" },
      handlerContext(options.signal ?? new AbortController().signal),
    )
    .then((result) => (answered = result as CallToolResult));
  return {
    after: async (ms: number) => {
      await vi.advanceTimersByTimeAsync(ms);
      return answered?.structuredContent as
        { status: string; data?: { stdoutBytes: string } } | undefined;
    },
    looks: () => looks,
  };
}

describe("a read of a running command", () => {
  afterEach(() => vi.useRealTimers());

  it("waits 8 seconds for a command that writes nothing", async () => {
    const read = await reading(() => ({}));
    expect(await read.after(7_700)).toBeUndefined();
    expect(await read.after(600)).toMatchObject({ status: "ok" });
  });

  it("answers a waiting page of 64 KiB at once", async () => {
    const read = await reading(() => ({ bytes: 65_536 }));
    expect(await read.after(0)).toMatchObject({ status: "ok" });
    expect(read.looks()).toBe(1);
  });

  it("answers output once it has been quiet for a second", async () => {
    // Something more at every look until the sixth, then nothing new.
    const read = await reading((number) => ({ bytes: Math.min(number, 6) }));
    expect(await read.after(2_000)).toBeUndefined();
    expect(await read.after(600)).toMatchObject({ data: { stdoutBytes: "6" } });
  });

  it("stops waiting when a Stop arrives", async () => {
    let stopping = false;
    const read = await reading(() => ({}), { stopping: () => stopping });
    expect(await read.after(1_000)).toBeUndefined();
    stopping = true;
    expect(await read.after(300)).toMatchObject({ status: "unknown" });
    expect(read.looks()).toBeLessThan(6);
  });

  it("stops looking when the call is aborted", async () => {
    const abort = new AbortController();
    const read = await reading(() => ({}), { signal: abort.signal });
    expect(await read.after(1_000)).toBeUndefined();
    abort.abort();
    expect(await read.after(300)).toBeDefined();
    expect(read.looks()).toBeLessThan(6);
  });

  it("keeps what it holds when a later look is never served", async () => {
    const read = await reading((number) =>
      number === 1 ? { bytes: 3 } : { status: "unavailable" },
    );
    expect(await read.after(300)).toMatchObject({
      status: "ok",
      data: { stdoutBytes: "3" },
    });
  });
});

it.each([
  ["the same request", {}, "handle-1"],
  ["another command", { command: "other" }, undefined],
  ["another stdin", { stdin: "other" }, undefined],
  ["another write", { write: true }, undefined],
])(
  "gives a repeated start of %s its handle or none",
  async (_, change, handle) => {
    let sent = 0;
    const { client } = await setup({
      processes: {
        start: vi.fn(
          async (...[, operationId, call]: Parameters<Processes["start"]>) => ({
            requestId: call.requestId,
            context: call.context,
            operationId,
            ...(++sent === 1
              ? { status: "ok" as const, data: { handle: "handle-1" } }
              : {
                  status: "unknown" as const,
                  code: "PROCESS_OUTCOME_UNKNOWN",
                  retry: "never" as const,
                }),
          }),
        ),
      } as unknown as Processes,
    });
    const start = {
      operationId: "command",
      workspaceId: "workspace",
      relativeCwd: ".",
      command: "true",
      stdin: "input",
      write: false,
    };
    await client.callTool({ name: "computer_shell_start", arguments: start });
    const again = await client.callTool({
      name: "computer_shell_start",
      arguments: { ...start, ...change },
    });
    const said = again.structuredContent as {
      status: string;
      data?: { handle?: string };
    };
    expect(said.status).toBe("unknown");
    expect(said.data?.handle).toBe(handle);
  },
);
