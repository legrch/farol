import { describe, expect, it, vi } from "vitest";
import { LiveTaskRegistry } from "../../../src/apps/desktop/live-task-registry";
import { describeTaskOwner } from "../../../tests/support/task-contract";
import { localOwner, scriptedStore } from "../../../tests/support/tasks";
import { createPromotionFence } from "../host/fence";
import type { LocalTaskOwnerPorts } from "./local";
import type { RegistryAnswer } from "./owner";
import type { PrivateLiveTaskStore } from "./store";

// The task owner in this process over a real registry and a scripted save: what
// it answers for a save that failed or never started, what it takes back, what
// it publishes, and when a save begins. The file itself is `persist.test.ts`.

describeTaskOwner("local", async () => {
  let lose = false;
  let leased = false;
  const registry = new LiveTaskRegistry(
    5,
    createPromotionFence({
      acquireForAdmission: async () =>
        leased ? null : { release: async () => undefined },
    }),
  );
  const { owner } = localOwner({
    registry,
    save: async () => {
      if (!lose) return;
      lose = false;
      throw new Error("LOST_SAVE");
    },
  });
  return {
    owner,
    loseNextSave: () => {
      lose = true;
    },
    holdLease: (held) => {
      leased = held;
    },
    dispose: async () => undefined,
  };
});

const flush = () => new Promise<void>((resolve) => setImmediate(resolve));

function value<T>(answer: RegistryAnswer<T>): T {
  if (answer.status !== "done")
    throw new Error(`${answer.status}: ${answer.code}`);
  return answer.value;
}

async function build(
  options: Readonly<{
    ports?: Partial<LocalTaskOwnerPorts>;
    lease?: () => Promise<boolean>;
  }> = {},
) {
  const saves: unknown[] = [];
  const state = { fail: false };
  const published: string[] = [];
  const registry = new LiveTaskRegistry(
    5,
    options.lease &&
      createPromotionFence({
        acquireForAdmission: async () => ({
          release: async () => undefined,
          verify: options.lease!,
        }),
      }),
  );
  const { owner } = localOwner({
    registry,
    save: async (stored) => {
      saves.push(stored);
      if (state.fail) throw new Error("DISK");
    },
    ports: {
      publishTasksState: () => {
        published.push(registry.snapshot().tasks[0]?.lifecycle ?? "none");
      },
      ...options.ports,
    },
  });
  const task = value(await owner.admit({ origin: "owner" }));
  const ref = owner.ref(task.taskId)!;
  saves.length = 0;
  published.length = 0;
  const held = () => registry.get(task.taskId);
  return { owner, registry, saves, state, published, ref, held };
}

const unconfirmed = { status: "unknown", code: "TASK_STATE_UNCONFIRMED" };

describe("a lifecycle the page or a turn reports", () => {
  it("is set and published in the call, then saved", async () => {
    const h = await build();
    const answer = h.owner.observe(h.ref, { activity: "running" });
    expect(h.held()?.lifecycle).toBe("running");
    expect(h.published).toEqual(["running"]);
    expect(value(await answer).lifecycle).toBe("running");
    expect(h.saves).toHaveLength(1);
  });

  it("writes nothing when it is already the task's", async () => {
    const h = await build();
    value(await h.owner.observe(h.ref, { activity: "idle" }));
    expect(h.published).toEqual([]);
    expect(h.saves).toEqual([]);
  });

  it("is shown unknown when its save fails, which is never repeated", async () => {
    const h = await build();
    h.state.fail = true;
    await expect(
      h.owner.observe(h.ref, { activity: "running" }),
    ).resolves.toMatchObject(unconfirmed);
    await flush();
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    expect(h.published).toEqual(["running", "outcome_unknown"]);
    expect(h.saves).toHaveLength(1);
  });

  it("surfaces nothing for a task gone while its save failed", async () => {
    const h = await build();
    h.state.fail = true;
    const answer = h.owner.observe(h.ref, { activity: "running" });
    h.registry.remove(h.ref.taskId);
    h.published.length = 0;
    await expect(answer).resolves.toMatchObject(unconfirmed);
    expect(h.published).toEqual([]);
  });

  it("is refused without a save for a task it does not hold", async () => {
    const h = await build();
    await expect(
      h.owner.observe(
        { taskId: "missing", turnId: "none" },
        { activity: "running" },
      ),
    ).resolves.toEqual({ status: "refused", code: "TASK_NOT_FOUND" });
    expect(h.published).toEqual([]);
    expect(h.saves).toEqual([]);
  });

  it("throws a publication's failure in the call, before any save", async () => {
    let broken = false;
    const h = await build({
      ports: {
        publishTasksState: () => {
          if (broken) throw new Error("OBSERVER_DOWN");
        },
      },
    });
    broken = true;
    expect(() => h.owner.observe(h.ref, { window: "failed" })).toThrow(
      "OBSERVER_DOWN",
    );
    await flush();
    expect(h.saves).toEqual([]);
  });
});

describe("a change whose save failed", () => {
  it("is taken back for an edit and for a close", async () => {
    const h = await build();
    h.state.fail = true;
    const label = h.held()!.label;
    for (const command of [
      () => h.owner.edit(h.ref, { label: "Lost" }),
      () => h.owner.edit(h.ref, { pinned: true }),
      () => h.owner.close(h.ref),
    ]) {
      await expect(command()).resolves.toMatchObject(unconfirmed);
      expect(h.held()).toMatchObject({ label, pinned: false });
    }
  });

  it("drops an admission", async () => {
    const h = await build();
    h.state.fail = true;
    await expect(h.owner.admit({ origin: "owner" })).resolves.toMatchObject(
      unconfirmed,
    );
    expect(h.registry.snapshot().tasks).toHaveLength(1);
  });

  it("of a running mark is unknown, and the turn's task shows it", async () => {
    const h = await build();
    h.state.fail = true;
    await expect(h.owner.begin(h.ref, 1)).resolves.toMatchObject(unconfirmed);
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    // The loss belongs to that mark alone.
    h.state.fail = false;
    value(await h.owner.begin(h.ref, 2));
  });

  it("of a Cancel's result closes the store: no later change is saved", async () => {
    const h = await build();
    value(await h.owner.begin(h.ref, 1));
    value(await h.owner.launch(h.ref, 1));
    const { ticket } = value(await h.owner.cancel(h.ref, 1));
    h.state.fail = true;
    await expect(
      h.owner.cancelled(ticket, 1, "cancelled"),
    ).resolves.toMatchObject(unconfirmed);
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    expect(h.owner.writable()).toBe(false);
    expect(h.owner.loaded()).toBe(false);
    h.saves.length = 0;
    await expect(h.owner.edit(h.ref, { pinned: true })).resolves.toEqual({
      status: "unavailable",
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(h.held()?.pinned).toBe(false);
    expect(h.saves).toEqual([]);
  });

  it("of an Agent's start takes back what was saved for it", async () => {
    const agentStartRolledBack = vi.fn(async () => undefined);
    const h = await build({ ports: { agentStartRolledBack } });
    h.state.fail = true;
    await expect(
      h.owner.observe(h.ref, {
        agentStart: {
          phase: "running",
          workspaceId: "workspace",
          parentDelivery: "not_applicable",
          workspaceEnforcement: "not_applicable",
          resultAvailable: false,
        },
      }),
    ).resolves.toMatchObject(unconfirmed);
    expect(agentStartRolledBack).toHaveBeenCalledExactlyOnceWith(h.ref.taskId);
    expect(h.held()?.agent ?? null).toBeNull();
  });
});

describe("a settlement of a closed admission's turn", () => {
  it("leaves the turn of the thread admitted again as it is", async () => {
    const { owner, registry } = localOwner();
    const thread = { origin: "thread", threadId: "thread", epoch: 1 } as const;
    value(await owner.admit(thread));
    const closed = owner.ref("thread")!;
    value(await owner.launch(closed, 1));
    value(await owner.close(closed));
    // The new admission has a route of its own, whose epochs start again.
    value(await owner.admit(thread));
    const ref = owner.ref("thread")!;
    value(await owner.launch(ref, 1));
    await expect(owner.settle(closed, 1, "completed")).resolves.toEqual({
      status: "refused",
      code: "TASK_TURN_STALE",
    });
    const { ticket } = value(await owner.cancel(ref, 1));
    await expect(
      owner.cancelled(ticket, 1, "cancelled"),
    ).resolves.toMatchObject({ status: "done" });
    expect(registry.get("thread")?.lifecycle).toBe("cancelled");
  });
});

describe("the lease", () => {
  it("refuses a running mark it cannot keep holding", async () => {
    let verified = true;
    const h = await build({ lease: async () => verified });
    verified = false;
    await expect(h.owner.begin(h.ref, 1)).resolves.toEqual({
      status: "refused",
      code: "TASK_ROUTE_UNAVAILABLE",
    });
    expect(h.held()?.lifecycle).toBe("idle");
  });
});

describe("saves", () => {
  it("are queued by each context in the tick it is written", async () => {
    const h = await build();
    const second = value(await h.owner.admit({ origin: "owner" }));
    h.saves.length = 0;
    const context = {
      epoch: 1,
      phase: "active",
      source: null,
      code: null,
    } as const;
    await Promise.all([
      h.owner.observe(h.ref, { context }),
      h.owner.observe(h.owner.ref(second.taskId)!, { context }),
    ]);
    expect(h.saves).toHaveLength(2);
    await h.owner.observe(h.ref, { context: null });
    expect(h.saves).toHaveLength(3);
  });

  it("keep a task whose close was lost, a context written in that tick included", async () => {
    type Stored = { tasks: { taskId: string; context?: unknown }[] };
    let closing: string | null = null;
    let lostOne = false;
    let stored: Stored = { tasks: [] };
    // The first save that no longer holds the closed task is lost.
    const { owner, registry } = localOwner({
      save: async (state) => {
        const next = state as Stored;
        if (
          closing &&
          !lostOne &&
          !next.tasks.some((task) => task.taskId === closing)
        ) {
          lostOne = true;
          throw new Error("DISK");
        }
        stored = next;
      },
    });
    const first = value(await owner.admit({ origin: "owner" })).taskId;
    const second = value(await owner.admit({ origin: "owner" })).taskId;
    closing = second;
    const context = {
      epoch: 1,
      phase: "active",
      source: null,
      code: null,
    } as const;
    const [written, closed] = await Promise.all([
      owner.observe(owner.ref(first)!, { context }),
      owner.close(owner.ref(second)!),
    ]);
    expect(written.status).toBe("done");
    expect(closed).toMatchObject(unconfirmed);
    const both = [first, second];
    expect(registry.snapshot().tasks.map((task) => task.taskId)).toEqual(both);
    expect(stored.tasks.map((task) => task.taskId)).toEqual(both);
    expect(stored.tasks[0]?.context).toEqual(context);
  });

  it("are all over when a drain answers, which says whether the last was kept", async () => {
    const h = await build();
    const queued = h.owner.edit(h.ref, { pinned: true });
    expect(value(await h.owner.drain()).running).toEqual([]);
    expect(h.saves).toHaveLength(1);
    await queued;
    h.state.fail = true;
    await h.owner.edit(h.ref, { pinned: false });
    await expect(h.owner.drain()).resolves.toMatchObject(unconfirmed);
    // A later save writes the whole state and covers the lost one.
    h.state.fail = false;
    await h.owner.edit(h.ref, { pinned: false });
    value(await h.owner.drain());
  });

  it("are no longer taken once Quit has sealed them, behind its writers", async () => {
    const h = await build();
    let written!: () => void;
    const writers = new Promise<void>((resolve) => {
      written = resolve;
    });
    const sealed = vi.fn();
    const sealing = h.owner.seal(Date.now() + 5_000, writers).then(sealed);
    value(await h.owner.edit(h.ref, { pinned: true }));
    expect(sealed).not.toHaveBeenCalled();
    written();
    await sealing;
    await expect(h.owner.edit(h.ref, { pinned: false })).resolves.toMatchObject(
      {
        status: "unavailable",
      },
    );
    expect(h.saves).toHaveLength(1);
  });
});

describe("opening", () => {
  const opening = (store: PrivateLiveTaskStore) =>
    localOwner({ ports: { openStore: () => store } }).owner;

  it("answers the tasks it read", async () => {
    const owner = opening(scriptedStore());
    await expect(owner.open()).resolves.toEqual({
      status: "done",
      value: { revision: 0, tasks: [] },
    });
    expect(owner.writable()).toBe(true);
  });

  it("is unavailable when the file cannot be read", async () => {
    const owner = opening({
      load: async () => {
        throw new Error("CORRUPT");
      },
    } as unknown as PrivateLiveTaskStore);
    await expect(owner.open()).resolves.toEqual({
      status: "unavailable",
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(owner.writable()).toBe(false);
  });

  it("is unknown when the save of what it reconciled fails", async () => {
    const owner = opening({
      load: async () => ({
        revision: 1,
        tasks: [
          {
            taskId: "task",
            sessionId: "task",
            turnId: "turn",
            label: "Task",
            provider: "chatgpt",
            requestedModel: null,
            observedModel: null,
            requestedMode: null,
            observedMode: null,
            hasComputer: false,
            pinned: false,
            lifecycle: "running",
            conversationUrl: null,
          },
        ],
      }),
      save: async () => {
        throw new Error("DISK");
      },
    } as unknown as PrivateLiveTaskStore);
    await expect(owner.open()).resolves.toMatchObject(unconfirmed);
    expect(owner.state?.tasks[0]?.lifecycle).toBe("outcome_unknown");
    expect(owner.writable()).toBe(false);
  });
});
