import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { describeTaskOwner } from "../../../../tests/support/task-contract";
import {
  fakeRegistry,
  remoteOwner,
  TestRegistry,
  Unconfirmed,
} from "../../../../tests/support/tasks";
import { createPromotionFence } from "../../../../tests/support/fence";
import type { RegistryAnswer } from "./owner";
import {
  createRemoteTaskOwner,
  type RemoteTaskOwnerPorts,
  type TaskRegistryClient,
} from "./remote";

// The task owner over the Go registry's client, here a fake that follows Go's
// rules: the order of commands, what is published and when, what a lost or
// refused answer shows, and what open, Quit do.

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
    failOnce: false,
    hold: null as Promise<void> | null,
  };
  const saves: unknown[] = [];
  const published: string[] = [];
  const built = remoteOwner({
    save: async (stored) => {
      await state.hold;
      if (state.fail) throw state.fail;
      if (state.failOnce) {
        state.failOnce = false;
        throw new Error("DISK");
      }
      saves.push(stored);
    },
    ports: {
      publishTasksState: () => {
        published.push(built.owner.state?.tasks[0]?.lifecycle ?? "none");
      },
      ...ports,
    },
  });
  const { owner, go } = built;
  value(await owner.open());
  const task = value(await owner.admit());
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
  return { ...built, ref, held, state, saves, published, hold };
}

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

// A page reports its address four times a second.
describe("an address Go already holds", () => {
  const url = "https://chatgpt.com/c/held";
  const report = (h: Awaited<ReturnType<typeof build>>) =>
    h.owner.observe(h.ref, { conversation: url });

  it("is answered in its turn without a request", async () => {
    const h = await build();
    const release = h.hold();
    const answers = [report(h), report(h), report(h)];
    release();
    for (const answer of await Promise.all(answers)) {
      expect(answer).toMatchObject({
        status: "done",
        value: { taskId: h.ref.taskId },
      });
    }
    expect(h.go.sent).toEqual(["observe"]);
    // Another admission of the task is Go's to refuse.
    await h.owner.observe(
      { ...h.ref, turnId: "replaced" },
      { conversation: url },
    );
    expect(h.go.sent).toEqual(["observe", "observe"]);
  });

  it("is not answered once the client ended or an answer was unknown", async () => {
    const ended = await build();
    value(await report(ended));
    ended.go.loseNext();
    await ended.owner.edit(ended.ref, { pinned: true });
    await expect(report(ended)).resolves.toEqual(unavailable);
    const unknown = await build();
    value(await report(unknown));
    unknown.go.loseNext({ keepClient: true });
    await unknown.owner.observe(unknown.ref, { activity: "running" });
    unknown.go.sent.length = 0;
    await report(unknown);
    expect(unknown.go.sent).toEqual(["observe"]);
  });

  it("is still sent while an address is owed", async () => {
    const h = await build();
    value(await report(h));
    h.state.fail = new Error("DISK");
    await h.owner.observe(h.ref, {
      conversation: "https://chatgpt.com/c/other",
    });
    // The page went back: what is owed is now the address Go holds.
    await report(h);
    h.state.fail = null;
    h.go.sent.length = 0;
    await expect(h.owner.saved()).resolves.toBe(true);
    expect(h.go.sent).toEqual(["observe", "read"]);
    expect(h.go.conversationUrl(h.ref.taskId)).toBe(url);
  });
});

type Built = Awaited<ReturnType<typeof build>>;
type Command = (h: Built) => Promise<unknown>;

// Whether the answer's loss leaves the task shown as unknown (decision 4).
const commands: [string, boolean, Command][] = [
  ["admit", false, (h) => h.owner.admit()],
  ["cancel", false, (h) => h.owner.cancel(h.ref)],
  ["cancelled", true, (h) => h.owner.cancelled("ticket", "cancelled")],
  ["window", true, (h) => h.owner.observe(h.ref, { window: "failed" })],
  ["activity", true, (h) => h.owner.observe(h.ref, { activity: "idle" })],
  [
    "conversation",
    true,
    (h) =>
      h.owner.observe(h.ref, { conversation: "https://chatgpt.com/c/one" }),
  ],
  ["context", false, (h) => h.owner.observe(h.ref, { context: null })],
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
    if (shown) {
      expect(h.held()?.lifecycle).toBe("outcome_unknown");
      expect(h.owner.state!.revision).toBeGreaterThan(revision);
    }
    await expect(h.owner.seal(Date.now() + 5_000)).rejects.toThrow(
      "LIVE_TASK_SAVE_UNCONFIRMED",
    );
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
    await expect(h.owner.admit()).resolves.toEqual(notSaved);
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
    await expect(h.owner.cancel(h.ref)).resolves.toEqual({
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
    value(await h.owner.observe(h.ref, { activity: "running" }));
    const { ticket } = value(await h.owner.cancel(h.ref));
    h.state.fail = new Error("DISK");
    await expect(h.owner.cancelled(ticket, "cancelled")).resolves.toEqual(
      notSaved,
    );
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    h.state.fail = null;
    value(await h.owner.edit(h.ref, { pinned: true }));
  });

  it("takes no later change after a save Go could not confirm", async () => {
    const h = await build();
    value(await h.owner.observe(h.ref, { activity: "running" }));
    const { ticket } = value(await h.owner.cancel(h.ref));
    h.state.fail = new Unconfirmed();
    await expect(h.owner.cancelled(ticket, "cancelled")).resolves.toMatchObject(
      { status: "unknown" },
    );
    h.state.fail = null;
    await expect(h.owner.edit(h.ref, { pinned: true })).resolves.toEqual(
      notSaved,
    );
    await expect(h.owner.saved()).resolves.toBe(false);
  });

  // The client lives on and a read is answered, which proves nothing durable.
  it("cannot confirm a save after any answer Go could not confirm", async () => {
    const h = await build();
    h.state.fail = new Unconfirmed();
    await expect(h.owner.edit(h.ref, { pinned: true })).resolves.toMatchObject({
      status: "unknown",
    });
    await expect(h.owner.saved()).resolves.toBe(false);
  });

  it("keeps a task whose close was not saved", async () => {
    const h = await build();
    h.state.fail = new Error("DISK");
    await h.owner.close(h.ref);
    expect(h.owner.ref(h.ref.taskId)).toEqual(h.ref);
  });
});

// A report Go provably did not store is owed to it: it is sent again, in order,
// before anything else about its task, and the task is shown unknown until then.
describe("a report that was not stored", () => {
  const address = "https://chatgpt.com/c/b";
  // A report that a running task stores, so that it can fail.
  const unsure = (h: Built) =>
    h.owner.observe(h.ref, { activity: "outcome_unknown" });
  const activity = (h: Built) =>
    h.owner.observe(h.ref, { activity: "running" });
  const selected = (h: Built) => h.owner.observe(h.ref, { window: "opened" });
  const conversation = (h: Built) =>
    h.owner.observe(h.ref, { conversation: address });
  const stored = (h: Built) => h.registry.get(h.ref.taskId)!.lifecycle;
  // A task whose page works.
  async function working() {
    const h = await build();
    value(await h.owner.observe(h.ref, { activity: "running" }));
    h.go.sent.length = 0;
    return h;
  }
  const disk = (h: Built, works: boolean) => {
    h.state.fail = works ? null : new Error("DISK");
  };

  it("is still owed after a later report, and then stored", async () => {
    const h = await build();
    disk(h, false);
    await expect(conversation(h)).resolves.toEqual(notSaved);
    // An address alone shows its task as unknown, as before the switch.
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    await expect(activity(h)).resolves.toEqual(notSaved);
    expect(h.go.conversationUrl(h.ref.taskId)).toBeNull();
    disk(h, true);
    await expect(h.owner.saved()).resolves.toBe(true);
    expect(h.go.conversationUrl(h.ref.taskId)).toBe(address);
    expect(h.held()?.lifecycle).toBe("running");
  });

  it("sends an unstored unknown Cancel before a later report of its task", async () => {
    const h = await working();
    const { ticket } = value(await h.owner.cancel(h.ref));
    disk(h, false);
    await h.owner.cancelled(ticket, "outcome_unknown");
    await expect(seen(h, "idle")).resolves.toEqual(notSaved);
    await expect(recovered(h)).resolves.toEqual(["cancelled", "observe"]);
    expect(stored(h)).toBe("outcome_unknown");
  });

  it("is not hidden by a window report of an idle task", async () => {
    const h = await build();
    disk(h, false);
    await activity(h);
    await expect(selected(h)).resolves.toEqual(notSaved);
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    disk(h, true);
    value(await selected(h));
    expect(h.held()?.lifecycle).toBe("running");
  });

  it("is sent when its task is selected, once the disk allows", async () => {
    const h = await build();
    disk(h, false);
    await activity(h);
    await selected(h);
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    disk(h, true);
    value(await selected(h));
    expect(h.held()?.lifecycle).toBe("running");
    // Once refused, once more for the first selection; then it is stored, then
    // the selection that waited behind it and the new one.
    expect(h.go.sent).toEqual(Array.from({ length: 5 }, () => "observe"));
  });

  it.each<[string, Command]>([
    ["a Cancel ticket", (h) => h.owner.cancel(h.ref)],
    ["a context summary", (h) => h.owner.observe(h.ref, { context: null })],
  ])("is not paid by %s", async (_name, command) => {
    const h = await working();
    disk(h, false);
    await unsure(h);
    await expect(command(h)).resolves.toMatchObject({ status: "done" });
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
    await expect(h.owner.saved()).resolves.toBe(false);
  });

  it("is dropped where Go says it is no longer of the task", async () => {
    const h = await working();
    disk(h, false);
    await unsure(h);
    disk(h, true);
    // The task was closed behind the owner's back.
    value(await h.go.close(h.ref));
    h.go.sent.length = 0;
    await expect(h.owner.saved()).resolves.toBe(true);
    await expect(h.owner.saved()).resolves.toBe(true);
    expect(h.go.sent.filter((name) => name === "observe")).toHaveLength(1);
  });

  const seen = (h: Built, state: "idle" | "running" | "outcome_unknown") =>
    h.owner.observe(h.ref, { activity: state });
  // What Go receives once the disk is back.
  async function recovered(h: Built) {
    disk(h, true);
    h.go.sent.length = 0;
    await expect(h.owner.saved()).resolves.toBe(true);
    return h.go.sent.slice(0, -1);
  }

  // An idle page resolves no unknown outcome, so it cannot stand for the report
  // before it.
  it.each([
    ["outcome_unknown", "outcome_unknown"],
    ["running", "completed"],
  ] as const)("keeps %s ahead of a later idle", async (first, ends) => {
    const h = await build();
    // A report of what the task already is stores nothing, so it cannot fail.
    if (first !== "running") value(await seen(h, "running"));
    disk(h, false);
    await seen(h, first);
    await seen(h, "idle");
    await expect(recovered(h)).resolves.toEqual(["observe", "observe"]);
    expect(stored(h)).toBe(ends);
  });

  // A failed load changes a cancelled task, and the load after it then makes it
  // idle; the last one alone would leave it cancelled.
  it("keeps a failed window ahead of a later opened one", async () => {
    const h = await working();
    const { ticket } = value(await h.owner.cancel(h.ref));
    value(await h.owner.cancelled(ticket, "cancelled"));
    disk(h, false);
    await h.owner.observe(h.ref, { window: "failed" });
    await selected(h);
    await expect(recovered(h)).resolves.toEqual(["observe", "observe"]);
    expect(stored(h)).toBe("idle");
  });

  it.each(["running", "outcome_unknown"] as const)(
    "stays bounded over %s and idle in turn",
    async (other) => {
      const h = await build();
      disk(h, false);
      for (let round = 0; round < 50; round += 1) {
        await seen(h, other);
        await seen(h, "idle");
      }
      await expect(recovered(h)).resolves.toEqual(["observe", "observe"]);
    },
  );

  it("is replaced by a page's later report like it", async () => {
    const h = await working();
    const { ticket } = value(await h.owner.cancel(h.ref));
    disk(h, false);
    await h.owner.cancelled(ticket, "outcome_unknown");
    for (let round = 0; round < 3; round += 1) {
      await activity(h);
      await selected(h);
      await conversation(h);
    }
    disk(h, true);
    h.go.sent.length = 0;
    await expect(h.owner.saved()).resolves.toBe(true);
    expect(h.go.sent).toEqual([
      "cancelled",
      "observe",
      "observe",
      "observe",
      "read",
    ]);
  });

  // A newer ticket would make Go refuse the owed result, and an idle page
  // behind it would then complete the task.
  it("lets no Cancel pass an owed Cancel's result", async () => {
    const h = await working();
    const { ticket } = value(await h.owner.cancel(h.ref));
    disk(h, false);
    await h.owner.cancelled(ticket, "outcome_unknown");
    h.go.sent.length = 0;
    await expect(h.owner.cancel(h.ref)).resolves.toEqual(unavailable);
    expect(h.go.sent).toEqual(["cancelled"]);
    await expect(recovered(h)).resolves.toEqual(["cancelled"]);
    expect(stored(h)).toBe("outcome_unknown");
    value(await activity(h));
    value(await h.owner.cancel(h.ref));
  });

  it("is never one whose answer was unknown", async () => {
    const h = await working();
    h.go.loseNext({ keepClient: true });
    await unsure(h);
    await h.owner.saved();
    await h.owner.edit(h.ref, { pinned: true });
    expect(h.go.sent.filter((name) => name === "observe")).toHaveLength(1);
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
  });

  it("is one that was never sent, the client being lost", async () => {
    const h = await working();
    h.go.loseNext();
    await h.owner.edit(h.ref, { pinned: true });
    await expect(unsure(h)).resolves.toEqual(unavailable);
    expect(h.held()?.lifecycle).toBe("outcome_unknown");
  });

  it("ends with the task", async () => {
    const h = await working();
    disk(h, false);
    await unsure(h);
    disk(h, true);
    // The report fails once more, and the close behind it is stored.
    h.state.failOnce = true;
    value(await h.owner.close(h.ref));
    h.go.sent.length = 0;
    await expect(h.owner.saved()).resolves.toBe(true);
    expect(h.go.sent).toEqual(["read"]);
  });

  it("is stored by Quit where the disk recovers", async () => {
    const h = await working();
    disk(h, false);
    await unsure(h);
    disk(h, true);
    await expect(h.owner.seal(Date.now() + 5_000)).resolves.toBeUndefined();
    expect(h.go.sent).toEqual(["observe", "observe", "drain"]);
    expect(stored(h)).toBe("outcome_unknown");
  });

  it("fails a Quit whose disk does not recover", async () => {
    const h = await working();
    disk(h, false);
    await unsure(h);
    await expect(h.owner.seal(Date.now() + 5_000)).rejects.toThrow(
      "LIVE_TASK_SAVE_FAILED",
    );
    expect(h.go.sent).toEqual(["observe", "observe", "drain"]);
  });
});

// A result whose ticket is forgotten is about no task: with the client lost,
// only a result for a remembered ticket puts its task in doubt.
describe("a Cancel ticket", () => {
  async function cancelling() {
    const h = await build();
    const task = value(await h.owner.admit());
    const other = h.owner.ref(task.taskId)!;
    value(await h.owner.observe(other, { activity: "running" }));
    const ticket = async () => value(await h.owner.cancel(other)).ticket;
    const shownAfterLoss = async (kept: string) => {
      h.go.loseNext();
      await h.owner.edit(h.ref, { pinned: true });
      await h.owner.cancelled(kept, "cancelled");
      return h.owner.state?.tasks.find((item) => item.taskId === other.taskId)
        ?.lifecycle;
    };
    return { ...h, other, ticket, shownAfterLoss };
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
    value(await h.owner.cancelled(ticket, "outcome_unknown"));
    value(await h.owner.observe(h.other, { activity: "running" }));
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
    value(await h.owner.close(h.other));
    const shown = h.owner.state;
    h.go.loseNext();
    await expect(h.owner.cancelled(ticket, "cancelled")).resolves.toMatchObject(
      { status: "unknown" },
    );
    // A doubt about a task counts as a step of what is shown.
    expect(h.owner.state).toEqual(shown);
  });
});

describe("confirmation of saved changes", () => {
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
    // Nothing was drained.
    expect(h.go.sent).not.toContain("drain");
    value(await h.owner.admit());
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

  // A run that was never given the tasks has sent no change.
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
  ) => h.owner.seal(Date.now() + budgetMs);

  it("waits for the queued save, drains last, then takes no more", async () => {
    const h = await build();
    const release = h.hold();
    const queued = h.owner.edit(h.ref, { pinned: true });
    const sealed = vi.fn();
    const sealing = seal(h).then(sealed);
    const late = h.owner.observe(h.ref, { activity: "running" });
    await flush();
    expect(sealed).not.toHaveBeenCalled();
    release();
    await Promise.all([queued, late]);
    await sealing;
    expect(h.go.sent).toEqual(["edit", "observe", "drain"]);
    await expect(h.owner.edit(h.ref, { pinned: false })).resolves.toEqual(
      unavailable,
    );
    expect(h.go.sent).toHaveLength(3);
  });

  const click = {
    command: "activate",
    demo: false,
    pending: false,
    writable: true,
  } as const;

  it.each(["sealed", "given up"])(
    "asks Go no judgement once %s",
    async (when) => {
      const h = await build();
      const steps = vi.spyOn(h.go, "steps");
      const query = { ...click, task: h.ref.taskId };
      let running: Promise<unknown> = Promise.resolve();
      let release = (): void => {};
      if (when === "sealed") await seal(h);
      else {
        release = h.hold();
        running = h.owner.edit(h.ref, { pinned: true });
        await expect(seal(h, 20)).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED");
      }
      await expect(h.owner.steps({ ...query, closed: false })).resolves.toEqual(
        unavailable,
      );
      // A desktop that takes no command says so, as Go would have.
      await expect(h.owner.steps({ ...query, closed: true })).resolves.toEqual({
        status: "refused",
        code: "TASK_OPERATION_IN_PROGRESS",
      });
      expect(steps).not.toHaveBeenCalled();
      release();
      await running;
    },
  );

  it("repays nothing for a save check that waits beside its drain", async () => {
    const h = await build();
    const release = h.hold();
    const sealing = seal(h);
    await vi.waitFor(() => expect(h.go.sent).toEqual(["drain"]));
    await h.owner.observe(h.ref, { activity: "running" });
    const check = h.owner.saved();
    await flush();
    release();
    await sealing;
    await expect(check).resolves.toBe(false);
    expect(h.go.sent).toEqual(["drain"]);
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

  it("is clean where a page still works", async () => {
    const h = await build();
    await h.owner.observe(h.ref, { activity: "running" });
    await seal(h);
    expect(h.go.sent).toEqual(["observe", "drain"]);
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

  it("asks for no change once the client ended, and still shows the tasks", async () => {
    const h = opening();
    value(await h.owner.open());
    h.go.loseNext();
    await h.owner.edit(h.owner.ref("task-0")!, { pinned: true });
    expect(h.owner.writable()).toBe(false);
    expect(h.owner.loaded()).toBe(true);
    expect(h.owner.state?.tasks).toHaveLength(2);
  });

  it("takes a file never written as read by nobody", async () => {
    const h = opening({ registry: new TestRegistry() });
    value(await h.owner.open());
    expect(h.owner.writable()).toBe(true);
    expect(h.owner.loaded()).toBe(false);
    expect(h.selected).toEqual([]);
  });

  it.each([
    ["there is no Go core", (): TaskRegistryClient | null => null],
    [
      "open is refused",
      () =>
        ({
          state: null,
          giveUp: () => undefined,
          open: async () => ({
            status: "unavailable",
            code: "TASK_STATE_UNAVAILABLE",
          }),
        }) as unknown as TaskRegistryClient,
    ],
  ] as const)(
    "holds no task when %s",
    async (_, registry: () => TaskRegistryClient | null) => {
      const owner = createRemoteTaskOwner({
        registry,
        createLiveChatGptRoute: () => ({ dispose: () => undefined }),
        liveTaskRoutes: new Map(),
        chatGptHomeUrl: () => "https://chatgpt.com/",
        selectedTaskId: () => "",
        setSelectedTaskId: () => undefined,
        selectionMoved: () => undefined,
        publishTasksState: () => undefined,
      });
      await expect(owner.open()).resolves.toEqual(unavailable);
      expect(owner.state).toBeNull();
      expect(owner.writable()).toBe(false);
      const ref = { taskId: "task-0", turnId: "turn-0" };
      for (const answer of [
        owner.admit(),
        owner.edit(ref, { pinned: true }),
        owner.close(ref),
        owner.read(),
      ]) {
        await expect(answer).resolves.toEqual(unavailable);
      }
      await owner.seal(Date.now() + 5_000);
    },
  );

  it("is unknown when its answer is lost, and Quit leaves no clean receipt", async () => {
    const h = opening();
    h.go.loseNext();
    await expect(h.owner.open()).resolves.toMatchObject({ status: "unknown" });
    expect(h.owner.state).toBeNull();
    expect(h.built).toEqual([]);
    await expect(h.owner.seal(Date.now() + 5_000)).rejects.toThrow(
      "LIVE_TASK_SAVE_UNCONFIRMED",
    );
  });

  it("holds no task when one route cannot be built", async () => {
    const h = opening({}, "task-1");
    await expect(h.owner.open()).resolves.toEqual(unavailable);
    expect(h.disposed).toEqual(["task-0"]);
    expect(h.routes.size).toBe(0);
    expect(h.owner.state).toBeNull();
    expect(h.owner.ref("task-0")).toBeNull();
    await expect(h.owner.admit()).resolves.toEqual(unavailable);
    expect(h.go.sent).toEqual(["open"]);
    // The write of the open ended, and nothing is sent after it.
    await expect(h.owner.saved()).resolves.toBe(true);
    expect(h.go.sent).toEqual(["open"]);
  });

  describe("under another engine", () => {
    const ADDRESS = "https://chatgpt.com/c/two";
    const third = {
      taskId: "task-2",
      sessionId: "session-2",
      turnId: "turn-2",
      label: "Task 2",
    };

    async function engines(
      how: Readonly<{ unopened?: boolean; failRouteOnce?: string }> = {},
    ) {
      const registry = stored();
      const disk = { full: false, hold: null as Promise<void> | null };
      const engine = () =>
        fakeRegistry({
          registry,
          closed: true,
          save: async () => {
            await disk.hold;
            if (disk.full) throw new Error("DISK");
          },
        });
      const first = engine();
      let go: TaskRegistryClient = first;
      const routes = new Map<string, { dispose: () => void }>();
      const disposed: string[] = [];
      const selected: string[] = [];
      // How often the window was laid out for a moved selection.
      const moved = vi.fn();
      let failing = how.failRouteOnce;
      const owner = createRemoteTaskOwner({
        registry: () => go,
        createLiveChatGptRoute: (taskId) => {
          if (taskId === failing) {
            failing = undefined;
            throw new Error("ROUTE");
          }
          return { dispose: () => disposed.push(taskId) };
        },
        liveTaskRoutes: routes,
        chatGptHomeUrl: () => "https://chatgpt.com/",
        selectedTaskId: () => selected.at(-1) ?? "",
        setSelectedTaskId: (taskId) => selected.push(taskId),
        selectionMoved: moved,
        publishTasksState: () => undefined,
      });
      if (!how.unopened) value(await owner.open());
      const successor = () => {
        const next = engine();
        go = next;
        return next;
      };
      const lifecycle = (taskId: string) =>
        owner.state?.tasks.find((task) => task.taskId === taskId)?.lifecycle;
      return {
        owner,
        registry,
        disk,
        first,
        successor,
        routes,
        disposed,
        selected,
        moved,
        lifecycle,
        ref: (taskId: string) => owner.ref(taskId)!,
      };
    }

    it.each(["cancelled", "outcome_unknown"] as const)(
      "hands an unsent %s to the next engine once",
      async (result) => {
        const h = await engines();
        const ref = h.ref("task-1");
        value(await h.owner.observe(ref, { activity: "running" }));
        const { ticket } = value(await h.owner.cancel(ref));
        value(await h.owner.observe(ref, { activity: "idle" }));
        const next = h.successor();
        await expect(h.owner.cancelled(ticket, result)).resolves.toEqual(
          unavailable,
        );
        const open = vi.spyOn(next, "open");
        value(await h.owner.open());
        expect(open.mock.calls[0]).toEqual([[{ ...ref, result }]]);
        expect(h.lifecycle(ref.taskId)).toBe(result);
        expect(next.sent).toEqual(["open"]);
        value(await h.owner.open());
        expect(next.sent).toEqual(["open", "open"]);
        expect(open.mock.calls[1]?.length).toBe(0);
      },
    );

    it("spends the cancellation once but doubts the old page until routes are restored", async () => {
      const h = await engines({ failRouteOnce: third.taskId });
      const ref = h.ref("task-1");
      value(await h.owner.observe(ref, { activity: "running" }));
      const { ticket } = value(await h.owner.cancel(ref));
      // The old client keeps its snapshot when the other core writes the file.
      vi.spyOn(h.first, "state", "get").mockReturnValue(h.first.state);
      h.registry.admit({ ...h.registry.get("task-0")!, ...third });
      const open = vi.spyOn(h.successor(), "open");
      await expect(h.owner.cancelled(ticket, "cancelled")).resolves.toEqual(
        unavailable,
      );
      expect(h.lifecycle(ref.taskId)).toBe("outcome_unknown");
      await expect(h.owner.open()).resolves.toEqual(unavailable);
      expect(h.routes.has(third.taskId)).toBe(false);
      expect(h.lifecycle(ref.taskId)).toBe("outcome_unknown");
      value(await h.owner.open());
      expect(open.mock.calls).toEqual([
        [[{ ...ref, result: "cancelled" }]],
        [],
      ]);
      expect(h.routes.has(third.taskId)).toBe(true);
      expect(h.lifecycle(ref.taskId)).toBe("cancelled");
    });

    it("keeps the result through a refused Open and spends it on a lost answer", async () => {
      const h = await engines();
      const ref = h.ref("task-1");
      value(await h.owner.observe(ref, { activity: "running" }));
      const { ticket } = value(await h.owner.cancel(ref));
      const next = h.successor();
      await h.owner.cancelled(ticket, "cancelled");
      const open = vi.spyOn(next, "open");
      h.disk.full = true;
      expect((await h.owner.open()).status).toBe("refused");
      h.disk.full = false;
      next.loseNext();
      expect((await h.owner.open()).status).toBe("unknown");
      expect(open.mock.calls[1]).toEqual([[{ ...ref, result: "cancelled" }]]);
      const last = vi.spyOn(h.successor(), "open");
      value(await h.owner.open());
      expect(last.mock.calls).toEqual([[]]);
      expect(h.lifecycle(ref.taskId)).toBe("cancelled");
    });

    it("settles the page without replaying activity that preceded its cancel", async () => {
      const h = await engines();
      const ref = h.ref("task-1");
      value(await h.owner.observe(ref, { activity: "running" }));
      const { ticket } = value(await h.owner.cancel(ref));
      const next = h.successor();
      await h.owner.observe(ref, { activity: "running" });
      await h.owner.cancelled(ticket, "cancelled");
      value(await h.owner.open());
      expect(h.lifecycle(ref.taskId)).toBe("cancelled");
      expect(next.sent).toEqual(["open"]);
    });

    it("keeps the pages and the selection, and saves again", async () => {
      const h = await engines();
      value(await h.owner.observe(h.ref("task-1"), { activity: "running" }));
      // The engine goes with a command under way.
      h.first.loseNext();
      await h.owner.edit(h.ref("task-1"), { pinned: true });
      await expect(h.owner.saved()).resolves.toBe(false);
      const pages = new Map(h.routes);
      const shown = h.owner.state!.revision;
      // Another writer of the file admitted a task the window has no page of.
      h.registry.admit({ ...h.registry.get("task-0")!, ...third });
      h.successor();
      value(await h.owner.open());
      for (const [taskId, page] of pages)
        expect(h.routes.get(taskId)).toBe(page);
      expect([...h.routes.keys()]).toContain("task-2");
      expect(h.selected).toEqual(["task-0"]);
      expect(h.moved).not.toHaveBeenCalled();
      expect(h.lifecycle("task-1")).toBe("outcome_unknown");
      expect(h.owner.state!.revision).toBeGreaterThan(shown);
      expect(h.owner.writable()).toBe(true);
      expect(h.owner.loaded()).toBe(true);
      await expect(h.owner.saved()).resolves.toBe(true);
      await h.owner.seal(Date.now() + 5_000);
    });

    it("shows the last tasks read-only until it has read them", async () => {
      const h = await engines();
      h.first.loseNext();
      await h.owner.edit(h.ref("task-1"), { pinned: true });
      const last = h.owner.state!.tasks;
      const next = h.successor();
      const readOnly = async () => {
        expect(h.owner.state?.tasks).toEqual(last);
        expect(h.owner.writable()).toBe(false);
        expect(h.owner.loaded()).toBe(false);
        for (const answer of [
          h.owner.admit(),
          h.owner.read(),
          h.owner.steps({
            command: "activate",
            task: "task-0",
            closed: false,
            demo: false,
            pending: false,
            writable: false,
          }),
        ])
          await expect(answer).resolves.toEqual(unavailable);
      };
      await readOnly();
      expect(next.sent).toEqual([]);
      vi.spyOn(next, "open").mockResolvedValueOnce({
        status: "refused",
        code: "TASK_STATE_UNAVAILABLE",
      });
      await expect(h.owner.open()).resolves.toMatchObject({
        status: "refused",
      });
      await readOnly();
      expect(next.sent).toEqual([]);
      await expect(h.owner.saved()).resolves.toBe(false);
    });

    it.each(["running", "outcome_unknown"] as const)(
      "sends it what was owed, an address and a page's %s",
      async (activity) => {
        const h = await engines();
        h.disk.full = true;
        await h.owner.observe(h.ref("task-1"), { conversation: ADDRESS });
        await h.owner.observe(h.ref("task-1"), { activity });
        await h.owner.observe(h.ref("task-1"), { window: "failed" });
        h.disk.full = false;
        const next = h.successor();
        value(await h.owner.open());
        await expect(h.owner.saved()).resolves.toBe(true);
        expect(next.sent).toEqual(["open", "observe", "observe", "read"]);
        expect(h.registry.held.urls.get("task-1")).toBe(ADDRESS);
        expect(h.lifecycle("task-1")).toBe(activity);
      },
    );

    it("completes a page that started and stopped meanwhile", async () => {
      const h = await engines();
      h.disk.full = true;
      await h.owner.observe(h.ref("task-1"), { activity: "running" });
      await h.owner.observe(h.ref("task-1"), { activity: "idle" });
      h.disk.full = false;
      h.successor();
      value(await h.owner.open());
      expect(h.lifecycle("task-1")).toBe("completed");
      await expect(h.owner.saved()).resolves.toBe(true);
    });

    it("keeps an unknown outcome over what its page was owed", async () => {
      const h = await engines();
      value(await h.owner.observe(h.ref("task-1"), { activity: "running" }));
      h.first.loseNext();
      await h.owner.edit(h.ref("task-0"), { pinned: true });
      // Nothing reaches the engine any more, so both are owed.
      await h.owner.observe(h.ref("task-1"), { activity: "running" });
      await h.owner.observe(h.ref("task-1"), { activity: "idle" });
      const next = h.successor();
      value(await h.owner.open());
      expect(h.lifecycle("task-1")).toBe("outcome_unknown");
      await expect(h.owner.saved()).resolves.toBe(true);
      expect(next.sent).toEqual(["open", "read"]);
    });

    it("forgets the doubt of a first open once a later engine read the file", async () => {
      const h = await engines({ unopened: true });
      h.first.loseNext();
      await expect(h.owner.open()).resolves.toMatchObject({
        status: "unknown",
      });
      await expect(h.owner.saved()).resolves.toBe(false);
      h.successor();
      value(await h.owner.open());
      await expect(h.owner.saved()).resolves.toBe(true);
      await h.owner.seal(Date.now() + 5_000);
    });

    it("keeps that doubt when the same engine answers", async () => {
      const h = await engines({ unopened: true });
      h.first.loseNext({ keepClient: true });
      await expect(h.owner.open()).resolves.toMatchObject({
        status: "unknown",
      });
      value(await h.owner.open());
      await expect(h.owner.saved()).resolves.toBe(false);
    });

    it("sends it no command that was asked of the last one", async () => {
      const h = await engines();
      let release!: () => void;
      h.disk.hold = new Promise<void>((resolve) => (release = resolve));
      const running = h.owner.edit(h.ref("task-0"), { label: "First" });
      const queued = h.owner.edit(h.ref("task-1"), { label: "Second" });
      await flush();
      h.first.loseNext();
      const next = h.successor();
      const opened = h.owner.open();
      h.disk.hold = null;
      release();
      await running;
      await expect(queued).resolves.toEqual(unavailable);
      value(await opened);
      expect(next.sent).toEqual(["open"]);
    });

    it("drops the page of a task the last one had closed", async () => {
      const h = await engines();
      h.first.loseNext();
      await h.owner.close(h.ref("task-0"));
      h.successor();
      value(await h.owner.open());
      expect(h.disposed).toEqual(["task-0"]);
      expect([...h.routes.keys()]).toEqual(["task-1"]);
    });

    it("moves the selection off a task the last one had closed", async () => {
      const h = await engines();
      h.first.loseNext();
      await h.owner.close(h.ref("task-0"));
      expect(h.selected).toEqual(["task-0"]);
      h.successor();
      value(await h.owner.open());
      expect(h.selected).toEqual(["task-0", "task-1"]);
      expect(h.moved).toHaveBeenCalledOnce();
    });

    it("selects nothing where no task is left", async () => {
      const h = await engines();
      value(await h.owner.close(h.ref("task-1")));
      h.first.loseNext();
      await h.owner.close(h.ref("task-0"));
      h.successor();
      value(await h.owner.open());
      expect(h.selected).toEqual(["task-0", ""]);
    });
  });

  describe("after a refusal", () => {
    let clock = 0;
    beforeEach(() => {
      clock = 0;
      vi.spyOn(performance, "now").mockImplementation(() => clock);
    });
    afterEach(() => void vi.restoreAllMocks());

    const refusal = {
      status: "refused",
      code: "TASK_STATE_UNAVAILABLE",
    } as const;

    async function refused() {
      const h = opening();
      const asked = vi.spyOn(h.go, "open").mockResolvedValueOnce(refusal);
      await expect(h.owner.open()).resolves.toEqual(refusal);
      return { ...h, asked };
    }

    type Owner = ReturnType<typeof opening>["owner"];

    it.each([
      ["display read", (owner: Owner) => owner.read()],
      [
        "judgement",
        (owner: Owner) =>
          owner.steps({
            command: "create",
            closed: false,
            demo: false,
            pending: false,
            writable: false,
          }),
      ],
      ["command", (owner: Owner) => owner.admit()],
    ])("is asked for again by the next %s, once", async (_, trigger) => {
      const h = await refused();
      clock = 4_999;
      await trigger(h.owner);
      await flush();
      expect(h.asked).toHaveBeenCalledTimes(1);
      clock = 5_000;
      await Promise.all([trigger(h.owner), trigger(h.owner)]);
      await flush();
      expect(h.asked).toHaveBeenCalledTimes(2);
      expect(h.owner.writable()).toBe(true);
      expect(h.built).toHaveLength(2);
      expect(h.published.length).toBeGreaterThan(0);
      // Only the open of the start selects: the owner may be on the home page.
      expect(h.selected).toEqual([]);
    });

    it("sends a command behind the open it asked for", async () => {
      const h = await refused();
      clock = 5_000;
      value(await h.owner.admit());
      expect(h.go.sent).toEqual(["open", "admit"]);
    });

    it("is asked for once a pause while it lasts, and not after Quit", async () => {
      const h = await refused();
      h.asked.mockResolvedValue(refusal);
      for (const at of [5_000, 5_001, 9_999, 10_000]) {
        clock = at;
        await h.owner.read();
        await flush();
      }
      expect(h.asked).toHaveBeenCalledTimes(3);
      await h.owner.seal(Date.now() + 5_000);
      clock = 60_000;
      await h.owner.read();
      await flush();
      expect(h.asked).toHaveBeenCalledTimes(3);
    });

    it("leaves an open of unknown outcome alone", async () => {
      const h = opening();
      const asked = vi.spyOn(h.go, "open");
      h.go.loseNext();
      await expect(h.owner.open()).resolves.toMatchObject({
        status: "unknown",
      });
      clock = 60_000;
      await h.owner.read();
      await h.owner.admit();
      await flush();
      expect(asked).toHaveBeenCalledTimes(1);
    });
  });
});

describe("the context of an earlier version", () => {
  it("is recovered and removed behind no command of the queue", async () => {
    const h = await build();
    const release = h.hold();
    const queued = h.owner.edit(h.ref, { pinned: true });
    await flush();
    await expect(h.owner.recover()).resolves.toMatchObject({ status: "done" });
    await expect(h.owner.deleteContext("gone")).resolves.toBe("deleted");
    expect(h.go.sent).toEqual(["edit", "recover", "delete-context"]);
    release();
    await queued;
  });

  const unknown = {
    status: "unknown",
    code: "TASK_STATE_UNCONFIRMED",
    seen: null,
  } as const;

  // Go may have stored what it could not confirm.
  it("leaves the tasks unsaved where Go could not confirm it", async () => {
    const h = await build();
    vi.spyOn(h.go, "recover").mockResolvedValue(unknown);
    await expect(h.owner.recover()).resolves.toMatchObject({
      status: "unknown",
    });
    await expect(h.owner.saved()).resolves.toBe(false);
    await expect(h.owner.seal(Date.now() + 1_000)).rejects.toThrow(
      "LIVE_TASK_SAVE_UNCONFIRMED",
    );
  });

  it.each([
    ["done", true],
    ["refused", true],
    ["unknown", false],
  ] as const)(
    "leaves the tasks unsaved until a late recovery ended %s",
    async (status, saved) => {
      const h = await build();
      let ends!: (value: typeof status) => void;
      const later = new Promise<typeof status>((resolve) => (ends = resolve));
      vi.spyOn(h.go, "recover").mockResolvedValue({ ...unknown, later });
      await h.owner.recover();
      await expect(h.owner.saved()).resolves.toBe(false);
      h.go.sent.length = 0;
      ends(status);
      await flush();
      // What it stored is read, and shown.
      expect(h.go.sent).toEqual(["read"]);
      await expect(h.owner.saved()).resolves.toBe(saved);
    },
  );

  // Until it ended, the tasks are not known to be saved.
  describe("under way at Quit", () => {
    async function late() {
      const h = await build();
      let ends!: (value: "done" | "unknown") => void;
      const later = new Promise<"done" | "unknown">((resolve) => {
        ends = resolve;
      });
      vi.spyOn(h.go, "recover").mockResolvedValue({ ...unknown, later });
      await h.owner.recover();
      return { ...h, ends };
    }

    it.each([
      ["done", undefined],
      ["unknown", "LIVE_TASK_SAVE_UNCONFIRMED"],
    ] as const)("is waited for, and ends %s", async (status, code) => {
      const h = await late();
      let quit: unknown = "waits";
      const sealed = h.owner.seal(Date.now() + 5_000).then(
        () => (quit = undefined),
        (error: Error) => (quit = error.message),
      );
      await flush();
      expect(quit).toBe("waits");
      expect(h.go.sent).toContain("drain");
      h.ends(status);
      await sealed;
      expect(quit).toBe(code);
    });

    it("is waited for before its first answer too", async () => {
      const h = await build();
      let answers!: (value: typeof unknown) => void;
      vi.spyOn(h.go, "recover").mockReturnValue(
        new Promise((resolve) => (answers = resolve)),
      );
      const recovering = h.owner.recover();
      const sealed = h.owner.seal(Date.now() + 5_000);
      await flush();
      answers(unknown);
      await recovering;
      await expect(sealed).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED");
    });

    it("is waited for no longer than Quit has", async () => {
      const h = await late();
      await expect(h.owner.seal(Date.now() + 50)).rejects.toThrow(
        "LIVE_TASK_SAVE_UNCONFIRMED",
      );
    });

    it("is not waited for where its engine is gone", async () => {
      let gone = false;
      const { owner, go } = remoteOwner({
        ports: { registry: () => (gone ? null : go) },
      });
      value(await owner.open());
      vi.spyOn(go, "recover").mockResolvedValue({
        ...unknown,
        later: new Promise(() => undefined),
      });
      await owner.recover();
      gone = true;
      await owner.seal(Date.now() + 5_000);
    });
  });

  // An engine that gave this run no tasks may still store what it recovers.
  it("cannot confirm a save where this run was given no tasks", async () => {
    const engine = fakeRegistry();
    let go: TaskRegistryClient = engine;
    const { owner } = remoteOwner({ ports: { registry: () => go } });
    vi.spyOn(engine, "open").mockResolvedValue({
      status: "refused",
      code: "TASK_STATE_UNAVAILABLE",
    });
    await owner.open();
    await expect(owner.saved()).resolves.toBe(true);
    let ends!: (value: "refused" | "unknown") => void;
    vi.spyOn(engine, "recover").mockImplementation(async () => ({
      ...unknown,
      later: new Promise((resolve) => (ends = resolve)),
    }));
    await owner.recover();
    await expect(owner.saved()).resolves.toBe(false);
    ends("refused");
    await flush();
    await expect(owner.saved()).resolves.toBe(true);
    await owner.recover();
    ends("unknown");
    await flush();
    await expect(owner.saved()).resolves.toBe(false);
    // The next engine reads what the last one left.
    go = fakeRegistry();
    value(await owner.open());
    await expect(owner.saved()).resolves.toBe(true);
  });

  it("answers for a request that could not be asked", async () => {
    const h = await build();
    vi.spyOn(h.go, "recover").mockRejectedValue(new Error("LOST"));
    vi.spyOn(h.go, "deleteContext").mockRejectedValue(new Error("LOST"));
    await expect(h.owner.recover()).resolves.not.toMatchObject({
      status: "done",
    });
    await expect(h.owner.deleteContext("gone")).resolves.toBe("failed");
  });

  it("asks nothing once sealed", async () => {
    const h = await build();
    await h.owner.seal(Date.now() + 1_000);
    h.go.sent.length = 0;
    await h.owner.recover();
    await expect(h.owner.deleteContext("gone")).resolves.toBe("failed");
    expect(h.go.sent).toEqual([]);
  });
});
