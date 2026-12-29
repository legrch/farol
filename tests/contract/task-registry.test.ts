import { execFileSync } from "node:child_process";
import {
  chmodSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import type { Client } from "../../apps/desktop/bridge/client.ts";
import { spawnCore } from "../../apps/desktop/bridge/spawn.ts";
import {
  TaskRegistryBridge,
  type RegistryAnswer,
} from "../../apps/desktop/bridge/task/registry.ts";

import {
  createRemoteTaskOwner,
  type TaskRegistryClient,
} from "../../apps/desktop/task/remote.ts";
import { liveTaskRecordSchemas } from "../support/record.ts";
import { ProductTaskSchema } from "../../apps/desktop/ipc/task/task.ts";
import { fakeRegistry, TestRegistry } from "../support/tasks.ts";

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

const launch = (stateDirectory: string): Promise<Client> =>
  spawnCore(executable, "profile", "task-registry-peer", 15_000, {
    home: stateDirectory,
    ownerId: "owner",
    computerId: "computer",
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

      const own = done(await bridge.admit());
      const mine = bridge.ref(own.taskId)!;
      done(await bridge.observe(mine, { window: "opened" }));
      done(
        await bridge.observe(mine, {
          conversation: "https://chatgpt.com/c/mine",
        }),
      );
      await follows();

      const second = done(await bridge.admit());
      const other = bridge.ref(second.taskId)!;
      done(await bridge.observe(other, { activity: "running" }));
      const { ticket } = done(await bridge.cancel(other));
      expect(done(await bridge.cancelled(ticket, "cancelled")).lifecycle).toBe(
        "cancelled",
      );
      await follows();

      expect(
        done(await bridge.observe(mine, { activity: "outcome_unknown" }))
          .lifecycle,
      ).toBe("outcome_unknown");
      done(
        await bridge.observe(mine, {
          context: { epoch: 2, phase: "active", source: null, code: null },
        }),
      );
      done(await bridge.observe(mine, { activity: "idle" }));
      done(await bridge.edit(mine, { label: "Renamed" }));
      done(await bridge.edit(other, { pinned: true }));
      expect(bridge.state!.tasks.map((task) => task.taskId)).toEqual([
        second.taskId,
        own.taskId,
      ]);
      await follows();
      // Nothing above made the client doubt what it holds.
      expect(methods.filter((name) => name === "task.registry.read")).toEqual([
        "task.registry.read",
      ]);

      expect(
        await bridge.edit(
          { taskId: own.taskId, turnId: "replaced" },
          { pinned: true },
        ),
      ).toEqual({ status: "refused", code: "TASK_TURN_STALE" });
      expect(
        await bridge.edit(
          { taskId: "nobody", turnId: "nothing" },
          { pinned: true },
        ),
      ).toEqual({ status: "refused", code: "TASK_NOT_FOUND" });

      // The file has one owner: a second core is refused and writes nothing.
      const rival = await launch(state);
      try {
        expect(await new TaskRegistryBridge(rival).open()).toEqual({
          status: "unavailable",
          code: "TASK_STATE_UNAVAILABLE",
        });
      } finally {
        await rival.close();
      }

      done(await bridge.close(other));
      await follows();
      expect(done(await bridge.drain())).toBe(bridge.state!.revision);
      expect(await bridge.admit()).toEqual({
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
    });
    done(await owner.open());
    const { taskId } = done(await owner.admit());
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
    await owner.seal(Date.now() + 5_000);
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
      const own = done(await bridge.admit());
      done(await writer.read());
      const mine = writer.ref(own.taskId)!;

      // An admission is one step, so the writer's is the second.
      done(await writer.edit(mine, { label: "Before the second" }));
      const second = done(await bridge.admit());
      expect(reads()).toBe(1);
      await agrees();

      // A change that takes no step still shows the writer's.
      done(await writer.edit(mine, { label: "Before nothing" }));
      done(
        await bridge.observe(bridge.ref(second.taskId)!, { window: "opened" }),
      );
      expect(reads()).toBe(2);
      await agrees();
    } finally {
      await client.close();
    }
  }, 60_000);
});

// One script over the desktop's owner: what each command answered and what is
// published after it, with each identity named by its first appearance.
async function script(registry: TaskRegistryClient) {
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
  for (let index = 1; index <= 5; index += 1) {
    await step(`admit ${index}`, owner.admit());
  }
  await step("sixth", owner.admit());
  const [first, second] = owner.state!.tasks;
  const mine = owner.ref(first!.taskId)!;
  const other = owner.ref(second!.taskId)!;
  await step("idle admitted", owner.observe(mine, { activity: "idle" }));
  await step("cancel idle", owner.cancel(mine));
  await step("running", owner.observe(mine, { activity: "running" }));
  const ticket = done(await step("cancel", owner.cancel(mine))).ticket;
  await step("cancelled", owner.cancelled(ticket, "cancelled"));
  await step("late cancelled", owner.cancelled(ticket, "cancelled"));
  await step("late cancel", owner.cancel(mine));
  await step("idle cancelled", owner.observe(mine, { activity: "idle" }));
  await step("running again", owner.observe(mine, { activity: "running" }));
  const lost = done(await step("cancel again", owner.cancel(mine))).ticket;
  await step("cancel unknown", owner.cancelled(lost, "outcome_unknown"));
  await step("idle unknown", owner.observe(mine, { activity: "idle" }));
  await step("running third", owner.observe(mine, { activity: "running" }));
  await step("idle", owner.observe(mine, { activity: "idle" }));
  await step("window", owner.observe(other, { window: "failed" }));
  await step("opened", owner.observe(other, { window: "opened" }));
  await step(
    "conversation",
    owner.observe(mine, { conversation: "https://chatgpt.com/c/mine" }),
  );
  // Go judges a command over the same tasks and changes none of them.
  const asked = { writable: true, task: mine.taskId } as const;
  await step(
    "steps of a held close",
    registry.steps({ ...asked, command: "close" }),
  );
  await step(
    "steps of a cancel",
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
  await step("rename", owner.edit(mine, { label: "  Renamed  " }));
  await step("pin", owner.edit(other, { pinned: true }));
  await step("close", owner.close(other));
  await step("closed", owner.edit(other, { pinned: false }));
  await step("running last", owner.observe(mine, { activity: "running" }));
  const kept = done(await step("cancel last", owner.cancel(mine))).ticket;
  await step("drain", owner.drain());
  await step("admit drained", owner.admit());
  await step("edit drained", owner.edit(mine, { pinned: true }));
  await step("cancel drained", owner.cancel(mine));
  await step("cancelled drained", owner.cancelled(kept, "outcome_unknown"));
  await step("observe drained", owner.observe(mine, { activity: "running" }));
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
  }, 60_000);

  it.each([
    ["an idle one's Agent", ["completed"]],
    ["running turns and Agents together", ["running", "completed", "running"]],
  ] as const)(
    "opens %s of an earlier version as the Go service does",
    async (name, lifecycles) => {
      const state = join(directory, `agents-${name.length}`);
      execFileSync("mkdir", ["-m", "700", state]);
      const made = await launch(state);
      try {
        const bridge = new TaskRegistryBridge(made);
        done(await bridge.open());
        for (const _ of lifecycles) done(await bridge.admit());
      } finally {
        await made.close();
      }
      const file = join(state, "live-tasks", "live-tasks.json");
      const record = JSON.parse(readFileSync(file, "utf8")) as {
        revision: number;
        tasks: Record<string, unknown>[];
      };
      const agents = [
        {
          phase: "completed",
          parentDelivery: "pending",
          resultAvailable: true,
        },
        {
          phase: "running",
          parentDelivery: "not_applicable",
          resultAvailable: false,
          observation: "unavailable",
        },
        {
          phase: "completed",
          parentDelivery: "acknowledged",
          resultAvailable: true,
        },
      ];
      record.tasks.forEach((task, index) => {
        task.lifecycle = lifecycles[index];
        task.agent = {
          ...agents[index],
          workspaceId: "00000000-0000-4000-8000-000000000001",
          workspaceEnforcement: "verified",
        };
      });
      writeFileSync(file, JSON.stringify(record));

      const registry = new TestRegistry();
      registry.restore({
        revision: record.revision,
        tasks: record.tasks.map(({ conversationUrl: _url, ...task }) =>
          ProductTaskSchema.parse(task),
        ),
      });
      const fake = fakeRegistry({ registry, closed: true });
      done(await fake.open());

      const client = await launch(state);
      try {
        const bridge = new TaskRegistryBridge(client);
        done(await bridge.open());
        expect(fake.state).toEqual(bridge.state);
        expect(bridge.state!.revision).toBe(record.revision + 1);
        expect(bridge.state!.tasks[0]!.agent?.phase).toBe("outcome_unknown");
      } finally {
        await client.close();
      }
    },
    60_000,
  );
});

describe("reports accepted by the registry", () => {
  it.each(["full", "recovered", "saved"] as const)(
    "ends Quit with the disk %s",
    async (end) => {
      const state = mkdtempSync(join(directory, "debt-"));
      const client = await launch(state);
      try {
        const bridge = new TaskRegistryBridge(client);
        const owner = overRegistry(bridge);
        done(await owner.open());
        const task = done(await owner.admit());
        const ref = owner.ref(task.taskId)!;
        const file = join(state, "live-tasks", "live-tasks.json");
        chmodSync(file, 0o644);
        const call = vi.spyOn(bridge, "observe");
        const url = "https://chatgpt.com/c/held";
        await owner.observe(ref, { conversation: url });
        await owner.observe(ref, { conversation: url });
        expect(call).toHaveBeenCalledTimes(1);
        expect(owner.state?.tasks[0]?.lifecycle).toBe("outcome_unknown");
        expect(await bridge.read()).toMatchObject({
          status: "done",
          storage: "pending",
        });
        await owner.observe(ref, { activity: "running" });
        await owner.observe(ref, { activity: "idle" });
        if (end !== "full") chmodSync(file, 0o600);
        if (end === "saved") expect(await owner.saved()).toBe(true);
        const quit = owner.seal(Date.now() + 5000);
        if (end === "full")
          await expect(quit).rejects.toThrow("LIVE_TASK_SAVE_FAILED");
        else {
          await quit;
          expect(JSON.parse(readFileSync(file, "utf8"))).toMatchObject({
            tasks: [{ lifecycle: "completed", conversationUrl: url }],
          });
        }
        expect(call).toHaveBeenCalledTimes(3);
      } finally {
        await client.close();
      }
    },
  );
});
