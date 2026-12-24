import { randomBytes, randomUUID } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { Client } from "@modelcontextprotocol/client";
import { StdioClientTransport } from "@modelcontextprotocol/client/stdio";
import { build } from "esbuild";
import { afterAll, afterEach, beforeAll, expect, it } from "vitest";
import { connectorLaunchBasename } from "../../../apps/desktop/bridge/connector-launch.ts";
import {
  startHandoffEngine,
  type HandoffEngine,
} from "../../fixtures/handoff-engine.ts";

// A whole journey as ChatGPT makes it: an MCP client over stdio, the bundled
// Computer MCP process of the package, its real socket client and framing, and a
// scripted engine. No Go engine, Codex, tunnel or app.

// Linux has no /private/tmp: its shared temporary directory stands in for the
// connector's parent, in this bundle only. The application keeps "/private/tmp".
const parent = process.platform === "linux" ? "/tmp" : "/private/tmp";
let bundle = "";
let built = "";

beforeAll(async () => {
  built = fs.mkdtempSync(path.join(os.tmpdir(), "farol-handoff-journey-"));
  bundle = path.join(built, "computer-mcp.cjs");
  await build({
    entryPoints: [path.resolve("apps/desktop/computer-mcp/main.ts")],
    outfile: bundle,
    bundle: true,
    platform: "node",
    format: "cjs",
    target: "node24",
    logLevel: "silent",
    plugins: [
      {
        name: "connector-parent",
        setup(setup) {
          setup.onLoad({ filter: /[\\/]bridge[\\/]parent\.ts$/ }, () => ({
            contents: `export const connectorParent = ${JSON.stringify(parent)};`,
            loader: "ts",
          }));
        },
      },
    ],
  });
}, 60_000);
afterAll(() => fs.rmSync(built, { recursive: true, force: true }));

const cleanup: (() => unknown)[] = [];
afterEach(async () => {
  while (cleanup.length) await cleanup.pop()!();
});

// One connector root as the Go backend makes it, with the engine on its socket.
async function connector(cutAfterCreate = false) {
  const root = fs.mkdtempSync(path.join(parent, "farol-mcp-journey-"));
  cleanup.push(() => fs.rmSync(root, { recursive: true, force: true }));
  const socketPath = path.join(root, "computer.sock");
  const binding = {
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  const token = randomBytes(32).toString("hex");
  const engine = await startHandoffEngine(socketPath, binding, token, {
    cutAfterCreate,
  });
  cleanup.push(() => engine.close());
  const launch = path.join(root, connectorLaunchBasename);
  fs.writeFileSync(
    launch,
    JSON.stringify({
      schema: "farol-go-connector/1",
      lifecycleRoot: path.join(root, "lifecycle"),
      challengeSha256: "c".repeat(64),
      opened: {
        endpoint: { binding, socketPath, token },
        execution: {
          ownerId: "owner",
          sessionId: "session",
          taskId: "task",
          taskEpoch: "1",
          participantId: "participant",
          turnId: "turn",
          generation: "1",
        },
        admissionOperationId: "admission",
      },
    }),
    { mode: 0o600 },
  );
  return { engine, launch };
}

// One adapter process, spoken to as ChatGPT's side speaks to it.
async function adapter(launch: string) {
  const transport = new StdioClientTransport({
    command: process.execPath,
    args: [bundle, "--launch-contract", launch],
    env: { PATH: "/usr/bin:/bin" },
    stderr: "pipe",
  });
  let said = "";
  transport.stderr!.on("data", (bytes) => (said += String(bytes)));
  const client = new Client({ name: "chatgpt-journey", version: "1" });
  const ended = new Promise<void>((resolve) => (client.onclose = resolve));
  cleanup.push(() => client.close());
  await client.connect(transport);
  return {
    ended,
    stderr: () => said,
    close: () => client.close(),
    tools: async () => (await client.listTools()).tools.map((t) => t.name),
    call: async (name: string, args: Record<string, unknown> = {}) => {
      const out = await client.callTool({ name, arguments: args });
      return out.structuredContent as {
        status: string;
        code?: string;
        operationId?: string;
        data?: Record<string, unknown>;
      };
    },
  };
}
type Adapter = Awaited<ReturnType<typeof adapter>>;

const goal =
  "PRIVATE goal: fix the test in src only; run it; report what changed";

async function listProjects(chat: Adapter) {
  const listed = await chat.call("coding_project_list");
  expect(listed.status).toBe("ok");
  const [project] = listed.data!.projects as {
    projectId: string;
    revision: string;
    capabilities: { create: boolean };
  }[];
  expect(project!.capabilities.create).toBe(true);
  return {
    projectId: project!.projectId,
    expectedRevision: project!.revision,
    message: goal,
  };
}

// From a started task to its result: status until running, correct it, stop it,
// wait for the end and read what it left.
async function follow(chat: Adapter, engine: HandoffEngine, taskId: string) {
  const status = async (includeResult = false) => {
    const out = await chat.call("coding_task_status", {
      taskId,
      ...(includeResult ? { includeResult } : {}),
    });
    expect(out.status).toBe("ok");
    return out.data as {
      row: { lifecycle: string; dispatchId: string };
      result?: { text: string; lifecycle: string };
    };
  };
  const until = async (lifecycle: string) => {
    const seen: string[] = [];
    while (seen.at(-1) !== lifecycle) {
      expect(seen.length).toBeLessThan(5);
      seen.push((await status()).row.lifecycle);
    }
    return seen;
  };
  expect(await until("running")).toEqual(["outcome_unknown", "running"]);
  const { dispatchId } = (await status()).row;
  const sent = await chat.call("coding_task_message", {
    operationId: randomUUID(),
    taskId,
    dispatchId,
    message: "PRIVATE correction",
  });
  expect(sent.status).toBe("ok");
  expect(engine.messages()).toEqual(["PRIVATE correction"]);
  const stopped = await chat.call("coding_task_stop", {
    operationId: randomUUID(),
    taskId,
    dispatchId,
  });
  expect(stopped).toMatchObject({
    status: "ok",
    data: { requested: true, ended: false },
  });
  await until("interrupted");
  expect((await status(true)).result).toMatchObject({
    lifecycle: "interrupted",
    text: "stopped after 1 correction(s)",
  });
}

const methods = (engine: HandoffEngine, method: string) =>
  engine.requests.filter((request) => request.method === method);

it("takes a task from the project list to its result", async () => {
  const { engine, launch } = await connector();
  const chat = await adapter(launch);
  expect(await chat.tools()).toEqual(
    expect.arrayContaining([
      "coding_project_list",
      "coding_task_list",
      "coding_task_status",
      "coding_task_operation_read",
      "coding_task_create",
      "coding_task_message",
      "coding_task_continue",
      "coding_task_stop",
    ]),
  );
  const args = await listProjects(chat);
  const operationId = randomUUID();
  const created = await chat.call("coding_task_create", {
    ...args,
    operationId,
  });
  expect(created).toMatchObject({
    status: "ok",
    operationId,
    data: { accepted: true, dispatchId: operationId },
  });
  await follow(chat, engine, created.data!.taskId as string);
  expect(engine.creates()).toBe(1);
  expect(methods(engine, "task.handoff.create")).toHaveLength(1);

  await chat.close();
  await chat.ended;
  // The process left as a member, with nothing unresolved.
  expect(chat.stderr()).toContain(
    'FAROL_MCP_GO_DRAIN:{"schema":1,"drained":true,"effectsUnresolved":false}',
  );
  const logged = JSON.stringify(engine.rows);
  expect(logged).toContain("coding_task_create");
  expect(logged).not.toContain("PRIVATE");
}, 60_000);

it("settles a create whose answer was cut off, without a second start", async () => {
  const { engine, launch } = await connector(true);
  const chat = await adapter(launch);
  const args = await listProjects(chat);
  const operationId = randomUUID();
  // The connection ends under the call: ChatGPT gets an unknown answer, or
  // none at all where the process is gone first.
  const lost = await chat
    .call("coding_task_create", { ...args, operationId })
    .catch(() => undefined);
  if (lost) expect(lost).toMatchObject({ status: "unknown", operationId });
  await chat.ended;
  expect(engine.creates()).toBe(1);
  expect(methods(engine, "task.handoff.create")).toHaveLength(1);

  const again = await adapter(launch);
  expect(engine.connections()).toBe(2);
  const read = await again.call("coding_task_operation_read", { operationId });
  expect(read).toMatchObject({
    status: "ok",
    data: { operationId, accepted: true, receipt: { state: "known" } },
  });
  const taskId = read.data!.taskId as string;
  // Sent again under the same operation ID, it names the same task.
  expect(
    await again.call("coding_task_create", { ...args, operationId }),
  ).toMatchObject({ status: "ok", data: { taskId } });
  expect(
    methods(engine, "task.handoff.create").map((r) => r.operationId),
  ).toEqual([operationId, operationId]);
  await follow(again, engine, taskId);
  expect(engine.creates()).toBe(1);
}, 60_000);
