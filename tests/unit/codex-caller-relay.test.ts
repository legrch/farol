import { EventEmitter } from "node:events";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const boundaries = vi.hoisted(() => ({
  createServer: vi.fn(),
  createConnection: vi.fn(),
  mkdir: vi.fn(),
  mkdtemp: vi.fn(),
  open: vi.fn(),
  realpath: vi.fn(),
  rename: vi.fn(),
  rmdir: vi.fn(),
  lstat: vi.fn(),
  chmod: vi.fn(),
  rm: vi.fn(),
}));
vi.mock("node:net", () => ({
  createServer: boundaries.createServer,
  createConnection: boundaries.createConnection,
}));
vi.mock("node:fs/promises", () => ({
  default: {
    mkdir: boundaries.mkdir,
    mkdtemp: boundaries.mkdtemp,
    open: boundaries.open,
    realpath: boundaries.realpath,
    rename: boundaries.rename,
    rmdir: boundaries.rmdir,
    lstat: boundaries.lstat,
    chmod: boundaries.chmod,
    rm: boundaries.rm,
  },
}));

import {
  startCodexCallerRelay,
  type CodexCallerRelayRuntime,
} from "../../src/apps/desktop/codex-caller-relay";
import { CodexCallerRelayClient } from "../support/relay";
import {
  CALLER_RELAY_MAX_FRAME_BYTES,
  type CodexCallerRelayOperation,
} from "../../src/pkg/caller-relay/protocol";

// Actual server/client data handlers, schema, registry and operation owner with
// in-memory net/fs boundaries. Fake listen/connect never touch OS sockets/files.
type Direction = "client" | "server";
type Transfer = (
  direction: Direction,
  connection: number,
  data: Buffer,
) => Buffer[];
let transfer: Transfer;
let accept: (socket: FakeSocket) => void;
const connections: { client: FakeSocket; server: FakeSocket }[] = [];
let runtime: CodexCallerRelayRuntime | null;
const realFs =
  await vi.importActual<typeof import("node:fs/promises")>("node:fs/promises");
const realRoots: string[] = [];
class FakeSocket extends EventEmitter {
  destroyed = false;
  peer!: FakeSocket;
  readonly frames: Buffer[] = [];
  constructor(
    readonly direction: Direction,
    readonly index: number,
  ) {
    super();
  }
  write = vi.fn((value: string | Buffer) => {
    const data = Buffer.from(value);
    this.frames.push(data);
    queueMicrotask(() => {
      for (const chunk of transfer(this.direction, this.index, data)) {
        if (!this.peer.destroyed) this.peer.emit("data", chunk);
      }
    });
    return true;
  });
  end = vi.fn((value?: string) => {
    if (value !== undefined) this.write(value);
    queueMicrotask(() => {
      if (!this.peer.destroyed) this.peer.emit("end");
    });
    return this;
  });
  pause = vi.fn(() => this);
  destroy = vi.fn(() => {
    if (!this.destroyed) {
      this.destroyed = true;
      this.emit("close");
    }
    return this;
  });
}
class FakeServer extends EventEmitter {
  listening = false;
  listen = vi.fn(() => {
    this.listening = true;
    queueMicrotask(() => this.emit("listening"));
    return this;
  });
  close = vi.fn(() => {
    this.listening = false;
    queueMicrotask(() => this.emit("close"));
    return this;
  });
}
function connect() {
  const index = connections.length;
  const client = new FakeSocket("client", index),
    server = new FakeSocket("server", index);
  client.peer = server;
  server.peer = client;
  connections.push({ client, server });
  accept(server);
  queueMicrotask(() => client.emit("connect"));
  return client;
}
const tool = {
  type: "function",
  name: "fixture_read",
  parameters: {
    type: "object",
    properties: { relativePath: { type: "string" } },
    required: ["relativePath"],
    additionalProperties: false,
  },
};
const output = "Fixture result café 🍐\nsecond line";
async function flush() {
  for (let n = 0; n < 40; n++) await Promise.resolve();
}
function responseFrame(index: number) {
  const value = connections[index]?.server.frames[0];
  if (!value) throw new Error("fixture response missing");
  return JSON.parse(value.toString("utf8")) as Record<string, unknown>;
}
async function rawRequest(value: unknown) {
  const socket = connect();
  const result = new Promise<Record<string, unknown>>((resolve) => {
    socket.on("data", (data: Buffer) => {
      resolve(JSON.parse(data.toString("utf8")) as Record<string, unknown>);
      socket.destroy();
    });
    socket.once("connect", () => socket.write(`${JSON.stringify(value)}\n`));
  });
  return result;
}
async function fixture() {
  runtime = await startCodexCallerRelay({
    root: "/fixture/relay",
    token: "0".repeat(64),
  });
  const invoke = vi.fn(async () => output);
  const turn = runtime.openTurn({
    identity: {
      sessionId: "session",
      threadId: "thread",
      turnId: "turn",
      rootTurnId: "turn",
    },
    tools: [tool],
    invoke,
  });
  const client = new CodexCallerRelayClient(runtime.endpoint, 100);
  const operation: CodexCallerRelayOperation = {
    operation: "invoke",
    ticket: turn.ticket,
    binding: turn.binding,
    operationId: "fixture-operation",
    name: "fixture_read",
    namespace: null,
    arguments: { relativePath: "fixture.md" },
  };
  return { runtime, turn, client, operation, invoke };
}
function mutate(
  direction: Direction,
  index: number,
  change: (value: Record<string, unknown>) => void,
) {
  transfer = (from, connection, data) => {
    if (from !== direction || connection !== index) return [data];
    const value = JSON.parse(data.toString("utf8")) as Record<string, unknown>;
    change(value);
    return [Buffer.from(`${JSON.stringify(value)}\n`)];
  };
}
function refused(value: Record<string, unknown>, code: string) {
  expect(value).toEqual({ ok: false, error: { code, retry: "never" } });
}
beforeEach(() => {
  vi.useFakeTimers({
    toFake: ["setTimeout", "clearTimeout", "Date", "performance"],
  });
  connections.length = 0;
  runtime = null;
  transfer = (_direction, _index, data) => [data];
  for (const mock of Object.values(boundaries)) mock.mockReset();
  boundaries.mkdir.mockResolvedValue(undefined);
  boundaries.realpath.mockImplementation(async (value: string) => value);
  boundaries.open.mockImplementation(async () => ({
    stat: async () => ({
      isDirectory: () => true,
      uid: process.geteuid?.(),
      mode: 0o700,
    }),
    close: async () => undefined,
  }));
  boundaries.chmod.mockResolvedValue(undefined);
  boundaries.rm.mockResolvedValue(undefined);
  boundaries.lstat.mockImplementation(async (value: string) => {
    if (value.endsWith(".sock"))
      throw Object.assign(new Error("fixture absent"), { code: "ENOENT" });
    return {
      isDirectory: () => true,
      isSymbolicLink: () => false,
      uid: process.geteuid?.(),
      mode: 0o700,
    };
  });
  boundaries.createServer.mockImplementation(
    (listener: (socket: FakeSocket) => void) => {
      accept = listener;
      return new FakeServer();
    },
  );
  boundaries.createConnection.mockImplementation(connect);
});
afterEach(async () => {
  await runtime?.close();
  vi.clearAllTimers();
  vi.useRealTimers();
  for (const root of realRoots.splice(0))
    await realFs.rm(root, { recursive: true, force: true });
});

describe("relay directory creation identity (real disposable filesystem)", () => {
  async function prepare() {
    vi.useRealTimers();
    for (const name of [
      "mkdir",
      "mkdtemp",
      "open",
      "realpath",
      "rename",
      "rmdir",
      "lstat",
    ] as const)
      boundaries[name].mockImplementation(realFs[name]);
    const parent = await realFs.mkdtemp("/tmp/fr-identity-");
    realRoots.push(parent);
    // Stop after the witness, before the fixture's fake network boundary.
    const root = path.join(parent, "r".repeat(100));
    return { parent, root, prepared: vi.fn() };
  }

  it("reports the descriptor identity of the created directory and removes only its empty staging parent", async () => {
    const f = await prepare();
    await expect(
      startCodexCallerRelay({
        root: f.root,
        onDirectoryPrepared: f.prepared,
      }),
    ).rejects.toThrow("CALLER_RELAY_SOCKET_PATH_TOO_LONG");
    const actual = await realFs.lstat(f.root);
    expect(f.prepared).toHaveBeenCalledOnce();
    expect(f.prepared.mock.calls[0]![0]).toMatchObject({
      path: await realFs.realpath(f.root),
      created: true,
      dev: actual.dev,
      ino: actual.ino,
      uid: actual.uid,
      mode: actual.mode,
    });
    expect(await realFs.readdir(f.parent)).toEqual([path.basename(f.root)]);
  });

  it.each(["directory", "symlink"] as const)(
    "refuses a %s replacement between publication and the first path stat",
    async (replacement) => {
      const f = await prepare();
      const moved = path.join(f.parent, "child-created");
      let original: Awaited<ReturnType<typeof realFs.lstat>> | undefined;
      boundaries.rename.mockImplementationOnce(async (from, to) => {
        await realFs.rename(from, to);
        original = await realFs.lstat(to);
        await realFs.rename(to, moved);
        if (replacement === "directory")
          await realFs.mkdir(to, { mode: 0o700 });
        else await realFs.symlink(moved, to);
      });
      await expect(
        startCodexCallerRelay({
          root: f.root,
          onDirectoryPrepared: f.prepared,
        }),
      ).rejects.toThrow("CALLER_RELAY_ROOT_CHANGED");
      expect(f.prepared).not.toHaveBeenCalled();
      expect(boundaries.createServer).not.toHaveBeenCalled();
      const owned = await realFs.lstat(moved);
      expect([owned.dev, owned.ino]).toEqual([original!.dev, original!.ino]);
      expect(await realFs.readdir(moved)).toEqual([]);
      const foreign = await realFs.lstat(f.root);
      expect(foreign.ino).not.toBe(owned.ino);
      expect(foreign.isSymbolicLink()).toBe(replacement === "symlink");
    },
  );

  it("refuses a staged directory replaced after open but before the first descriptor stat", async () => {
    const f = await prepare();
    const moved = path.join(f.parent, "child-created");
    let substituted: string | undefined;
    boundaries.open.mockImplementation(async (file, flags) => {
      const handle = await realFs.open(file, flags);
      // The initial shared path is absent. This hook runs on the fresh staged
      // directory, before prepareRoot can take its first identity observation.
      await realFs.rename(file, moved);
      await realFs.mkdir(file, { mode: 0o700 });
      substituted = file;
      return handle;
    });
    await expect(
      startCodexCallerRelay({ root: f.root, onDirectoryPrepared: f.prepared }),
    ).rejects.toThrow("CALLER_RELAY_ROOT_CHANGED");
    expect(f.prepared).not.toHaveBeenCalled();
    expect(boundaries.createServer).not.toHaveBeenCalled();
    expect(boundaries.rename).not.toHaveBeenCalled();
    await expect(realFs.lstat(f.root)).rejects.toMatchObject({
      code: "ENOENT",
    });
    const owned = await realFs.lstat(moved);
    const foreign = await realFs.lstat(substituted!);
    expect([foreign.dev, foreign.ino]).not.toEqual([owned.dev, owned.ino]);
    expect(await realFs.readdir(moved)).toEqual([]);
    expect(await realFs.readdir(substituted!)).toEqual([]);
  });

  it("never reports an existing directory as child-created", async () => {
    const f = await prepare();
    await realFs.mkdir(f.root, { mode: 0o700 });
    await expect(
      startCodexCallerRelay({
        root: f.root,
        onDirectoryPrepared: f.prepared,
      }),
    ).rejects.toThrow("CALLER_RELAY_SOCKET_PATH_TOO_LONG");
    expect(f.prepared.mock.calls[0]![0]).toMatchObject({ created: false });
    expect(boundaries.mkdtemp).not.toHaveBeenCalled();
    expect(boundaries.rename).not.toHaveBeenCalled();
  });
});

describe("one invocation (actual handlers, CPU boundaries)", () => {
  const answered = {
    ok: true,
    operation: "invoke",
    operationId: "fixture-operation",
    output,
  };

  it("reads a frame that arrives in pieces", async () => {
    const f = await fixture();
    transfer = (_from, _index, data) => [
      data.subarray(0, 3),
      data.subarray(3, data.length - 1),
      data.subarray(data.length - 1),
    ];
    expect(await f.client.request(f.operation)).toEqual(answered);
    expect(f.invoke).toHaveBeenCalledTimes(1);
  });

  it("answers a repeated operation without invoking its tool again", async () => {
    const f = await fixture();
    const description = await f.client.request({
      operation: "describe",
      ticket: f.turn.ticket,
      binding: f.turn.binding,
    });
    expect(description.ok && description.operation).toBe("describe");
    const first = await f.client.request(f.operation);
    expect(await f.client.request(f.operation)).toEqual(first);
    expect(f.invoke).toHaveBeenCalledTimes(1);
    expect(connections).toHaveLength(3);
  });

  it("keeps the answer whose reply was lost", async () => {
    const f = await fixture();
    transfer = (from, index, data) =>
      from === "server" && index === 0 ? [] : [data];
    await expect(f.client.request(f.operation)).rejects.toThrow(
      "CALLER_RELAY_RESPONSE_INVALID",
    );
    expect(await f.client.request(f.operation)).toEqual(answered);
    expect(f.invoke).toHaveBeenCalledTimes(1);
  });

  it("refuses another operation while one runs, and takes it afterwards", async () => {
    const f = await fixture();
    let release!: () => void;
    const barrier = new Promise<void>((resolve) => {
      release = resolve;
    });
    f.invoke.mockImplementationOnce(async () => {
      await barrier;
      return output;
    });
    const pending = f.client.request(f.operation);
    await flush();
    const other = {
      ...f.operation,
      operationId: "another-operation",
      token: "0".repeat(64),
    };
    refused(await rawRequest(other), "CALLER_RELAY_OPERATION_IN_PROGRESS");
    release();
    await expect(pending).resolves.toEqual(answered);
    expect(await rawRequest(other)).toEqual({
      ...answered,
      operationId: "another-operation",
    });
    expect(f.invoke).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["binding", "f".repeat(64), "CALLER_RELAY_BINDING_INVALID"],
    ["ticket", "f".repeat(64), "CALLER_RELAY_TICKET_NOT_FOUND"],
    ["token", "f".repeat(64), "CALLER_RELAY_UNAUTHORIZED"],
    ["operation", "describe", "CALLER_RELAY_REQUEST_INVALID"],
    ["operation", "received", "CALLER_RELAY_REQUEST_INVALID"],
  ])("refuses a crossed %s before the tool", async (field, value, code) => {
    const f = await fixture();
    mutate("client", 0, (request) => {
      request[field] = value;
    });
    await f.client.request(f.operation);
    refused(responseFrame(0), code);
    expect(f.invoke).not.toHaveBeenCalled();
  });

  it.each([
    [
      "two frames",
      (data: Buffer) => Buffer.concat([data, data]),
      "CALLER_RELAY_REQUEST_INVALID",
    ],
    [
      "an oversized frame",
      () => Buffer.alloc(CALLER_RELAY_MAX_FRAME_BYTES + 1, 0x78),
      "CALLER_RELAY_REQUEST_TOO_LARGE",
    ],
  ])("refuses %s before the tool", async (_name, change, code) => {
    const f = await fixture();
    transfer = (from, _index, data) =>
      from === "client" ? [change(data)] : [data];
    await f.client.request(f.operation);
    refused(responseFrame(0), code);
    expect(f.invoke).not.toHaveBeenCalled();
  });

  it.each([
    ["non-text output", 1, "CALLER_RELAY_OUTPUT_INVALID"],
    [
      "output over the character limit",
      "x".repeat(512 * 1_024 + 1),
      "CALLER_RELAY_OUTPUT_INVALID",
    ],
    [
      "escaped output over the frame",
      "\\".repeat(400_000),
      "CALLER_RELAY_OUTPUT_TOO_LARGE",
    ],
    [
      "multibyte output over the frame",
      "🍐".repeat(200_000),
      "CALLER_RELAY_OUTPUT_TOO_LARGE",
    ],
  ])("refuses %s and does not run it again", async (_name, value, code) => {
    const f = await fixture();
    f.invoke.mockResolvedValue(value as string);
    const refusal = { ok: false, error: { code, retry: "never" } };
    expect(await f.client.request(f.operation)).toEqual(refusal);
    expect(await f.client.request(f.operation)).toEqual(refusal);
    expect(f.invoke).toHaveBeenCalledTimes(1);
  });

  it("says nothing of a tool's own error", async () => {
    const f = await fixture();
    f.invoke.mockRejectedValue(new Error("fixture private diagnostic"));
    expect(await f.client.request(f.operation)).toEqual({
      ok: false,
      error: { code: "CALLER_RELAY_NATIVE_TOOL_FAILED", retry: "never" },
    });
    expect(f.runtime.diagnostics().lastRefusalCode).toBe(
      "CALLER_RELAY_NATIVE_TOOL_FAILED",
    );
  });
});
