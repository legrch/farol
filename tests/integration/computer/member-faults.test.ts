import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs";
import path from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";
import {
  buildComputerMcp,
  computerMcp,
  connectorRoot,
} from "../../fixtures/computer-mcp-process.ts";
import {
  serveConnector,
  type Fields,
  type Scripted,
} from "../../fixtures/connector-engine.ts";
import { restoreLaunch } from "../../support/connect.ts";

const sha256 = (text: string) =>
  createHash("sha256").update(text).digest("hex");

// What a caller gets when the process or its engine fails under a call: the
// bundled Computer MCP process over stdio, its real socket client and framing,
// and an engine that answers as the script says. No Go engine, tunnel or app.
let adapter: Awaited<ReturnType<typeof buildComputerMcp>>;
beforeAll(async () => {
  adapter = await buildComputerMcp();
}, 300_000);
afterAll(() => adapter?.remove());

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
  return { engine, model: await computerMcp(cleanup, adapter.command, launch) };
}

// What Go says of a command that runs and has written nothing.
const running = (body: Fields): Fields => ({
  execution: body.execution,
  callId: body.callId,
  operationId: body.operationId,
  handle: body.handle,
  state: "running",
  rootState: "running",
  rootWaited: false,
  supervisorState: "running",
  exitSignal: 0,
  groupCleanup: "pending",
  descendantCleanup: "pending",
  stdoutBase64: "",
  stderrBase64: "",
  stdoutOffset: body.stdoutOffset,
  stderrOffset: body.stderrOffset,
  stdoutNext: "0",
  stderrNext: "0",
  stdoutBytes: "0",
  stderrBytes: "0",
  outputLimitReached: false,
  outputDrained: false,
  cancelRequested: false,
  timedOut: false,
  authorityLost: false,
});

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

// The process that left as a member ends with 0, whether a Stop, the client or
// the end of its stdin closed it. On a Stop nobody ends it: it does so itself.
it.each(["a Stop", "SIGTERM", "the end of stdin"])(
  "leaves as a member on %s during a read of a running command",
  async (how) => {
    let looks = 0;
    let looked = () => {};
    const waiting = new Promise<void>((resolve) => (looked = resolve));
    const { engine, launch } = await connectorRoot(
      cleanup,
      (path, binding, token) =>
        serveConnector(path, binding, token, methods, (_method, body) => {
          if (++looks === 2) looked();
          return { data: running(body) };
        }),
    );
    // Its own pipes, so that the exit of the process is seen.
    const child = spawn(
      adapter.command[0],
      [...adapter.command.slice(1), "--launch-contract", launch],
      { env: { PATH: "/usr/bin:/bin" }, stdio: ["pipe", "pipe", "ignore"] },
    );
    cleanup.push(() => child.kill("SIGKILL"));
    child.stdout.resume();
    const send = (message: object) =>
      child.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
    send({
      id: 1,
      method: "initialize",
      params: {
        protocolVersion: "2025-06-18",
        capabilities: {},
        clientInfo: { name: "closing", version: "1" },
      },
    });
    await once(child.stdout, "data");
    send({ method: "notifications/initialized" });
    send({
      id: 2,
      method: "tools/call",
      params: {
        name: "computer_shell_read",
        arguments: { operationId: "command-1", handle: "process-1" },
      },
    });
    await waiting;
    const exited = once(child, "exit");
    if (how === "a Stop") engine.stop();
    else if (how === "SIGTERM") child.kill("SIGTERM");
    else child.stdin.end();
    expect(await exited).toEqual([0, null]);
    expect(engine.asked).toContain("computer.member.leave");
  },
  20_000,
);

it("asks the engine for the read and nothing else beside its log rows", async () => {
  const { engine, model } = await chat((_method, body) => ({
    data: { ...body, text: "", bytes: "0", sha256: sha256("") },
  }));
  const from = engine.asked.length;
  await model.call("computer_workspace_read", file);
  await vi.waitFor(() => expect(engine.rows).toHaveLength(2), {
    timeout: 10_000,
  });
  expect(
    engine.asked.slice(from).filter((m) => m !== "operation.log.append"),
  ).toEqual(["computer.workspace.read"]);
});

it("writes a large answer out whole to a slow reader before it ends", async () => {
  const text = "x".repeat(256 * 1024);
  let asked = () => {};
  const arrived = new Promise<void>((resolve) => (asked = resolve));
  const { engine, launch } = await connectorRoot(
    cleanup,
    (path, binding, token) =>
      serveConnector(path, binding, token, methods, (_method, body) => {
        asked();
        return {
          data: {
            ...body,
            text,
            bytes: String(text.length),
            sha256: sha256(text),
          },
        };
      }),
  );
  // Its own pipes: the SDK's client takes what is written as it comes.
  const child = spawn(
    adapter.command[0],
    [...adapter.command.slice(1), "--launch-contract", launch],
    { env: { PATH: "/usr/bin:/bin" }, stdio: ["pipe", "pipe", "ignore"] },
  );
  cleanup.push(() => child.kill("SIGKILL"));
  let out = "";
  let answered = () => {};
  const initialized = new Promise<void>((resolve) => (answered = resolve));
  child.stdout.on("data", (bytes) => {
    out += String(bytes);
    if (out.includes("\n")) answered();
  });
  const send = (message: object) =>
    child.stdin.write(JSON.stringify({ jsonrpc: "2.0", ...message }) + "\n");
  send({
    id: 1,
    method: "initialize",
    params: {
      protocolVersion: "2025-06-18",
      capabilities: {},
      clientInfo: { name: "slow-reader", version: "1" },
    },
  });
  await initialized;
  child.stdout.pause();
  send({ method: "notifications/initialized" });
  send({
    id: 2,
    method: "tools/call",
    params: { name: "computer_workspace_read", arguments: file },
  });
  await arrived;
  await sleep(200);
  const closed = once(child, "close");
  engine.stop();
  await sleep(300);
  child.stdout.resume();
  await closed;
  const answer = JSON.parse(out.trim().split("\n").at(-1)!);
  expect(answer.id).toBe(2);
  expect(answer.result.structuredContent.data.text).toHaveLength(text.length);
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

// Without its launch file the process ends in the loader and tries no
// connection. Put back, the file takes it to the address of the engine that is
// gone: the same exit, and here it is seen to have come.
it("comes to the address of a restored launch file once and ends", async () => {
  const { engine, launch } = await connectorRoot(
    cleanup,
    (path, binding, token) =>
      serveConnector(path, binding, token, methods, () => "hold"),
  );
  const bytes = fs.readFileSync(launch);
  await engine.close();
  fs.rmSync(path.dirname(launch), { recursive: true });
  const ends = async () => {
    const child = spawn(
      adapter.command[0],
      [...adapter.command.slice(1), "--launch-contract", launch],
      { env: { PATH: "/usr/bin:/bin" }, stdio: ["pipe", "ignore", "ignore"] },
    );
    cleanup.push(() => child.kill("SIGKILL"));
    expect(await once(child, "exit")).toEqual([1, null]);
  };
  await ends();
  const restored = await restoreLaunch(launch, bytes);
  await expect(restoreLaunch(launch, bytes)).rejects.toThrow("EEXIST");
  await ends();
  const came = await restored.witness();
  await ends();
  expect(await came()).toEqual({ connections: 1, hellos: 1 });
  await restored.remove();
  expect(fs.existsSync(path.dirname(launch))).toBe(false);
}, 20_000);
