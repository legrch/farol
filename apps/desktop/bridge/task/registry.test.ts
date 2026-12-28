import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";
import { readFileSync } from "node:fs";
import path from "node:path";
import { PassThrough } from "node:stream";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { orderRows, orderTable } from "../../../../tests/support/order";
import { orderSteps } from "../../../../tests/support/tasks";
import { Client } from "../client.ts";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../errors.ts";
import { Decoder, frame } from "../frame.ts";
import { TaskModelPolicyBridge } from "./policy.ts";
import {
  TaskRegistryBridge,
  taskPlans,
  type RegistryAnswer,
} from "./registry.ts";
import type {
  Json,
  Outcome,
  Request,
  TaskRegistryCommand,
  TaskRegistryTask,
} from "../wire.ts";

// The client over a scripted core: each method answers what the test queued
// for it, and every request is kept. No process or file is involved; the same
// client runs against the real Go service in tests/contract.

const context = { profileId: "profile", backendGeneration: "1" };

type Reply = Partial<Outcome> | Error | Promise<Partial<Outcome>>;
type Call = Readonly<{
  method: string;
  body: Json;
  id: string;
  operationId: string | undefined;
}>;

function core() {
  const calls: Call[] = [];
  const queued = new Map<string, Reply[]>();
  let lost: BridgeError | undefined;
  const late: ((reply: Partial<Outcome>) => void)[] = [];
  const client: Pick<Client, "request" | "verifiedContext"> = {
    get verifiedContext() {
      if (lost) throw lost;
      return context;
    },
    async request(method, body, options = {}) {
      calls.push({
        method,
        body,
        id: options.id!,
        operationId: options.operationId,
      });
      const reply = queued.get(method)?.shift();
      if (reply === undefined) throw new Error(`unscripted ${method}`);
      const whole = (answer: Partial<Outcome>): Outcome => ({
        status: "ok",
        requestId: options.id!,
        context,
        ...(options.operationId === undefined
          ? {}
          : { operationId: options.operationId }),
        ...answer,
      });
      if (reply instanceof ReadExpiredError)
        late.push((answer) => options.late!(whole(answer)));
      if (reply instanceof Error) throw reply;
      if (reply instanceof Promise) return whole(await reply);
      return whole(reply);
    },
  };
  return {
    calls,
    client,
    late,
    methods: () => calls.map((call) => call.method.slice(14)),
    lose(error: BridgeError) {
      lost = error;
    },
    on(method: string, ...replies: Reply[]) {
      // A name without a dot is the registry's own.
      const name = method.includes(".") ? method : `task.registry.${method}`;
      queued.set(name, [...(queued.get(name) ?? []), ...replies]);
    },
  };
}

function wire(
  taskId: string,
  fields: Partial<TaskRegistryTask> = {},
): TaskRegistryTask {
  return {
    taskId,
    sessionId: `${taskId}-session`,
    turnId: `${taskId}-turn`,
    label: `Task ${taskId}`,
    hasComputer: false,
    pinned: false,
    lifecycle: "idle",
    ...fields,
  };
}

function shaped(taskId: string, fields: Record<string, unknown> = {}) {
  return {
    taskId,
    sessionId: `${taskId}-session`,
    turnId: `${taskId}-turn`,
    label: `Task ${taskId}`,
    provider: "chatgpt",
    requestedModel: null,
    observedModel: null,
    requestedMode: null,
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "idle",
    ...fields,
  };
}

const state = (revision: number, ...tasks: TaskRegistryTask[]): Reply => ({
  data: { revision: String(revision), tasks } as unknown as Json,
});
const change = (revision: number, task?: TaskRegistryTask): Reply => ({
  data: {
    revision: String(revision),
    ...(task ? { task } : {}),
  } as unknown as Json,
});
const lostAnswer = () => new BridgeError("unknown", "response_timeout");

// A client that holds tasks "a" and "b" at revision 10.
async function opened() {
  const fake = core();
  const bridge = new TaskRegistryBridge(fake.client);
  fake.on("open", state(10, wire("a"), wire("b")));
  await bridge.open();
  fake.calls.length = 0;
  return { fake, bridge, a: bridge.ref("a")!, b: bridge.ref("b")! };
}

type Opened = Awaited<ReturnType<typeof opened>>;

const agent = {
  phase: "running",
  workspaceId: "workspace",
  parentDelivery: "pending",
  workspaceEnforcement: "verified",
  resultAvailable: false,
} as const;

// Every command of the client with the body it must send and an answer it
// takes from the state above.
const commands: readonly Readonly<{
  name: string;
  method: string;
  run: (o: Opened) => Promise<RegistryAnswer<unknown>>;
  body: Json;
  reply: Reply;
}>[] = [
  {
    name: "open",
    method: "open",
    run: (o) => o.bridge.open(),
    body: {},
    reply: state(10, wire("a"), wire("b")),
  },
  {
    name: "read",
    method: "read",
    run: (o) => o.bridge.read(),
    body: {},
    reply: state(10, wire("a"), wire("b")),
  },
  {
    name: "admit",
    method: "admit",
    run: (o) => o.bridge.admit(),
    body: {},
    reply: change(11, wire("c")),
  },
  {
    name: "cancel",
    method: "cancel",
    run: (o) => o.bridge.cancel(o.a),
    body: { taskId: "a", turnId: "a-turn" },
    reply: { data: { revision: "10", ticket: "ticket-1" } },
  },
  {
    name: "cancelled",
    method: "cancelled",
    run: (o) => o.bridge.cancelled("ticket-1", "cancelled"),
    body: { ticket: "ticket-1", result: "cancelled" },
    reply: change(11, wire("a", { lifecycle: "cancelled" })),
  },
  {
    name: "observe",
    method: "observe",
    run: (o) => o.bridge.observe(o.a, { window: "opened" }),
    body: { taskId: "a", turnId: "a-turn", window: "opened" },
    reply: change(10, wire("a")),
  },
  {
    name: "edit",
    method: "edit",
    run: (o) => o.bridge.edit(o.a, { label: "New name" }),
    body: { taskId: "a", turnId: "a-turn", label: "New name" },
    reply: change(11, wire("a", { label: "New name" })),
  },
  {
    name: "close",
    method: "close",
    run: (o) => o.bridge.close(o.a),
    body: { taskId: "a", turnId: "a-turn" },
    reply: change(11),
  },
  {
    name: "drain",
    method: "drain",
    run: (o) => o.bridge.drain(),
    body: {},
    reply: { data: { revision: "10" } },
  },
];

// Every way a request can end other than done, with the answer it must be.
const endings: readonly Readonly<{
  name: string;
  reply: Reply;
  status: "refused" | "unavailable" | "unknown";
  code: string;
}>[] = [
  {
    name: "the owner refuses",
    reply: { status: "refused", code: "TASK_TURN_STALE" },
    status: "refused",
    code: "TASK_TURN_STALE",
  },
  {
    name: "the server refuses before any owner",
    reply: new BridgeError("refused", "stale backend context"),
    status: "refused",
    code: "stale backend context",
  },
  {
    name: "the owner is unavailable",
    reply: { status: "unavailable", code: "TASK_STATE_UNAVAILABLE" },
    status: "unavailable",
    code: "TASK_STATE_UNAVAILABLE",
  },
  {
    name: "the method is unsupported",
    reply: { status: "unsupported", code: "capability_unsupported" },
    status: "unavailable",
    code: "capability_unsupported",
  },
  {
    name: "the deadline passed before the write",
    reply: new RequestNotSentError("request_deadline_expired"),
    status: "unavailable",
    code: "request_deadline_expired",
  },
  {
    name: "the client refuses to frame it",
    reply: new BridgeError("refused", "oversized_request"),
    status: "unavailable",
    code: "oversized_request",
  },
  {
    name: "there is no backend",
    reply: new BridgeError("unavailable", "backend_unavailable"),
    status: "unavailable",
    code: "backend_unavailable",
  },
  {
    name: "the answer times out",
    reply: lostAnswer(),
    status: "unknown",
    code: "response_timeout",
  },
  {
    name: "the connection is lost",
    reply: new BridgeError("unknown", "backend_exited"),
    status: "unknown",
    code: "backend_exited",
  },
  {
    name: "the request fails in no known way",
    reply: new Error("broken"),
    status: "unknown",
    code: "task_registry_request_failed",
  },
  {
    name: "the owner does not know",
    reply: { status: "unknown", code: "TASK_STATE_UNCONFIRMED" },
    status: "unknown",
    code: "TASK_STATE_UNCONFIRMED",
  },
  {
    name: "the answer has another request's id",
    reply: { requestId: "other" },
    status: "unknown",
    code: "task_registry_answer_crossed",
  },
  {
    name: "the answer comes from another backend",
    reply: { context: { profileId: "profile", backendGeneration: "2" } },
    status: "unknown",
    code: "task_registry_answer_crossed",
  },
  {
    name: "the answer is unreadable",
    reply: { data: { revision: "eleven" } },
    status: "unknown",
    code: "task_registry_answer_unreadable",
  },
  {
    name: "the answer is done and carries a code",
    reply: { code: "TASK_NOT_FOUND" },
    status: "unknown",
    code: "task_registry_answer_unreadable",
  },
];

// The real client over a child that answers as Go does: one request after the
// other, a save after `saving` milliseconds.
async function serial(saving: number) {
  const child = Object.assign(new EventEmitter(), {
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    exitCode: null,
    signalCode: null,
  });
  child.stdin.once("finish", () => child.emit("close", 0, null));
  const answers: Record<string, (body: Record<string, unknown>) => object> = {
    "task.registry.open": () => ({
      status: "ok",
      data: { revision: "10", tasks: [wire("a")] },
    }),
    "task.registry.edit": () => ({
      status: "ok",
      data: { revision: "11", task: wire("a", { label: "New name" }) },
    }),
    "task.registry.steps": (body) =>
      body.pending
        ? { status: "refused", code: "TASK_OPERATION_IN_PROGRESS" }
        : { status: "ok", data: { steps: [] } },
    "task.registry.read": () => ({
      status: "ok",
      data: { revision: "11", tasks: [wire("a", { label: "New name" })] },
    }),
    "task.model.resolve": () => ({
      status: "ok",
      data: { revision: "7", status: "unavailable" },
    }),
  };
  let line = Promise.resolve();
  const take = (request: Request) => {
    const { body, operationId } = request.params as {
      body: Record<string, unknown>;
      operationId?: string;
    };
    const reply = (result: object) =>
      child.stdout.write(
        frame({
          jsonrpc: "2.0",
          id: request.id,
          result: {
            requestId: request.id,
            context,
            ...(operationId === undefined ? {} : { operationId }),
            ...result,
          },
        }),
      );
    if (request.method === "core.handshake") {
      reply({
        status: "ok",
        data: {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "build",
          ...context,
          capabilities: [],
          maxFrameBytes: 1048576,
        },
      });
      return;
    }
    line = line.then(async () => {
      if (request.method === "task.registry.edit")
        await new Promise((resolve) => setTimeout(resolve, saving));
      reply(answers[request.method]!(body));
    });
  };
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (raw) => take(raw as Request)),
  );
  const client = new Client(child as unknown as ChildProcessWithoutNullStreams);
  await client.handshake(
    {
      protocolMajor: 1,
      protocolMinor: 0,
      buildId: "build",
      profileId: "profile",
    },
    1000,
  );
  return client;
}

describe("a judgement behind a slow save", () => {
  afterEach(() => void vi.useRealTimers());

  it("waits for it, and the client lives", async () => {
    const client = await serial(6_000);
    const bridge = new TaskRegistryBridge(client);
    await bridge.open();
    vi.useFakeTimers();
    const saved = bridge.edit(bridge.ref("a")!, { label: "New name" });
    const clicked = bridge.steps({
      command: "activate",
      task: "a",
      closed: false,
      demo: false,
      pending: true,
      writable: true,
    });
    await vi.advanceTimersByTimeAsync(6_000);
    await expect(saved).resolves.toMatchObject({ status: "done" });
    await expect(clicked).resolves.toEqual({
      status: "refused",
      code: "TASK_OPERATION_IN_PROGRESS",
    });
    expect(bridge.usable).toBe(true);
    vi.useRealTimers();
    await client.close();
  });

  // Each changes nothing, so none may end the client for waiting its turn.
  it.each([
    [
      "a display read",
      (client: Client) => new TaskRegistryBridge(client).read(),
      { status: "done" },
    ],
    [
      "a model resolution",
      (client: Client) =>
        new TaskModelPolicyBridge(client).resolve(7, null, {
          harness: "codex",
        }),
      { status: "unavailable" },
    ],
  ])("%s waits for it, and the client lives", async (_, ask, answered) => {
    const client = await serial(6_000);
    const bridge = new TaskRegistryBridge(client);
    await bridge.open();
    vi.useFakeTimers();
    const saved = bridge.edit(bridge.ref("a")!, { label: "New name" });
    const waited = ask(client).then(
      (value) => value,
      (error: BridgeError) => ({ failed: error.code }),
    );
    await vi.advanceTimersByTimeAsync(6_000);
    await expect(waited).resolves.toMatchObject(answered);
    await expect(saved).resolves.toMatchObject({ status: "done" });
    expect(bridge.usable).toBe(true);
    vi.useRealTimers();
    await client.close();
  });
});

describe("task registry bridge", () => {
  it("is usable until its client ends", () => {
    const fake = core();
    const bridge = new TaskRegistryBridge(fake.client);
    expect(bridge.usable).toBe(true);
    fake.lose(new BridgeError("unavailable", "backend_unavailable"));
    expect(bridge.usable).toBe(false);
  });

  describe.each(commands)("$name", ({ method, run, body, reply }) => {
    it("sends one request of this shape and takes the answer", async () => {
      const o = await opened();
      o.fake.on(method, reply);
      expect((await run(o)).status).toBe("done");
      expect(o.fake.calls.map((call) => call.method)).toEqual([
        `task.registry.${method}`,
      ]);
      const [call] = o.fake.calls;
      expect(call!.body).toEqual(body);
      // Only a read takes no operation identity.
      expect(call!.operationId === undefined).toBe(method === "read");
    });

    it.each(endings)(
      "answers once and repeats nothing when $name",
      async (ending) => {
        const o = await opened();
        const failed =
          ending.reply instanceof Error
            ? ending.reply
            : // A crossed or unreadable answer keeps the command's own data.
              { ...reply, ...ending.reply };
        o.fake.on(method, failed);
        const read = state(10, wire("a"), wire("b"));
        const looks = ending.status === "unknown" && method !== "read";
        if (looks) o.fake.on("read", read);
        const answer = await run(o);
        expect(answer).toMatchObject({
          status: ending.status,
          code: ending.code,
        });
        expect(o.fake.methods()).toEqual(looks ? [method, "read"] : [method]);
        if (answer.status === "unknown")
          expect(answer.seen).toEqual(
            looks ? { revision: 10, tasks: [shaped("a"), shaped("b")] } : null,
          );
        expect(o.bridge.state).toEqual({
          revision: 10,
          tasks: [shaped("a"), shaped("b")],
        });
      },
    );
  });

  // While the pipe to the core is full nothing is written, so the same request
  // is asked for again until it is.
  const full = () => new RequestNotSentError();
  const rename = (o: Opened) => o.bridge.edit(o.a, { label: "New name" });
  const renamed = change(11, wire("a", { label: "New name" }));

  it("asks again until a full pipe takes the request", async () => {
    const o = await opened();
    o.fake.on("edit", full(), full(), renamed);
    await expect(rename(o)).resolves.toMatchObject({ status: "done" });
    expect(o.fake.methods()).toEqual(["edit", "edit", "edit"]);
    const [first, ...rest] = o.fake.calls;
    for (const again of rest) expect(again).toEqual(first);
  });

  it("answers at once when the client closes while the pipe is full", async () => {
    const o = await opened();
    o.fake.on(
      "edit",
      full(),
      new BridgeError("unavailable", "backend_unavailable"),
    );
    await expect(rename(o)).resolves.toEqual({
      status: "unavailable",
      code: "backend_unavailable",
    });
    expect(o.fake.calls).toHaveLength(2);
  });

  it("gives a pipe that stays full two seconds", async () => {
    const o = await opened();
    o.fake.on("edit", ...Array.from({ length: 1_000 }, full));
    vi.useFakeTimers();
    try {
      let answer: unknown;
      void rename(o).then((value) => (answer = value));
      await vi.advanceTimersByTimeAsync(1_900);
      expect(answer).toBeUndefined();
      await vi.advanceTimersByTimeAsync(200);
      expect(answer).toEqual({ status: "unavailable", code: "backpressure" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("asks no more when its wait ends after the two seconds", async () => {
    const o = await opened();
    o.fake.on("edit", full(), renamed);
    let now = 0;
    vi.useFakeTimers({ toFake: ["setTimeout"] });
    const clock = vi.spyOn(performance, "now").mockImplementation(() => now);
    try {
      let answer: unknown;
      void rename(o).then((value) => (answer = value));
      await vi.advanceTimersByTimeAsync(0);
      now = 2_500;
      await vi.advanceTimersByTimeAsync(10);
      expect(answer).toEqual({ status: "unavailable", code: "backpressure" });
      expect(o.fake.calls).toHaveLength(1);
    } finally {
      clock.mockRestore();
      vi.useRealTimers();
    }
  });

  it("asks no more once Quit gave up", async () => {
    const o = await opened();
    o.fake.on("edit", full(), renamed);
    const answer = rename(o);
    o.bridge.giveUp();
    await expect(answer).resolves.toEqual({
      status: "unavailable",
      code: "backpressure",
    });
    expect(o.fake.calls).toHaveLength(1);
  });

  it("sends nothing without a verified backend", async () => {
    const o = await opened();
    o.fake.lose(new BridgeError("unavailable", "handshake_required"));
    for (const command of commands)
      expect(await command.run(o)).toEqual({
        status: "unavailable",
        code: "handshake_required",
      });
    expect(o.fake.calls).toEqual([]);
  });

  it("hands out today's shape in today's order, and keeps what a command needs", async () => {
    const fake = core();
    const bridge = new TaskRegistryBridge(fake.client);
    expect(bridge.state).toBeNull();
    expect(bridge.ref("a")).toBeNull();
    fake.on(
      "open",
      state(
        7,
        wire("b", {
          pinned: true,
          requestedModel: "Account default",
          lifecycle: "running",
          conversationUrl: "https://chatgpt.com/c/b",
          agent: { ...agent, observation: "current" },
          context: { epoch: "3", phase: "active" },
        }),
        wire("a", {
          context: {
            epoch: "4",
            phase: "blocked",
            source: "retained_agent",
            code: "quota",
          },
        }),
      ),
    );
    const answer = await bridge.open();
    const expected = {
      revision: 7,
      tasks: [
        shaped("b", {
          pinned: true,
          requestedModel: "Account default",
          lifecycle: "running",
          agent: { ...agent, observation: "current" },
          context: { epoch: 3, phase: "active", source: null, code: null },
        }),
        shaped("a", {
          context: {
            epoch: 4,
            phase: "blocked",
            source: "retained_agent",
            code: "quota",
          },
        }),
      ],
    };
    expect(answer).toEqual({ status: "done", value: expected });
    expect(bridge.state).toEqual(expected);
    expect(bridge.ref("b")).toEqual({ taskId: "b", turnId: "b-turn" });
    expect(bridge.conversationUrl("b")).toBe("https://chatgpt.com/c/b");
    expect(bridge.conversationUrl("a")).toBeNull();
    // A reader cannot change what the client holds.
    bridge.state!.tasks.length = 0;
    expect(bridge.state).toEqual(expected);
  });

  it("answers a change with a copy, its nested parts included", async () => {
    const o = await opened();
    o.fake.on(
      "observe",
      // Two fields, two steps.
      change(
        12,
        wire("a", { agent, context: { epoch: "2", phase: "active" } }),
      ),
    );
    const answer = await o.bridge.observe(o.a, { agent });
    if (answer.status !== "done") throw new Error(answer.status);
    const held = o.bridge.state;
    answer.value.label = "Changed by the caller";
    answer.value.agent!.phase = "failed";
    answer.value.context!.epoch = 9;
    expect(o.bridge.state).toEqual(held);
    expect(o.bridge.state!.tasks[0]).toMatchObject({
      label: "Task a",
      agent: { phase: "running" },
      context: { epoch: 2 },
    });
  });

  it.each([
    ["a task the parsers refuse", wire("a", { label: "x".repeat(81) })],
    [
      "an address the URL parser refuses",
      wire("a", { conversationUrl: "not a url" }),
    ],
    [
      "a context epoch no number holds",
      wire("a", {
        context: { epoch: "18446744073709551615", phase: "active" },
      }),
    ],
  ])("calls %s unreadable", async (_name, task) => {
    const fake = core();
    const bridge = new TaskRegistryBridge(fake.client);
    fake.on("read", state(1, task));
    expect(await bridge.read()).toEqual({
      status: "unknown",
      code: "task_registry_answer_unreadable",
      seen: null,
    });
    expect(bridge.state).toBeNull();
  });

  it("calls an answer about another task or admission unreadable", async () => {
    for (const answered of [wire("b"), wire("a", { turnId: "later-turn" })]) {
      const o = await opened();
      o.fake.on("observe", change(11, answered));
      o.fake.on("read", state(10, wire("a"), wire("b")));
      expect(
        await o.bridge.observe(o.a, { activity: "running" }),
      ).toMatchObject({
        status: "unknown",
        code: "task_registry_answer_unreadable",
      });
    }
    const o = await opened();
    // A close answers no task, and every other change answers one.
    o.fake.on("close", change(11, wire("a")));
    o.fake.on("edit", change(11));
    o.fake.on(
      "read",
      state(10, wire("a"), wire("b")),
      state(10, wire("a"), wire("b")),
    );
    expect((await o.bridge.close(o.a)).status).toBe("unknown");
    expect((await o.bridge.edit(o.a, { pinned: true })).status).toBe("unknown");
  });

  it("sends the admission the caller captured, so a late command of a closed one is refused", async () => {
    const o = await opened();
    // The task was closed and another made of its identity: a new admission.
    o.fake.on("read", state(12, wire("a", { turnId: "second" }), wire("b")));
    await o.bridge.read();
    expect(o.bridge.ref("a")).toEqual({ taskId: "a", turnId: "second" });
    o.fake.on("observe", { status: "refused", code: "TASK_TURN_STALE" });
    expect(await o.bridge.observe(o.a, { activity: "idle" })).toEqual({
      status: "refused",
      code: "TASK_TURN_STALE",
    });
    expect(o.fake.calls.at(-1)!.body).toMatchObject({ turnId: "a-turn" });
  });

  it("ignores a revision that goes backwards, in a change and in a read", async () => {
    const o = await opened();
    o.fake.on("edit", change(11, wire("a", { label: "Newer" })));
    await o.bridge.edit(o.a, { label: "Newer" });
    const held = o.bridge.state;
    // A late answer of an earlier change, and a read behind the held state.
    o.fake.on("observe", change(10, wire("a", { lifecycle: "running" })));
    const late = await o.bridge.observe(o.a, { activity: "running" });
    expect(late).toMatchObject({
      status: "done",
      value: { lifecycle: "running" },
    });
    o.fake.on("read", state(9, wire("a")));
    expect(await o.bridge.read()).toEqual({ status: "done", value: held });
    expect(o.bridge.state).toEqual(held);
    expect(o.fake.methods()).toEqual(["edit", "observe", "read"]);
  });

  // A client holding "a" at work and "b" idle at revision 10.
  async function atWork() {
    const o = await opened();
    o.fake.on(
      "read",
      state(10, wire("a", { lifecycle: "running" }), wire("b")),
    );
    await o.bridge.read();
    o.fake.calls.length = 0;
    return o;
  }

  // Each command with the task it answers and the revision steps that shows.
  const accounted: readonly Readonly<{
    name: string;
    method: string;
    run: (o: Opened) => Promise<RegistryAnswer<unknown>>;
    task: TaskRegistryTask | undefined;
    steps: number;
  }>[] = [
    {
      name: "an observation that moves two fields",
      method: "observe",
      run: (o) => o.bridge.observe(o.a, { agent }),
      task: wire("a", {
        lifecycle: "running",
        agent,
        context: { epoch: "2", phase: "active" },
      }),
      steps: 2,
    },
    {
      name: "a page that is idle again",
      method: "observe",
      run: (o) => o.bridge.observe(o.a, { activity: "idle" }),
      task: wire("a", { lifecycle: "completed" }),
      steps: 1,
    },
    {
      name: "a page that still works",
      method: "observe",
      run: (o) => o.bridge.observe(o.a, { activity: "running" }),
      task: wire("a", { lifecycle: "running" }),
      steps: 0,
    },
    {
      name: "an admission",
      method: "admit",
      run: (o) => o.bridge.admit(),
      task: wire("c"),
      steps: 1,
    },
    {
      name: "a close",
      method: "close",
      run: (o) => o.bridge.close(o.b),
      task: undefined,
      steps: 1,
    },
  ];

  it.each(accounted)(
    "applies $name without a read, and reads at any other revision",
    async ({ method, run, task, steps }) => {
      const exact = await atWork();
      exact.fake.on(method, change(10 + steps, task));
      expect((await run(exact)).status).toBe("done");
      expect(exact.fake.methods()).toEqual([method]);
      expect(exact.bridge.state!.revision).toBe(10 + steps);

      // One step more was another's; one fewer cannot be what is shown.
      for (const revision of [10 + steps + 1, 10 + steps - 1]) {
        if (revision < 10) continue;
        const other = await atWork();
        other.fake.on(method, change(revision, task));
        other.fake.on("read", state(revision, wire("b"), wire("a")));
        expect((await run(other)).status).toBe("done");
        expect(other.fake.methods()).toEqual([method, "read"]);
        expect(other.bridge.state).toEqual({
          revision,
          tasks: [shaped("b"), shaped("a")],
        });
      }
    },
  );

  it("reads when the answered task was admitted again, or is one it does not hold", async () => {
    const again = await opened();
    again.fake.on(
      "admit",
      change(11, wire("a", { turnId: "second", lifecycle: "running" })),
    );
    again.fake.on("read", state(11, wire("a", { turnId: "second" })));
    await again.bridge.admit();
    expect(again.fake.methods()).toEqual(["admit", "read"]);

    const unheld = await opened();
    unheld.fake.on("close", change(11));
    unheld.fake.on("read", state(11, wire("a"), wire("b")));
    await unheld.bridge.close({ taskId: "gone", turnId: "gone-turn" });
    expect(unheld.fake.methods()).toEqual(["close", "read"]);
  });

  it("reads when a ticket or a drain shows a state it has not seen", async () => {
    for (const [method, run, data] of [
      [
        "cancel",
        (o: Opened) => o.bridge.cancel(o.a),
        { revision: "11", ticket: "ticket" },
      ],
      ["drain", (o: Opened) => o.bridge.drain(), { revision: "11" }],
    ] as const) {
      const o = await opened();
      o.fake.on(method, { data });
      o.fake.on("read", state(11, wire("a")));
      expect((await run(o)).status).toBe("done");
      expect(o.fake.methods()).toEqual([method, "read"]);
      expect(o.bridge.state!.revision).toBe(11);
    }
    const o = await opened();
    o.fake.on("drain", { data: { revision: "10" } });
    expect(await o.bridge.drain()).toEqual({ status: "done", value: 10 });
  });

  it("reads before it applies anything after an unknown it could not look past", async () => {
    const o = await opened();
    o.fake.on("edit", lostAnswer());
    o.fake.on("read", new RequestNotSentError());
    expect(await o.bridge.edit(o.a, { pinned: true })).toEqual({
      status: "unknown",
      code: "response_timeout",
      seen: null,
    });
    o.fake.calls.length = 0;
    // One step on from the held revision, which the lost change may have taken.
    o.fake.on("observe", change(11, wire("b", { lifecycle: "running" })));
    o.fake.on("read", state(11, wire("b"), wire("a")));
    await o.bridge.observe(o.b, { activity: "running" });
    expect(o.fake.methods()).toEqual(["observe", "read"]);
    expect(o.bridge.state!.tasks.map((task) => task.taskId)).toEqual([
      "b",
      "a",
    ]);
  });

  it("keeps the registry's order through a pin, an admission and a close", async () => {
    const o = await opened();
    o.fake.on("edit", change(11, wire("b", { pinned: true })));
    await o.bridge.edit(o.b, { pinned: true });
    o.fake.on("admit", change(12, wire("c")));
    await o.bridge.admit();
    const order = () => o.bridge.state!.tasks.map((task) => task.taskId);
    expect(order()).toEqual(["b", "a", "c"]);
    o.fake.on("edit", change(13, wire("c", { pinned: true })));
    await o.bridge.edit(o.bridge.ref("c")!, { pinned: true });
    expect(order()).toEqual(["b", "c", "a"]);
    o.fake.on("edit", change(14, wire("b")));
    await o.bridge.edit(o.b, { pinned: false });
    expect(order()).toEqual(["c", "b", "a"]);
    // A rename moves nothing.
    o.fake.on("edit", change(15, wire("a", { label: "Renamed" })));
    await o.bridge.edit(o.a, { label: "Renamed" });
    expect(order()).toEqual(["c", "b", "a"]);
    o.fake.on("close", change(16));
    expect(await o.bridge.close(o.b)).toEqual({ status: "done", value: null });
    expect(order()).toEqual(["c", "a"]);
    expect(o.bridge.ref("b")).toBeNull();
    expect(o.fake.methods()).not.toContain("read");
  });

  it("sends only an address the URL parser accepted", async () => {
    const o = await opened();
    o.fake.on(
      "observe",
      change(10, wire("a", { conversationUrl: "https://chatgpt.com/c/1" })),
      change(10, wire("a")),
    );
    await o.bridge.observe(o.a, {
      conversation: " https://chatgpt.com/c/1\n",
    });
    expect(o.fake.calls[0]!.body).toEqual({
      taskId: "a",
      turnId: "a-turn",
      conversation: { url: "https://chatgpt.com/c/1" },
    });
    expect(o.bridge.conversationUrl("a")).toBe("https://chatgpt.com/c/1");
    await o.bridge.observe(o.a, { conversation: null });
    expect(o.fake.calls[1]!.body).toMatchObject({ conversation: {} });
    expect(o.bridge.conversationUrl("a")).toBeNull();
    o.fake.calls.length = 0;
    for (const conversation of [
      "chatgpt.com/c/1",
      "https://exa mple.com/",
      `https://chatgpt.com/${"a".repeat(2_048)}`,
    ])
      expect(await o.bridge.observe(o.a, { conversation })).toEqual({
        status: "refused",
        code: "TASK_COMMAND_INVALID",
      });
    expect(o.fake.calls).toEqual([]);
  });

  it("refuses half of a surrogate pair in an identity before sending", async () => {
    const o = await opened();
    const half = "x\ud800";
    for (const answer of [
      await o.bridge.edit({ taskId: half, turnId: "t" }, { pinned: true }),
      await o.bridge.close({ taskId: "a", turnId: half }),
      await o.bridge.cancel({ taskId: half, turnId: "t" }),
      await o.bridge.cancelled(half, "cancelled"),
      await o.bridge.observe(o.a, {
        conversation: `https://chatgpt.com/c/${half}`,
      }),
      await o.bridge.observe(o.a, { agent: { ...agent, workspaceId: half } }),
    ])
      expect(answer).toEqual({
        status: "refused",
        code: "TASK_IDENTITY_INVALID",
      });
    expect(o.fake.calls).toEqual([]);
  });

  it("refuses a command the wire cannot carry before sending", async () => {
    const o = await opened();
    for (const answer of [
      await o.bridge.edit({ taskId: "", turnId: "t" }, { pinned: true }),
      await o.bridge.cancel({ taskId: "a", turnId: "x".repeat(481) }),
      await o.bridge.cancelled("", "cancelled"),
    ])
      expect(answer).toEqual({
        status: "refused",
        code: "TASK_COMMAND_INVALID",
      });
    expect(o.fake.calls).toEqual([]);
  });

  // The plans Go gives, which its own test holds against the same file.
  const given = JSON.parse(
    readFileSync(
      path.join(
        import.meta.dirname,
        "../../../../tests/fixtures/task-command-plans.json",
      ),
      "utf8",
    ),
  ) as Record<TaskRegistryCommand["command"], string[][]>;

  // What a desktop with nothing against it knows of each command.
  const open = { closed: false, demo: false, pending: false, writable: true };
  const summary = (
    phase: "running" | "completed" | "outcome_unknown",
    parentDelivery: "not_applicable" | "pending" | "acknowledged",
  ) => ({ ...agent, phase, parentDelivery });
  const agents = {
    idle: {},
    running: { agent: summary("running", "not_applicable") },
    undelivered: { agent: summary("completed", "pending") },
    delivered: { agent: summary("completed", "acknowledged") },
    unresolved: { agent: summary("outcome_unknown", "not_applicable") },
  } as const;

  // Steps as Go answers them, asked of a client that holds these tasks.
  const judged = async (
    query: TaskRegistryCommand,
    steps: readonly string[],
    ...tasks: TaskRegistryTask[]
  ) => {
    const fake = core();
    const bridge = new TaskRegistryBridge(fake.client);
    fake.on("open", state(10, ...tasks));
    await bridge.open();
    fake.on("steps", { data: { steps: [...steps] } });
    return bridge.steps(query);
  };
  const unread = {
    status: "unknown",
    code: "task_registry_answer_unreadable",
    seen: null,
  };

  it("takes exactly the plans Go gives a command", () => {
    expect(taskPlans).toEqual(given);
  });

  it("takes the plan of every row Go answers with one", async () => {
    const table = orderTable();
    const taken = new Set<string>();
    for (const { command, facts, line } of orderRows()) {
      const answer = table.get(line)!;
      if (/^[A-Z_]+$/.test(answer)) continue;
      const flag = (name: string) => facts[name] === "1";
      const query: TaskRegistryCommand = {
        command: command as TaskRegistryCommand["command"],
        task: "a",
        closed: flag("closed"),
        demo: flag("demo"),
        pending: flag("pending"),
        writable: flag("writable"),
        busy: flag("busy"),
        ready: flag("ready"),
        page: flag("page"),
        route: flag("route"),
      };
      const plan = orderSteps(answer);
      const tasks =
        facts.task === "none"
          ? []
          : [wire("a", agents[facts.task as keyof typeof agents])];
      await expect(judged(query, plan, ...tasks), line).resolves.toEqual({
        status: "done",
        value: plan,
      });
      taken.add(`${command} ${plan.join()}`);
    }
    expect([...taken].sort()).toEqual(
      Object.entries(given)
        .flatMap(([command, plans]) =>
          plans.map((plan) => `${command} ${plan.join()}`),
        )
        .sort(),
    );
  });

  it.each([
    ["close", ["context", "remove", "route"]],
    ["close", ["remove", "route", "context"]],
    ["close", ["remove", "context"]],
    ["close", ["context", "route"]],
    ["close", ["remove", "remove", "context"]],
    ["close", ["remove", "context", "disk"]],
    ["close", []],
    ["cancel", ["turn"]],
    ["cancel", ["agent", "page"]],
    ["cancel", []],
    ["create", ["remove"]],
  ] as const)(
    "calls %s answered with %j unreadable",
    async (command, steps) => {
      const query = {
        ...open,
        command,
        task: "a",
        ready: true,
        page: true,
        route: true,
      };
      await expect(judged(query, steps)).resolves.toEqual(unread);
    },
  );

  const close = ["remove", "context", "route"] as const;
  const cancel = {
    ...open,
    command: "cancel",
    task: "a",
    route: true,
  } as const;
  const closing = { ...open, command: "close", task: "a" } as const;

  // Each plan here is one of its command's, over a fact that rules it out.
  it.each([
    ["a close of a page in use", { ...closing, busy: true }, close, {}],
    ["a close without the mutation", { ...closing, pending: true }, close, {}],
    ["a close of a closed desktop", { ...closing, closed: true }, close, {}],
    ["a close over fixtures", { ...closing, demo: true }, close, {}],
    ["a close unwritable", { ...closing, writable: false }, close, {}],
    ["a close of a running Agent", closing, close, agents.running],
    ["a close of an undelivered one", closing, close, agents.undelivered],
    ["an Agent stop of an idle task", cancel, ["agent"], {}],
    ["an Agent stop of a done one", cancel, ["agent"], agents.delivered],
    ["a page stop over a running Agent", cancel, ["page"], agents.running],
    [
      "a page stop over an undelivered Agent",
      cancel,
      ["page"],
      agents.undelivered,
    ],
    ["a page stop without a page", { ...cancel, route: false }, ["page"], {}],
    [
      "a create without a page",
      { ...open, command: "create", ready: true, page: false },
      [],
      "none",
    ],
    [
      "a create unverified",
      { ...open, command: "create", ready: false, page: true },
      [],
      "none",
    ],
    [
      "a rename without the mutation",
      { ...open, command: "rename", task: "a", pending: true },
      [],
      {},
    ],
  ] as const)("calls %s unreadable", async (_name, query, steps, fields) => {
    const tasks = fields === "none" ? [] : [wire("a", fields)];
    await expect(
      judged({ task: "a", ...query }, steps, ...tasks),
    ).resolves.toEqual(unread);
  });

  it("sends each observed fact as the wire has it", async () => {
    const o = await opened();
    const facts = [
      [{ window: "failed" }, { window: "failed" }],
      [{ activity: "running" }, { activity: "running" }],
      [
        { agent: { ...agent, assignmentBindingSha256: undefined } },
        { agent: { summary: agent } },
      ],
      [{ agent: null }, { agent: {} }],
      [
        { context: { epoch: 3, phase: "active", source: null, code: null } },
        { context: { summary: { epoch: "3", phase: "active" } } },
      ],
      [{ context: null }, { context: {} }],
    ] as const;
    for (const [fact, body] of facts) {
      o.fake.on("observe", change(10, wire("a")));
      expect((await o.bridge.observe(o.a, fact)).status).toBe("done");
      expect(o.fake.calls.at(-1)!.body).toEqual({
        taskId: "a",
        turnId: "a-turn",
        ...body,
      });
    }
  });
});

describe("the context of an earlier version", () => {
  it("shows what Go found, as a recovery answers it", async () => {
    const { fake, bridge } = await opened();
    fake.on(
      "task.context.recover",
      state(
        11,
        wire("a", { context: { epoch: "1", phase: "active" } }),
        wire("b"),
      ),
    );
    await expect(bridge.recover()).resolves.toMatchObject({ status: "done" });
    expect(bridge.state).toMatchObject({
      revision: 11,
      tasks: [{ context: { epoch: 1, phase: "active" } }, { taskId: "b" }],
    });
    expect(fake.calls.map((call) => call.method)).toEqual([
      "task.context.recover",
    ]);
  });

  it.each([
    ["refused", { status: "refused", code: "TASK_STATE_UNAVAILABLE" }],
    ["lost or late", lostAnswer()],
  ] as const)(
    "keeps what it holds and stays usable when a recovery is %s",
    async (_name, reply) => {
      const { fake, bridge } = await opened();
      fake.on("task.context.recover", reply);
      const unmoved = state(10, wire("a"), wire("b"));
      fake.on("read", unmoved, unmoved);
      const answer = await bridge.recover();
      expect(answer.status).not.toBe("done");
      expect(bridge.state?.revision).toBe(10);
      // The client lives on: the next read is answered.
      await expect(bridge.read()).resolves.toMatchObject({ status: "done" });
    },
  );

  it.each([
    ["done", state(11, wire("a"), wire("b"))],
    ["refused", { status: "refused", code: "TASK_STATE_UNAVAILABLE" }],
    ["unknown", { status: "unknown", code: "TASK_STATE_UNCONFIRMED" }],
  ] as const)(
    "is unknown past its time, and says later that it ended %s",
    async (status, reply) => {
      const { fake, bridge } = await opened();
      const unmoved = state(10, wire("a"), wire("b"));
      fake.on("task.context.recover", new ReadExpiredError());
      fake.on("read", unmoved, unmoved);
      const answer = await bridge.recover();
      if (answer.status !== "unknown") throw new Error(answer.status);
      expect(answer.seen).toMatchObject({ revision: 10 });
      let ended: string | undefined;
      void answer.later!.then((value) => (ended = value));
      await bridge.read();
      expect(ended).toBeUndefined();
      fake.late[0]!(reply as Partial<Outcome>);
      await expect(answer.later).resolves.toBe(status);
      // It is asked once, whatever came of it.
      expect(fake.calls.map((call) => call.method)).toEqual([
        "task.context.recover",
        "task.registry.read",
        "task.registry.read",
      ]);
    },
  );

  // Go answers it beside other requests, so another answer may come first.
  describe("answered after a change that came while it ran", () => {
    const [old, moved] = ["old", "new"].map(
      (id) => `https://chatgpt.com/c/${id}`,
    ) as [string, string];
    const found = { epoch: "1", phase: "active" } as const;

    // The change moves the state to `seen`; the recovery then answers `revision`.
    async function overtaken(seen: number, revision: number) {
      const { fake, bridge, a } = await opened();
      let answers!: (reply: Partial<Outcome>) => void;
      fake.on(
        "task.context.recover",
        new Promise((resolve) => (answers = resolve)),
      );
      const recovering = bridge.recover();
      const label = seen === 10 ? {} : { label: "Named" };
      fake.on(
        "observe",
        change(seen, wire("a", { conversationUrl: moved, ...label })),
      );
      await bridge.observe(a, { conversation: moved });
      const later = revision > seen;
      answers(
        state(
          revision,
          wire("a", {
            context: found,
            conversationUrl: later ? moved : old,
            ...(later ? label : {}),
          }),
          wire("b"),
        ) as Partial<Outcome>,
      );
      await expect(recovering).resolves.toMatchObject({
        status: "done",
        value: { revision: Math.max(seen, revision) },
      });
      // No answer is asked for again, so none that fails can leave an old state.
      expect(fake.methods()).not.toContain("read");
      return bridge;
    }

    it("shows a newer state", async () => {
      const bridge = await overtaken(11, 12);
      expect(bridge.state).toMatchObject({
        revision: 12,
        tasks: [{ label: "Named", context: { epoch: 1 } }, { taskId: "b" }],
      });
      expect(bridge.conversationUrl("a")).toBe(moved);
    });

    // An address moves no revision.
    it.each([
      ["an older state", 11, 10],
      ["an older address", 10, 10],
    ])("does not go back to %s", async (_name, seen, revision) => {
      const bridge = await overtaken(seen, revision);
      expect(bridge.state!.tasks[0]!.context).toBeUndefined();
      expect(bridge.conversationUrl("a")).toBe(moved);
    });
  });

  describe("where Go had no room for the call", () => {
    beforeEach(() => void vi.useFakeTimers());
    afterEach(() => void vi.useRealTimers());
    const full: Reply = { status: "unavailable", code: "handler_backpressure" };

    it.each([
      [
        "task.context.recover",
        state(11, wire("a"), wire("b")),
        (bridge: TaskRegistryBridge) => bridge.recover(),
        { status: "done" },
      ],
      [
        "task.context.delete",
        { data: { status: "deleted" } } as Reply,
        async (bridge: TaskRegistryBridge) => ({
          status: await bridge.deleteContext("gone"),
        }),
        { status: "deleted" },
      ],
    ] as const)("asks %s again", async (method, reply, ask, is) => {
      const { fake, bridge } = await opened();
      fake.on(method, full, full, reply);
      const answer = ask(bridge);
      await vi.runAllTimersAsync();
      await expect(answer).resolves.toMatchObject(is);
      // Go ran none of the first ones, and each is a call of its own.
      expect(new Set(fake.calls.map((call) => call.operationId)).size).toBe(3);
    });

    it("gives up after five, and at once when Quit does", async () => {
      const { fake, bridge } = await opened();
      fake.on("task.context.recover", full, full, full, full, full);
      const answer = bridge.recover();
      await vi.runAllTimersAsync();
      await expect(answer).resolves.toMatchObject({ status: "unavailable" });
      expect(fake.calls).toHaveLength(5);
      fake.on("task.context.delete", full);
      const removal = bridge.deleteContext("gone");
      bridge.giveUp();
      await vi.runAllTimersAsync();
      await expect(removal).resolves.toBe("failed");
      expect(fake.calls).toHaveLength(6);
    });
  });

  it.each([
    ["deleted", { data: { status: "deleted" } }, "deleted"],
    ["failed", { data: { status: "failed" } }, "failed"],
    [
      "refused",
      { status: "refused", code: "TASK_OPERATION_IN_PROGRESS" },
      "failed",
    ],
    ["lost", lostAnswer(), "failed"],
  ] as const)("says a removal answered %s is %s", async (_name, reply, is) => {
    const { fake, bridge } = await opened();
    fake.on("task.context.delete", reply as Reply);
    await expect(bridge.deleteContext("gone")).resolves.toBe(is);
    expect(fake.calls).toMatchObject([
      { method: "task.context.delete", body: { taskId: "gone" } },
    ]);
  });
});
