import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { createRouteBTaskLifecycle } from "../../apps/desktop/runtime/lifecycle";
import { createTaskCommands } from "../../apps/desktop/task/command";
import { TaskMutationGate } from "../../apps/desktop/task/gate";
import { createAgentRecords } from "../../apps/desktop/task/agent";
import { createTaskSurface } from "../../apps/desktop/task/surface";
import { activationObligations } from "../../apps/desktop/update/obligations";
import {
  remoteOwner,
  TestRegistry,
  Unconfirmed,
  writeLiveTasks,
} from "../support/tasks";
import type { ProductTask } from "../../src/modules/chat/contract/product-task";

// Every change of the live tasks against a save that fails, as the desktop sees
// it: a save that did not happen is refused (`TASK_STATE_UNAVAILABLE`), and one
// that cannot be shown to have happened is unknown and ends further changes.
// Each row states what is shown, what the file holds and what an update would
// be told. The owner, the Agent record, the surface, commands, turn and close
// lifecycles and the obligations reader are the production ones; the registry
// is the tests' fake of the Go one, and only the window and the route are
// scripted. How Go classifies a failing filesystem call is `apps/engine/modules/task/infra/repos/registry`'s tests'.

const points = ["not saved", "not confirmed"] as const;
type Point = (typeof points)[number];
const unconfirmed = (point: Point) => point === "not confirmed";
const code = (point: Point) =>
  unconfirmed(point) ? "TASK_STATE_UNCONFIRMED" : "TASK_STATE_UNAVAILABLE";
const roots: string[] = [];

afterEach(async () => {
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
  const stored = seed.map((value) => ({ ...value, conversationUrl: null }));
  await writeLiveTasks(root, { revision: 1, tasks: stored });
  const seeded = new TestRegistry(5);
  seeded.held = {
    revision: 1,
    tasks: [...seed],
    urls: new Map(),
    turns: new Map(),
  };

  const routes = new Map<string, never>();
  const surface = createTaskSurface<
    Readonly<{ ok: boolean; error?: string; selectedTaskId?: string | null }>
  >({
    currentWindow: () => null,
    demoMode: false,
    channels: { tasksState: "tasks" },
    desktopAdmission: { closed: () => false, quitInProgress: false },
    owner: {
      get state() {
        return owner.state;
      },
      ref: (taskId) => owner.ref(taskId),
      observe: (task, fact) => owner.observe(task, fact),
    },
    liveTaskRoutes: routes,
    taskSurfaceFailures: new Map(),
    parseResult: (candidate) => candidate as never,
    publishTaskSurfaceStatus: () => undefined,
    applyLayout: () => undefined,
    focusForLayoutAfterRendererCommit: () => undefined,
  });
  const { owner, registry, go } = remoteOwner({
    registry: seeded,
    closed: true,
    newId: () => "new-task",
    save: async (next) => {
      // One write fails; the ones after it would succeed.
      const failing = fault;
      fault = null;
      if (failing === "not saved") throw new Error("ENOSPC");
      if (failing === "not confirmed") throw new Unconfirmed();
      await writeLiveTasks(root, {
        revision: next.revision,
        tasks: next.tasks,
      });
    },
    ports: {
      liveTaskRoutes: routes,
      publishTasksState: () => surface.publishTasksState(),
    },
  });
  const route = {
    setTitle: () => undefined,
    holdSend: () => () => undefined,
    cancelActiveTask: async () => "cancelled" as const,
  };
  const commandRoutes = new Map(seed.map((value) => [value.taskId, route]));
  const close = createRouteBTaskLifecycle({
    owns: () => false,
    existingSurface: () => null,
    holdsTask: (taskId) => owner.ref(taskId) !== null,
    beginTurn: () => undefined,
    endTurn: () => undefined,
    writable: () => true,
    steps: (query) => owner.steps(query),
    holdMutations: () => null,
    admissionReady: () => true,
    openTask: async () => ({ ok: false, code: "TASK_ROUTE_BUSY" }),
    removeTask: (taskId) => {
      const task = owner.ref(taskId);
      return task
        ? owner.close(task)
        : Promise.resolve({ status: "refused", code: "TASK_NOT_FOUND" });
    },
    deleteContext: async () => "none",
    disposeRoute: () => undefined,
  });
  const commands = createTaskCommands({
    parseCommand: (value: unknown) => ({ success: true, data: value as never }),
    taskFailure: surface.taskFailure,
    taskSuccess: surface.taskSuccess,
    desktopAdmission: {
      closed: () => false,
      engineDown: () => false,
      hurry: () => () => undefined,
    },
    demoMode: false,
    taskMutations: new TaskMutationGate(),
    owner,
    writable: owner.writable,
    turnEpoch: () => 1,
    // Go runs no turn for these tasks: their pages do their own work.
    routeTurns: { turn: () => "none", cancel: async () => "unavailable" },
    liveTaskRoutes: commandRoutes,
    selectedTaskId: () => "",
    setSelectedTaskId: () => undefined,
    setSection: () => undefined,
    setShellOverlay: () => undefined,
    setSetupOpen: () => undefined,
    chatGptRoute: () => ({}),
    routeBTaskLifecycle: close,
    applyLayout: () => undefined,
    publishLayout: () => undefined,
    publishTasksState: surface.publishTasksState,
    recordAgentUnknown: createAgentRecords({
      owner,
      publishTasksState: () => surface.publishTasksState(),
    }).recordAgentUnknown,
    openLiveTaskSurface: async () => true,
    chatGptTaskAdmissionReady: () => true,
    createLiveChatGptRoute: () => route,
  } as unknown as Parameters<typeof createTaskCommands>[0]);

  return {
    registry,
    surface,
    owner,
    go,
    commands,
    // The next write of the live tasks fails at this point.
    fail(point: Point) {
      fault = point;
    },
    shown: () =>
      owner.state?.tasks.map((value) => [value.taskId, value.lifecycle]),
    async disk() {
      const record = JSON.parse(await fs.readFile(file, "utf8")) as {
        tasks: ProductTask[];
      };
      return record.tasks.map((value) => [value.taskId, value.lifecycle]);
    },
    async agents() {
      const record = JSON.parse(await fs.readFile(file, "utf8")) as {
        tasks: ProductTask[];
      };
      return record.tasks.map((value) => [value.taskId, value.agent?.phase]);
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
  await harness.owner.open();
  return harness;
}

describe.each(points)("a change whose save is %s", (point) => {
  // Nothing is changed ahead of the answer, so a failure leaves what is shown
  // and what is stored as they were.
  const untouched = async (h: Awaited<ReturnType<typeof build>>) => {
    expect(h.shown()).toEqual([["a", "idle"]]);
    expect(await h.disk()).toEqual([["a", "idle"]]);
    expect(await h.owes()).toEqual([]);
  };

  it("admit by the owner: the task is never shown, and unknown unless nothing was stored", async () => {
    const h = await started([task("a")]);
    h.fail(point);
    await expect(
      h.commands.run({ kind: "task.create-chatgpt" }),
    ).resolves.toMatchObject({
      ok: false,
      error: unconfirmed(point)
        ? "TASK_OUTCOME_UNKNOWN"
        : "TASK_STATE_UNAVAILABLE",
    });
    await untouched(h);
  });

  it("Cancel of an earlier version's running Agent: unknown, and it stays running unless recorded", async () => {
    const h = await started([
      {
        ...task("a"),
        agent: {
          phase: "running",
          workspaceId: "00000000-0000-4000-8000-000000000001",
          parentDelivery: "not_applicable",
          workspaceEnforcement: "not_applicable",
          resultAvailable: false,
        },
      },
    ]);
    h.fail(point);
    await expect(
      h.commands.run({ kind: "task.cancel", taskId: "a" }),
    ).resolves.toMatchObject({
      ok: false,
      error: "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN",
    });
    expect(h.owner.state?.tasks[0]?.agent?.phase).toBe("running");
    expect(await h.owes()).toEqual(["AGENT_RUNNING:1"]);
  });

  it("Cancel: the receipt states the click", async () => {
    const h = await started([task("a")]);
    await h.owner.observe(h.owner.ref("a")!, { activity: "running" });
    h.fail(point);
    await expect(
      h.commands.run({ kind: "task.cancel", taskId: "a" }),
    ).resolves.toMatchObject({ ok: true, selectedTaskId: "a" });
    expect(h.shown()).toEqual([["a", "outcome_unknown"]]);
    expect(await h.disk()).toEqual([["a", "running"]]);
    expect(await h.owes()).toEqual(["TASK_RUNNING:1"]);
    // Only an unconfirmed save ends the changes.
    await expect(
      h.commands.run({ kind: "task.close", taskId: "a" }),
    ).resolves.toMatchObject(
      unconfirmed(point)
        ? { ok: false, error: "TASK_STATE_UNAVAILABLE" }
        : { ok: true },
    );
  });

  it("close: the task stays, and is unknown unless nothing was stored", async () => {
    const h = await started([task("a")]);
    h.fail(point);
    await expect(
      h.commands.run({ kind: "task.close", taskId: "a" }),
    ).resolves.toMatchObject({
      ok: false,
      error: unconfirmed(point)
        ? "TASK_OUTCOME_UNKNOWN"
        : "TASK_STATE_UNAVAILABLE",
    });
    await untouched(h);
  });

  it("open: a run that cannot save what it reconciles has no tasks", async () => {
    const h = await build([task("a", "running")]);
    h.fail(point);
    await expect(h.owner.open()).resolves.toEqual(
      unconfirmed(point)
        ? { status: "unknown", code: code(point), seen: null }
        : { status: "refused", code: code(point) },
    );
    expect(h.owner.state).toBeNull();
    expect(h.owner.writable()).toBe(false);
    expect(await h.disk()).toEqual([["a", "running"]]);
    expect(await h.owes()).toEqual(["TASK_RUNNING:1"]);
    // What may have been stored is not proven saved: an update waits, and Quit
    // leaves no clean receipt.
    await expect(h.owner.saved()).resolves.toBe(!unconfirmed(point));
    const quit = h.owner.seal(
      Date.now() + 5_000,
      Promise.resolve({ tasks: new Set<string>(), unconfirmed: false }),
    );
    await (unconfirmed(point)
      ? expect(quit).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED")
      : expect(quit).resolves.toBeUndefined());
  });
});

// Go restores whatever the file holds, so a start can find several.
it("at start records every Agent that owes a result, one refused write stopping none", async () => {
  const given = (
    id: string,
    phase: "running" | "completed" | "cancelled",
  ): ProductTask => ({
    ...task(id),
    agent: {
      phase,
      workspaceId: "00000000-0000-4000-8000-000000000001",
      parentDelivery: phase === "completed" ? "pending" : "not_applicable",
      workspaceEnforcement: "not_applicable",
      resultAvailable: phase === "completed",
    },
  });
  const h = await started([
    given("a", "running"),
    given("b", "completed"),
    given("c", "running"),
    given("d", "cancelled"),
    given("e", "running"),
  ]);
  const records = createAgentRecords({
    owner: h.owner,
    publishTasksState: () => h.surface.publishTasksState(),
  });
  const close = (taskId: string) =>
    h.commands.run({ kind: "task.close", taskId });

  h.fail("not saved");
  await records.recoverAgentRecord();
  expect(await h.agents()).toEqual([
    ["a", "running"],
    ["b", "outcome_unknown"],
    ["c", "outcome_unknown"],
    ["d", "cancelled"],
    ["e", "outcome_unknown"],
  ]);
  expect(await h.owes()).toEqual(["AGENT_RUNNING:1"]);
  await expect(close("a")).resolves.toMatchObject({
    error: "AGENT_ALREADY_RUNNING",
  });

  await records.recoverAgentRecord();
  expect(await h.agents()).toEqual([
    ["a", "outcome_unknown"],
    ["b", "outcome_unknown"],
    ["c", "outcome_unknown"],
    ["d", "cancelled"],
    ["e", "outcome_unknown"],
  ]);
  // Neither an update nor Quit waits for what nobody can take any more.
  expect(records.agentResultOwed()).toBe(false);
  expect(await h.owes()).toEqual([]);
  for (const taskId of ["a", "b", "c", "d", "e"])
    await expect(close(taskId)).resolves.toMatchObject({ ok: true });
  expect(await h.agents()).toEqual([]);
});

it("a Cancel gives a finished Agent's task its way out when the start could not record it", async () => {
  const h = await started([
    {
      ...task("a"),
      agent: {
        phase: "completed",
        workspaceId: "00000000-0000-4000-8000-000000000001",
        parentDelivery: "pending",
        workspaceEnforcement: "verified",
        resultAvailable: true,
      },
    },
  ]);
  expect(await h.owes()).toEqual(["AGENT_RESULT_UNDELIVERED:1"]);
  await expect(
    h.commands.run({ kind: "task.close", taskId: "a" }),
  ).resolves.toMatchObject({ ok: false, error: "AGENT_ALREADY_RUNNING" });
  await expect(
    h.commands.run({ kind: "task.cancel", taskId: "a" }),
  ).resolves.toMatchObject({
    ok: false,
    error: "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN",
  });
  expect(await h.agents()).toEqual([["a", "outcome_unknown"]]);
  expect(await h.owes()).toEqual([]);
  await expect(
    h.commands.run({ kind: "task.close", taskId: "a" }),
  ).resolves.toMatchObject({ ok: true });
});
