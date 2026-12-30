import { Client as McpClient } from "@modelcontextprotocol/client";
import { InMemoryTransport } from "@modelcontextprotocol/server";
import { afterEach, expect, it, vi } from "vitest";
import type { OperationsRecorder } from "../../operations/recorder";
import { BridgeError, RequestNotSentError } from "../../bridge/errors.ts";
import type { Client } from "../../bridge/client.ts";
import { ComputerBridge } from "./computer.ts";
import {
  handoffBridge,
  type HandoffEffectMethod,
  type HandoffMethod,
} from "./handoff.ts";
import { createGoComputerMcpServer } from "../server.ts";
import {
  maxFrameBytes,
  protocolMajor,
  protocolMinor,
  validate,
  type ComputerConnectorExecution,
  type Identity,
  type Json,
  type Outcome,
} from "../../bridge/wire.ts";

// The handoff codec and its MCP tools over a fake request port with controlled
// DTOs: no socket, Go core or provider is exercised here.
const context = { profileId: "profile", backendGeneration: "backend" };
const execution: ComputerConnectorExecution = {
  ownerId: "owner",
  sessionId: "session",
  taskId: "task",
  taskEpoch: "1",
  participantId: "participant",
  turnId: "turn",
  generation: "1",
};
const reads: HandoffMethod[] = [
  "task.handoff.catalogue",
  "task.handoff.list",
  "task.handoff.status",
  "task.handoff.result",
  "task.handoff.operation",
];
const effects: HandoffEffectMethod[] = [
  "task.handoff.create",
  "task.handoff.message",
  "task.handoff.continue",
  "task.handoff.stop",
];
const every = [...reads, ...effects];
function identity(capabilities: readonly string[]): Identity {
  return {
    protocolMajor,
    protocolMinor,
    maxFrameBytes,
    buildId: "build",
    ...context,
    capabilities: [...capabilities],
  };
}

const taskId = `t-${"0".repeat(24)}`;
const otherTask = `t-${"1".repeat(24)}`;
const createdBy = "00000000-0000-4000-8000-000000000001";
const operationId = "00000000-0000-4000-8000-000000000002";
const revision = "a".repeat(40);
const secret = "PRIVATE goal and paths";
const row = {
  taskId,
  dispatchId: createdBy,
  lifecycle: "running",
  cancelRequested: false,
  revision: "2",
};
const capabilities = {
  create: false,
  continue: false,
  resume: false,
  message: true,
  cancel: false,
};
const receipt = {
  state: "known",
  code: "",
  reference: { threadId: "thread", turnId: "turn-1" },
  lifecycle: "running",
  result: "",
  cancelRequested: false,
};
const unknownReceipt = {
  state: "outcome_unknown",
  code: "",
  reference: {},
  result: "",
  cancelRequested: false,
};

type Body = Record<string, unknown>;
// The fields a case alters in an answer.
type Data = {
  taskId?: string;
  dispatchId?: string;
  operationId?: string;
  accepted?: boolean;
  requested?: boolean;
  note?: string;
  receipt?: object;
  row?: { taskId: string; dispatchId?: string };
  rows?: object[];
};
type Answer = {
  requestId?: string | undefined;
  context: object;
  operationId?: string;
  status: string;
  code?: string;
  data?: Data;
};

// What the Go owner would answer to one request, before a case alters it.
function reply(method: string, body: Body, sent: string | undefined): object {
  switch (method) {
    case "task.handoff.catalogue":
      return { projects: [] };
    case "task.handoff.list":
      return { rows: [row] };
    case "task.handoff.status":
      return {
        row: { ...row, taskId: body.taskId },
        reference: receipt.reference,
        capabilities,
        mayNeedApproval: true,
        observed: true,
      };
    case "task.handoff.result":
      return {
        taskId: body.taskId,
        dispatchId: body.dispatchId,
        lifecycle: "completed",
        retained: true,
        observed: true,
        text: "PRIVATE result",
      };
    case "task.handoff.operation":
      return {
        operationId: body.operationId,
        action: "create",
        taskId,
        accepted: true,
        receipt: unknownReceipt,
      };
    case "task.handoff.stop":
      return { taskId, receipt, requested: true, ended: false };
    case "task.handoff.message":
      return { taskId, accepted: true, receipt };
    default:
      return { taskId, dispatchId: sent, accepted: true, receipt };
  }
}

type Sent = {
  method: string;
  body: Body;
  options: { id?: string; operationId?: string; timeoutMs?: number };
};
type Alter = (out: Answer, sent: Sent) => unknown;
function port(alter: Alter = (out) => out) {
  const sent: Sent[] = [];
  const request: Client["request"] = async (method, body, options = {}) => {
    const entry = { method, body: body as Body, options };
    sent.push(entry);
    return (await alter(
      {
        requestId: options.id,
        context,
        ...(options.operationId === undefined
          ? {}
          : { operationId: options.operationId }),
        status: "ok",
        data: reply(method, entry.body, options.operationId) as Data,
      },
      entry,
    )) as Outcome;
  };
  return { sent, request };
}

const close: (() => Promise<unknown>)[] = [];
afterEach(async () => {
  while (close.length) await close.pop()!();
});

async function mcp(served: readonly string[] = every, alter?: Alter) {
  const peer = port(alter);
  const handoff = handoffBridge(peer, identity(served));
  const record = vi.fn<OperationsRecorder["record"]>();
  const onEffectUnknown = vi.fn();
  const server = createGoComputerMcpServer(
    new ComputerBridge(peer),
    execution,
    context,
    {
      operations: { record },
      onEffectUnknown,
      ...(handoff ? { handoff } : {}),
    },
  );
  const client = new McpClient({ name: "handoff-test", version: "1" });
  close.push(
    () => server.close(),
    () => client.close(),
  );
  const [a, b] = InMemoryTransport.createLinkedPair();
  await Promise.all([client.connect(a), server.connect(b)]);
  const tools = (await client.listTools()).tools;
  return {
    ...peer,
    record,
    onEffectUnknown,
    tools,
    coding: tools.filter((tool) => tool.name.startsWith("coding_")),
    call: async (name: string, args: Record<string, unknown> = {}) => {
      const out = await client.callTool({ name, arguments: args });
      return {
        isError: out.isError === true,
        content: out.structuredContent as Body,
      };
    },
  };
}

type Case = readonly [
  tool: string,
  method: string,
  args: Record<string, unknown>,
];
const calls: readonly Case[] = [
  ["coding_project_list", "task.handoff.catalogue", {}],
  ["coding_task_list", "task.handoff.list", { limit: 1 }],
  ["coding_task_status", "task.handoff.status", { taskId }],
  ["coding_task_operation_read", "task.handoff.operation", { operationId }],
  [
    "coding_task_create",
    "task.handoff.create",
    {
      operationId,
      projectId: "project",
      expectedRevision: revision,
      message: secret,
    },
  ],
  [
    "coding_task_message",
    "task.handoff.message",
    { operationId, taskId, dispatchId: createdBy, message: secret },
  ],
  [
    "coding_task_continue",
    "task.handoff.continue",
    { operationId, taskId, dispatchId: createdBy, message: secret },
  ],
  [
    "coding_task_stop",
    "task.handoff.stop",
    { operationId, taskId, dispatchId: createdBy },
  ],
];
const effectCalls = calls.filter(([, method]) =>
  (effects as string[]).includes(method),
);

it("offers no tool without its method and keeps today's catalogue text", async () => {
  expect(handoffBridge(port(), identity([]))).toBeUndefined();
  const none = await mcp([]);
  expect(none.coding).toEqual([]);
  expect(
    none.tools.find((tool) => tool.name === "computer_workspace_catalogue")!
      .description,
  ).toMatch(/Task tools are unavailable\.$/u);

  const see = await mcp(reads);
  expect(see.coding.map((tool) => tool.name).sort()).toEqual([
    "coding_project_list",
    "coding_task_list",
    "coding_task_operation_read",
    "coding_task_status",
  ]);
  for (const tool of see.coding)
    expect(tool.annotations).toMatchObject({
      readOnlyHint: true,
      destructiveHint: false,
    });

  const one = await mcp([...reads, "task.handoff.create"]);
  expect(
    one.coding
      .filter((tool) => tool.annotations?.readOnlyHint === false)
      .map((tool) => tool.name),
  ).toEqual(["coding_task_create"]);

  const create = one.coding.find((tool) => tool.name === "coding_task_create")!;
  expect(create.description).toContain("Commands must be on");
  expect(create.description).toContain("A read-only agent cannot write");
  expect(create.description).toContain("capabilities.create");

  const all = await mcp();
  expect(all.coding.map((tool) => tool.name).sort()).toEqual(
    [...calls.map(([tool]) => tool)].sort(),
  );
  expect(
    all.tools.find((tool) => tool.name === "computer_workspace_catalogue")!
      .description,
  ).not.toContain("Task tools are unavailable.");

  const statusOnly = await mcp(["task.handoff.status"]);
  expect(statusOnly.coding).toHaveLength(1);
  expect(statusOnly.coding[0]!.inputSchema.properties).not.toHaveProperty(
    "includeResult",
  );
  expect(statusOnly.coding[0]!.description).not.toContain("includeResult");
});

it.each([
  ["an effect without all reads", [...reads.slice(1), "task.handoff.stop"]],
  ["a repeated method", [...reads, reads[0]!]],
])("refuses %s as a capability set", (_name, served) => {
  expect(() => handoffBridge(port(), identity(served))).toThrow(
    "TASK_CAPABILITY_UNAVAILABLE",
  );
});

it("tells the caller how to settle an effect and promises no unsupported action", async () => {
  const all = await mcp();
  const described = (name: string) =>
    all.coding.find((tool) => tool.name === name)!.description!;
  for (const [name, method] of effectCalls) {
    expect(described(name)).toContain("coding_task_operation_read");
    expect(described(name)).toContain("never invent a new operationId");
    expect(described(name)).toContain(
      `capabilities.${method === "task.handoff.stop" ? "cancel" : method.split(".")[2]}`,
    );
    expect(all.coding.find((t) => t.name === name)!.annotations).toMatchObject({
      readOnlyHint: false,
      destructiveHint: true,
      idempotentHint: false,
    });
  }
  expect(described("coding_task_stop")).toContain("requested is not ended");
  expect(described("coding_task_stop")).toContain(
    "Disconnecting ChatGPT stops nothing",
  );
});

it.each(calls)(
  "%s sends one well-formed request and records only its kind",
  async (tool, method, args) => {
    const selected = await mcp();
    const before = Date.now();
    const out = await selected.call(tool, args);
    expect(out.isError).toBe(false);
    expect(out.content).toMatchObject({ status: "ok", context });
    expect(selected.sent).toHaveLength(1);
    const sent = selected.sent[0]!;
    const effect = (effects as string[]).includes(method);
    expect(sent.method).toBe(method);
    // The connector's own wait: it counts Go's silence, not the call's age.
    expect(sent.options.timeoutMs).toBeUndefined();
    expect(sent.options.id).toBe(out.content.requestId);
    expect(sent.options.operationId).toBe(effect ? operationId : undefined);
    const { deadlineMillis, ...body } = sent.body;
    const { operationId: named, ...rest } = args;
    expect(body).toEqual(effect ? rest : args);
    if (effect) {
      expect(out.content.operationId).toBe(named);
      expect(Number(deadlineMillis)).toBeGreaterThanOrEqual(before + 15_000);
      expect(Number(deadlineMillis)).toBeLessThanOrEqual(Date.now() + 15_000);
    } else expect(deadlineMillis).toBeUndefined();
    expect(selected.onEffectUnknown).not.toHaveBeenCalled();
    expect(selected.record).toHaveBeenCalledTimes(1);
    const [metadata] = selected.record.mock.calls[0]!;
    expect(metadata).toEqual({
      source: "ChatGPT",
      kind: tool,
      target: {},
      requestId: out.content.requestId,
    });
    expect(JSON.stringify(selected.record.mock.calls)).not.toContain("PRIVATE");
  },
);

it.each([
  ["coding_task_create", { operationId: "create-1" }],
  ["coding_task_create", { message: "x".repeat(8193) }],
  ["coding_task_create", { message: "é".repeat(4097) }],
  ["coding_task_create", { expectedRevision: "HEAD" }],
  ["coding_task_create", { sandbox: "danger-full-access" }],
  ["coding_task_message", { taskId: "t-short" }],
  ["coding_task_stop", { dispatchId: undefined }],
  ["coding_task_list", { limit: 51 }],
])("%s refuses %j before any request", async (tool, change) => {
  const selected = await mcp();
  const args = calls.find(([name]) => name === tool)![2];
  expect((await selected.call(tool, { ...args, ...change })).isError).toBe(
    true,
  );
  expect(selected.sent).toEqual([]);
});

it("reads the current turn's result only when asked", async () => {
  const selected = await mcp();
  const plain = await selected.call("coding_task_status", { taskId });
  expect(plain.content.data).not.toHaveProperty("result");
  expect(selected.sent).toHaveLength(1);
  const full = await selected.call("coding_task_status", {
    taskId,
    includeResult: true,
  });
  expect(full.content.data).toMatchObject({
    row: { taskId },
    result: { dispatchId: createdBy, text: "PRIVATE result" },
  });
  expect(
    selected.sent.slice(1).map((sent) => [sent.method, sent.body]),
  ).toEqual([
    ["task.handoff.status", { taskId }],
    ["task.handoff.result", { taskId, dispatchId: createdBy }],
  ]);
  expect(JSON.stringify(selected.record.mock.calls)).not.toContain("PRIVATE");

  const unstarted = await mcp(every, (out) => {
    delete out.data!.row?.dispatchId;
    return out;
  });
  const none = await unstarted.call("coding_task_status", {
    taskId,
    includeResult: true,
  });
  expect(none.isError).toBe(false);
  expect(unstarted.sent).toHaveLength(1);
  expect(none.content.data).toMatchObject({
    resultUnavailable: { status: "refused", code: "TASK_STATE_REFUSED" },
  });
});

it.each([
  [
    "crossed",
    (out: Answer) => (out.data!.taskId = otherTask),
    { status: "unknown", code: "TASK_OBSERVATION_UNKNOWN" },
  ],
  [
    "refused",
    (out: Answer) => {
      out.status = "refused";
      out.code = "TASK_TURN_STALE";
      delete out.data;
    },
    { status: "refused", code: "TASK_TURN_STALE" },
  ],
])(
  "keeps the status it read when the result read is %s",
  async (_name, alter, unavailable) => {
    const selected = await mcp(every, (out, sent) => {
      if (sent.method === "task.handoff.result") alter(out);
      return out;
    });
    const checked = await selected.call("coding_task_status", {
      taskId,
      includeResult: true,
    });
    expect(checked.isError).toBe(false);
    expect(checked.content).toMatchObject({
      status: "ok",
      requestId: selected.sent[0]!.options.id,
      data: {
        row,
        capabilities,
        resultUnavailable: unavailable,
      },
    });
    expect(checked.content.data).not.toHaveProperty("result");
    expect(
      selected.coding.find((tool) => tool.name === "coding_task_status")!
        .description,
    ).toContain("resultUnavailable");
  },
);

const evidence = {
  reportedCommands: [{ reportedExitCode: 0 }, {}],
  commandCount: 2,
  reportedPaths: [{ path: "src/a.ts" }],
  unnamedPathCount: 0,
  fileChangeCount: 1,
  failedFileChangeCount: 0,
  otherCount: 0,
  gaps: [{ kind: "history_completeness" }],
};

it.each([
  { evidenceState: "read", evidence },
  { evidenceState: "unreadable" },
  { evidenceState: "turn_not_seen_ended" },
])(
  "asks for evidence only when asked and passes on that it was $evidenceState",
  async (told) => {
    const selected = await mcp(every, (out, sent) => {
      if (sent.body.includeEvidence)
        Object.assign(out.data as Body, structuredClone(told));
      return out;
    });
    const out = await selected.call("coding_task_status", {
      taskId,
      includeEvidence: true,
    });
    expect(out.content).toMatchObject({ status: "ok", data: told });
    await selected.call("coding_task_status", {
      taskId,
      includeEvidence: false,
    });
    expect(selected.sent.map((sent) => sent.body)).toEqual([
      { taskId, includeEvidence: true },
      { taskId },
    ]);
    expect(JSON.stringify(selected.record.mock.calls)).not.toContain(
      "src/a.ts",
    );
  },
);

it.each(effectCalls)(
  "%s answers unknown while the same operation ID is still in flight",
  async (tool, _method, args) => {
    // What SocketConnectorClient throws for a repeat of a pending operation.
    const selected = await mcp(every, () => {
      throw new BridgeError("refused", "duplicate_operation_id");
    });
    const out = await selected.call(tool, args);
    expect(out.content).toMatchObject({
      status: "unknown",
      code: "TASK_OUTCOME_UNKNOWN",
      operationId,
    });
    expect(selected.onEffectUnknown).toHaveBeenCalledTimes(1);
  },
);

it.each(
  calls.filter(
    ([, method]) =>
      method === "task.handoff.operation" ||
      (effects as string[]).includes(method),
  ),
)("%s leaves the worker's text to the status", async (tool, _method, args) => {
  const selected = await mcp(every, (out) => {
    const data = out.data as { receipt: object };
    data.receipt = { ...data.receipt, result: "PRIVATE worker text" };
    return out;
  });
  const out = await selected.call(tool, args);
  expect(out.content.data).toHaveProperty("receipt.state");
  expect(out.content.data).not.toHaveProperty("receipt.result");
  expect(JSON.stringify(out.content)).not.toContain("PRIVATE worker text");
});

const alterations: readonly (readonly [
  string,
  string,
  (out: Answer) => void,
])[] = [
  ["another request", "coding_task_create", (o) => (o.requestId = "other")],
  ["another context", "coding_task_create", (o) => (o.context = {})],
  ["another operation", "coding_task_stop", (o) => (o.operationId = "other")],
  [
    "a read with an operation",
    "coding_task_list",
    (o) => (o.operationId = operationId),
  ],
  ["no data", "coding_task_create", (o) => delete o.data],
  ["an extra field", "coding_task_create", (o) => (o.data!.note = "x")],
  ["a code on success", "coding_task_create", (o) => (o.code = "TASK_INVALID")],
  [
    "a refusal without code",
    "coding_task_create",
    (o) => (o.status = "refused"),
  ],
  [
    "a refusal beside a started turn",
    "coding_task_create",
    (o) => ((o.status = "refused"), (o.code = "TASK_STATE_REFUSED")),
  ],
  [
    "success without acceptance",
    "coding_task_create",
    (o) => (o.data!.accepted = false),
  ],
  [
    "a foreign turn",
    "coding_task_create",
    (o) => (o.data!.dispatchId = createdBy),
  ],
  [
    "the old turn",
    "coding_task_continue",
    (o) => (o.data!.dispatchId = createdBy),
  ],
  [
    "another turn",
    "coding_task_message",
    (o) => (o.data!.dispatchId = operationId),
  ],
  ["another task", "coding_task_continue", (o) => (o.data!.taskId = otherTask)],
  ["another task", "coding_task_message", (o) => (o.data!.taskId = otherTask)],
  ["another task", "coding_task_stop", (o) => (o.data!.taskId = otherTask)],
  [
    "a stop not requested",
    "coding_task_stop",
    (o) => (o.data!.requested = false),
  ],
  [
    "another task",
    "coding_task_status",
    (o) => (o.data!.row!.taskId = otherTask),
  ],
  [
    "another operation",
    "coding_task_operation_read",
    (o) => (o.data!.operationId = createdBy),
  ],
  [
    "more rows than asked",
    "coding_task_list",
    (o) => o.data!.rows!.push({ ...row, taskId: otherTask }),
  ],
];
it.each(alterations)(
  "reads %s from %s as unknown",
  async (_name, tool, change) => {
    const selected = await mcp(every, (out) => {
      change(out);
      return out;
    });
    const [, method, args] = calls.find(([name]) => name === tool)!;
    const out = await selected.call(tool, args);
    const effect = (effects as string[]).includes(method);
    expect(out.isError).toBe(true);
    expect(out.content).toMatchObject({
      status: "unknown",
      code: effect ? "TASK_OUTCOME_UNKNOWN" : "TASK_OBSERVATION_UNKNOWN",
      retry: "never",
    });
    expect(out.content).not.toHaveProperty("data");
    expect(selected.sent).toHaveLength(1);
    expect(selected.onEffectUnknown).toHaveBeenCalledTimes(effect ? 1 : 0);
  },
);

it.each(effectCalls)(
  "%s never sends a lost effect again",
  async (tool, _method, args) => {
    for (const lost of [
      new BridgeError("unknown", "response_timeout"),
      Error("PRIVATE transport detail"),
    ]) {
      const selected = await mcp(every, () => {
        throw lost;
      });
      const out = await selected.call(tool, args);
      expect(out.content).toMatchObject({
        status: "unknown",
        code:
          lost instanceof BridgeError
            ? "response_timeout"
            : "TASK_OUTCOME_UNKNOWN",
        operationId,
        retry: "never",
      });
      expect(JSON.stringify(out.content)).not.toContain("PRIVATE");
      expect(selected.sent).toHaveLength(1);
      expect(selected.onEffectUnknown).toHaveBeenCalledTimes(1);
    }
  },
);

// The envelope Go gives a receipt may say "ok": the receipt decides.
it.each([
  ["ok", "outcome_unknown", "unknown", "TASK_OUTCOME_UNKNOWN"],
  ["unknown", "outcome_unknown", "unknown", "TASK_UNAVAILABLE"],
  ["refused", "outcome_unknown", "unknown", "TASK_UNAVAILABLE"],
  ["ok", "refused", "refused", "TASK_REVISION_CHANGED"],
  ["refused", "refused", "refused", "TASK_UNAVAILABLE"],
  ["unknown", "refused", "unknown", "TASK_UNAVAILABLE"],
])(
  "keeps the certainty of a %s answer with a %s receipt",
  async (wire, state, status, code) => {
    const selected = await mcp(every, (out) => {
      out.status = wire;
      if (wire !== "ok") out.code = "TASK_UNAVAILABLE";
      out.data!.receipt = {
        ...unknownReceipt,
        state,
        code: state === "refused" ? "TASK_REVISION_CHANGED" : "",
      };
      return out;
    });
    const out = await selected.call("coding_task_create", effectCalls[0]![2]);
    // The task ID stays readable, so the caller can look without sending again.
    expect(out.content).toMatchObject({
      status,
      code,
      operationId,
      data: { taskId, receipt: { state } },
    });
    expect(selected.sent).toHaveLength(1);
    expect(selected.onEffectUnknown).toHaveBeenCalledTimes(
      status === "unknown" ? 1 : 0,
    );
  },
);

it("passes a refusal through and returns a stored unknown receipt as read data", async () => {
  const refused = await mcp(every, (out) => {
    delete out.data;
    return { ...out, status: "refused", code: "TASK_NOT_FOUND" };
  });
  expect(
    (await refused.call("coding_task_status", { taskId })).content,
  ).toMatchObject({ status: "refused", code: "TASK_NOT_FOUND" });

  const selected = await mcp();
  const read = await selected.call("coding_task_operation_read", {
    operationId,
  });
  expect(read.content).toMatchObject({
    status: "ok",
    data: { accepted: true, receipt: { state: "outcome_unknown" } },
  });
});

it("refuses a method the backend did not name without a request", async () => {
  const peer = port();
  const see = handoffBridge(peer, identity(reads))!;
  const out = await see.effect(
    "task.handoff.stop",
    { taskId, dispatchId: createdBy },
    operationId,
    { requestId: "call", context },
  );
  expect(out).toMatchObject({
    status: "refused",
    code: "connector_method_unsupported",
  });
  expect(peer.sent).toEqual([]);
});

it("sends bodies the wire shapes accept", async () => {
  const selected = await mcp();
  for (const [tool, , args] of effectCalls) await selected.call(tool, args);
  const shapes = [
    "TaskHandoffCreate",
    "TaskHandoffFollow",
    "TaskHandoffFollow",
    "TaskHandoffStop",
  ];
  expect(
    selected.sent.map((sent, index) =>
      validate(shapes[index]!, sent.body as Json),
    ),
  ).toEqual([true, true, true, true]);
});
// Only where no byte of it was written to Go's socket.
it.each([
  new RequestNotSentError(),
  new BridgeError("unavailable", "connector_unavailable"),
])(
  "says that nothing was done for a task call never sent (%s)",
  async (error) => {
    const selected = await mcp(every, () => {
      throw error;
    });
    const created = await selected.call(
      "coding_task_create",
      effectCalls[0]![2],
    );
    expect(created.content).toMatchObject({
      status: "refused",
      code: error.code,
    });
    const read = await selected.call("coding_task_status", { taskId });
    expect(read.content).toMatchObject({
      status: "unavailable",
      code: error.code,
    });
    expect(selected.onEffectUnknown).not.toHaveBeenCalled();
  },
);

it("withholds the status if the task grant expires before the result", async () => {
  let now = 0;
  const expires = 1;
  const selected = await mcp(every, (out, sent) => {
    if (sent.method === "task.handoff.status") now = expires;
    if (sent.method === "task.handoff.result" && now >= expires) {
      out.status = "unavailable";
      out.code = "TASK_UNAVAILABLE";
      delete out.data;
    }
    return out;
  });
  const checked = await selected.call("coding_task_status", {
    taskId,
    includeResult: true,
  });
  expect(selected.sent).toHaveLength(2);
  expect(checked.content).toMatchObject({
    status: "unavailable",
    code: "TASK_UNAVAILABLE",
    requestId: selected.sent[0]!.options.id,
  });
  expect(checked.content).not.toHaveProperty("data");
});
