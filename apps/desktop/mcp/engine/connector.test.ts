import { EventEmitter } from "node:events";
import { createConnection } from "node:net";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Client } from "../../bridge/client.ts";
import {
  BridgeError,
  HealthObservationExpiredError,
  PollingObservationExpiredError,
  RequestNotSentError,
} from "../../bridge/errors.ts";
import { ComputerBridge } from "./computer.ts";
import { ConnectorProcessBridge, connectorProcessMethods } from "./process.ts";
import { SocketConnectorClient, type ConnectorSocket } from "./connector.ts";
import { ConnectorVerificationBridge } from "../../bridge/computer/verification.ts";
import { Decoder, frame, parseJSON } from "../../bridge/frame.ts";
import {
  maxFrameBytes,
  protocolMajor,
  protocolMinor,
  type ComputerConnectorEndpoint,
  type ComputerConnectorHealthRequest,
  type ComputerConnectorHealthState,
  type Identity,
  type Json,
  type Request,
} from "../../bridge/wire.ts";

// Every connection is an in-memory double. These tests do not qualify native
// sockets, endpoint protection, peer credentials, module authority or activation.
vi.mock("node:net", () => ({ createConnection: vi.fn() }));

class MemorySocket extends EventEmitter implements ConnectorSocket {
  destroyed = false;
  writable = true;
  writableLength = 0;
  writes: Buffer[] = [];
  acceptWrites = true;
  writeFailure = false;
  onWrite: ((bytes: Buffer) => void) | undefined;
  // Caller IDs never reach the wire: each request carries the next sequenced
  // wire ID. Fixture replies name requests by caller ID; receive() swaps in
  // the wire ID that request was sent under. Unknown IDs pass unchanged.
  readonly wireIds = new Map<string, string>();
  write(bytes: Uint8Array): boolean {
    const copy = Buffer.from(bytes);
    this.writes.push(copy);
    if (this.writeFailure) throw Error("private fixture transport detail");
    this.onWrite?.(copy);
    return this.acceptWrites;
  }
  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.writable = false;
    this.emit("close");
  }
  receive(value: unknown): void {
    this.emit("data", frame(this.toWire(value)));
  }
  toWire(value: unknown): unknown {
    if (value === null || typeof value !== "object" || !("id" in value))
      return value;
    const wire = this.wireIds.get(value.id as string);
    if (wire === undefined) return value;
    const result = (value as { result?: Record<string, unknown> }).result;
    return {
      ...value,
      id: wire,
      ...(result && result.requestId === value.id
        ? { result: { ...result, requestId: wire } }
        : {}),
    };
  }
}
function endpoint(): ComputerConnectorEndpoint {
  return {
    binding: {
      buildId: "build",
      profileId: "profile",
      backendGeneration: "backend",
      runtimeId: "runtime",
      connectorGeneration: "9007199254740993",
    },
    socketPath: "/private/tmp/fixture/computer.sock",
    token: "a".repeat(64),
  };
}
const methods = [
  "computer.workspace.read",
  "computer.workspace.list",
  "computer.workspace.search",
  "computer.workspace.catalogue",
  "computer.workspace.bootstrap",
  "computer.workspace.mutation.read",
  "computer.connector.verify",
  "computer.connector.catalogueverify",
  "computer.connector.verification",
  "computer.member.join",
  "computer.member.leave",
  "computer.member.observe",
];
const effectMethods = ["computer.workspace.write", "computer.workspace.edit"];
function identity(): Identity {
  return {
    protocolMajor,
    protocolMinor,
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    maxFrameBytes,
    capabilities: ["core.status", ...methods, ...effectMethods],
  };
}
const context = { profileId: "profile", backendGeneration: "backend" };
function decode(bytes: Buffer): unknown {
  expect(bytes.readUInt32BE()).toBe(bytes.length - 4);
  return parseJSON(bytes.subarray(4).toString("utf8"));
}
function requestAt(
  socket: MemorySocket,
  index = socket.writes.length - 1,
): Request {
  return decode(socket.writes[index]!) as Request;
}
function response(id: string, data: Json = {}): object {
  return {
    jsonrpc: "2.0",
    id,
    result: { status: "ok", requestId: id, context, data },
  };
}
function effectResponse(
  id: string,
  operationId: string,
  status: "ok" | "refused" | "unknown" | "unavailable" | "unsupported" = "ok",
) {
  return {
    jsonrpc: "2.0",
    id,
    result: { status, requestId: id, operationId, context, data: {} },
  };
}
const clients: SocketConnectorClient[] = [];
function fixture(selected = endpoint()) {
  const socket = new MemorySocket();
  const factory = vi.fn(() => socket);
  const client = new SocketConnectorClient(selected, factory);
  const request = client.request.bind(client);
  client.request = (method, body, options = {}) => {
    const before = socket.writes.length;
    const result = request(method, body, options);
    if (options.id !== undefined && socket.writes.length > before)
      socket.wireIds.set(options.id, requestAt(socket).id);
    return result;
  };
  clients.push(client);
  return { socket, factory, client };
}
function opening(f = fixture(), timeoutMs = 1000) {
  const connected = f.client.connect(timeoutMs);
  f.socket.emit("connect");
  return { ...f, connected };
}
async function ready(selectedIdentity = identity()) {
  const f = opening();
  f.socket.receive(endpoint().binding);
  f.socket.receive(
    response(requestAt(f.socket).id, selectedIdentity as unknown as Json),
  );
  await f.connected;
  return f;
}
function error(state: string, code: string) {
  return { state, code, message: code };
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.clearAllMocks();
});
afterEach(async () => {
  for (const client of clients.splice(0)) await client.close();
  expect(vi.getTimerCount()).toBe(0);
  vi.useRealTimers();
});

it("uses the selected Unix factory once, exact hello ACK, then canonical handshake", async () => {
  const f = opening();
  expect(f.factory).toHaveBeenCalledExactlyOnceWith(endpoint().socketPath);
  expect(decode(f.socket.writes[0]!)).toEqual({
    binding: endpoint().binding,
    token: endpoint().token,
  });
  expect(f.socket.writes).toHaveLength(1);
  expect(() => f.client.verifiedContext).toThrow("handshake_required");
  await expect(f.client.request(methods[0]!, {})).rejects.toMatchObject(
    error("unavailable", "handshake_required"),
  );
  await expect(f.client.connect()).rejects.toMatchObject(
    error("refused", "connector_already_used"),
  );
  const ack = frame(endpoint().binding);
  for (const byte of ack) f.socket.emit("data", Buffer.from([byte]));
  const handshake = requestAt(f.socket);
  expect(handshake).toEqual({
    jsonrpc: "2.0",
    id: expect.any(String),
    method: "core.handshake",
    params: {
      body: {
        protocolMajor,
        protocolMinor,
        buildId: "build",
        profileId: "profile",
      },
    },
  });
  const bytes = frame(response(handshake.id, identity() as unknown as Json));
  f.socket.emit("data", bytes.subarray(0, 7));
  f.socket.emit("data", bytes.subarray(7));
  const verified = await f.connected;
  expect(verified).toEqual(identity());
  expect(Object.isFrozen(verified)).toBe(true);
  expect(Object.isFrozen(verified.capabilities)).toBe(true);
  expect(f.client.verifiedContext).toEqual(context);
  expect(Object.isFrozen(f.client.verifiedContext)).toBe(true);
});

it("defaults to net.createConnection({path}) without any child abstraction", async () => {
  const socket = new MemorySocket();
  vi.mocked(createConnection).mockReturnValueOnce(
    socket as unknown as ReturnType<typeof createConnection>,
  );
  const client = new SocketConnectorClient(endpoint());
  clients.push(client);
  const connected = client.connect();
  const rejected = expect(connected).rejects.toMatchObject(
    error("unavailable", "connector_closed"),
  );
  expect(createConnection).toHaveBeenCalledExactlyOnceWith({
    path: endpoint().socketPath,
  });
  await client.close();
  await rejected;
});

it("snapshots the constructor endpoint and never exposes it in a public DTO", async () => {
  const selected = endpoint();
  const f = fixture(selected);
  const mutable = selected as {
    binding: { buildId: string };
    socketPath: string;
    token: string;
  };
  mutable.binding.buildId = "changed";
  mutable.socketPath = "/private/tmp/other.sock";
  mutable.token = "b".repeat(64);
  const opened = opening(f);
  expect(decode(f.socket.writes[0]!)).toEqual({
    binding: endpoint().binding,
    token: endpoint().token,
  });
  expect(f.factory).toHaveBeenCalledExactlyOnceWith(endpoint().socketPath);
  expect(JSON.stringify(f.client)).not.toContain(endpoint().token);
  expect(JSON.stringify(f.client)).not.toContain(endpoint().socketPath);
  const rejected = expect(opened.connected).rejects.toMatchObject(
    error("unavailable", "connector_closed"),
  );
  await f.client.close();
  await rejected;
});

it.each([
  null,
  {},
  { ...endpoint(), token: "auth secret" },
  { ...endpoint(), socketPath: "relative.sock" },
  { ...endpoint(), socketPath: "/private/tmp/\0socket" },
  { ...endpoint(), socketPath: "/" + "a".repeat(100) },
  {
    ...endpoint(),
    binding: {
      ...endpoint().binding,
      connectorGeneration: "18446744073709551616",
    },
  },
  { ...endpoint(), extra: true },
])("rejects malformed endpoint %# before invoking a factory", (selected) => {
  const factory = vi.fn();
  expect(
    () =>
      new SocketConnectorClient(selected as ComputerConnectorEndpoint, factory),
  ).toThrow("invalid_connector_endpoint");
  expect(factory).not.toHaveBeenCalled();
});

it.each(Object.keys(endpoint().binding))(
  "rejects a crossed ACK %s before core dispatch",
  async (field) => {
    const f = opening();
    const rejected = expect(f.connected).rejects.toMatchObject(
      error("refused", "crossed_connector_ack"),
    );
    f.socket.receive({
      ...endpoint().binding,
      [field]: field === "connectorGeneration" ? "9007199254740994" : "other",
    });
    await rejected;
    expect(f.socket.writes).toHaveLength(1);
    expect(f.socket.destroyed).toBe(true);
  },
);

it.each([
  {},
  { ...endpoint().binding, token: endpoint().token },
  { ...endpoint().binding, connectorGeneration: 1 },
  { ...endpoint().binding, operationId: "op" },
])("rejects non-exact ACK shape %#", async (ack) => {
  const f = opening();
  const rejected = expect(f.connected).rejects.toMatchObject(
    error("refused", "invalid_connector_ack"),
  );
  f.socket.receive(ack);
  await rejected;
  expect(f.socket.writes).toHaveLength(1);
});

it.each([
  ["buildId", "other"],
  ["profileId", "other"],
  ["backendGeneration", "other"],
  // A protocol 1.0 backend (unsequenced requests) is a different major.
  ["protocolMajor", 1],
  ["protocolMajor", 3],
  ["protocolMinor", 1],
  ["maxFrameBytes", 8192],
])("requires exact handshake identity %s", async (field, value) => {
  const f = opening();
  f.socket.receive(endpoint().binding);
  const rejected = expect(f.connected).rejects.toMatchObject(
    error("refused", "wrong_backend_identity"),
  );
  f.socket.receive(
    response(requestAt(f.socket).id, {
      ...identity(),
      [field]: value,
    } as unknown as Json),
  );
  await rejected;
  expect(() => f.client.verifiedContext).toThrow("connector_unavailable");
  expect(f.socket.destroyed).toBe(true);
});

it("rejects invalid identity and crossed handshake result context", async () => {
  for (const crossed of [false, true]) {
    const f = opening();
    f.socket.receive(endpoint().binding);
    const id = requestAt(f.socket).id;
    const rejected = expect(f.connected).rejects.toMatchObject(
      error(
        crossed ? "unknown" : "refused",
        crossed ? "crossed_response_context" : "invalid_backend_identity",
      ),
    );
    f.socket.receive({
      jsonrpc: "2.0",
      id,
      result: {
        status: "ok",
        requestId: id,
        context: crossed ? { ...context, backendGeneration: "other" } : context,
        data: crossed ? identity() : {},
      },
    });
    await rejected;
  }
});

it("implements the real Client.request signature and ComputerBridge list composition", async () => {
  const f = await ready();
  const transport: Pick<Client, "request"> = f.client;
  const bridge = new ComputerBridge(transport);
  const body = {
    ownerId: "owner",
    sessionId: "session",
    taskId: "task",
    taskEpoch: "9007199254740993",
    participantId: "participant",
    turnId: "turn",
    generation: "18446744073709551615",
    callId: "call",
    workspaceId: "workspace",
    relativePath: ".",
  };
  const result = bridge.list(body, { requestId: "list", context });
  expect(requestAt(f.socket)).toEqual({
    jsonrpc: "2.0",
    // The second request on this stream, after the handshake.
    id: expect.stringMatching(/^desktop-call:[0-9a-f-]{36}:2$/u),
    method: "computer.workspace.list",
    params: { context, body },
  });
  f.socket.receive(
    response("list", {
      ...body,
      entries: ["AGENTS.md", "folder/"],
      truncated: false,
    }),
  );
  await expect(result).resolves.toEqual({
    status: "ok",
    requestId: "list",
    context,
    data: { ...body, entries: ["AGENTS.md", "folder/"], truncated: false },
  });
});

it.each(methods)(
  "permits only named read route %s with exact IDs",
  async (method) => {
    const f = await ready();
    const result = f.client.request(method, {}, { id: "read" });
    expect(requestAt(f.socket).params).toEqual({ context, body: {} });
    f.socket.receive(response("read"));
    await expect(result).resolves.toMatchObject({
      status: "ok",
      requestId: "read",
    });
  },
);

it.each([
  "core.handshake",
  "core.status",
  "computer.settings.document.publish",
  "computer.settings.list",
  "task.create",
  "unknown",
])("withholds route %s without a write", async (method) => {
  const f = await ready();
  const count = f.socket.writes.length;
  await expect(
    f.client.request(method, {}, { operationId: "op" }),
  ).rejects.toMatchObject(error("unsupported", "connector_method_unsupported"));
  expect(f.socket.writes).toHaveLength(count);
});

it.each(methods)("forbids operation IDs on read route %s", async (method) => {
  const f = await ready();
  const count = f.socket.writes.length;
  await expect(
    f.client.request(method, {}, { operationId: "op" }),
  ).rejects.toMatchObject(error("refused", "connector_operation_id_forbidden"));
  expect(f.socket.writes).toHaveLength(count);
});

it.each(effectMethods)(
  "requires a caller-selected valid operation ID on %s before submission",
  async (method) => {
    const f = await ready();
    const count = f.socket.writes.length;
    for (const operationId of [
      undefined,
      "",
      "bad id",
      "-op",
      "x".repeat(129),
      "op\0",
      "op\n",
      "op\ud800",
      null,
      1,
    ]) {
      await expect(
        f.client.request(method, {}, { operationId: operationId as string }),
      ).rejects.toMatchObject(
        error("refused", "connector_operation_id_required"),
      );
    }
    expect(f.socket.writes).toHaveLength(count);
    const operationId = "a".repeat(128);
    const pending = f.client.request(method, {}, { id: "valid", operationId });
    expect(requestAt(f.socket).params.operationId).toBe(operationId);
    f.socket.receive(effectResponse("valid", operationId));
    await expect(pending).resolves.toMatchObject({ operationId });
  },
);

it.each(effectMethods)(
  "sends and correlates the outer operation ID on every %s outcome",
  async (method) => {
    const f = await ready();
    let unknownSeen = false;
    for (const status of [
      "ok",
      "refused",
      "unknown",
      "unavailable",
      "unsupported",
    ] as const) {
      const id = `request-${status}`;
      const operationId = `caller/${status}:op`;
      const body = { operationId: "untrusted-body-operation" };
      const pending = f.client.request(method, body, { id, operationId });
      expect(requestAt(f.socket)).toEqual({
        jsonrpc: "2.0",
        id: f.socket.wireIds.get(id),
        method,
        params: { context, body, operationId },
      });
      // A live operation ID cannot be submitted twice; after settlement the
      // module-owned operation store is its fence, not a client history.
      const count = f.socket.writes.length;
      await expect(
        f.client.request(method, body, { id: `new-${id}`, operationId }),
      ).rejects.toMatchObject(error("refused", "duplicate_operation_id"));
      expect(f.socket.writes).toHaveLength(count);
      const ack = effectResponse(id, operationId, status);
      f.socket.receive(ack);
      await expect(pending).resolves.toEqual(ack.result);
      unknownSeen ||= status === "unknown";
      expect(f.client.hasUnresolvedEffect).toBe(unknownSeen);
    }
  },
);

it.each(["ok", "refused", "unknown", "unavailable", "unsupported"] as const)(
  "observes only an unresolved original effect for returned %s",
  async (status) => {
    const f = await ready();
    const pending = f.client.request(
      effectMethods[0]!,
      {},
      {
        id: "effect",
        operationId: "original",
      },
    );
    f.socket.receive(effectResponse("effect", "original", status));
    await pending;
    expect(f.client.hasUnresolvedEffect).toBe(status === "unknown");
    await f.client.close();
    expect(f.client.terminal?.submittedEffectCount).toBe(0);
    expect(f.client.hasUnresolvedEffect).toBe(status === "unknown");
    expect(f.socket.writes).toHaveLength(3);
  },
);

it("keeps backend outcome_unknown sticky after pending removal and later known result bytes", async () => {
  const f = await ready();
  const pending = f.client.request(
    effectMethods[0]!,
    {},
    {
      id: "effect",
      operationId: "original",
    },
  );
  f.socket.receive({
    ...effectResponse("effect", "original"),
    result: {
      ...effectResponse("effect", "original").result,
      data: { phase: "outcome_unknown" },
    },
  });
  await pending;
  expect(f.client.hasUnresolvedEffect).toBe(true);
  const read = f.client.request(
    "computer.workspace.mutation.read",
    {},
    { id: "known-read" },
  );
  f.socket.receive(response("known-read", { phase: "completed" }));
  await read;
  // Read-only reconciliation cannot clear the original caller's UNKNOWN.
  expect(f.client.hasUnresolvedEffect).toBe(true);
  await f.client.close();
  expect(f.client.terminal).toMatchObject({
    submittedPendingCount: 0,
    submittedEffectCount: 0,
  });
  expect(f.client.hasUnresolvedEffect).toBe(true);
  expect(f.socket.writes).toHaveLength(4);
});

it("does not turn a read-only UNKNOWN or unsent effect into an unresolved submitted effect", async () => {
  const f = await ready();
  const read = f.client.request(methods[0]!, {}, { id: "read" });
  f.socket.receive({
    ...response("read"),
    result: {
      status: "unknown",
      requestId: "read",
      context,
      code: "READ_UNKNOWN",
    },
  });
  await read;
  f.socket.writableLength = maxFrameBytes + 4;
  await expect(
    f.client.request(
      effectMethods[0]!,
      {},
      {
        id: "unsent",
        operationId: "original",
      },
    ),
  ).rejects.toBeInstanceOf(RequestNotSentError);
  await f.client.close();
  expect(f.client.hasUnresolvedEffect).toBe(false);
  expect(f.client.terminal?.submittedEffectCount).toBe(0);
  expect(f.socket.writes).toHaveLength(3);
});

it("never resubmits a pending operation under another request ID or effect method", async () => {
  const f = await ready();
  const pending = f.client.request(
    effectMethods[0]!,
    {},
    { id: "write", operationId: "op" },
  );
  for (const id of ["write", "edit"]) {
    await expect(
      f.client.request(effectMethods[1]!, {}, { id, operationId: "op" }),
    ).rejects.toMatchObject(error("refused", "duplicate_operation_id"));
  }
  expect(f.socket.writes).toHaveLength(3);
  f.socket.receive(effectResponse("write", "op"));
  await pending;
});

it("correlates concurrent effects received out of order", async () => {
  const f = await ready();
  const a = f.client.request(
    effectMethods[0]!,
    {},
    { id: "a", operationId: "op-a" },
  );
  const b = f.client.request(
    effectMethods[1]!,
    {},
    { id: "b", operationId: "op-b" },
  );
  f.socket.emit(
    "data",
    Buffer.concat([
      frame(f.socket.toWire(effectResponse("b", "op-b"))),
      frame(f.socket.toWire(effectResponse("a", "op-a"))),
    ]),
  );
  await expect(a).resolves.toMatchObject({
    requestId: "a",
    operationId: "op-a",
  });
  await expect(b).resolves.toMatchObject({
    requestId: "b",
    operationId: "op-b",
  });
});

it.each([
  "missing",
  "crossed",
  "invalid",
  "request",
  "context",
  "fault",
  "malformed",
])("leaves both effects unknown and stops on a %s effect ACK", async (kind) => {
  const f = await ready();
  const a = f.client.request(
    effectMethods[0]!,
    {},
    { id: "a", operationId: "op-a" },
  );
  const b = f.client.request(
    effectMethods[1]!,
    {},
    { id: "b", operationId: "op-b" },
  );
  const rejectedA = expect(a).rejects.toMatchObject({ state: "unknown" });
  const rejectedB = expect(b).rejects.toMatchObject({ state: "unknown" });
  const ack = effectResponse(
    "a",
    kind === "crossed" ? "op-b" : kind === "invalid" ? "" : "op-a",
  );
  const { operationId: _omitted, ...withoutOperation } = ack.result;
  f.socket.receive(
    kind === "fault"
      ? {
          jsonrpc: "2.0",
          id: "a",
          error: { code: -32602, message: "private peer detail" },
        }
      : {
          ...ack,
          result:
            kind === "missing"
              ? withoutOperation
              : {
                  ...ack.result,
                  ...(kind === "request" ? { requestId: "b" } : {}),
                  ...(kind === "context"
                    ? { context: { ...context, backendGeneration: "other" } }
                    : {}),
                  ...(kind === "malformed" ? { unexpected: true } : {}),
                },
        },
  );
  await rejectedA;
  await rejectedB;
  expect(f.client.hasUnresolvedEffect).toBe(true);
  expect(f.client.terminal).toMatchObject({
    submittedPendingCount: 2,
    submittedEffectCount: 2,
  });
  expect(f.socket.destroyed).toBe(true);
  await expect(f.client.connect()).rejects.toMatchObject(
    error("refused", "connector_already_used"),
  );
  expect(f.factory).toHaveBeenCalledTimes(1);
  expect(f.socket.writes).toHaveLength(4);
});

it("forbids operation IDs in the handshake outcome", async () => {
  const f = opening();
  f.socket.receive(endpoint().binding);
  expect(requestAt(f.socket).params).not.toHaveProperty("operationId");
  const rejected = expect(f.connected).rejects.toMatchObject(
    error("unknown", "crossed_response_context"),
  );
  f.socket.receive({
    ...effectResponse(requestAt(f.socket).id, "op"),
    result: {
      ...effectResponse(requestAt(f.socket).id, "op").result,
      data: identity(),
    },
  });
  await rejected;
  expect(f.socket.destroyed).toBe(true);
});

it("retains submitted operation IDs through backpressure without consuming unsent ones", async () => {
  const f = await ready();
  f.socket.acceptWrites = false;
  const first = f.client.request(
    effectMethods[0]!,
    {},
    { id: "first", operationId: "op-first" },
  );
  await expect(
    f.client.request(
      effectMethods[1]!,
      {},
      { id: "duplicate", operationId: "op-first" },
    ),
  ).rejects.toMatchObject(error("refused", "duplicate_operation_id"));
  await expect(
    f.client.request(
      effectMethods[1]!,
      {},
      { id: "not-sent", operationId: "op-next" },
    ),
  ).rejects.toBeInstanceOf(RequestNotSentError);
  expect(f.socket.writes).toHaveLength(3);
  f.socket.receive(effectResponse("first", "op-first"));
  await first;
  f.socket.acceptWrites = true;
  f.socket.emit("drain");
  const next = f.client.request(
    effectMethods[1]!,
    {},
    { id: "not-sent", operationId: "op-next" },
  );
  f.socket.receive(effectResponse("not-sent", "op-next"));
  await expect(next).resolves.toMatchObject({ operationId: "op-next" });
  expect(f.socket.writes).toHaveLength(4);
});

it.each(["error", "end", "close", "write-throw", "timeout", "client-close"])(
  "keeps a submitted effect unknown on %s without retry or reconnect",
  async (event) => {
    const f = await ready();
    if (event === "write-throw") f.socket.writeFailure = true;
    const pending = f.client.request(
      effectMethods[0]!,
      {},
      { id: "write", operationId: "op", timeoutMs: 20 },
    );
    const rejected = expect(pending).rejects.toMatchObject({
      state: "unknown",
    });
    if (event === "timeout") await vi.advanceTimersByTimeAsync(20);
    else if (event === "client-close") await f.client.close();
    else if (event !== "write-throw") f.socket.emit(event);
    await rejected;
    expect(f.client.hasUnresolvedEffect).toBe(true);
    expect(f.client.terminal).toMatchObject({
      submittedPendingCount: 1,
      submittedEffectCount: 1,
    });
    f.socket.receive(effectResponse("write", "op")); // A late ACK cannot recover the stream.
    await f.client.close();
    expect(f.client.hasUnresolvedEffect).toBe(true);
    await expect(
      f.client.request(
        effectMethods[1]!,
        {},
        { id: "retry", operationId: "op" },
      ),
    ).rejects.toMatchObject(error("unavailable", "connector_unavailable"));
    await expect(f.client.connect()).rejects.toMatchObject(
      error("refused", "connector_already_used"),
    );
    expect(f.factory).toHaveBeenCalledTimes(1);
    expect(f.socket.writes).toHaveLength(3);
  },
);

it("stops on a late duplicate effect ACK and leaves another submitted effect unknown", async () => {
  const f = await ready();
  const a = f.client.request(
    effectMethods[0]!,
    {},
    { id: "a", operationId: "op-a" },
  );
  f.socket.receive(effectResponse("a", "op-a"));
  await a;
  const b = f.client.request(
    effectMethods[1]!,
    {},
    { id: "b", operationId: "op-b" },
  );
  const rejected = expect(b).rejects.toMatchObject(
    error("unknown", "crossed_response_id"),
  );
  f.socket.receive(effectResponse("a", "op-a"));
  await rejected;
  expect(f.socket.destroyed).toBe(true);
  expect(f.socket.writes).toHaveLength(4);
});

it("submits more effects than the former 4096-request stream budget with constant state", async () => {
  const f = await ready();
  f.socket.onWrite = (bytes) => {
    const request = decode(bytes) as Request;
    f.socket.receive(effectResponse(request.id, request.params.operationId!));
  };
  for (let i = 0; i < 10000; i++)
    await f.client.request(
      effectMethods[i % 2]!,
      {},
      { id: `r${i}`, operationId: `op${i}` },
    );
  expect(f.socket.writes).toHaveLength(10002);
  const retained = f.client as unknown as { pending: Map<string, unknown> };
  expect(retained.pending.size).toBe(0);
  expect(requestAt(f.socket).id).toMatch(/^desktop-call:[0-9a-f-]{36}:10001$/u);
  expect(f.client.hasUnresolvedEffect).toBe(false);
});

it("accepts one slow catalogue after 2s using its bounded explicit socket deadline", async () => {
  // Real ComputerBridge → SocketConnectorClient timer with a fake socket.
  // No native Go, filesystem, app, network or production authority.
  const f = await ready();
  const selected = {
    ownerId: "owner",
    sessionId: "session",
    taskId: "task",
    taskEpoch: "9007199254740993",
    participantId: "participant",
    turnId: "turn",
    generation: "18446744073709551615",
    callId: "slow-catalogue",
  };
  const pending = new ComputerBridge(f.client).catalogue(selected, {
    requestId: "slow-catalogue",
    context,
    timeoutMs: 18_000,
  });
  const sent = requestAt(f.socket);
  expect(sent.method).toBe("computer.workspace.catalogue");
  await vi.advanceTimersByTimeAsync(2_500);
  expect(f.socket.destroyed).toBe(false);
  expect(f.client.verifiedContext).toEqual(context);
  f.socket.receive(
    response(sent.id, {
      ...selected,
      workspaces: [
        {
          workspaceId: "workspace",
          root: "/approved",
          approvedRoot: { path: "/approved", device: "1", inode: "2" },
        },
      ],
      consistency: "twice-checked current authority and physical roots",
      next: "Use the approved workspaceId.",
    }),
  );
  await expect(pending).resolves.toMatchObject({
    status: "ok",
    data: { workspaces: [{ workspaceId: "workspace" }] },
  });
  expect(
    f.socket.writes.filter(
      (bytes) =>
        (decode(bytes) as Request).method === "computer.workspace.catalogue",
    ),
  ).toHaveLength(1);

  // A call with no deadline of its own gets the same budget and terminal fence.
  const ordinary = f.client.request(
    "computer.workspace.list",
    {},
    { id: "ordinary" },
  );
  const rejected = expect(ordinary).rejects.toMatchObject(
    error("unknown", "response_timeout"),
  );
  await vi.advanceTimersByTimeAsync(18_000);
  await rejected;
  expect(f.socket.destroyed).toBe(true);
  expect(f.factory).toHaveBeenCalledTimes(1);
});

it("terminates an unanswered catalogue at its finite 18s deadline without replay", async () => {
  const f = await ready();
  const selected = {
    ownerId: "owner",
    sessionId: "session",
    taskId: "task",
    taskEpoch: "9007199254740993",
    participantId: "participant",
    turnId: "turn",
    generation: "18446744073709551615",
    callId: "bounded-catalogue",
  };
  const pending = new ComputerBridge(f.client).catalogue(selected, {
    requestId: "bounded-catalogue",
    context,
    timeoutMs: 18_000,
  });
  expect(requestAt(f.socket).method).toBe("computer.workspace.catalogue");
  const unknown = expect(pending).resolves.toMatchObject({
    status: "unknown",
    code: "response_timeout",
    retry: "never",
  });
  await vi.advanceTimersByTimeAsync(17_999);
  expect(f.socket.destroyed).toBe(false);
  await vi.advanceTimersByTimeAsync(1);
  await unknown;
  expect(f.socket.destroyed).toBe(true);
  expect(
    f.socket.writes.filter(
      (bytes) =>
        (decode(bytes) as Request).method === "computer.workspace.catalogue",
    ),
  ).toHaveLength(1);
  await expect(
    f.client.request("computer.workspace.catalogue", {}),
  ).rejects.toMatchObject(error("unavailable", "connector_unavailable"));
  expect(f.factory).toHaveBeenCalledTimes(1);
});

it("waits for Go's whole execution lease before it gives a search up", async () => {
  // The tools pass no deadline of their own: the stream's is what they get.
  const f = await ready();
  const selected = {
    ownerId: "owner",
    sessionId: "session",
    taskId: "task",
    taskEpoch: "1",
    participantId: "participant",
    turnId: "turn",
    generation: "1",
    callId: "long-search",
    workspaceId: "workspace",
    relativePath: ".",
    pattern: "needle",
  };
  const pending = new ComputerBridge(f.client).search(selected, {
    requestId: "long-search",
    context,
  });
  const sent = requestAt(f.socket);
  await vi.advanceTimersByTimeAsync(15_000);
  expect(f.socket.destroyed).toBe(false);
  const { pattern: _, ...named } = selected;
  f.socket.receive(
    response(sent.id, {
      ...named,
      pattern: "needle",
      matches: [],
      resultLimited: false,
      scanLimited: true,
    }),
  );
  await expect(pending).resolves.toMatchObject({ status: "ok" });
});

// Sends one effect with no deadline of its own, as the change bridge does.
function queuedEffect(
  f: Awaited<ReturnType<typeof ready>>,
  operationId: string,
) {
  const pending = f.client.request(effectMethods[0]!, {}, { operationId });
  return { pending, id: requestAt(f.socket).id };
}

it("lets a status observation wait behind a 12 s catalogue", async () => {
  // The core serves the observation after the catalogue, not beside it.
  const f = await ready();
  const catalogue = f.client.request("computer.workspace.catalogue", {});
  const first = requestAt(f.socket);
  const { binding } = endpoint();
  const status = new ConnectorVerificationBridge(f.client, {
    binding,
  }).observe();
  const second = requestAt(f.socket);
  await vi.advanceTimersByTimeAsync(12_000);
  f.socket.receive(response(first.id));
  f.socket.receive(response(second.id, { binding } as unknown as Json));
  await expect(catalogue).resolves.toMatchObject({ status: "ok" });
  await expect(status).resolves.toEqual({ binding });
  expect(f.socket.destroyed).toBe(false);
});

it("counts the engine's silence, not the age of a queued call", async () => {
  const f = await ready();
  const first = queuedEffect(f, "first");
  const second = queuedEffect(f, "second");
  await vi.advanceTimersByTimeAsync(15_000);
  f.socket.receive(effectResponse(first.id, "first"));
  await vi.advanceTimersByTimeAsync(5_000);
  f.socket.receive(effectResponse(second.id, "second"));
  await expect(first.pending).resolves.toMatchObject({ status: "ok" });
  await expect(second.pending).resolves.toMatchObject({ status: "ok" });
  expect(f.socket.destroyed).toBe(false);
});

it("gives a queued call up after 30 s however busy the engine stays", async () => {
  const f = await ready();
  const ahead = ["a", "b", "c"].map((name) => queuedEffect(f, name));
  const last = queuedEffect(f, "last");
  const unknown = expect(last.pending).rejects.toMatchObject(
    error("unknown", "response_timeout"),
  );
  for (const [index, name] of ["a", "b", "c"].entries()) {
    await vi.advanceTimersByTimeAsync(9_000);
    f.socket.receive(effectResponse(ahead[index]!.id, name));
    await ahead[index]!.pending;
  }
  await vi.advanceTimersByTimeAsync(2_999);
  expect(f.socket.destroyed).toBe(false);
  await vi.advanceTimersByTimeAsync(1);
  await unknown;
  expect(f.socket.destroyed).toBe(true);
});

it("does not let the answer of a later call extend an earlier one", async () => {
  const f = await ready();
  const hung = queuedEffect(f, "hung");
  const later = queuedEffect(f, "later");
  const unknown = expect(hung.pending).rejects.toMatchObject(
    error("unknown", "response_timeout"),
  );
  await vi.advanceTimersByTimeAsync(10_000);
  f.socket.receive(effectResponse(later.id, "later"));
  await later.pending;
  await vi.advanceTimersByTimeAsync(8_000);
  await unknown;
  expect(f.socket.destroyed).toBe(true);
});

it("keeps a deadline its caller named, whatever was answered before it", async () => {
  const f = await ready();
  const first = queuedEffect(f, "first");
  const named = f.client.request(methods[0]!, {}, { timeoutMs: 18_000 });
  const unknown = expect(named).rejects.toMatchObject(
    error("unknown", "response_timeout"),
  );
  await vi.advanceTimersByTimeAsync(15_000);
  f.socket.receive(effectResponse(first.id, "first"));
  await first.pending;
  await vi.advanceTimersByTimeAsync(3_000);
  await unknown;
  expect(f.socket.destroyed).toBe(true);
});

it("rejects operation IDs, invalid IDs/deadlines/body and oversized frames before writing", async () => {
  const f = await ready();
  const count = f.socket.writes.length;
  await expect(
    f.client.request(methods[0]!, {}, { operationId: "op" }),
  ).rejects.toMatchObject(error("refused", "connector_operation_id_forbidden"));
  await expect(
    f.client.request(methods[0]!, {}, { id: "bad id" }),
  ).rejects.toMatchObject(error("refused", "invalid_request"));
  for (const timeoutMs of [0, -1, NaN, Infinity, 30001]) {
    await expect(
      f.client.request(methods[0]!, {}, { timeoutMs }),
    ).rejects.toMatchObject(error("refused", "invalid_deadline"));
  }
  await expect(f.client.request(methods[0]!, NaN)).rejects.toMatchObject(
    error("refused", "invalid_request"),
  );
  await expect(
    f.client.request(methods[0]!, "x".repeat(maxFrameBytes)),
  ).rejects.toMatchObject(error("refused", "invalid_request_frame"));
  expect(f.socket.writes).toHaveLength(count);
});

it("correlates out-of-order and coalesced responses and never reuses a wire ID", async () => {
  const f = await ready();
  const a = f.client.request(methods[0]!, {}, { id: "a" });
  const b = f.client.request(methods[0]!, {}, { id: "b" });
  await expect(
    f.client.request(methods[0]!, {}, { id: "a" }),
  ).rejects.toMatchObject(error("refused", "duplicate_request_id"));
  f.socket.emit(
    "data",
    Buffer.concat([
      frame(f.socket.toWire(response("b"))),
      frame(f.socket.toWire(response("a"))),
    ]),
  );
  await expect(a).resolves.toMatchObject({ requestId: "a" });
  await expect(b).resolves.toMatchObject({ requestId: "b" });
  // A settled caller ID may be reused; its call takes the next wire sequence.
  const first = f.socket.wireIds.get("a");
  const again = f.client.request(methods[0]!, {}, { id: "a" });
  expect(requestAt(f.socket).id).toMatch(/:4$/u);
  expect(requestAt(f.socket).id).not.toBe(first);
  f.socket.receive(response("a"));
  await expect(again).resolves.toMatchObject({ requestId: "a" });
});

it.each([
  "id",
  "null-id",
  "requestId",
  "profileId",
  "backendGeneration",
  "operationId",
  "both",
  "neither",
  "event",
])("fails closed on crossed/malformed response %s", async (crossed) => {
  const f = await ready();
  const id = "request";
  const pending = f.client.request(methods[0]!, {}, { id });
  const rejected = expect(pending).rejects.toMatchObject({ state: "unknown" });
  const value = {
    jsonrpc: "2.0",
    id: crossed === "id" ? "other" : crossed === "null-id" ? null : id,
    result: {
      status: "ok",
      requestId: crossed === "requestId" ? "other" : id,
      context: {
        profileId: crossed === "profileId" ? "other" : context.profileId,
        backendGeneration:
          crossed === "backendGeneration" ? "other" : context.backendGeneration,
      },
      ...(crossed === "operationId" ? { operationId: "op" } : {}),
      data: {},
    },
    ...(crossed === "both" ? { error: { code: -1, message: "secret" } } : {}),
  };
  f.socket.receive(
    crossed === "neither"
      ? { jsonrpc: "2.0", id }
      : crossed === "event"
        ? {
            jsonrpc: "2.0",
            method: "core.event",
            params: {
              context,
              stream: "stream",
              sequence: "1",
              kind: "changed",
              data: {},
            },
          }
        : value,
  );
  await rejected;
  expect(f.socket.destroyed).toBe(true);
  await expect(f.client.request(methods[0]!, {})).rejects.toMatchObject(
    error("unavailable", "connector_unavailable"),
  );
  expect(f.factory).toHaveBeenCalledTimes(1);
});

it("suppresses raw peer fault diagnostics and retains a correlated refusal", async () => {
  const f = await ready();
  const pending = f.client.request(methods[0]!, {}, { id: "fault" });
  const rejected = expect(pending).rejects.toMatchObject(
    error("refused", "connector_protocol_refused"),
  );
  f.socket.receive({
    jsonrpc: "2.0",
    id: "fault",
    error: {
      code: -32602,
      message: endpoint().token,
      data: { auth: "private" },
    },
  });
  await rejected;
  expect(f.socket.destroyed).toBe(false);
});

it.each(["error", "end", "close", "write-throw", "timeout", "client-close"])(
  "keeps submitted call unknown on %s and never reconnects",
  async (event) => {
    const f = await ready();
    if (event === "write-throw") f.socket.writeFailure = true;
    const pending = f.client.request(
      methods[0]!,
      {},
      { id: "submitted", timeoutMs: 20 },
    );
    const rejected = expect(pending).rejects.toMatchObject({
      state: "unknown",
    });
    if (event === "timeout") await vi.advanceTimersByTimeAsync(20);
    else if (event === "client-close") await f.client.close();
    else if (event !== "write-throw")
      f.socket.emit(event, Error(endpoint().token));
    await rejected;
    expect(f.socket.writes).toHaveLength(3);
    await expect(
      f.client.request(methods[0]!, {}, { id: "next" }),
    ).rejects.toMatchObject({ state: "unavailable" });
    await expect(f.client.connect()).rejects.toMatchObject({
      state: "refused",
    });
    expect(f.factory).toHaveBeenCalledTimes(1);
  },
);

it("separates prewrite failure from submitted calls already on the same stream", async () => {
  const f = await ready();
  const pending = f.client.request(methods[0]!, {}, { id: "submitted" });
  const rejected = expect(pending).rejects.toMatchObject({ state: "unknown" });
  f.socket.writable = false;
  const count = f.socket.writes.length;
  await expect(
    f.client.request(methods[0]!, {}, { id: "not-sent" }),
  ).rejects.toMatchObject({ state: "unavailable" });
  await rejected;
  expect(f.socket.writes).toHaveLength(count);
});

it("bounds backpressure and write buffers without enqueueing or consuming unsent IDs", async () => {
  const f = await ready();
  f.socket.acceptWrites = false;
  const first = f.client.request(methods[0]!, {}, { id: "first" });
  const count = f.socket.writes.length;
  await expect(
    f.client.request(methods[0]!, {}, { id: "not-sent" }),
  ).rejects.toBeInstanceOf(RequestNotSentError);
  expect(f.socket.writes).toHaveLength(count);
  f.socket.receive(response("first"));
  await first;
  f.socket.acceptWrites = true;
  f.socket.emit("drain");
  f.socket.writableLength = maxFrameBytes;
  await expect(
    f.client.request(methods[0]!, {}, { id: "not-sent" }),
  ).rejects.toBeInstanceOf(RequestNotSentError);
  f.socket.writableLength = 0;
  const second = f.client.request(methods[0]!, {}, { id: "not-sent" });
  f.socket.receive(response("not-sent"));
  await second;
  expect(f.socket.writes).toHaveLength(count + 1);
});

it("bounds pending calls at 32 and rejects only the unsubmitted overflow", async () => {
  const f = await ready();
  const pending = Array.from({ length: 32 }, (_, i) =>
    f.client.request(methods[0]!, {}, { id: `r${i}` }),
  );
  const settled = Promise.allSettled(pending);
  const count = f.socket.writes.length;
  await expect(
    f.client.request(methods[0]!, {}, { id: "overflow" }),
  ).rejects.toBeInstanceOf(RequestNotSentError);
  expect(f.socket.writes).toHaveLength(count);
  await f.client.close();
  for (const result of await settled) {
    expect(result.status).toBe("rejected");
    if (result.status === "rejected")
      expect(result.reason).toMatchObject({ state: "unknown" });
  }
});

it("has no request cap beyond the former 4096 including the handshake", async () => {
  const f = await ready();
  f.socket.onWrite = (bytes) => {
    const request = decode(bytes) as Request;
    f.socket.receive(response(request.id));
  };
  for (let i = 0; i < 10000; i++)
    await f.client.request(methods[0]!, {}, { id: `r${i}` });
  expect(f.socket.writes).toHaveLength(10002); // Authentication hello is not a core request.
  const ids = f.socket.writes
    .slice(1)
    .map((bytes) => (decode(bytes) as Request).id);
  const nonce = /^desktop-call:([0-9a-f-]{36}):1$/u.exec(ids[0]!)![1];
  expect(ids).toEqual(ids.map((_, i) => `desktop-call:${nonce}:${i + 1}`));
});

it("starts a reconnect at sequence 1 under a fresh nonce", async () => {
  const first = await ready();
  const second = await ready();
  const one = requestAt(first.socket, 1).id;
  const two = requestAt(second.socket, 1).id;
  expect(one).toMatch(/^desktop-call:[0-9a-f-]{36}:1$/u);
  expect(two).toMatch(/^desktop-call:[0-9a-f-]{36}:1$/u);
  expect(one).not.toBe(two);
});

it.each(["opening", "binding", "handshake"])(
  "bounds total connection timeout during %s",
  async (phase) => {
    const f = fixture();
    const connected = f.client.connect(50);
    const rejected = expect(connected).rejects.toMatchObject(
      error(
        phase === "handshake" ? "unknown" : "unavailable",
        "connector_timeout",
      ),
    );
    if (phase !== "opening") f.socket.emit("connect");
    if (phase === "handshake") f.socket.receive(endpoint().binding);
    await vi.advanceTimersByTimeAsync(50);
    await rejected;
    expect(f.socket.destroyed).toBe(true);
    expect(f.factory).toHaveBeenCalledTimes(1);
  },
);

it("handles a factory refusal and invalid deadline with no writes or leaked diagnostics", async () => {
  const factory = vi.fn(() => {
    throw new BridgeError("refused", endpoint().token);
  });
  const client = new SocketConnectorClient(endpoint(), factory);
  clients.push(client);
  await expect(client.connect(30001)).rejects.toMatchObject(
    error("refused", "invalid_deadline"),
  );
  expect(factory).not.toHaveBeenCalled();
  await expect(client.connect()).rejects.toMatchObject(
    error("unavailable", "connector_unavailable"),
  );
  await expect(client.connect()).rejects.toMatchObject(
    error("refused", "connector_already_used"),
  );
  expect(factory).toHaveBeenCalledTimes(1);
});

it.each(["zero", "oversized", "utf8", "duplicate", "truncated"])(
  "rejects malformed framing %s with bounded decoding",
  async (kind) => {
    const f = await ready();
    const pending = f.client.request(methods[0]!, {}, { id: "request" });
    const rejected = expect(pending).rejects.toMatchObject({
      state: "unknown",
    });
    if (kind === "zero" || kind === "oversized") {
      const bytes = Buffer.alloc(4);
      bytes.writeUInt32BE(kind === "zero" ? 0 : maxFrameBytes + 1);
      f.socket.emit("data", bytes);
    } else if (kind === "utf8") {
      f.socket.emit("data", Buffer.from([0, 0, 0, 1, 0xff]));
    } else if (kind === "duplicate") {
      const bytes = Buffer.from('{"id":"request","id":"request"}', "utf8");
      const header = Buffer.alloc(4);
      header.writeUInt32BE(bytes.length);
      f.socket.emit("data", Buffer.concat([header, bytes]));
    } else {
      f.socket.emit("data", Buffer.from([0, 0]));
      f.socket.emit("end");
    }
    await rejected;
    expect(f.socket.destroyed).toBe(true);
  },
);

it("fails closed on a duplicate response after completion", async () => {
  const f = await ready();
  const pending = f.client.request(methods[0]!, {}, { id: "once" });
  f.socket.receive(response("once"));
  await pending;
  f.socket.receive(response("once"));
  expect(f.socket.destroyed).toBe(true);
  await expect(f.client.request(methods[0]!, {})).rejects.toMatchObject({
    state: "unavailable",
  });
});

it("keeps socket opening and hello write failures unavailable before a core call", async () => {
  for (const stage of ["opening", "hello"]) {
    const f = fixture();
    const connected = f.client.connect();
    const rejected = expect(connected).rejects.toMatchObject(
      error("unavailable", "connector_transport_failed"),
    );
    if (stage === "opening") f.socket.emit("error", Error(endpoint().token));
    else {
      f.socket.writeFailure = true;
      f.socket.emit("connect");
    }
    await rejected;
    expect(f.socket.writes).toHaveLength(stage === "opening" ? 0 : 1);
    expect(f.factory).toHaveBeenCalledTimes(1);
  }
});

it("never queues a handshake when the hello is backpressured", async () => {
  const f = fixture();
  f.socket.acceptWrites = false;
  const opened = opening(f);
  const rejected = expect(opened.connected).rejects.toMatchObject(
    error("unavailable", "backpressure"),
  );
  f.socket.receive(endpoint().binding);
  await rejected;
  f.socket.emit("drain");
  expect(f.socket.writes).toHaveLength(1);
  expect(f.socket.destroyed).toBe(true);
});

it("sanitizes a handshake fault and closes the exact stream once", async () => {
  const f = opening();
  const destroy = vi.spyOn(f.socket, "destroy");
  f.socket.receive(endpoint().binding);
  const rejected = expect(f.connected).rejects.toMatchObject(
    error("refused", "connector_protocol_refused"),
  );
  f.socket.receive({
    jsonrpc: "2.0",
    id: requestAt(f.socket).id,
    error: { code: -32003, message: endpoint().token },
  });
  await rejected;
  await f.client.close();
  await f.client.close();
  expect(destroy).toHaveBeenCalledTimes(1);
  for (const event of ["connect", "data", "error", "drain", "end", "close"])
    expect(f.socket.listenerCount(event)).toBe(0);
});

it("observes idle EOF once, retaining the same frozen content-free record for late subscribers", async () => {
  const f = await ready();
  const destroy = vi.spyOn(f.socket, "destroy");
  const observed = vi.fn();
  const off = f.client.onTerminal(observed);
  expect(f.client.terminal).toBeUndefined();
  expect(f.client.hasUnresolvedEffect).toBe(false);
  f.socket.emit("end");
  const first = f.client.terminal;
  expect(first).toEqual({
    reason: "transport_ended",
    phase: "ready",
    submittedPendingCount: 0,
    submittedEffectCount: 0,
    binding: endpoint().binding,
  });
  expect(Object.isFrozen(first)).toBe(true);
  expect(Object.isFrozen(first!.binding)).toBe(true);
  expect(() => Object.assign(first!, { reason: "closed" })).toThrow();
  expect(() =>
    Object.assign(first!.binding, { runtimeId: "changed" }),
  ).toThrow();
  off();
  off();
  await f.client.close();
  f.socket.emit("close");
  expect(observed).toHaveBeenCalledExactlyOnceWith(first);
  const late = vi.fn();
  f.client.onTerminal(late)();
  expect(late).toHaveBeenCalledExactlyOnceWith(first);
  expect(late.mock.calls[0]![0]).toBe(first);
  expect(f.client.terminal).toBe(first);
  expect(f.client.hasUnresolvedEffect).toBe(false);
  expect(destroy).toHaveBeenCalledTimes(1);
  await expect(f.client.request(methods[0]!, {})).rejects.toMatchObject(
    error("unavailable", "connector_unavailable"),
  );
  await expect(f.client.connect()).rejects.toMatchObject(
    error("refused", "connector_already_used"),
  );
  expect(f.factory).toHaveBeenCalledTimes(1);
});

it.each(["end", "error", "close"])(
  "counts submitted effects on %s before settling unknown without retaining content or raw errors",
  async (event) => {
    const f = await ready();
    const observed = vi.fn();
    f.client.onTerminal((terminal) => {
      expect(f.client.hasUnresolvedEffect).toBe(true);
      observed(terminal);
    });
    const read = f.client.request(
      methods[0]!,
      { private: "read body" },
      { id: "read" },
    );
    const effect = f.client.request(
      effectMethods[0]!,
      { content: "secret body" },
      {
        id: "effect",
        operationId: "private-operation",
      },
    );
    const code = {
      end: "connector_transport_ended",
      error: "connector_transport_failed",
      close: "connector_transport_closed",
    }[event]!;
    const reason = {
      end: "transport_ended",
      error: "transport_failed",
      close: "transport_closed",
    }[event]!;
    const rejected = Promise.all([
      expect(read).rejects.toMatchObject(error("unknown", code)),
      expect(effect).rejects.toMatchObject(error("unknown", code)),
    ]);
    f.socket.emit(
      event,
      Error(`${endpoint().token} ${endpoint().socketPath} raw-private-error`),
    );
    await rejected;
    expect(f.client.terminal).toEqual({
      reason,
      phase: "ready",
      submittedPendingCount: 2,
      submittedEffectCount: 1,
      binding: endpoint().binding,
    });
    await f.client.close();
    expect(observed).toHaveBeenCalledTimes(1);
    const text = JSON.stringify(f.client.terminal);
    for (const secret of [
      endpoint().token,
      endpoint().socketPath,
      "secret body",
      "read body",
      "raw-private-error",
      "private-operation",
    ])
      expect(text).not.toContain(secret);
    expect(f.socket.destroyed).toBe(true);
    expect(f.socket.writes).toHaveLength(4);
  },
);

it("allows unsubscribe before and during notification and isolates throwing or reentrant observers", async () => {
  const f = await ready();
  const removed = vi.fn();
  const off = f.client.onTerminal(removed);
  off();
  off();
  const skipped = vi.fn();
  let skip = () => {};
  f.client.onTerminal(() => {
    skip();
    void f.client.close();
    throw Error("private observer detail");
  });
  skip = f.client.onTerminal(skipped);
  const observed = vi.fn();
  f.client.onTerminal(observed);
  const pending = f.client.request(methods[0]!, {}, { id: "pending" });
  const rejected = expect(pending).rejects.toMatchObject({ state: "unknown" });
  f.socket.emit("end");
  await rejected;
  expect(removed).not.toHaveBeenCalled();
  expect(skipped).not.toHaveBeenCalled();
  expect(observed).toHaveBeenCalledTimes(1);
  expect(f.socket.destroyed).toBe(true);
  expect(vi.getTimerCount()).toBe(0);
  expect(() =>
    f.client.onTerminal(() => {
      throw Error("late observer");
    })(),
  ).not.toThrow();
});

it("classifies a local close and a truncated frame without replacing the first terminal", async () => {
  const local = await ready();
  await local.client.close();
  expect(local.client.terminal?.reason).toBe("closed");
  const truncated = await ready();
  truncated.socket.emit("data", Buffer.from([0, 0]));
  truncated.socket.emit("end");
  await truncated.client.close();
  expect(truncated.client.terminal?.reason).toBe("protocol_violation");
});

it("retains the pre-ready phase and handshake pending count without exposing malformed identity", async () => {
  const f = opening();
  f.socket.receive(endpoint().binding);
  const rejected = expect(f.connected).rejects.toMatchObject(
    error("refused", "invalid_backend_identity"),
  );
  f.socket.receive(
    response(requestAt(f.socket).id, { private: endpoint().token }),
  );
  await rejected;
  expect(f.client.terminal).toEqual({
    reason: "protocol_violation",
    phase: "handshake",
    submittedPendingCount: 1,
    submittedEffectCount: 0,
    binding: endpoint().binding,
  });
  expect(() => f.client.verifiedContext).toThrow("connector_unavailable");
});

function processIdentity(): Identity {
  return {
    ...identity(),
    capabilities: [...identity().capabilities, ...connectorProcessMethods],
  };
}

it.each(connectorProcessMethods)(
  "requires the complete advertised process slice for %s",
  async (method) => {
    for (const missing of [null, ...connectorProcessMethods]) {
      const selected =
        missing === null
          ? identity()
          : {
              ...processIdentity(),
              capabilities: processIdentity().capabilities.filter(
                (value) => value !== missing,
              ),
            };
      const f = await ready(selected);
      await expect(
        f.client.request(
          method,
          {},
          method.endsWith("read") ? {} : { operationId: "original" },
        ),
      ).rejects.toMatchObject(
        error("unsupported", "connector_method_unsupported"),
      );
      expect(f.socket.writes).toHaveLength(2);
    }
  },
);

it.each(["computer.process.start", "computer.process.cancel"])(
  "keeps %s as a correlated one-shot effect",
  async (method) => {
    const f = await ready(processIdentity());
    await expect(f.client.request(method, {})).rejects.toMatchObject(
      error("refused", "connector_operation_id_required"),
    );
    const pending = f.client.request(
      method,
      {},
      { id: "process-call", operationId: "original" },
    );
    expect(requestAt(f.socket).params.operationId).toBe("original");
    // While live, the operation cannot be submitted again under another ID.
    await expect(
      f.client.request(method, {}, { id: "another", operationId: "original" }),
    ).rejects.toMatchObject(error("refused", "duplicate_operation_id"));
    expect(f.socket.writes).toHaveLength(3);
    f.socket.receive(effectResponse("process-call", "original"));
    await expect(pending).resolves.toMatchObject({
      status: "ok",
      operationId: "original",
    });
  },
);

it("allows process observations without an outer effect operation", async () => {
  const f = await ready(processIdentity());
  await expect(
    f.client.request("computer.process.read", {}, { operationId: "original" }),
  ).rejects.toMatchObject(error("refused", "connector_operation_id_forbidden"));
  const pending = f.client.request(
    "computer.process.read",
    { operationId: "original" },
    { id: "read-process" },
  );
  expect(requestAt(f.socket).params).not.toHaveProperty("operationId");
  f.socket.receive(response("read-process"));
  await expect(pending).resolves.toMatchObject({ status: "ok" });
  expect(f.client.hasUnresolvedEffect).toBe(false);
});

it.each(["computer.process.start", "computer.process.cancel"])(
  "retains an unknown %s after transport loss",
  async (method) => {
    const f = await ready(processIdentity());
    const pending = f.client.request(
      method,
      {},
      { id: "process-call", operationId: "original" },
    );
    const rejected = expect(pending).rejects.toMatchObject({
      state: "unknown",
    });
    f.socket.emit("end");
    await rejected;
    expect(f.client.hasUnresolvedEffect).toBe(true);
    expect(f.client.terminal).toMatchObject({
      submittedPendingCount: 1,
      submittedEffectCount: 1,
    });
    expect(f.factory).toHaveBeenCalledTimes(1);
    expect(f.socket.writes).toHaveLength(3);
  },
);

it("carries an actual process bridge start through the socket adapter", async () => {
  const f = await ready(processIdentity());
  const opened = {
    endpoint: endpoint(),
    admissionOperationId: "admission",
    execution: {
      ownerId: "owner",
      sessionId: "session",
      taskId: "task",
      taskEpoch: "1",
      participantId: "participant",
      turnId: "turn",
      generation: "1",
    },
  };
  const bridge = new ConnectorProcessBridge(f.client, opened, context);
  const pending = bridge.start(
    {
      workspaceId: "workspace",
      relativeCwd: ".",
      command: "printf fixture",
      write: false,
    },
    "original",
    { requestId: "process-call", context },
  );
  const request = requestAt(f.socket);
  expect(request.method).toBe("computer.process.start");
  expect(request.params).toMatchObject({
    operationId: "original",
    body: {
      execution: opened.execution,
      callId: "process-call",
      command: "printf fixture",
    },
  });
  const ack = effectResponse("process-call", "original");
  f.socket.receive({
    ...ack,
    result: {
      ...ack.result,
      data: {
        execution: opened.execution,
        callId: "process-call",
        operationId: "original",
        handle: "owned-handle",
      },
    },
  });
  await expect(pending).resolves.toMatchObject({
    status: "ok",
    operationId: "original",
    data: { handle: "owned-handle" },
  });
  expect(f.socket.writes).toHaveLength(3);
});

// Actual inherited framing against an in-memory pipe peer, separate from the
// socket doubles above. No child is spawned and no native/provider is exercised.
async function healthPipePeer() {
  const child = Object.assign(new EventEmitter(), {
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
  });
  const calls: Request[] = [];
  const receive = (value: unknown) => child.stdout.write(frame(value));
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (value) => {
      const request = value as Request;
      calls.push(request);
      if (request.method === "core.handshake")
        receive(response(request.id, identity() as unknown as Json));
      else if (request.method === "core.status") receive(response(request.id));
    }),
  );
  const client = new Client(child as unknown as ChildProcessWithoutNullStreams);
  await client.handshake(
    { protocolMajor, protocolMinor, buildId: "build", profileId: "profile" },
    1000,
  );
  return { client, calls, receive };
}

function healthRequest(withSnapshot = true): ComputerConnectorHealthRequest {
  return {
    binding: endpoint().binding,
    expectedInstanceId: "original-instance",
    ...(withSnapshot
      ? {
          snapshot: {
            snapshotAtMillis: "9007199254740993",
            runtimeInstanceId: "original-instance",
            runtimeStartedAtMillis: "1",
            runtimeLifecycle: "running" as const,
            runtimeLimited: false,
            live: true,
            ready: true,
            truncated: false,
          },
        }
      : {}),
  };
}

it("uses ordered read-only IDs for connector health without spending effect IDs", async () => {
  const f = await healthPipePeer();
  try {
    const body = {
      binding: {
        buildId: "build",
        profileId: "profile",
        backendGeneration: "generation",
        runtimeId: "runtime",
        connectorGeneration: "1",
      },
      expectedInstanceId: "instance",
    };
    let nonce = "";
    for (let sequence = 1; sequence <= 2; sequence++) {
      const pending = f.client.request("computer.connector.health", body);
      const request = f.calls.at(-1)!;
      const match = /^desktop-poll-health:([^:]+):([0-9]+)$/u.exec(request.id);
      expect(match).not.toBeNull();
      if (sequence === 1) nonce = match![1]!;
      expect(match![1]).toBe(nonce);
      expect(match![2]).toBe(String(sequence));
      f.receive(response(request.id, {}));
      await expect(pending).resolves.toMatchObject({ status: "ok" });
    }
    await expect(
      f.client.request("computer.connector.health", {}),
    ).rejects.toMatchObject({ code: "invalid_request" });
    await expect(f.client.request("core.status", {})).resolves.toMatchObject({
      status: "ok",
    });
  } finally {
    await f.client.close();
  }
});

function healthResult(request: Request) {
  const original = request.params
    .body as unknown as ComputerConnectorHealthRequest;
  const data: ComputerConnectorHealthState = {
    binding: original.binding,
    expectedInstanceId: original.expectedInstanceId,
    ...(original.snapshot
      ? { sampleAtMillis: original.snapshot.snapshotAtMillis }
      : {}),
    state: "unobserved",
    reason: "missing_snapshot",
    localReady: false,
  };
  return {
    jsonrpc: "2.0",
    id: request.id,
    result: { status: "ok", requestId: request.id, context, data },
  };
}

it.each([true, false])(
  "delivers an immediate original health presentation for host validation (snapshot=%s)",
  async (withSnapshot) => {
    const f = await healthPipePeer();
    try {
      const pending = f.client.request(
        "computer.connector.health",
        healthRequest(withSnapshot) as unknown as Json,
        { id: "health-caller", timeoutMs: 100 },
      );
      const reply = healthResult(f.calls.at(-1)!);
      f.receive(reply);
      await expect(pending).resolves.toEqual({
        ...reply.result,
        requestId: "health-caller",
      });
      expect(f.client.verifiedContext).toEqual(context);
    } finally {
      await f.client.close();
    }
  },
);

it.each([
  [true, true],
  [true, false],
  [false, true],
  [false, false],
])(
  "discards the late original health observation without poisoning the pipe (snapshot=%s timer=%s)",
  async (withSnapshot, timerRuns) => {
    const f = await healthPipePeer();
    try {
      const pending = f.client.request(
        "computer.connector.health",
        healthRequest(withSnapshot) as unknown as Json,
        { id: "health-caller", timeoutMs: 100 },
      );
      const expired = expect(pending).rejects.toBeInstanceOf(
        HealthObservationExpiredError,
      );
      if (timerRuns) vi.advanceTimersByTime(100);
      else vi.setSystemTime(Date.now() + 100);
      f.receive(healthResult(f.calls.at(-1)!));
      await expired;
      await expect(pending).rejects.toMatchObject({
        state: "refused",
        code: "connector_health_expired",
      });
      vi.advanceTimersByTime(1);
      await expect(f.client.request("core.status", {})).resolves.toMatchObject({
        status: "ok",
      });
      expect(f.client.verifiedContext).toEqual(context);
      expect(f.client.lifecycleObservations).toEqual([]);
      expect(
        f.calls.filter((call) => call.method === "computer.connector.health"),
      ).toHaveLength(1);
    } finally {
      await f.client.close();
    }
  },
);

it("correlates a late health result against the original framed sample, independent of later caller mutation", async () => {
  const f = await healthPipePeer();
  try {
    const original = healthRequest();
    const body = {
      ...original,
      binding: { ...original.binding },
      snapshot: { ...original.snapshot! },
    };
    const pending = f.client.request(
      "computer.connector.health",
      body as unknown as Json,
      { timeoutMs: 100 },
    );
    const expired = expect(pending).rejects.toBeInstanceOf(
      HealthObservationExpiredError,
    );
    body.binding.runtimeId = "changed";
    body.expectedInstanceId = "changed";
    body.snapshot.snapshotAtMillis = "1";
    vi.advanceTimersByTime(100);
    f.receive(healthResult(f.calls.at(-1)!));
    await expired;
    expect(f.client.verifiedContext).toEqual(context);
  } finally {
    await f.client.close();
  }
});

it.each(
  [
    "binding-buildId",
    "binding-profileId",
    "binding-backendGeneration",
    "binding-runtimeId",
    "binding-connectorGeneration",
    "instance",
    "sample",
    "missing-sample",
    "outer-id",
    "request-id",
    "profile",
    "generation",
    "operation",
    "refused-data",
    "unknown-data",
    "unavailable-data",
    "unsupported-data",
    "code",
    "protocol-error",
    "empty",
    "empty-browser-poll",
    "null",
    "malformed",
    "unknown-state",
    "extra-field",
  ].flatMap((kind) => [
    { kind, expiredFirst: false },
    { kind, expiredFirst: true },
  ]),
)(
  "fails closed on late health $kind (expired=$expiredFirst) without resending",
  async ({ kind, expiredFirst }) => {
    const f = await healthPipePeer();
    try {
      const pending = f.client.request(
        "computer.connector.health",
        healthRequest() as unknown as Json,
        { timeoutMs: 100 },
      );
      const rejected = expect(pending).rejects.toMatchObject({
        state: expiredFirst ? "refused" : "unknown",
      });
      const original = healthResult(f.calls.at(-1)!);
      const data = original.result.data;
      const withData = (changed: unknown) => ({
        ...original,
        result: { ...original.result, data: changed },
      });
      let reply: unknown = original;
      if (kind.startsWith("binding-")) {
        const key = kind.slice("binding-".length);
        reply = withData({ ...data, binding: { ...data.binding, [key]: "2" } });
      } else {
        switch (kind) {
          case "instance":
            reply = withData({ ...data, expectedInstanceId: "crossed" });
            break;
          case "sample":
            reply = withData({ ...data, sampleAtMillis: "9007199254740992" });
            break;
          case "missing-sample":
            reply = withData({ ...data, sampleAtMillis: undefined });
            break;
          case "outer-id":
            reply = { ...original, id: "crossed" };
            break;
          case "request-id":
            original.result.requestId = "crossed";
            break;
          case "profile":
          case "generation":
            reply = {
              ...original,
              result: {
                ...original.result,
                context: {
                  ...context,
                  [kind === "profile" ? "profileId" : "backendGeneration"]:
                    "stale",
                },
              },
            };
            break;
          case "operation":
            reply = {
              ...original,
              result: { ...original.result, operationId: "effect" },
            };
            break;
          case "refused-data":
          case "unknown-data":
          case "unavailable-data":
          case "unsupported-data":
            original.result.status = kind.replace("-data", "");
            break;
          case "code":
            reply = {
              ...original,
              result: { ...original.result, code: "error" },
            };
            break;
          case "protocol-error":
            reply = {
              jsonrpc: "2.0",
              id: original.id,
              error: { code: -32602, message: "invalid_request" },
            };
            break;
          case "empty":
            reply = withData({});
            break;
          case "empty-browser-poll":
            reply = withData({ command: null });
            break;
          case "null":
            reply = withData(null);
            break;
          case "malformed":
            reply = withData({ ...data, localReady: "false" });
            break;
          case "unknown-state":
            reply = withData({ ...data, state: "unexpected" });
            break;
          case "extra-field":
            reply = withData({ ...data, extra: true });
            break;
        }
      }
      if (expiredFirst) await vi.advanceTimersByTimeAsync(201);
      else vi.setSystemTime(Date.now() + 100);
      f.receive(reply);
      await rejected;
      if (kind === "protocol-error" || kind === "sample") {
        const [failure] = f.client.lifecycleObservations;
        expect(failure).toMatchObject({
          event: "failure",
          code: expiredFirst ? "crossed_response_context" : "response_timeout",
          state: "outcome_unknown",
        });
        expect(failure?.correlation).toEqual(
          expiredFirst
            ? {
                lane: "expired-health",
                mismatch: kind === "protocol-error" ? "fault" : "diagnostic",
              }
            : undefined,
        );
      }
      expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
      await expect(f.client.request("core.status", {})).rejects.toMatchObject({
        state: "unavailable",
      });
      expect(
        f.calls.filter((call) => call.method === "computer.connector.health"),
      ).toHaveLength(1);
    } finally {
      await f.client.close();
    }
  },
);

it("refuses a late health sample when the original request carried no snapshot", async () => {
  const f = await healthPipePeer();
  try {
    const pending = f.client.request(
      "computer.connector.health",
      healthRequest(false) as unknown as Json,
      { timeoutMs: 100 },
    );
    const rejected = expect(pending).rejects.toMatchObject({
      state: "unknown",
      code: "response_timeout",
    });
    const reply = healthResult(f.calls.at(-1)!);
    vi.setSystemTime(Date.now() + 100);
    f.receive({
      ...reply,
      result: {
        ...reply.result,
        data: { ...reply.result.data, sampleAtMillis: "1" },
      },
    });
    await rejected;
    expect(() => f.client.verifiedContext).toThrow();
  } finally {
    await f.client.close();
  }
});

it("isolates a missing original health reply without replay", async () => {
  const f = await healthPipePeer();
  try {
    const pending = f.client.request(
      "computer.connector.health",
      healthRequest() as unknown as Json,
      { timeoutMs: 100 },
    );
    const rejected = expect(pending).rejects.toMatchObject({
      state: "refused",
      code: "connector_health_expired",
    });
    const original = f.calls.at(-1)!;
    await vi.advanceTimersByTimeAsync(201);
    await rejected;
    expect(f.client.verifiedContext).toEqual(context);
    f.receive(healthResult(original));
    expect(f.client.verifiedContext).toEqual(context);
    expect(
      f.calls.filter((call) => call.method === "computer.connector.health"),
    ).toHaveLength(1);
  } finally {
    await f.client.close();
  }
});

it.each([
  { matching: true, expiredFirst: false },
  { matching: false, expiredFirst: false },
  { matching: true, expiredFirst: true },
  { matching: false, expiredFirst: true },
])(
  "preserves polling diagnostic expiry and correlation (matching=$matching expired=$expiredFirst)",
  async ({ matching, expiredFirst }) => {
    const f = await healthPipePeer();
    try {
      const pending = f.client.request(
        "computer.connector.polling",
        {
          binding: { ...endpoint().binding },
          samples: { cycles: "9007199254740993", errors: "1" },
        },
        { timeoutMs: 100 },
      );
      const rejected =
        matching || expiredFirst
          ? expect(pending).rejects.toBeInstanceOf(
              PollingObservationExpiredError,
            )
          : expect(pending).rejects.toMatchObject({
              state: "unknown",
              code: "response_timeout",
            });
      const request = f.calls.at(-1)!;
      expect(request.id).not.toMatch(/^desktop-poll-/u);
      if (expiredFirst) await vi.advanceTimersByTimeAsync(101);
      else vi.setSystemTime(Date.now() + 100);
      f.receive(
        response(request.id, {
          binding: { ...endpoint().binding },
          state: "recent",
          observedAtMillis: "10",
          ageSeconds: "1",
          cycles: "9007199254740993",
          errors: matching ? "1" : "2",
        }),
      );
      await rejected;
      if (matching) expect(f.client.verifiedContext).toEqual(context);
      else {
        expect(() => f.client.verifiedContext).toThrow();
        const [failure] = f.client.lifecycleObservations;
        expect(failure).toMatchObject({
          event: "failure",
          code: expiredFirst ? "crossed_response_context" : "response_timeout",
          state: "outcome_unknown",
        });
        expect(failure?.correlation).toEqual(
          expiredFirst
            ? { lane: "expired-polling", mismatch: "diagnostic" }
            : undefined,
        );
      }
      expect(
        f.calls.filter((call) => call.method === "computer.connector.polling"),
      ).toHaveLength(1);
    } finally {
      await f.client.close();
    }
  },
);

const diagnosticBody = (kind: "health" | "polling"): Json =>
  (kind === "health"
    ? healthRequest()
    : {
        binding: endpoint().binding,
        samples: { cycles: "10", errors: "0" },
      }) as unknown as Json;
function diagnosticReply(request: Request, status = "ok"): unknown {
  if (status !== "ok")
    return {
      jsonrpc: "2.0",
      id: request.id,
      result: {
        status,
        requestId: request.id,
        context,
        code: "diagnostic_refused",
      },
    };
  if (request.method === "computer.connector.health")
    return healthResult(request);
  const body = request.params.body as unknown as {
    binding: unknown;
    samples: { cycles?: string; errors?: string };
  };
  return {
    jsonrpc: "2.0",
    id: request.id,
    result: {
      status: "ok",
      requestId: request.id,
      context,
      data: {
        binding: body.binding,
        state: "recent",
        observedAtMillis: "200000",
        ageSeconds: "1",
        ...body.samples,
      },
    },
  };
}
it.each(["health", "polling"] as const)(
  "keeps unrelated work alive after the full diagnostic %s timeout",
  async (kind) => {
    const f = await healthPipePeer();
    try {
      const pending = f.client
        .request("computer.connector." + kind, diagnosticBody(kind), {
          timeoutMs: 100,
        })
        .catch((error: unknown) => error);
      const original = f.calls.at(-1)!;
      await vi.advanceTimersByTimeAsync(201);
      const expired = await pending;
      f.receive(diagnosticReply(original));
      expect(f.client.verifiedContext).toEqual(context);
      expect(expired).toBeInstanceOf(
        kind === "health"
          ? HealthObservationExpiredError
          : PollingObservationExpiredError,
      );
      await expect(f.client.request("core.status", {})).resolves.toMatchObject({
        status: "ok",
      });
      expect(f.client.lifecycleObservations).toEqual([]);
      expect(
        f.calls.filter((call) => call.method === "computer.connector." + kind),
      ).toHaveLength(1);
    } finally {
      await f.client.close();
    }
  },
);

it.each(["health", "polling"] as const)(
  "keeps a valid late %s refusal isolated before and after timer dispatch",
  async (kind) => {
    for (const status of ["refused", "unknown", "unavailable", "unsupported"])
      for (const expiredFirst of [false, true]) {
        const f = await healthPipePeer();
        try {
          const pending = f.client.request(
            "computer.connector." + kind,
            diagnosticBody(kind),
            { timeoutMs: 100 },
          );
          const rejected = expect(pending).rejects.toBeInstanceOf(
            kind === "health"
              ? HealthObservationExpiredError
              : PollingObservationExpiredError,
          );
          const request = f.calls.at(-1)!;
          if (expiredFirst) await vi.advanceTimersByTimeAsync(201);
          else vi.setSystemTime(Date.now() + 100);
          f.receive(diagnosticReply(request, status));
          await rejected;
          expect(f.client.verifiedContext).toEqual(context);
          await expect(
            f.client.request("core.status", {}),
          ).resolves.toMatchObject({ status: "ok" });
          expect(f.client.lifecycleObservations).toEqual([]);
        } finally {
          await f.client.close();
        }
      }
  },
);

it.each([
  ["health", "diagnostics-first"],
  ["polling", "diagnostics-first"],
  ["mixed", "diagnostics-first"],
  ["health", "ordinary-first"],
  ["polling", "ordinary-first"],
  ["mixed", "ordinary-first"],
] as const)(
  "isolates pending diagnostics from ordinary capacity (%s, %s)",
  async (kind, order) => {
    const f = await healthPipePeer();
    const diagnostics: Request[] = [];
    const ordinary: Request[] = [];
    const outcomes: Promise<unknown>[] = [];
    const admitDiagnostics = () => {
      for (let n = 0; n < 32; n++) {
        const selected =
          kind === "mixed" ? (n % 2 ? "polling" : "health") : kind;
        outcomes.push(
          f.client
            .request("computer.connector." + selected, diagnosticBody(selected))
            .catch((error: unknown) => error),
        );
        diagnostics.push(f.calls.at(-1)!);
      }
      expect(
        diagnostics.every(
          (request) =>
            request.method === "computer.connector.health" ||
            request.method === "computer.connector.polling",
        ),
      ).toBe(true);
      expect(new Set(diagnostics.map((request) => request.id)).size).toBe(32);
    };
    const admitOrdinary = () => {
      for (let n = 0; n < 32; n++) {
        outcomes.push(
          f.client
            // Two of them, since one alone may have sixteen calls out.
            .request(methods[n % 2]!, {}, { id: `ordinary-${n}` })
            .catch((error: unknown) => error),
        );
        ordinary.push(f.calls.at(-1)!);
      }
      expect(
        ordinary.every((request, n) => request.method === methods[n % 2]),
      ).toBe(true);
      expect(new Set(ordinary.map((request) => request.id)).size).toBe(32);
    };
    try {
      if (order === "diagnostics-first") {
        admitDiagnostics();
        await expect(
          f.client.request("core.status", {}),
        ).resolves.toMatchObject({ status: "ok" });
        admitOrdinary();
      } else {
        admitOrdinary();
        admitDiagnostics();
      }
      const sent = f.calls.length;
      await expect(
        f.client.request(methods[2]!, {}, { id: "ordinary-overflow" }),
      ).rejects.toBeInstanceOf(RequestNotSentError);
      for (const selected of ["health", "polling"] as const)
        await expect(
          f.client.request(
            "computer.connector." + selected,
            diagnosticBody(selected),
          ),
        ).rejects.toBeInstanceOf(RequestNotSentError);
      expect(f.calls).toHaveLength(sent);
      for (const request of ordinary) f.receive(response(request.id));
      for (const request of diagnostics) f.receive(diagnosticReply(request));
      expect(await Promise.all(outcomes)).toEqual(
        Array.from({ length: 64 }, () =>
          expect.objectContaining({ status: "ok" }),
        ),
      );
      await expect(
        f.client.request("core.status", {}, { id: "ordinary-overflow" }),
      ).resolves.toMatchObject({ status: "ok" });
      expect(f.client.verifiedContext).toEqual(context);
      expect(f.client.lifecycleObservations).toEqual([]);
    } finally {
      await f.client.close();
      await Promise.all(outcomes);
    }
  },
);

it("caps unanswered diagnostics without blocking the original Stop or weakening one-shot IDs", async () => {
  const f = await healthPipePeer();
  const held: Request[] = [];
  try {
    for (let n = 0; n < 32; n++) {
      const kind = n % 2 ? "polling" : "health";
      const pending = f.client
        .request("computer.connector." + kind, diagnosticBody(kind), {
          timeoutMs: 100,
        })
        .catch((error: unknown) => error);
      held.push(f.calls.at(-1)!);
      await vi.advanceTimersByTimeAsync(101);
      expect(await pending).toBeInstanceOf(
        kind === "health"
          ? HealthObservationExpiredError
          : PollingObservationExpiredError,
      );
    }
    const count = f.calls.length;
    for (const kind of ["health", "polling"] as const)
      await expect(
        f.client.request("computer.connector." + kind, diagnosticBody(kind)),
      ).rejects.toBeInstanceOf(RequestNotSentError);
    expect(f.calls).toHaveLength(count);
    await expect(f.client.request("core.status", {})).resolves.toMatchObject({
      status: "ok",
    });
    const stop = f.client.request(
      "computer.connector.stop",
      { kind: "owner" },
      { id: "original-stop", operationId: "stop-operation" },
    );
    const request = f.calls.at(-1)!;
    // The live Stop cannot be submitted twice under its caller ID.
    await expect(
      f.client.request(
        "computer.connector.stop",
        { kind: "owner" },
        { id: "original-stop", operationId: "stop-operation" },
      ),
    ).rejects.toMatchObject({ code: "duplicate_request_id" });
    f.receive({
      jsonrpc: "2.0",
      id: request.id,
      result: {
        status: "ok",
        requestId: request.id,
        operationId: "stop-operation",
        context,
        data: { status: "done", state: { sequence: "1", served: "none" } },
      },
    });
    await expect(stop).resolves.toMatchObject({
      status: "ok",
      operationId: "stop-operation",
      requestId: "original-stop",
    });
    // A reply releases only its own diagnostic slot. No original work is retried.
    f.receive(diagnosticReply(held[0]!));
    const resumed = f.client.request(
      "computer.connector.health",
      diagnosticBody("health"),
      { id: "fresh-read" },
    );
    f.receive(diagnosticReply(f.calls.at(-1)!));
    await expect(resumed).resolves.toMatchObject({ status: "ok" });
    expect(f.client.verifiedContext).toEqual(context);
    expect(
      f.calls.filter((call) => call.method === "computer.connector.stop"),
    ).toHaveLength(1);
  } finally {
    await f.client.close();
  }
});

it("does not accept a duplicate original late diagnostic after consuming its correlation", async () => {
  const f = await healthPipePeer();
  try {
    const pending = f.client
      .request("computer.connector.health", diagnosticBody("health"), {
        timeoutMs: 100,
      })
      .catch((error: unknown) => error);
    const request = f.calls.at(-1)!;
    await vi.advanceTimersByTimeAsync(201);
    await pending;
    const reply = diagnosticReply(request);
    f.receive(reply);
    expect(f.client.verifiedContext).toEqual(context);
    f.receive(reply);
    expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
  } finally {
    await f.client.close();
  }
});

const handoffReads = [
  "task.handoff.catalogue",
  "task.handoff.list",
  "task.handoff.status",
  "task.handoff.result",
  "task.handoff.operation",
];
const handoffEffects = [
  "task.handoff.create",
  "task.handoff.message",
  "task.handoff.continue",
  "task.handoff.stop",
];
function handoffIdentity(
  names: readonly string[] = [...handoffReads, ...handoffEffects],
): Identity {
  return {
    ...identity(),
    capabilities: [...identity().capabilities, ...names],
  };
}

// The handshake itself refuses a name given twice.
it.each([...handoffReads, ...handoffEffects])(
  "sends %s only where the identity names it once, an effect only beside every read",
  async (method) => {
    const effect = handoffEffects.includes(method);
    const all = [...handoffReads, ...handoffEffects];
    for (const names of [
      [],
      all.filter((name) => name !== method),
      ...(effect
        ? handoffReads.map((read) => all.filter((n) => n !== read))
        : []),
    ]) {
      const f = await ready(handoffIdentity(names));
      await expect(
        f.client.request(method, {}, effect ? { operationId: "original" } : {}),
      ).rejects.toMatchObject(
        error("unsupported", "connector_method_unsupported"),
      );
      expect(f.socket.writes).toHaveLength(2);
      expect(f.client.hasUnresolvedEffect).toBe(false);
    }
  },
);

it("sends the handoff reads alone where no effect is named", async () => {
  const f = await ready(handoffIdentity(handoffReads));
  const pending = f.client.request("task.handoff.list", {}, { id: "list" });
  expect(requestAt(f.socket).method).toBe("task.handoff.list");
  expect(requestAt(f.socket).params).not.toHaveProperty("operationId");
  f.socket.receive(response("list"));
  await expect(pending).resolves.toMatchObject({ status: "ok" });
});

it.each(handoffEffects)(
  "carries %s with its operation id and remembers a lost answer",
  async (method) => {
    const f = await ready(handoffIdentity());
    await expect(f.client.request(method, {})).rejects.toMatchObject(
      error("refused", "connector_operation_id_required"),
    );
    const pending = f.client.request(method, {}, { operationId: "original" });
    expect(requestAt(f.socket)).toMatchObject({
      method,
      params: { context, operationId: "original" },
    });
    const rejected = expect(pending).rejects.toMatchObject({
      state: "unknown",
    });
    f.socket.emit("end");
    await rejected;
    expect(f.client.hasUnresolvedEffect).toBe(true);
    expect(f.client.terminal).toMatchObject({ submittedEffectCount: 1 });
    expect(f.factory).toHaveBeenCalledTimes(1);
    expect(f.socket.writes).toHaveLength(3);
  },
);
