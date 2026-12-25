import { describe, expect, it, vi } from "vitest";
import { remoteOwner, TestRegistry } from "../../../tests/support/tasks";
import { createContextHost, type ContextHostPorts } from "./context";

// The context host over a scripted controller. Main's `let`s are fields the ports
// read afresh; the controller records what it was given; the local task owner
// and its registry are the real ones.

function fake<T>(value: unknown): T {
  return value as T;
}

const threadA = "0199c0de-0000-7000-8000-00000000d001";
const threadB = "0199c0de-0000-7000-8000-00000000d002";

function build(
  options: Readonly<{
    persist?: () => Promise<void>;
    // What Go answers the restart reconciliation; none reconciles nothing.
    restore?: () => Promise<unknown>;
    unreachable?: boolean;
    registryRestored?: boolean;
    storeLoaded?: boolean;
  }>,
) {
  const events: string[] = [];
  const registry = new TestRegistry(5);
  const state = {
    registryRestored: options.registryRestored ?? true,
    storeLoaded: options.storeLoaded ?? true,
  };
  const persistLiveTaskState = vi.fn(async () => {
    events.push("persist");
    await options.persist?.();
  });
  const publishTasksState = vi.fn(() => {
    events.push("publish");
  });
  const { owner } = remoteOwner({
    registry,
    save: () => persistLiveTaskState(),
    ports: { publishTasksState: () => publishTasksState() },
  });

  const restore = vi.fn(
    async (_tasks: readonly string[], _loaded: boolean, _model: string) =>
      options.restore ? options.restore() : restored(),
  );
  const controller = { restore };
  const controllerOptions: Record<string, unknown>[] = [];
  const createCodexContextController = vi.fn((given: unknown) => {
    controllerOptions.push(given as Record<string, unknown>);
    return fake<ReturnType<ContextHostPorts["createCodexContextController"]>>(
      Promise.resolve(options.unreachable ? null : controller),
    );
  });
  const connectContextSession = vi.fn(() => null);
  const ports: ContextHostPorts = {
    contextOwnerId: "owner-desktop",
    contextProviderProfileId: "profile-isolated-farol",
    contextModel: "chatgpt",
    owner,
    tasksLoaded: () => state.storeLoaded && state.registryRestored,
    publishTasksState,
    connectContextSession,
    observeLaunch: () => null,
    createCodexContextController,
  };
  const host = createContextHost(ports);
  return {
    host,
    events,
    registry,
    restore,
    connectContextSession,
    controller,
    controllerOptions,
    createCodexContextController,
    persistLiveTaskState,
    publishTasksState,
  };
}

// Go's answer to a reconciliation that found nothing to say, with `value`
// over it.
function restored(value: Record<string, unknown> = {}) {
  return {
    status: "done" as const,
    value: {
      status: "reconciled",
      unresolved: 0,
      held: false,
      views: [],
      swept: [],
      ...value,
    },
  };
}

function task(taskId: string, label: string) {
  return {
    taskId,
    sessionId: taskId,
    turnId: `turn-${taskId}`,
    label,
    provider: "chatgpt" as const,
    requestedModel: "Account default",
    observedModel: null,
    requestedMode: "Account default",
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "idle" as const,
  };
}

describe("context controller start", () => {
  it("builds the controller over Go's context owner", async () => {
    const h = build({});
    await expect(h.host.contextOfClosedTask()).resolves.toBeNull();
    await h.host.initializeCodexContextController();
    await expect(h.host.contextOfClosedTask()).resolves.toBe(h.controller);
    expect(h.controllerOptions).toHaveLength(1);
    expect(h.controllerOptions[0]).toMatchObject({
      ownerId: "owner-desktop",
      providerProfileId: "profile-isolated-farol",
      connect: h.connectContextSession,
    });
  });

  it("drops what a lost core said of the fence", async () => {
    const h = build({});
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    expect(h.host.recovery.get()).not.toBeNull();
    h.host.forgetController();
    expect(h.host.recovery.get()).toBeNull();
  });

  it("keeps no controller where Go's context owner cannot be reached", async () => {
    const h = build({ unreachable: true });
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    await expect(h.host.contextOfClosedTask()).resolves.toBeNull();
    expect(h.host.recovery.get()).toBeNull();
  });

  it("publishes a changed context of a live task after saving it, and ignores an unknown task", async () => {
    const h = build({});
    await h.host.initializeCodexContextController();
    const given = h.controllerOptions[0] as unknown as {
      onContextView(taskId: string, context: unknown): Promise<void>;
    };
    h.registry.admit(task(threadA, "Task"));
    const context = {
      epoch: 2,
      phase: "blocked",
      source: null,
      code: "CONTEXT_BLOCKED",
    };
    await given.onContextView(threadB, context);
    expect(h.events).toEqual([]);
    await given.onContextView(threadA, context);
    expect(h.registry.get(threadA)?.context).toEqual(context);
    expect(h.events).toEqual(["persist", "publish", "publish"]);
  });
});

describe("restart reconciliation", () => {
  const view = (taskId: string, more: Record<string, unknown> = {}) => ({
    task: taskId,
    epoch: "3",
    phase: "outcome_unknown",
    source: "retained_agent",
    code: "CONTEXT_OUTCOME_UNKNOWN",
    ...more,
  });
  it("does nothing without a controller", async () => {
    const h = build({});
    await h.host.reconcileContextAfterRestart();
    expect(h.persistLiveTaskState).not.toHaveBeenCalled();
    expect(h.restore).not.toHaveBeenCalled();
    expect(h.host.recovery.get()).toBeNull();
  });

  it("tells Go the live tasks and whether the registry was read, and keeps its answer", async () => {
    const h = build({
      restore: async () => restored({ unresolved: 1 }),
    });
    h.registry.admit(task(threadA, "Task"));
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    expect(h.restore).toHaveBeenCalledExactlyOnceWith(
      [threadA],
      true,
      "chatgpt",
    );
    expect(h.host.recovery.get()).toEqual({
      status: "reconciled",
      unresolved: 1,
    });
  });

  it.each([{ storeLoaded: false }, { registryRestored: false }])(
    "says the registry was not read with %o",
    async (unread) => {
      const h = build({ ...unread });
      await h.host.initializeCodexContextController();
      await h.host.reconcileContextAfterRestart();
      expect(h.restore.mock.calls[0]?.[1]).toBe(false);
    },
  );

  it.each([
    [
      { status: "kept", code: "CONTEXT_STORE_UNREADABLE" },
      { status: "kept", code: "CONTEXT_STORE_UNREADABLE" },
    ],
    [
      { status: "kept", code: "CONTEXT_TASK_UNREADABLE" },
      { status: "kept", code: "CONTEXT_TASK_UNREADABLE" },
    ],
    [
      { status: "kept", code: "EXECUTION_FENCE_UNRECONCILED", held: true },
      { status: "kept", code: "EXECUTION_FENCE_UNRECONCILED", held: true },
    ],
    [
      { status: "kept", held: false },
      { status: "kept", code: "EXECUTION_FENCE_UNRECONCILED", held: false },
    ],
  ])("keeps the recovery of %o", async (answer, recovery) => {
    const h = build({ restore: async () => restored(answer) });
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    expect(h.host.recovery.get()).toEqual(recovery);
  });

  it.each(["lost", "refused"])(
    "shows stored context as blocked and recovers nothing when the answer is %s",
    async (status) => {
      const h = build({ restore: async () => ({ status, code: "X" }) });
      h.registry.admit(task(threadA, "A"));
      h.registry.admit(task(threadB, "Quiet"));
      h.registry.setContext(threadA, {
        epoch: 2,
        phase: "active",
        source: null,
        code: null,
      });
      await h.host.initializeCodexContextController();
      await h.host.reconcileContextAfterRestart();
      expect(h.registry.get(threadA)?.context).toEqual({
        epoch: 2,
        phase: "blocked",
        source: null,
        code: "CONTEXT_STATE_UNREADABLE",
      });
      expect(h.registry.get(threadB)?.context ?? null).toBeNull();
      // The connector stays closed: nothing was proved.
      expect(h.host.recovery.get()).toBeNull();
    },
  );

  it("replaces a restored task's context by what Go holds, and saves only a change", async () => {
    const h = build({
      restore: async () => restored({ views: [view(threadA)] }),
    });
    h.registry.admit(task(threadA, "Unknown"));
    h.registry.admit(task(threadB, "Quiet"));
    h.registry.setContext(threadB, {
      epoch: 1,
      phase: "active",
      source: null,
      code: null,
    });
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    expect(h.registry.get(threadA)?.context).toEqual({
      epoch: 3,
      phase: "outcome_unknown",
      source: "retained_agent",
      code: "CONTEXT_OUTCOME_UNKNOWN",
    });
    // A task with no stored session shows none.
    expect(h.registry.get(threadB)?.context).toBeNull();
    // One save and publication for each task that changed, and one more.
    expect(h.persistLiveTaskState).toHaveBeenCalledTimes(2);
    expect(h.publishTasksState).toHaveBeenCalledTimes(3);
  });

  it("neither saves nor publishes when no context changed", async () => {
    const h = build({});
    h.registry.admit(task(threadA, "Task"));
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    expect(h.persistLiveTaskState).not.toHaveBeenCalled();
    expect(h.publishTasksState).not.toHaveBeenCalled();
  });

  it("keeps the stored context when saving a changed one fails", async () => {
    const h = build({
      persist: async () => {
        throw new Error("disk");
      },
      restore: async () => restored({ views: [view(threadA)] }),
    });
    h.registry.admit(task(threadA, "Task"));
    await h.host.initializeCodexContextController();
    await expect(
      h.host.reconcileContextAfterRestart(),
    ).resolves.toBeUndefined();
    expect(h.persistLiveTaskState).toHaveBeenCalledOnce();
    expect(h.publishTasksState).not.toHaveBeenCalled();
    expect(h.registry.get(threadA)?.context).toBeUndefined();
  });
});

describe("another start", () => {
  it("builds a fresh controller", async () => {
    const h = build({});
    await h.host.initializeCodexContextController();
    await h.host.initializeCodexContextController();
    expect(h.createCodexContextController).toHaveBeenCalledTimes(2);
    await expect(h.host.contextOfClosedTask()).resolves.toBe(h.controller);
  });
});
