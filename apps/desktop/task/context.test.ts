import {
  mkdtemp,
  readFile,
  realpath,
  rm,
  stat,
  writeFile,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { remoteOwner, TestRegistry } from "../../../tests/support/tasks";
import {
  createContextHost,
  type ContextHostPorts,
  type ExecutionFence,
} from "./context";

// The Route B and context host over scripted owners. Main's `let`s are fields
// the ports read afresh; the controller, the fence, the Route B starter and the
// routes are fakes that record what they were given; the local task owner, its
// registry and the mutation gate are the real ones, and the state directory is a real private
// temporary directory so the recovery record is written on a real file system.
// No provider, window, account, connector or Browser route runs.

function fake<T>(value: unknown): T {
  return value as T;
}

const roots: string[] = [];
afterEach(async () => {
  while (roots.length > 0) {
    const root = roots.pop();
    if (root) await rm(root, { recursive: true, force: true });
  }
});

async function privateTemp(): Promise<string> {
  const root = await realpath(
    await mkdtemp(path.join(os.tmpdir(), "context-host-")),
  );
  roots.push(root);
  return root;
}

const threadA = "0199c0de-0000-7000-8000-00000000d001";
const threadB = "0199c0de-0000-7000-8000-00000000d002";

function build(
  options: Readonly<{
    root: string;
    registry?: TestRegistry;
    persist?: () => Promise<void>;
    open?: (taskId: string) => Promise<boolean>;
    relay?: boolean;
    start?: () => Promise<unknown>;
    // What Go answers the restart reconciliation; none reconciles nothing.
    restore?: () => Promise<unknown>;
    unreachable?: boolean;
    registryRestored?: boolean;
    storeLoaded?: boolean;
    recoveryFile?: string;
  }>,
) {
  const events: string[] = [];
  const registry = options.registry ?? new TestRegistry(5);
  const liveTaskRoutes = new Map<string, ChatGptRoute>();
  const state = {
    registryRestored: options.registryRestored ?? true,
    storeLoaded: options.storeLoaded ?? true,
    relay: options.relay ?? false,
  };
  const surface = {
    id: "route",
    dispose: vi.fn(),
    admitRouteBTurn: vi.fn(() => {
      events.push("admit-turn");
    }),
  };
  const createLiveChatGptRoute = vi.fn((taskId: string, label: string) => {
    events.push(`route:${taskId}:${label}`);
    return fake<ChatGptRoute>(surface);
  });
  const fallbackRoutes: unknown[] = [];
  const createContextSummaryFallbackRoute = vi.fn(
    (task: Readonly<{ taskId: string }>, url?: string) => {
      fallbackRoutes.push({ task, url });
      return fake<ChatGptRoute>({ id: "fallback" });
    },
  );
  const persistLiveTaskState = vi.fn(async () => {
    events.push("persist");
    await options.persist?.();
  });
  const publishTasksState = vi.fn(() => {
    events.push("publish");
  });
  const openLiveTaskSurface = vi.fn(async (taskId: string) => {
    events.push(`open:${taskId}`);
    return options.open ? options.open(taskId) : true;
  });

  const { owner } = remoteOwner({
    registry,
    save: () => persistLiveTaskState(),
    ports: { publishTasksState: () => publishTasksState() },
  });

  const fence = {
    raise: vi.fn(async () => {}),
    lower: vi.fn(async () => {}),
    reconcile: vi.fn(async (_unresolved: unknown) => {}),
    release: vi.fn(async () => {}),
    acquireAdmission: vi.fn(async () => ({ admitted: false as const })),
  };
  const createExecutionFence = vi.fn((root: string) => {
    events.push(`fence:${root}`);
    return fake<ExecutionFence>(fence);
  });

  const continuity = { id: "continuity" };
  const restore = vi.fn(
    async (_tasks: readonly string[], _loaded: boolean, _model: string) =>
      options.restore ? options.restore() : restored(),
  );
  const controller = { continuity, restore };
  const controllerOptions: Record<string, unknown>[] = [];
  const createCodexContextController = vi.fn((given: unknown) => {
    controllerOptions.push(given as Record<string, unknown>);
    return fake<ReturnType<ContextHostPorts["createCodexContextController"]>>(
      Promise.resolve(options.unreachable ? null : controller),
    );
  });
  const runtime = {
    owns: vi.fn(() => false),
    close: vi.fn(async () => {}),
    endpoint: { baseUrl: "http://127.0.0.1:1", token: "t" },
    id: "route-b",
  };
  const runtimeStarts: Record<string, unknown>[] = [];
  const startRouteBRuntime = vi.fn(async (given: unknown) => {
    runtimeStarts.push(given as Record<string, unknown>);
    if (options.start) return fake<never>(await options.start());
    return fake<never>(runtime);
  });
  const relayHandle = { openTurn: vi.fn() };
  const connectContextSession = vi.fn(() => null);
  const routeBTaskSurfaces = { admit: vi.fn() };
  const turnOwner = { id: "turn-owner" };

  const writable = () => true;
  const ports: ContextHostPorts = {
    statePaths: () => ({
      state: path.join(options.root, "state"),
      summaryFenceRecovery:
        options.recoveryFile ??
        path.join(options.root, "state", "context", "fence-recovery.json"),
      secureMcpLaunch: path.join(options.root, "launch"),
    }),
    contextOwnerId: "owner-desktop",
    contextProviderProfileId: "profile-isolated-farol",
    contextModel: "chatgpt",
    owner,
    liveTaskRoutes,
    routeTurnOwner: () => fake<never>(turnOwner),
    tasksLoaded: () => state.storeLoaded && state.registryRestored,
    writable,
    routeBTaskSurfaces:
      fake<ContextHostPorts["routeBTaskSurfaces"]>(routeBTaskSurfaces),
    callerRelay: () => (state.relay ? fake<never>(relayHandle) : null),
    publishTasksState,
    openLiveTaskSurface,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
    connectContextSession,
    createExecutionFence,
    createCodexContextController,
    startRouteBRuntime:
      fake<ContextHostPorts["startRouteBRuntime"]>(startRouteBRuntime),
  };
  const host = createContextHost(ports);
  return {
    host,
    ports,
    events,
    registry,
    liveTaskRoutes,
    owner,
    state,
    surface,
    fence,
    createExecutionFence,
    restore,
    connectContextSession,
    controller,
    controllerOptions,
    createCodexContextController,
    runtime,
    runtimeStarts,
    writable,
    startRouteBRuntime,
    relayHandle,
    routeBTaskSurfaces,
    turnOwner,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
    fallbackRoutes,
    persistLiveTaskState,
    publishTasksState,
    openLiveTaskSurface,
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

// Go's claim admits the task; what is left here is the task's page.
describe("Route B task surface", () => {
  const claim = { epoch: 7, admission: `turn-${threadA}` };
  // The task as Go's claim of a first turn leaves it.
  function claimed(registry = new TestRegistry(5)) {
    registry.admit({
      ...task(threadA, "Codex task 3"),
      lifecycle: "running" as const,
    });
    return registry;
  }

  it("builds the route of the claimed turn, then opens its surface, and writes nothing", async () => {
    const h = build({ root: await privateTemp(), registry: claimed() });
    await expect(h.host.openRouteBTask(threadA, claim)).resolves.toEqual({
      ok: true,
      surface: h.surface,
    });
    expect(h.liveTaskRoutes.get(threadA)).toBe(h.surface);
    expect(h.owner.conversationUrl(threadA)).toBeNull();
    // The route is Route B, and its epoch advanced, before anything opens a
    // page.
    expect(h.events.filter((event) => event !== "publish")).toEqual([
      `route:${threadA}:Codex task 3`,
      "admit-turn",
      `open:${threadA}`,
    ]);
    expect(h.surface.admitRouteBTurn).toHaveBeenCalledExactlyOnceWith(7);
    expect(h.persistLiveTaskState).not.toHaveBeenCalled();
  });

  it.each([
    ["that cannot be read", () => new TestRegistry(5), claim],
    [
      "that another admission made",
      () => claimed(),
      { epoch: 7, admission: "turn-another" },
    ],
  ])("builds nothing for a task %s", async (_name, registry, given) => {
    const h = build({ root: await privateTemp(), registry: registry() });
    await expect(h.host.openRouteBTask(threadA, given)).resolves.toEqual({
      ok: false,
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(h.createLiveChatGptRoute).not.toHaveBeenCalled();
    expect(h.liveTaskRoutes.size).toBe(0);
    expect(h.openLiveTaskSurface).not.toHaveBeenCalled();
  });

  it("refuses with TASK_SURFACE_UNREACHABLE when the surface does not open, keeping the admitted task", async () => {
    const h = build({
      root: await privateTemp(),
      registry: claimed(),
      open: async () => false,
    });
    await expect(h.host.openRouteBTask(threadA, claim)).resolves.toEqual({
      ok: false,
      code: "TASK_SURFACE_UNREACHABLE",
    });
    expect(h.registry.get(threadA)).not.toBeNull();
    expect(h.liveTaskRoutes.get(threadA)).toBe(h.surface);
  });
});

describe("context controller start", () => {
  it("raises the fence on the launch root and builds the controller over Go's context owner", async () => {
    const root = await privateTemp();
    const h = build({ root });
    expect(h.host.controller.get()).toBeNull();
    expect(h.host.fence.get()).toBeNull();
    await h.host.initializeCodexContextController();
    expect(h.createExecutionFence).toHaveBeenCalledOnce();
    expect(h.createExecutionFence).toHaveBeenCalledWith(
      path.join(root, "launch"),
    );
    expect(h.host.fence.get()).toBe(h.fence);
    expect(h.host.controller.get()).toBe(h.controller);
    expect(h.controllerOptions).toHaveLength(1);
    expect(h.controllerOptions[0]).toMatchObject({
      ownerId: "owner-desktop",
      providerProfileId: "profile-isolated-farol",
      connect: h.connectContextSession,
      fence: h.fence,
    });
    expect(h.controllerOptions[0]?.summaryRoutes).toMatchObject({
      createFallback: h.createContextSummaryFallbackRoute,
      recoverFallback: h.createContextSummaryFallbackRoute,
    });
  });

  it("keeps no controller where Go's context owner cannot be reached", async () => {
    const h = build({ root: await privateTemp(), unreachable: true });
    await h.host.initializeCodexContextController();
    await h.host.initializeRouteBRuntime();
    await h.host.reconcileContextAfterRestart();
    expect(h.host.controller.get()).toBeNull();
    expect(h.startRouteBRuntime).not.toHaveBeenCalled();
    expect(h.host.recovery.get()).toBeNull();
  });

  it("reads retained routes and live tasks afresh", async () => {
    const h = build({ root: await privateTemp() });
    await h.host.initializeCodexContextController();
    const given = h.controllerOptions[0] as unknown as {
      liveTask(taskId: string): boolean;
      summaryRoutes: { retained(task: { taskId: string }): unknown };
    };
    expect(given.liveTask(threadA)).toBe(false);
    h.registry.admit(task(threadA, "Task"));
    expect(given.liveTask(threadA)).toBe(true);
    expect(given.summaryRoutes.retained({ taskId: threadA })).toBeNull();
    h.liveTaskRoutes.set(threadA, h.surface as unknown as ChatGptRoute);
    expect(given.summaryRoutes.retained({ taskId: threadA })).toBe(h.surface);
  });

  it("calls a stored address cleared only once the owner wrote it", async () => {
    const h = build({ root: await privateTemp() });
    await h.host.initializeCodexContextController();
    const given = h.controllerOptions[0] as unknown as {
      summaryRoutes: { forget(task: { taskId: string }): Promise<boolean> };
    };
    const forget = (taskId: string) => given.summaryRoutes.forget({ taskId });
    // A task that is gone keeps no address.
    await expect(forget(threadB)).resolves.toBe(true);
    h.registry.admit(task(threadA, "Task"));
    const observe = vi.spyOn(h.ports.owner, "observe");
    await expect(forget(threadA)).resolves.toBe(true);
    expect(observe).toHaveBeenCalledWith(expect.anything(), {
      conversation: null,
    });
    observe.mockResolvedValueOnce({
      status: "unknown",
      code: "task_registry_answer_lost",
      seen: null,
    });
    await expect(forget(threadA)).resolves.toBe(false);
  });

  it("publishes a changed context of a live task after saving it, and ignores an unknown task", async () => {
    const h = build({ root: await privateTemp() });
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
    expect(h.events).toEqual([`fence:${h.ports.statePaths().secureMcpLaunch}`]);
    await given.onContextView(threadA, context);
    expect(h.registry.get(threadA)?.context).toEqual(context);
    expect(h.events.slice(1)).toEqual(["persist", "publish", "publish"]);
  });
});

describe("Route B runtime start", () => {
  it("does nothing without a controller", async () => {
    const h = build({ root: await privateTemp() });
    await h.host.initializeRouteBRuntime();
    expect(h.startRouteBRuntime).not.toHaveBeenCalled();
    expect(h.host.routeB.get()).toBeNull();
  });

  it("starts once over the state root, the surfaces and the continuity", async () => {
    const root = await privateTemp();
    const h = build({ root });
    await h.host.initializeCodexContextController();
    await h.host.initializeRouteBRuntime();
    expect(h.host.routeB.get()).toBe(h.runtime);
    expect(h.runtimeStarts).toHaveLength(1);
    expect(h.runtimeStarts[0]).toEqual({
      stateRoot: path.join(root, "state"),
      surfaces: h.routeBTaskSurfaces,
      owner: h.turnOwner,
      ready: h.writable,
      compaction: h.controller.continuity,
    });
    // A second start finds the runtime and leaves it alone.
    await h.host.initializeRouteBRuntime();
    expect(h.startRouteBRuntime).toHaveBeenCalledOnce();
    expect(h.host.routeB.get()).toBe(h.runtime);
  });

  it("hands the runtime the relay read at the start when there is one", async () => {
    const h = build({ root: await privateTemp(), relay: true });
    await h.host.initializeCodexContextController();
    await h.host.initializeRouteBRuntime();
    expect(h.runtimeStarts[0]?.relay).toBe(h.relayHandle);
  });

  it("leaves Route B unavailable when the start fails, and does not retry", async () => {
    const h = build({
      root: await privateTemp(),
      start: async () => {
        throw new Error("PORT_IN_USE");
      },
    });
    await h.host.initializeCodexContextController();
    await expect(h.host.initializeRouteBRuntime()).resolves.toBeUndefined();
    expect(h.host.routeB.get()).toBeNull();
    expect(h.startRouteBRuntime).toHaveBeenCalledOnce();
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
  const record = (root: string) =>
    path.join(root, "state", "context", "fence-recovery.json");

  it("does nothing without a controller", async () => {
    const root = await privateTemp();
    const h = build({ root });
    await h.host.reconcileContextAfterRestart();
    expect(h.persistLiveTaskState).not.toHaveBeenCalled();
    expect(h.restore).not.toHaveBeenCalled();
    expect(h.host.recovery.get()).toBeNull();
    await expect(stat(record(root))).rejects.toMatchObject({ code: "ENOENT" });
  });

  it("tells Go the live tasks and whether the registry was read, and records its answer once", async () => {
    const root = await privateTemp();
    const h = build({
      root,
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
    const written = JSON.parse(await readFile(record(root), "utf8")) as Record<
      string,
      unknown
    >;
    expect(written).toMatchObject({
      schema: 1,
      status: "reconciled",
      unresolved: 1,
    });
    expect(typeof written.at).toBe("string");
    expect(((await stat(record(root))).mode & 0o777).toString(8)).toBe("600");
  });

  it.each([{ storeLoaded: false }, { registryRestored: false }])(
    "says the registry was not read with %o",
    async (unread) => {
      const h = build({ root: await privateTemp(), ...unread });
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
    const root = await privateTemp();
    const h = build({ root, restore: async () => restored(answer) });
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    expect(h.host.recovery.get()).toEqual(recovery);
    expect(JSON.parse(await readFile(record(root), "utf8"))).toMatchObject(
      recovery,
    );
  });

  it.each(["lost", "refused"])(
    "shows stored context as blocked and recovers nothing when the answer is %s",
    async (status) => {
      const root = await privateTemp();
      const h = build({ root, restore: async () => ({ status, code: "X" }) });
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
      await expect(stat(record(root))).rejects.toMatchObject({
        code: "ENOENT",
      });
    },
  );

  it("keeps the recovery result when it cannot be recorded", async () => {
    const root = await privateTemp();
    const blocker = path.join(root, "blocker");
    await writeFile(blocker, "file");
    const h = build({
      root,
      recoveryFile: path.join(blocker, "sub", "fence-recovery.json"),
    });
    await h.host.initializeCodexContextController();
    await expect(
      h.host.reconcileContextAfterRestart(),
    ).resolves.toBeUndefined();
    expect(h.host.recovery.get()).toEqual({
      status: "reconciled",
      unresolved: 0,
    });
  });

  it("replaces a restored task's context by what Go holds, and saves only a change", async () => {
    const h = build({
      root: await privateTemp(),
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
    const h = build({ root: await privateTemp() });
    h.registry.admit(task(threadA, "Task"));
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    expect(h.persistLiveTaskState).not.toHaveBeenCalled();
    expect(h.publishTasksState).not.toHaveBeenCalled();
  });

  it("keeps the stored context when saving a changed one fails", async () => {
    const h = build({
      root: await privateTemp(),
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

describe("cells", () => {
  it("reflect the state the owner holds and what main writes back", async () => {
    const h = build({ root: await privateTemp() });
    expect(h.host.controller.get()).toBeNull();
    expect(h.host.fence.get()).toBeNull();
    expect(h.host.recovery.get()).toBeNull();
    expect(h.host.routeB.get()).toBeNull();
    await h.host.initializeCodexContextController();
    await h.host.reconcileContextAfterRestart();
    await h.host.initializeRouteBRuntime();
    expect(h.host.controller.get()).toBe(h.controller);
    expect(h.host.fence.get()).toBe(h.fence);
    expect(h.host.recovery.get()).toEqual({
      status: "reconciled",
      unresolved: 0,
    });
    expect(h.host.routeB.get()).toBe(h.runtime);
    // Quit takes the runtime and clears it; a later start then runs again.
    const closing = h.host.routeB.get();
    h.host.routeB.set(null);
    expect(closing).toBe(h.runtime);
    expect(h.host.routeB.get()).toBeNull();
    await h.host.initializeRouteBRuntime();
    expect(h.startRouteBRuntime).toHaveBeenCalledTimes(2);
  });

  it("a second controller start builds a fresh fence and controller over the cells", async () => {
    const h = build({ root: await privateTemp() });
    await h.host.initializeCodexContextController();
    await h.host.initializeCodexContextController();
    expect(h.createExecutionFence).toHaveBeenCalledTimes(2);
    expect(h.createCodexContextController).toHaveBeenCalledTimes(2);
    expect(h.host.controller.get()).toBe(h.controller);
  });
});
