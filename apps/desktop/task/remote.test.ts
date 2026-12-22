import { describe, expect, it, vi } from "vitest";
import { describeTaskOwner } from "../../../tests/support/task-contract";
import {
  fakeRegistry,
  remoteOwner,
  TestRegistry,
  Unconfirmed,
} from "../../../tests/support/tasks";
import { createPromotionFence } from "../host/fence";
import type { RegistryAnswer, TaskOwner } from "./owner";
import { createRemoteTaskOwner, type RemoteTaskOwnerPorts } from "./remote";

// The task owner over the Go registry's client, here a fake that follows Go's
// rules: the order of commands, what is published and when, what a lost or
// refused answer shows, and what open, an update and Quit do.

describeTaskOwner("remote", async () => {
  let lose = false;
  let leased = false;
  const registry = new TestRegistry(
    5,
    createPromotionFence({
      acquireForAdmission: async () =>
        leased ? null : { release: async () => undefined },
    }),
  );
  // A lost answer here leaves the client alive: the contract asks each command
  // only how it classifies one.
  const { owner, go } = remoteOwner({
    registry,
    save: async () => {
      if (!lose) return;
      lose = false;
      go.loseNext({ keepClient: true });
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

const unavailable = {
  status: "unavailable",
  code: "TASK_STATE_UNAVAILABLE",
};
const notSaved = { status: "refused", code: "TASK_STATE_UNAVAILABLE" };

async function build(ports: Partial<RemoteTaskOwnerPorts> = {}) {
  const state = {
    fail: null as Error | null,
    hold: null as Promise<void> | null,
  };
  const saves: unknown[] = [];
  const published: string[] = [];
  const rolledBack: string[] = [];
  const built = remoteOwner({
    save: async (stored) => {
      await state.hold;
      if (state.fail) throw state.fail;
      saves.push(stored);
    },
    ports: {
      publishTasksState: () => {
        published.push(built.owner.state?.tasks[0]?.lifecycle ?? "none");
      },
      agentStartRolledBack: async (taskId) => {
        rolledBack.push(taskId);
      },
      ...ports,
    },
  });
  const { owner, go } = built;
  value(await owner.open());
  const task = value(await owner.admit({ origin: "owner" }));
  const ref = owner.ref(task.taskId)!;
  saves.length = 0;
  published.length = 0;
  go.sent.length = 0;
  const held = () =>
    owner.state?.tasks.find((item) => item.taskId === ref.taskId);
  const hold = () => {
    let release!: () => void;
    state.hold = new Promise<void>((resolve) => (release = resolve));
    return () => {
      state.hold = null;
      release();
    };
  };
  return { ...built, ref, held, state, saves, published, rolledBack, hold };
}

const agent = {
  phase: "running",
  workspaceId: "workspace",
  parentDelivery: "not_applicable",
  workspaceEnforcement: "not_applicable",
  resultAvailable: false,
} as const;

describe("order and publication", () => {
  it("sends one command at a time, in call order", async () => {
    const h = await build();
    const release = h.hold();
    const answers = [
      h.owner.edit(h.ref, { label: "First" }),
      h.owner.edit(h.ref, { label: "Second" }),
      h.owner.observe(h.ref, { activity: "running" }),
    ];
    await flush();
    expect(h.go.sent).toEqual(["edit"]);
    release();
    await Promise.all(answers);
    expect(h.go.sent).toEqual(["edit", "edit", "observe"]);
    expect(h.held()).toMatchObject({ label: "Second", lifecycle: "running" });
  });

  it("publishes after an answer that changed the state, never before", async () => {
    const h = await build();
    const release = h.hold();
    const answer = h.owner.observe(h.ref, { window: "failed" });
    await flush();
    expect(h.published).toEqual([]);
    expect(h.held()?.lifecycle).toBe("idle");
    release();
    await answer;
    expect(h.published).toEqual(["failed"]);
    value(await h.owner.observe(h.ref, { window: "failed" }));
    expect(h.published).toEqual(["failed"]);
  });

  it("keeps answering when the window cannot be told", async () => {
    const h = await build({
      publishTasksState: () => {
        throw new Error("OBSERVER_DOWN");
      },
    });
    await expect(
      h.owner.observe(h.ref, { window: "failed" }),
    ).resolves.toMatchObject({ status: "done" });
    await expect(h.owner.edit(h.ref, { pinned: true })).resolves.toMatchObject({
      status: "done",
    });
  });

  it("answers a command whose client throws as unknown, and sends the next", async () => {
    const h = await build();
    vi.spyOn(h.go, "edit").mockRejectedValueOnce(new Error("BROKEN"));
    await expect(h.owner.edit(h.ref, { pinned: true })).resolves.toEqual({
      status: "unknown",
      code: "TASK_STATE_UNCONFIRMED",
      seen: null,
    });
    value(await h.owner.edit(h.ref, { pinned: true }));
  });
});

type Command = (h: Awaited<ReturnType<typeof build>>) => Promise<unknown>;

// Whether the answer's loss leaves the task shown as unknown (decision 4).
const commands: [string, boolean, Command][] = [
  ["admit", false, (h) => h.owner.admit({ origin: "owner" })],
  ["begin", true, (h) => h.owner.begin(h.ref, 1)],
  ["launch", false, (h) => h.owner.launch(h.ref, 1)],
  ["settle", true, (h) => h.owner.settle(h.ref, 1, "completed")],
  ["cancel", false, (h) => h.owner.cancel(h.ref, 1)],
  ["cancelled", true, (h) => h.owner.cancelled("ticket", 1, "cancelled")],
  ["window", true, (h) => h.owner.observe(h.ref, { window: "failed" })],
  ["activity", true, (h) => h.owner.observe(h.ref, { activity: "idle" })],
  [
    "conversation",
    true,
    (h) =>
      h.owner.observe(h.ref, { conversation: "https://chatgpt.com/c/one" }),
  ],
  ["context", false, (h) => h.owner.observe(h.ref, { context: null })],
  ["agent", false, (h) => h.owner.observe(h.ref, { agent: null })],
  ["agentStart", false, (h) => h.owner.observe(h.ref, { agentStart: agent })],
  ["edit", false, (h) => h.owner.edit(h.ref, { pinned: true })],
  ["close", false, (h) => h.owner.close(h.ref)],
];

describe.each(commands)("a lost answer to %s", (name, doubtful, command) => {
  it("is unknown, is never sent again and leaves the tasks visible", async () => {
    const h = await build();
    const before = h.held()!;
    const revision = h.owner.state!.revision;
    h.go.loseNext();
    const lost = command(h);
    const queued = h.owner.edit(h.ref, { label: "After the loss" });
    // A `cancelled` whose ticket this run never saw is about no task.
    const shown = doubtful && name !== "cancelled";
    await expect(lost).resolves.toMatchObject({
      status: "unknown",
      code: "TASK_STATE_UNCONFIRMED",
    });
    await expect(queued).resolves.toEqual(unavailable);
    expect(h.go.sent).toHaveLength(2);
    expect(h.held()?.label).toBe(before.label);
    expect(h.rolledBack).toEqual([]);
    if (shown) {
      expect(h.held()?.lifecycle).toBe("outcome_unknown");
      expect(h.owner.state!.revision).toBeGreaterThan(revision);
    }
    await expect(
      h.owner.seal(Date.now() + 5_000, Promise.resolve()),
    ).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED");
  });
});

describe("a change that was not saved", () => {
  it("changes nothing and is refused", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    const before = h.owner.state;
    await expect(h.owner.edit(h.ref, { label: "Lost" })).resolves.toEqual(
      notSaved,
    );
    await expect(h.owner.close(h.ref)).resolves.toEqual(notSaved);
    await expect(h.owner.admit({ origin: "owner" })).resolves.toEqual(notSaved);
    expect(h.owner.state).toEqual(before);
    expect(h.published).toEqual([]);
  });

  it("shows a task's unsaved fact as unknown until a later answer about it", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    const revision = h.owner.state!.revision;
    await expect(
      h.owner.observe(h.ref, { activity: "running" }),
    ).resolves.toEqual(notSaved);
    expect(h.published).toEqual(["outcome_unknown"]);
    const doubted = h.owner.state!.revision;
    expect(doubted).toBeGreaterThan(revision);
    // The overlay is not sent back: Go holds an idle task, which no Cancel takes.
    await expect(h.owner.cancel(h.ref, 0)).resolves.toEqual({
      status: "refused",
      code: "TASK_NOT_RUNNING",
    });
    expect(h.registry.get(h.ref.taskId)?.lifecycle).toBe("idle");
    h.state.fail = null;
    value(await h.owner.observe(h.ref, { activity: "running" }));
    expect(h.held()?.lifecycle).toBe("running");
    expect(h.owner.state!.revision).toBeGreaterThan(doubted);
  });

  it("closes no later change after a Cancel's result that was not saved", async () => {
    const h = await build();
    value(await h.owner.begin(h.ref, 1));
    value(await h.owner.launch(h.ref, 1));
    const { ticket } = value(await h.owner.cancel(h.ref, 1));
    h.state.fail = new Error("DISK");
    await expect(h.owner.cancelled(ticket, 1, "cancelled")).resolves.toEqual(
      notSaved,
    );
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    h.state.fail = null;
    value(await h.owner.edit(h.ref, { pinned: true }));
  });

  it("takes no later change after a save Go could not confirm", async () => {
    const h = await build();
    value(await h.owner.begin(h.ref, 1));
    const { ticket } = value(await h.owner.cancel(h.ref, 1));
    h.state.fail = new Unconfirmed();
    await expect(
      h.owner.cancelled(ticket, 1, "cancelled"),
    ).resolves.toMatchObject({ status: "unknown" });
    h.state.fail = null;
    await expect(h.owner.edit(h.ref, { pinned: true })).resolves.toEqual(
      notSaved,
    );
  });

  it("keeps a task whose close was not saved", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    await h.owner.close(h.ref);
    expect(h.owner.ref(h.ref.taskId)).toEqual(h.ref);
  });
});

describe("which later answer ends a doubt", () => {
  const conversation = "https://chatgpt.com/c/one";
  const facts = {
    lifecycle: (h: Awaited<ReturnType<typeof build>>) =>
      h.owner.observe(h.ref, { activity: "running" }),
    conversation: (h: Awaited<ReturnType<typeof build>>) =>
      h.owner.observe(h.ref, { conversation }),
  };
  // A turn is launched, and each of `lost` is then not saved.
  async function doubted(...lost: (keyof typeof facts)[]) {
    const h = await build();
    value(await h.owner.begin(h.ref, 1));
    value(await h.owner.launch(h.ref, 1));
    h.state.fail = new Error("DISK");
    if (lost.includes("lifecycle")) await h.owner.settle(h.ref, 1, "completed");
    if (lost.includes("conversation")) await facts.conversation(h);
    h.state.fail = null;
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    return h;
  }

  it.each<[string, Command]>([
    ["a Cancel ticket", (h) => h.owner.cancel(h.ref, 1)],
    ["a rename", (h) => h.owner.edit(h.ref, { label: "Renamed" })],
    ["an Agent summary", (h) => h.owner.observe(h.ref, { agent: null })],
    ["a context summary", (h) => h.owner.observe(h.ref, { context: null })],
    ["a launch", (h) => h.owner.launch(h.ref, 1)],
  ])("is not %s", async (_name, command) => {
    const h = await doubted("lifecycle");
    await expect(command(h)).resolves.toMatchObject({ status: "done" });
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    await expect(h.owner.saved()).resolves.toBe(false);
  });

  it.each<[string, Command]>([
    ["a begin", (h) => h.owner.begin(h.ref, 1)],
    ["a settle", (h) => h.owner.settle(h.ref, 1, "completed")],
    [
      "a Cancel's result",
      async (h) => {
        const { ticket } = value(await h.owner.cancel(h.ref, 1));
        return h.owner.cancelled(ticket, 1, "cancelled");
      },
    ],
    ["an activity report", (h) => facts.lifecycle(h)],
  ])(
    "is %s, for the lifecycle and the conversation",
    async (_name, command) => {
      const h = await doubted("lifecycle", "conversation");
      await expect(command(h)).resolves.toMatchObject({ status: "done" });
      await expect(h.owner.saved()).resolves.toBe(true);
    },
  );

  // A window report changes nothing about a running task, so it says nothing
  // of a turn's end that was not stored.
  it.each(["opened", "failed"] as const)(
    "is not a window report (%s) of a task Go holds as running",
    async (window) => {
      const h = await doubted("lifecycle");
      value(await h.owner.observe(h.ref, { window }));
      expect(h.registry.get(h.ref.taskId)?.lifecycle).toBe("running");
      expect(h.held()?.lifecycle).toBe("outcome_unknown");
      await expect(h.owner.saved()).resolves.toBe(false);
    },
  );

  it("is a window report of a task Go does not hold as running", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    await facts.lifecycle(h);
    h.state.fail = null;
    value(await h.owner.observe(h.ref, { window: "opened" }));
    expect(h.held()?.lifecycle).toBe("idle");
    await expect(h.owner.saved()).resolves.toBe(true);
  });

  it("is a conversation report only for the conversation", async () => {
    const address = await doubted("conversation");
    value(await facts.conversation(address));
    expect(address.held()?.lifecycle).toBe("running");

    const both = await doubted("lifecycle", "conversation");
    value(await facts.conversation(both));
    expect(both.held()?.lifecycle).toBe("outcome_unknown");
    await expect(both.owner.saved()).resolves.toBe(false);
  });

  it("ends with the task", async () => {
    const h = await doubted("lifecycle", "conversation");
    value(await h.owner.close(h.ref));
    await expect(h.owner.saved()).resolves.toBe(true);
    await expect(
      h.owner.seal(Date.now() + 5_000, Promise.resolve()),
    ).resolves.toBeUndefined();
  });
});

// A result whose ticket is forgotten is about no task: with the client lost,
// only a result for a remembered ticket puts its task in doubt.
describe("a Cancel ticket", () => {
  const thread = { origin: "thread", threadId: "thread", epoch: 1 } as const;
  async function cancelling() {
    const h = await build();
    const task = value(await h.owner.admit(thread));
    const ref = h.owner.ref(task.taskId)!;
    value(await h.owner.launch(ref, 1));
    const ticket = async () => value(await h.owner.cancel(ref, 1)).ticket;
    const shownAfterLoss = async (kept: string) => {
      h.go.loseNext();
      await h.owner.edit(h.ref, { pinned: true });
      await h.owner.cancelled(kept, 1, "cancelled");
      return h.owner.state?.tasks.find((item) => item.taskId === ref.taskId)
        ?.lifecycle;
    };
    return { ...h, thread: ref, ticket, shownAfterLoss };
  }

  it("is remembered until its result is answered", async () => {
    const h = await cancelling();
    await expect(h.shownAfterLoss(await h.ticket())).resolves.toBe(
      "outcome_unknown",
    );
  });

  it("is forgotten once its result was answered", async () => {
    const h = await cancelling();
    const ticket = await h.ticket();
    value(await h.owner.cancelled(ticket, 1, "outcome_unknown"));
    value(await h.owner.observe(h.thread, { activity: "running" }));
    await expect(h.shownAfterLoss(ticket)).resolves.toBe("running");
  });

  it("is forgotten once its task has a newer one", async () => {
    const h = await cancelling();
    const older = await h.ticket();
    await h.ticket();
    await expect(h.shownAfterLoss(older)).resolves.toBe("running");
  });

  it("is forgotten once its task is closed", async () => {
    const h = await cancelling();
    const ticket = await h.ticket();
    value(await h.owner.close(h.thread));
    value(await h.owner.admit(thread));
    await expect(h.shownAfterLoss(ticket)).resolves.toBe("running");
  });
});

describe("an Agent's start", () => {
  const start = (h: Awaited<ReturnType<typeof build>>) =>
    h.owner.observe(h.ref, { agentStart: agent });

  it("takes back what was saved for it on a proven refusal", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    await expect(start(h)).resolves.toEqual(notSaved);
    expect(h.rolledBack).toEqual([h.ref.taskId]);
  });

  it("keeps it when the outcome is unknown or nothing was sent", async () => {
    const h = await build();
    h.state.fail = new Unconfirmed();
    await expect(start(h)).resolves.toMatchObject({ status: "unknown" });
    const unsent = await build();
    unsent.go.loseNext();
    await unsent.owner.edit(unsent.ref, { pinned: true });
    await expect(start(unsent)).resolves.toEqual(unavailable);
    expect([...h.rolledBack, ...unsent.rolledBack]).toEqual([]);
  });
});

describe("what an update waits for", () => {
  it("answers after the save it was running, and leaves the tasks usable", async () => {
    const h = await build();
    const release = h.hold();
    const queued = h.owner.edit(h.ref, { pinned: true });
    let answered: boolean | undefined;
    const saved = h.owner.saved().then((value) => (answered = value));
    await flush();
    expect(answered).toBeUndefined();
    release();
    await Promise.all([queued, saved]);
    expect(answered).toBe(true);
    // The update is aborted: nothing was drained.
    expect(h.go.sent).not.toContain("drain");
    value(await h.owner.admit({ origin: "owner" }));
    value(await h.owner.edit(h.ref, { pinned: false }));
  });

  it("is not satisfied by a task in doubt", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    await h.owner.observe(h.ref, { activity: "running" });
    await expect(h.owner.saved()).resolves.toBe(false);
  });

  it("is not satisfied once the client was lost after the open", async () => {
    const h = await build();
    h.go.loseNext();
    await h.owner.edit(h.ref, { pinned: true });
    await expect(h.owner.saved()).resolves.toBe(false);
  });

  // A run that was never given the tasks has sent no change. The update's own
  // reader of the file still decides whether work is owed.
  it("waits for nothing where there is no Go core", async () => {
    const { owner } = remoteOwner({ ports: { registry: () => null } });
    await expect(owner.open()).resolves.toEqual(unavailable);
    await expect(owner.saved()).resolves.toBe(true);
  });

  it("waits for nothing after a refused open", async () => {
    const { owner, go } = remoteOwner({ closed: true });
    vi.spyOn(go, "open").mockResolvedValueOnce({
      status: "refused",
      code: "TASK_ROUTE_UNAVAILABLE",
    });
    await expect(owner.open()).resolves.toMatchObject({ status: "refused" });
    await expect(owner.saved()).resolves.toBe(true);
  });

  it("is not satisfied after an open whose answer was lost", async () => {
    const { owner, go } = remoteOwner({ closed: true });
    go.loseNext();
    await expect(owner.open()).resolves.toMatchObject({ status: "unknown" });
    await expect(owner.saved()).resolves.toBe(false);
  });

  it("waits for an open that is still running", async () => {
    const { owner, go } = remoteOwner({ closed: true });
    let answer!: () => void;
    const open = go.open.bind(go);
    vi.spyOn(go, "open").mockImplementationOnce(async () => {
      await new Promise<void>((resolve) => (answer = resolve));
      go.loseNext();
      return open();
    });
    const opening = owner.open();
    let answered: boolean | undefined;
    const saved = owner.saved().then((value) => (answered = value));
    await flush();
    expect(answered).toBeUndefined();
    answer();
    await Promise.all([opening, saved]);
    expect(answered).toBe(false);
  });
});

describe("Quit", () => {
  const seal = (
    h: { owner: ReturnType<typeof remoteOwner>["owner"] },
    budgetMs = 5_000,
    writers: Promise<void> = Promise.resolve(),
  ) => h.owner.seal(Date.now() + budgetMs, writers);

  it("waits for its writers and the queued save, drains last, then takes no more", async () => {
    const h = await build();
    let written!: () => void;
    const writers = new Promise<void>((resolve) => (written = resolve));
    const release = h.hold();
    const queued = h.owner.edit(h.ref, { pinned: true });
    const sealed = vi.fn();
    const sealing = seal(h, 5_000, writers).then(sealed);
    const late = h.owner.observe(h.ref, { activity: "running" });
    await flush();
    expect(sealed).not.toHaveBeenCalled();
    release();
    await Promise.all([queued, late]);
    expect(h.go.sent).toEqual(["edit", "observe"]);
    written();
    await sealing;
    expect(h.go.sent).toEqual(["edit", "observe", "drain"]);
    await expect(h.owner.edit(h.ref, { pinned: false })).resolves.toEqual(
      unavailable,
    );
    expect(h.go.sent).toHaveLength(3);
  });

  it("gives up on a save that never answers, and sends nothing behind it", async () => {
    const h = await build();
    const release = h.hold();
    const running = h.owner.edit(h.ref, { pinned: true });
    const queued = h.owner.edit(h.ref, { label: "Never sent" });
    await expect(seal(h, 20)).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED");
    release();
    await expect(running).resolves.toMatchObject({ status: "done" });
    await expect(queued).resolves.toEqual(unavailable);
    await flush();
    expect(h.go.sent).toEqual(["edit"]);
  });

  it("rejects when the drain's answer is lost", async () => {
    const h = await build();
    h.go.loseNext();
    await expect(seal(h)).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED");
  });

  it("rejects for a task in doubt", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    await h.owner.observe(h.ref, { activity: "running" });
    await expect(seal(h)).rejects.toThrow("LIVE_TASK_SAVE_FAILED");
  });

  it("ends at once where no task was ever opened", async () => {
    const { owner, go } = remoteOwner({ closed: true });
    await seal({ owner });
    expect(go.sent).toEqual([]);
  });
});

describe("opening", () => {
  const stored = () => {
    const registry = new TestRegistry();
    for (const [index, lifecycle] of (["running", "idle"] as const).entries()) {
      registry.admit({
        taskId: `task-${index}`,
        sessionId: `session-${index}`,
        turnId: `turn-${index}`,
        label: `Task ${index}`,
        provider: "chatgpt",
        requestedModel: null,
        observedModel: null,
        requestedMode: null,
        observedMode: null,
        hasComputer: false,
        pinned: false,
        lifecycle,
      });
    }
    registry.held.urls.set("task-1", "https://chatgpt.com/c/one");
    return registry;
  };

  function opening(
    options: Parameters<typeof fakeRegistry>[0] = {},
    failing: string | null = null,
  ) {
    const routes = new Map<string, { dispose: () => void }>();
    const disposed: string[] = [];
    const built: string[] = [];
    const selected: string[] = [];
    const published: unknown[] = [];
    const { owner, go } = remoteOwner({
      registry: stored(),
      closed: true,
      ...options,
      ports: {
        liveTaskRoutes: routes,
        createLiveChatGptRoute: (taskId, label, url) => {
          if (taskId === failing) throw new Error("ROUTE");
          built.push(`${taskId}|${label}|${url}`);
          return { dispose: () => disposed.push(taskId) };
        },
        setSelectedTaskId: (taskId) => selected.push(taskId),
        publishTasksState: () => published.push(owner.state),
      },
    });
    return { owner, go, routes, disposed, built, selected, published };
  }

  it("builds a route per task, then selects the first", async () => {
    const h = opening();
    expect(h.owner.state).toBeNull();
    expect(h.owner.writable()).toBe(false);
    value(await h.owner.open());
    expect(h.built).toEqual([
      "task-0|Task 0|https://chatgpt.com/",
      "task-1|Task 1|https://chatgpt.com/c/one",
    ]);
    expect([...h.routes.keys()]).toEqual(["task-0", "task-1"]);
    expect(h.selected).toEqual(["task-0"]);
    expect(h.owner.state?.tasks[0]?.lifecycle).toBe("outcome_unknown");
    expect(h.published).toHaveLength(1);
    expect(h.owner.writable()).toBe(true);
    expect(h.owner.loaded()).toBe(true);
  });

  it("takes a file never written as read by nobody", async () => {
    const h = opening({ registry: new TestRegistry() });
    value(await h.owner.open());
    expect(h.owner.writable()).toBe(true);
    expect(h.owner.loaded()).toBe(false);
    expect(h.selected).toEqual([]);
  });

  it.each([
    ["there is no Go core", (): TaskOwner | null => null],
    [
      "open is refused",
      () =>
        ({
          state: null,
          open: async () => ({
            status: "unavailable",
            code: "TASK_STATE_UNAVAILABLE",
          }),
        }) as unknown as TaskOwner,
    ],
  ] as const)(
    "holds no task when %s",
    async (_, registry: () => TaskOwner | null) => {
      const owner = createRemoteTaskOwner({
        registry,
        createLiveChatGptRoute: () => ({ dispose: () => undefined }),
        liveTaskRoutes: new Map(),
        chatGptHomeUrl: () => "https://chatgpt.com/",
        setSelectedTaskId: () => undefined,
        publishTasksState: () => undefined,
        agentStartRolledBack: async () => undefined,
      });
      await expect(owner.open()).resolves.toEqual(unavailable);
      expect(owner.state).toBeNull();
      expect(owner.writable()).toBe(false);
      const ref = { taskId: "task-0", turnId: "turn-0" };
      for (const answer of [
        owner.admit({ origin: "owner" }),
        owner.begin(ref, 1),
        owner.edit(ref, { pinned: true }),
        owner.close(ref),
        owner.read(),
      ]) {
        await expect(answer).resolves.toEqual(unavailable);
      }
      await owner.seal(Date.now() + 5_000, Promise.resolve());
    },
  );

  it("is unknown when its answer is lost, and Quit leaves no clean receipt", async () => {
    const h = opening();
    h.go.loseNext();
    await expect(h.owner.open()).resolves.toMatchObject({ status: "unknown" });
    expect(h.owner.state).toBeNull();
    expect(h.built).toEqual([]);
    await expect(
      h.owner.seal(Date.now() + 5_000, Promise.resolve()),
    ).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED");
  });

  it("holds no task when one route cannot be built", async () => {
    const h = opening({}, "task-1");
    await expect(h.owner.open()).resolves.toEqual(unavailable);
    expect(h.disposed).toEqual(["task-0"]);
    expect(h.routes.size).toBe(0);
    expect(h.owner.state).toBeNull();
    expect(h.owner.ref("task-0")).toBeNull();
    await expect(h.owner.admit({ origin: "owner" })).resolves.toEqual(
      unavailable,
    );
    expect(h.go.sent).toEqual(["open"]);
    // The write of the open ended, and nothing is sent after it.
    await expect(h.owner.saved()).resolves.toBe(true);
    expect(h.go.sent).toEqual(["open"]);
  });
});
