import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createRouteBTaskLifecycle } from "../../apps/desktop/runtime/lifecycle";
import { createTaskCommands } from "../../apps/desktop/task/command";
import { TaskMutationGate } from "../../apps/desktop/task/gate";
import { createTaskPersist } from "../../apps/desktop/task/persist";
import { PrivateLiveTaskStore } from "../../apps/desktop/task/store";
import { createTaskSurface } from "../../apps/desktop/task/surface";
import { createTurnLifecycle } from "../../apps/desktop/task/turns";
import { activationObligations } from "../../src/apps/desktop/legacy-activation-obligations";
import { LiveTaskRegistry } from "../../src/apps/desktop/live-task-registry";
import type { ProductTask } from "../../src/modules/chat/contract/product-task";

// Every change of the live tasks against a failure of its one durable write,
// at three points: before the rename, at it and after it. Each row states
// what the process holds, what the disk holds and what an update would be told.
// The registry, persistence, store, surface, commands, turn and close
// lifecycles and the obligations reader are the production ones; only the
// window, the route and the failing filesystem call are scripted.
//
// KNOWN DEFECT, pinned and not to be kept: after the rename the new state is
// on disk, yet the command is answered as not saved and memory is rolled back,
// so a refused change reappears at the next start. The Go owner of this file
// changes it: it commits in memory only after the write, and classifies a
// failure after the rename by reading the file again.

const stamp = "2026-09-18T16:00:00.000Z";
const points = ["before the rename", "at the rename", "after the rename"];
type Point = (typeof points)[number];
const landed = (point: Point) => point === "after the rename";
const roots: string[] = [];

afterEach(async () => {
  vi.restoreAllMocks();
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

function task(
  id: string,
  lifecycle: ProductTask["lifecycle"] = "idle",
): ProductTask {
  return {
    taskId: id,
    sessionId: id,
    turnId: `turn-${id}`,
    label: `Task ${id}`,
    provider: "chatgpt",
    requestedModel: null,
    observedModel: null,
    requestedMode: null,
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle,
  };
}

async function build(seed: ProductTask[]) {
  const userData = await fs.mkdtemp(path.join(os.tmpdir(), "farol-faults-"));
  roots.push(userData);
  const root = path.join(userData, "farol-state", "live-tasks");
  const file = path.join(root, "live-tasks.json");
  let fault: Point | null = null;
  const beforeCommit = async () => {
    if (fault === "before the rename") throw new Error("ENOSPC");
  };
  const opened = () =>
    new PrivateLiveTaskStore(
      { root },
      { beforeCommit, now: () => Date.parse(stamp) },
    );
  await opened().save({
    revision: 1,
    tasks: seed.map((value) => ({
      ...value,
      provider: "chatgpt" as const,
      conversationUrl: null,
    })),
  });

  const registry = new LiveTaskRegistry(5);
  const state = {
    store: null as PrivateLiveTaskStore | null,
    chain: Promise.resolve(),
  };
  const routes = new Map<string, never>();
  const surface = createTaskSurface<
    Readonly<{ ok: boolean; error?: string; selectedTaskId?: string | null }>
  >({
    currentWindow: () => null,
    demoMode: false,
    channels: { tasksState: "tasks" },
    desktopAdmission: { closed: () => false },
    liveTaskRegistry: registry,
    liveTaskRoutes: routes,
    taskSurfaceFailures: new Map(),
    parseResult: (candidate) => candidate as never,
    persistLiveTaskState: () => persist.persist(),
    publishTaskSurfaceStatus: () => undefined,
    applyLayout: () => undefined,
    focusForLayoutAfterRendererCommit: () => undefined,
  });
  const persist = createTaskPersist({
    liveTaskStore: () => state.store,
    setLiveTaskStore: (value) => {
      state.store = value;
    },
    liveTaskPersistence: () => state.chain,
    setLiveTaskPersistence: (value) => {
      state.chain = value;
    },
    setLiveTaskRegistryRestored: () => undefined,
    setSelectedTaskId: () => undefined,
    chatGptHomeUrl: () => "https://chatgpt.com/",
    liveTaskRegistry: registry,
    liveTaskRoutes: routes,
    liveTaskConversationUrls: new Map(),
    statePaths: () => ({ liveTasks: root }),
    createLiveChatGptRoute: () => ({ dispose: () => undefined }),
    openStore: opened,
    publishTasksState: surface.publishTasksState,
    surfaceLiveTaskPersistenceFailure:
      surface.surfaceLiveTaskPersistenceFailure,
    env: {},
  });
  const route = {
    setTitle: () => undefined,
    cancelActiveTask: async () => "cancelled" as const,
  };
  const commandRoutes = new Map(seed.map((value) => [value.taskId, route]));
  const turns = createTurnLifecycle({
    surfaceFor: async () => ({ ok: false, code: "TASK_ROUTE_BUSY" }),
    apply: surface.setLiveTaskLifecycle,
    epoch: () => 0,
    endAdmission: () => undefined,
    inFlight: () => undefined,
  });
  const close = createRouteBTaskLifecycle({
    owns: () => false,
    existingSurface: () => null,
    beginTurn: () => undefined,
    liveTask: (taskId) => registry.get(taskId) !== null,
    markRunning: persist.markRunningDurable,
    mutationInFlight: () => false,
    admissionReady: () => true,
    admitTask: async () => ({ ok: false, code: "TASK_ROUTE_BUSY" }),
    removeAgentInput: async () => undefined,
    snapshotTasks: () => registry.snapshot(),
    removeTask: (taskId) => registry.remove(taskId) !== null,
    rollbackTasks: (before, mutated) => registry.rollback(before, mutated),
    persist: () => persist.persist(),
    deleteContext: async () => "none",
    disposeRoute: () => undefined,
  });
  const commands = createTaskCommands({
    parseCommand: (value: unknown) => ({ success: true, data: value as never }),
    taskFailure: surface.taskFailure,
    taskSuccess: surface.taskSuccess,
    desktopAdmission: { closed: () => false },
    demoMode: false,
    taskMutations: new TaskMutationGate(),
    liveTaskRegistry: registry,
    liveTaskRoutes: commandRoutes,
    liveTaskConversationUrls: new Map(),
    selectedTaskId: () => "",
    setSelectedTaskId: () => undefined,
    setSection: () => undefined,
    setShellOverlay: () => undefined,
    setSetupOpen: () => undefined,
    liveTaskStore: () => state.store,
    setLiveTaskStore: (value: PrivateLiveTaskStore | null) => {
      state.store = value;
    },
    persistedProductAgentExpiry: () => null,
    chatGptRoute: () => ({}),
    routeBTaskLifecycle: close,
    turnLifecycle: turns,
    randomUUID: () => "new-task",
    applyLayout: () => undefined,
    publishLayout: () => undefined,
    publishTasksState: surface.publishTasksState,
    openLiveTaskSurface: async () => true,
    persistLiveTaskState: () => persist.persist(),
    surfaceLiveTaskPersistenceFailure:
      surface.surfaceLiveTaskPersistenceFailure,
    chatGptTaskAdmissionReady: () => true,
    createLiveChatGptRoute: () => route,
  } as unknown as Parameters<typeof createTaskCommands>[0]);

  return {
    registry,
    state,
    surface,
    persist,
    commands,
    // The next write fails at this point. `rename` and the `chmod` that
    // follows it are the filesystem calls themselves.
    fail(point: Point) {
      fault = point;
      if (point === "at the rename") {
        vi.spyOn(fs, "rename").mockRejectedValueOnce(new Error("EIO"));
      }
      if (point === "after the rename") {
        const chmod = fs.chmod;
        vi.spyOn(fs, "chmod").mockImplementation(async (target, mode) => {
          if (target === file) throw new Error("EIO");
          return chmod(target, mode);
        });
      }
    },
    memory: () =>
      registry.snapshot().tasks.map((value) => [value.taskId, value.lifecycle]),
    async disk() {
      // A failed write leaves no temporary file behind.
      expect(await fs.readdir(root)).toEqual(["live-tasks.json"]);
      const record = JSON.parse(await fs.readFile(file, "utf8")) as {
        tasks: ProductTask[];
      };
      return record.tasks.map((value) => [value.taskId, value.lifecycle]);
    },
    async owes() {
      const report = await activationObligations(userData);
      expect(report.unreadable).toEqual([]);
      return report.obligations;
    },
  };
}

// A harness that has read its seed back, as the app does at start.
async function started(seed: ProductTask[]) {
  const harness = await build(seed);
  await harness.persist.initialize();
  return harness;
}

describe.each(points)("a durable write that fails %s", (point) => {
  it("admit by the owner: the task is refused and dropped from memory", async () => {
    const h = await started([task("a")]);
    h.fail(point);
    const result = await h.commands.run({ kind: "task.create-chatgpt" });

    expect(result).toMatchObject({
      ok: false,
      error: "TASK_STATE_UNAVAILABLE",
    });
    expect(h.memory()).toEqual([["a", "idle"]]);
    // Defect: the refused task is on disk and returns at the next start.
    expect(await h.disk()).toEqual(
      landed(point)
        ? [
            ["a", "idle"],
            ["new-task", "idle"],
          ]
        : [["a", "idle"]],
    );
    expect(await h.owes()).toEqual([]);
  });

  it("admit of a Codex thread: a refused running task can still block an update", async () => {
    const h = await started([]);
    h.fail(point);
    // What `admitRouteBTask` calls; it answers TASK_STATE_UNAVAILABLE.
    await expect(
      h.registry.admitDurable(task("thread", "running"), h.persist.persist),
    ).rejects.toThrow();

    expect(h.memory()).toEqual([]);
    expect(await h.disk()).toEqual(
      landed(point) ? [["thread", "running"]] : [],
    );
    expect(await h.owes()).toEqual(landed(point) ? ["TASK_RUNNING:1"] : []);
  });

  it("begin: the turn proceeds and the task shows an unknown outcome", async () => {
    const h = await started([task("a")]);
    h.fail(point);

    await expect(h.persist.markRunningDurable("a")).resolves.toBe(true);

    expect(h.memory()).toEqual([["a", "outcome_unknown"]]);
    // Before the rename a turn runs that no update can see: deliberate today.
    expect(await h.disk()).toEqual([["a", landed(point) ? "running" : "idle"]]);
    expect(await h.owes()).toEqual(landed(point) ? ["TASK_RUNNING:1"] : []);
  });

  it("settle: the ended turn shows an unknown outcome", async () => {
    const h = await started([task("a")]);
    await h.persist.markRunningDurable("a");
    h.fail(point);

    h.surface.setLiveTaskLifecycle("a", "completed");
    await h.state.chain;
    await new Promise((resolve) => setImmediate(resolve));

    expect(h.memory()).toEqual([["a", "outcome_unknown"]]);
    expect(await h.disk()).toEqual([
      ["a", landed(point) ? "completed" : "running"],
    ]);
    expect(await h.owes()).toEqual(landed(point) ? [] : ["TASK_RUNNING:1"]);
  });

  it("Cancel: the receipt states the click, the store closes", async () => {
    const h = await started([task("a")]);
    await h.persist.markRunningDurable("a");
    h.fail(point);

    const result = await h.commands.run({ kind: "task.cancel", taskId: "a" });

    expect(result).toMatchObject({ ok: true, selectedTaskId: "a" });
    expect(h.memory()).toEqual([["a", "outcome_unknown"]]);
    expect(h.state.store).toBeNull();
    expect(await h.disk()).toEqual([
      ["a", landed(point) ? "cancelled" : "running"],
    ]);
    expect(await h.owes()).toEqual(landed(point) ? [] : ["TASK_RUNNING:1"]);
    await expect(
      h.commands.run({ kind: "task.close", taskId: "a" }),
    ).resolves.toMatchObject({ error: "TASK_STATE_UNAVAILABLE" });
  });

  it("close: the task is refused and brought back in memory", async () => {
    // A restored running task, the one close an update cares about.
    const h = await started([task("a", "running")]);
    h.fail(point);

    const result = await h.commands.run({ kind: "task.close", taskId: "a" });

    expect(result).toMatchObject({
      ok: false,
      error: "TASK_STATE_UNAVAILABLE",
    });
    expect(h.memory()).toEqual([["a", "outcome_unknown"]]);
    // Defect: the task shown as kept is gone from disk, with its obligation.
    expect(await h.disk()).toEqual(
      landed(point) ? [] : [["a", "outcome_unknown"]],
    );
    expect(await h.owes()).toEqual(
      landed(point) ? [] : ["TASK_OUTCOME_UNKNOWN:1"],
    );
  });

  it("restore: the tasks are shown, the store closes", async () => {
    const h = await build([task("a", "running")]);
    h.fail(point);

    await h.persist.initialize();

    expect(h.memory()).toEqual([["a", "outcome_unknown"]]);
    expect(h.registry.snapshot().revision).toBe(2);
    expect(h.state.store).toBeNull();
    expect(await h.disk()).toEqual([
      ["a", landed(point) ? "outcome_unknown" : "running"],
    ]);
    expect(await h.owes()).toEqual([
      landed(point) ? "TASK_OUTCOME_UNKNOWN:1" : "TASK_RUNNING:1",
    ]);
  });
});
