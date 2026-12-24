import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, realpathSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { spawnCore, type Client } from "../../apps/desktop/bridge/client.ts";
import {
  TaskRegistryBridge,
  type RegistryAnswer,
} from "../../apps/desktop/bridge/registry.ts";

import {
  createRemoteTaskOwner,
  type TaskRegistryClient,
} from "../../apps/desktop/task/remote.ts";
import { liveTaskRecordSchemas } from "../../apps/desktop/task/record.ts";
import { activationObligations } from "../../apps/desktop/update/obligations.ts";
import { ProductTaskSchema } from "../../src/modules/chat/contract/product-task.ts";
import { fakeRegistry, type WireTurns } from "../support/tasks.ts";

// The desktop's registry client against the real Go service, its file and its
// lease, over the real frames and launch arguments. The peer is the
// tests/fixtures/task-registry command: `farol serve` takes a state directory
// only with a macOS profile. Nothing native, no window and no installed state.

let directory: string;
let executable: string;
beforeAll(() => {
  directory = realpathSync(mkdtempSync(join(tmpdir(), "farol-registry-")));
  executable = join(directory, "task-registry");
  execFileSync(
    "go",
    ["build", "-o", executable, "./tests/fixtures/task-registry"],
    { cwd: process.cwd() },
  );
}, 300_000);
afterAll(() => rmSync(directory, { recursive: true, force: true }));

const none = { tasks: new Set<string>(), unconfirmed: false };

const launch = (stateDirectory: string): Promise<Client> =>
  spawnCore(executable, "profile", "task-registry-cpu", 15_000, {
    profile: {
      beforeSpawn: () => ({
        state: "qualified",
        binding: {
          profileId: "profile",
          root: stateDirectory,
          home: stateDirectory,
          device: "1",
          inode: "1",
        },
      }),
      close: () => ({ state: "closed" }),
    },
    ownerId: "owner",
    computerId: "computer",
    storeMode: "open",
    stateDirectory,
  });

function done<T>(answer: RegistryAnswer<T>): T {
  if (answer.status !== "done")
    throw new Error(`${answer.status}: ${answer.code}`);
  return answer.value;
}

describe("desktop task registry client over the Go service", () => {
  it("follows every command without reading, and the next run restores what it left", async () => {
    const state = join(directory, "state");
    const client = await launch(state);
    const methods: string[] = [];
    const bridge = new TaskRegistryBridge({
      get verifiedContext() {
        return client.verifiedContext;
      },
      request: (method, body, options) => {
        methods.push(method);
        return client.request(method, body, options);
      },
    });
    // What Go holds, asked by a second reader of the same connection.
    const witness = new TaskRegistryBridge(client);
    const follows = async () => {
      done(await witness.read());
      expect(bridge.state).toEqual(witness.state);
    };
    try {
      expect(await bridge.read()).toMatchObject({ status: "refused" });
      expect(done(await bridge.open())).toEqual({ revision: 0, tasks: [] });

      const own = done(await bridge.admit({ origin: "owner" }));
      const mine = bridge.ref(own.taskId)!;
      done(await bridge.observe(mine, { window: "opened" }));
      done(
        await bridge.observe(mine, {
          conversation: "https://chatgpt.com/c/mine",
        }),
      );
      await follows();

      const threaded = done(
        await bridge.admit({
          origin: "thread",
          threadId: "thread-1",
          epoch: 1,
        }),
      );
      expect(threaded).toMatchObject({
        taskId: "thread-1",
        lifecycle: "running",
      });
      const thread = bridge.ref("thread-1")!;
      expect(done(await bridge.launch(thread, 1)).turnInFlight).toBe(true);
      const { ticket } = done(await bridge.cancel(thread, 1));
      expect(
        done(await bridge.cancelled(ticket, 1, "cancelled")).lifecycle,
      ).toBe("cancelled");
      done(await bridge.settle(thread, 1, "completed"));
      await follows();

      // A turn that ends unknown moves two steps at once.
      done(await bridge.begin(mine, 1));
      done(await bridge.launch(mine, 1));
      expect(
        done(await bridge.settle(mine, 1, "outcome_unknown")).lifecycle,
      ).toBe("outcome_unknown");
      const agent = {
        phase: "running",
        workspaceId: "workspace",
        parentDelivery: "pending",
        workspaceEnforcement: "verified",
        resultAvailable: false,
      } as const;
      done(await bridge.observe(mine, { agentStart: agent }));
      done(
        await bridge.observe(mine, {
          agent: { ...agent, phase: "completed", resultAvailable: true },
        }),
      );
      done(
        await bridge.observe(mine, {
          context: { epoch: 2, phase: "active", source: null, code: null },
        }),
      );
      done(await bridge.observe(mine, { activity: "idle" }));
      done(await bridge.edit(mine, { label: "Renamed" }));
      done(await bridge.edit(thread, { pinned: true }));
      expect(bridge.state!.tasks.map((task) => task.taskId)).toEqual([
        "thread-1",
        own.taskId,
      ]);
      await follows();
      // Nothing above made the client doubt what it holds.
      expect(methods.filter((name) => name === "task.registry.read")).toEqual([
        "task.registry.read",
      ]);

      expect(
        await bridge.begin({ taskId: own.taskId, turnId: "replaced" }, 3),
      ).toEqual({ status: "refused", code: "TASK_TURN_STALE" });
      expect(
        await bridge.begin({ taskId: "nobody", turnId: "nothing" }, 1),
      ).toEqual({ status: "refused", code: "TASK_NOT_FOUND" });

      // The file has one owner: a second core is refused and writes nothing.
      const other = await launch(state);
      try {
        expect(await new TaskRegistryBridge(other).open()).toEqual({
          status: "unavailable",
          code: "TASK_STATE_UNAVAILABLE",
        });
      } finally {
        await other.close();
      }

      done(await bridge.close(thread));
      await follows();
      expect(done(await bridge.drain())).toMatchObject({ running: [] });
      expect(await bridge.admit({ origin: "owner" })).toEqual({
        status: "refused",
        code: "TASK_OPERATION_IN_PROGRESS",
      });
    } finally {
      await client.close();
    }
    const left = bridge.state!;

    // The schema the old readers hold reads the file Go wrote.
    const file = liveTaskRecordSchemas(ProductTaskSchema).record.parse(
      JSON.parse(
        readFileSync(join(state, "live-tasks", "live-tasks.json"), "utf8"),
      ),
    );
    expect(file).toMatchObject({
      revision: left.revision,
      tasks: [
        { label: "Renamed", conversationUrl: "https://chatgpt.com/c/mine" },
      ],
    });

    const next = await launch(state);
    try {
      const restored = new TaskRegistryBridge(next);
      expect(done(await restored.open())).toEqual(left);
      expect(restored.conversationUrl(left.tasks[0]!.taskId)).toBe(
        "https://chatgpt.com/c/mine",
      );
    } finally {
      await next.close();
    }
  }, 60_000);

  it("is opened again under a second engine, keeping what the window holds", async () => {
    const state = mkdtempSync(join(directory, "successor-"));
    let client = await launch(state);
    let bridge = new TaskRegistryBridge(client);
    const sent: string[] = [];
    const recorded = (of: Client) => {
      const spied = vi.spyOn(of, "request");
      return () => {
        for (const [, , options] of spied.mock.calls)
          if (options?.operationId) sent.push(options.operationId);
      };
    };
    let record = recorded(client);
    const routes = new Map<string, { dispose: () => void }>();
    const selected: string[] = [];
    const owner = createRemoteTaskOwner({
      registry: () => bridge,
      createLiveChatGptRoute: () => ({ dispose: () => undefined }),
      liveTaskRoutes: routes,
      chatGptHomeUrl: () => "https://chatgpt.com/",
      selectedTaskId: () => selected.at(-1) ?? "",
      setSelectedTaskId: (taskId) => selected.push(taskId),
      selectionMoved: () => undefined,
      publishTasksState: () => undefined,
      turnMark: () => 0,
      agentStartRolledBack: async () => undefined,
    });
    done(await owner.open());
    const { taskId } = done(await owner.admit({ origin: "owner" }));
    const page = { dispose: () => undefined };
    routes.set(taskId, page);
    done(await owner.observe(owner.ref(taskId)!, { activity: "running" }));
    const shown = owner.state!.revision;
    await client.close();
    record();
    expect(owner.writable()).toBe(false);
    expect(owner.state?.tasks).toHaveLength(1);

    client = await launch(state);
    record = recorded(client);
    bridge = new TaskRegistryBridge(client);
    expect(owner.state?.tasks).toHaveLength(1);
    done(await owner.open());
    expect(routes.get(taskId)).toBe(page);
    expect(selected).toEqual([]);
    expect(owner.state?.tasks[0]?.lifecycle).toBe("outcome_unknown");
    expect(owner.state!.revision).toBeGreaterThan(shown);
    expect(owner.writable()).toBe(true);
    done(await owner.edit(owner.ref(taskId)!, { label: "Kept" }));
    await expect(owner.saved()).resolves.toBe(true);
    await owner.seal(Date.now() + 5_000, Promise.resolve(none));
    record();
    expect(new Set(sent).size).toBe(sent.length);
    await client.close();
  });

  it("reads when another writer changed a task its command does not name", async () => {
    const client = await launch(join(directory, "shared"));
    const methods: string[] = [];
    const bridge = new TaskRegistryBridge({
      get verifiedContext() {
        return client.verifiedContext;
      },
      request: (method, body, options) => {
        methods.push(method);
        return client.request(method, body, options);
      },
    });
    const writer = new TaskRegistryBridge(client);
    const reads = () =>
      methods.filter((name) => name === "task.registry.read").length;
    const agrees = async () => {
      expect(bridge.state).toEqual(done(await writer.read()));
    };
    try {
      done(await bridge.open());
      const own = done(await bridge.admit({ origin: "owner" }));
      done(await writer.read());
      const mine = writer.ref(own.taskId)!;

      // A thread's admission is one step, so the writer's is the second.
      done(await writer.edit(mine, { label: "Before the thread" }));
      done(
        await bridge.admit({
          origin: "thread",
          threadId: "thread-1",
          epoch: 1,
        }),
      );
      expect(reads()).toBe(1);
      await agrees();

      // A settle of a turn never launched takes one of its two steps.
      done(await writer.edit(mine, { label: "Before the settle" }));
      done(await bridge.settle(bridge.ref("thread-1")!, 1, "completed"));
      expect(reads()).toBe(2);
      await agrees();

      // A change that takes no step still shows the writer's.
      done(await writer.edit(mine, { label: "Before nothing" }));
      done(await bridge.observe(bridge.ref("thread-1")!, { window: "opened" }));
      expect(reads()).toBe(3);
      await agrees();
    } finally {
      await client.close();
    }
  }, 60_000);
});

// One script over the desktop's owner and, for the thread admission and the turn
// calls it does not make, over the client it speaks through: what each command
// answered and what is published after it, with each identity named by its first
// appearance.
async function script(registry: TaskRegistryClient & WireTurns) {
  const owner = overRegistry(registry);
  const names = new Map<string, string>();
  const trace: unknown[] = [];
  const named = (value: unknown) =>
    JSON.parse(
      JSON.stringify(value ?? null).replace(
        /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g,
        (id) => {
          if (!names.has(id)) names.set(id, `id${names.size}`);
          return names.get(id)!;
        },
      ),
    ) as unknown;
  async function step<T>(
    name: string,
    command: Promise<RegistryAnswer<T>>,
  ): Promise<RegistryAnswer<T>> {
    const answer = await command;
    trace.push({
      name,
      answer:
        answer.status === "done" ? "done" : `${answer.status}:${answer.code}`,
      state: named(owner.state),
    });
    return answer;
  }
  await step("open", owner.open());
  for (let index = 1; index <= 4; index += 1) {
    await step(`admit ${index}`, owner.admit({ origin: "owner" }));
  }
  const thread = { origin: "thread", threadId: "thread", epoch: 1 } as const;
  await step("admit thread", registry.admit(thread));
  await step("sixth", owner.admit({ origin: "owner" }));
  const [first, second] = owner.state!.tasks;
  const mine = owner.ref(first!.taskId)!;
  const other = owner.ref(second!.taskId)!;
  await step("begin", registry.begin(mine, 1));
  await step("idle admitted", owner.observe(mine, { activity: "idle" }));
  await step("launch", registry.launch(mine, 1));
  await step("idle in flight", owner.observe(mine, { activity: "idle" }));
  await step("settle", registry.settle(mine, 1, "completed"));
  await step("begin again", registry.begin(mine, 2));
  await step("launch again", registry.launch(mine, 2));
  await step("stale settle", registry.settle(mine, 1, "outcome_unknown"));
  await step("stale launch", registry.launch(mine, 1));
  const ticket = done(await step("cancel", owner.cancel(mine, 2))).ticket;
  await step("cancelled", owner.cancelled(ticket, 2, "cancelled"));
  await step("late cancelled", owner.cancelled(ticket, 2, "cancelled"));
  await step("settle cancelled", registry.settle(mine, 2, "outcome_unknown"));
  await step("late cancel", owner.cancel(mine, 2));
  await step("running", owner.observe(mine, { activity: "running" }));
  // A Cancel of no turn: taken after the turn ended, not while one is open, and
  // stale once one was opened since.
  const none = done(await step("cancel no turn", owner.cancel(mine, 0))).ticket;
  await step("begin third", registry.begin(mine, 3));
  await step("cancel no turn open", owner.cancel(mine, 0));
  await step("cancelled no turn late", owner.cancelled(none, 0, "cancelled"));
  await step("settle third", registry.settle(mine, 3, "completed"));
  await step("running again", owner.observe(mine, { activity: "running" }));
  const taken = done(await step("cancel none", owner.cancel(mine, 0))).ticket;
  await step("cancelled none", owner.cancelled(taken, 0, "cancelled"));
  await step("idle", owner.observe(mine, { activity: "idle" }));
  await step("window", owner.observe(other, { window: "failed" }));
  await step("opened", owner.observe(other, { window: "opened" }));
  await step(
    "conversation",
    owner.observe(mine, { conversation: "https://chatgpt.com/c/mine" }),
  );
  const agent = {
    phase: "running",
    workspaceId: "workspace",
    parentDelivery: "pending",
    workspaceEnforcement: "verified",
    resultAvailable: false,
  } as const;
  await step("agent start", owner.observe(mine, { agentStart: agent }));
  await step("second agent", owner.observe(other, { agentStart: agent }));
  await step("close agent", owner.close(mine));
  // Go judges a command over the same tasks and changes none of them.
  const asked = { writable: true, task: mine.taskId } as const;
  await step(
    "steps of a held close",
    registry.steps({ ...asked, command: "close" }),
  );
  await step(
    "steps of an agent cancel",
    registry.steps({ ...asked, command: "cancel", route: true }),
  );
  await step(
    "steps of a close",
    registry.steps({ writable: true, task: other.taskId, command: "close" }),
  );
  await step(
    "steps of a gone task",
    registry.steps({ writable: true, task: "gone", command: "pin" }),
  );
  await step("cancel agent", owner.cancel(mine, 3));
  await step("agent gone", owner.observe(mine, { agent: null }));
  await step("rename", owner.edit(mine, { label: "  Renamed  " }));
  await step("pin", owner.edit(other, { pinned: true }));
  await step("close", owner.close(other));
  await step("closed", owner.edit(other, { pinned: false }));
  await step("drain", owner.drain());
  await step("admit drained", owner.admit({ origin: "owner" }));
  await step("edit drained", owner.edit(mine, { pinned: true }));
  await step("settle drained", registry.settle(mine, 3, "completed"));
  return trace;
}

const overRegistry = (registry: TaskRegistryClient) =>
  createRemoteTaskOwner({
    registry: () => registry,
    createLiveChatGptRoute: () => ({ dispose: () => undefined }),
    liveTaskRoutes: new Map(),
    chatGptHomeUrl: () => "https://chatgpt.com/",
    selectedTaskId: () => "",
    setSelectedTaskId: () => undefined,
    selectionMoved: () => undefined,
    publishTasksState: () => undefined,
    turnMark: () => 0,
    agentStartRolledBack: async () => undefined,
  });

describe("the desktop tests' fake registry", () => {
  it("answers and publishes what the Go service does", async () => {
    const userData = join(directory, "script");
    execFileSync("mkdir", ["-m", "700", "-p", userData]);
    const state = join(userData, "farol-state");
    execFileSync("mkdir", ["-m", "700", state]);
    const client = await launch(state);
    let real: unknown[];
    try {
      real = await script(new TaskRegistryBridge(client));
    } finally {
      await client.close();
    }
    expect(await script(fakeRegistry({ closed: true }))).toEqual(real);
    // An old reader takes the file Go wrote for what it holds: the thread's
    // turn never ended.
    const report = await activationObligations(userData);
    expect(report.unreadable).toEqual([]);
    expect(report.obligations).toEqual(["TASK_RUNNING:1"]);
  }, 60_000);
});
