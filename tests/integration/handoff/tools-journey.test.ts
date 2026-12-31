import { randomUUID } from "node:crypto";
import { afterAll, afterEach, beforeAll, expect, it } from "vitest";
import {
  buildComputerMcp,
  computerMcp,
  connectorRoot,
  type ComputerMcp,
} from "../../fixtures/computer-mcp-process.ts";
import {
  handoffRevision,
  startHandoffEngine,
  type HandoffEngine,
} from "../../fixtures/handoff-engine.ts";

// A whole journey as ChatGPT makes it: an MCP client over stdio, the engine's
// Computer MCP process, its real socket client and framing, and a
// scripted engine. No Go engine, Codex, tunnel or app.
let built: Awaited<ReturnType<typeof buildComputerMcp>>;
beforeAll(async () => {
  built = await buildComputerMcp();
}, 300_000);
afterAll(() => built?.remove());

const cleanup: (() => unknown)[] = [];
afterEach(async () => {
  while (cleanup.length) await cleanup.pop()!();
});

const connector = (options: Parameters<typeof startHandoffEngine>[3] = {}) =>
  connectorRoot(cleanup, (socketPath, binding, token) =>
    startHandoffEngine(socketPath, binding, token, options),
  );
const adapter = (launch: string) => computerMcp(cleanup, built.command, launch);

const goal =
  "PRIVATE goal: fix the test in src only; run it; report what changed";

async function listProjects(chat: ComputerMcp) {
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
async function follow(
  chat: ComputerMcp,
  engine: HandoffEngine,
  taskId: string,
) {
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
  expect((await chat.tools()).map((tool) => tool.name)).toEqual(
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
  const { engine, launch } = await connector({ cutAfter: "create" });
  const chat = await adapter(launch);
  const args = await listProjects(chat);
  const operationId = randomUUID();
  // The connection ends under the call: ChatGPT is told before the process
  // goes.
  expect(
    await chat.call("coding_task_create", { ...args, operationId }),
  ).toMatchObject({ status: "unknown", operationId });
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

it("passes on that the service offers nothing now, never as unknown", async () => {
  const { engine, launch } = await connector({ unavailable: true });
  const chat = await adapter(launch);
  const code = "TASK_CAPABILITY_UNAVAILABLE";
  expect(await chat.call("coding_project_list")).toMatchObject({
    status: "unavailable",
    code,
  });
  const operationId = randomUUID();
  expect(
    await chat.call("coding_task_create", {
      operationId,
      projectId: "project",
      expectedRevision: handoffRevision,
      message: goal,
    }),
  ).toMatchObject({ status: "unavailable", code, operationId });
  expect(engine.creates()).toBe(0);
}, 60_000);

it("lists the coding tools and refuses them where the handoff is switched off", async () => {
  const { engine, launch } = await connector({ off: true });
  const chat = await adapter(launch);
  expect(
    (await chat.tools()).filter((tool) => tool.name.startsWith("coding_")),
  ).toHaveLength(8);
  const refused = {
    status: "refused",
    code: "connector_method_unsupported",
    message: expect.stringContaining("Farol was started without coding tasks"),
  };
  expect(await chat.call("coding_project_list")).toMatchObject(refused);
  expect(
    await chat.call("coding_task_create", {
      operationId: randomUUID(),
      projectId: "project",
      expectedRevision: handoffRevision,
      message: goal,
    }),
  ).toMatchObject(refused);
  expect(engine.requests).toEqual([]);
}, 60_000);

it.each(["message", "stop"] as const)(
  "tells a lost %s answer as unknown and does not send it again",
  async (action) => {
    const { engine, launch } = await connector({ cutAfter: action });
    const chat = await adapter(launch);
    const created = await chat.call("coding_task_create", {
      ...(await listProjects(chat)),
      operationId: randomUUID(),
    });
    const taskId = created.data!.taskId as string;
    // The first read after the start does not know the outcome yet.
    await chat.call("coding_task_status", { taskId });
    const status = await chat.call("coding_task_status", { taskId });
    const { dispatchId } = status.data!.row as { dispatchId: string };
    const operationId = randomUUID();
    expect(
      await chat.call(`coding_task_${action}`, {
        operationId,
        taskId,
        dispatchId,
        ...(action === "message" ? { message: "PRIVATE correction" } : {}),
      }),
    ).toMatchObject({ status: "unknown", operationId });
    await chat.ended;

    const again = await adapter(launch);
    expect(
      await again.call("coding_task_operation_read", { operationId }),
    ).toMatchObject({ status: "ok", data: { operationId, accepted: true } });
    expect(methods(engine, `task.handoff.${action}`)).toHaveLength(1);
  },
  60_000,
);
