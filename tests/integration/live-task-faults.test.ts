import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createRouteBTaskLifecycle } from "../../apps/desktop/runtime/lifecycle";
import { createTaskCommands } from "../../apps/desktop/task/command";
import { TaskMutationGate } from "../../apps/desktop/task/gate";
import { PrivateProductAgentStore } from "../../apps/desktop/task/inputs";
import { productAgentAssignmentBinding } from "../../apps/desktop/task/summary";
import { createTaskSurface } from "../../apps/desktop/task/surface";
import { activationObligations } from "../../apps/desktop/update/obligations";
import {
  remoteOwner,
  TestRegistry,
  Unconfirmed,
  writeLiveTasks,
} from "../support/tasks";
import type { ProductTask } from "../../src/modules/chat/contract/product-task";
import { ProductSettingsSchema } from "../../src/pkg/product-settings/contract";

// Every change of the live tasks against a save that fails, as the desktop sees
// it: a save that did not happen is refused (`TASK_STATE_UNAVAILABLE`), and one
// that cannot be shown to have happened is unknown and ends further changes.
// Each row states what is shown, what the file holds and what an update would
// be told. The owner, the Agent input store, the surface, commands, turn and
// close lifecycles and the obligations reader are the production ones; the
// registry is the tests' fake of the Go one, and only the window, the route,
// the settings and the Agent run are scripted. How Go classifies a failing
// filesystem call is `modules/task/infra/repos/registry`'s tests'.

const stamp = "2026-09-18T16:00:00.000Z";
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

const workspaceId = "00000000-0000-4000-8000-000000000001";
const buildId = "5".repeat(64);

// The owner's settings under which `task.start-agent` admits a native Agent:
// host, live check and Agent check all of this build, over one verified
// workspace.
function agentSettings() {
  const executableSha256 = "1".repeat(64);
  const schemaSha256 = "3".repeat(64);
  const host = { executableSha256, schemaSha256, verifiedAt: stamp };
  const step = {
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown",
    verified: null,
    needsAction: null,
    unavailable: null,
    outcomeUnknown: false,
  };
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000010",
      generation: 7,
      name: "This Mac",
      workspaces: [
        {
          workspaceId,
          root: "/workspace/approved",
          label: "Primary",
          access: "read",
          excludedPaths: [],
        },
      ],
    },
    nativeHosts: {
      generation: 1,
      codex: {
        ...host,
        executablePath: "/usr/local/bin/codex",
        version: "1.0.0",
        protocol: "codex-app-server/v2",
        liveVerification: {
          ...host,
          model: "gpt-6-astra",
          buildId,
          dynamicTool: "farol_ping",
        },
        agentVerification: {
          ...host,
          model: "gpt-6-astra",
          buildId,
          workspaceId,
          computerGeneration: 7,
          transport: "codex-native-agent/spawn-prompt-sha256-v1",
          authorityRole: "agent",
          hostRole: null,
          delegationDigest: "7".repeat(64),
          parentThreadSha256: "8".repeat(64),
          childThreadSha256: "9".repeat(64),
          boundedRunning: true,
          modelTurnsSubmitted: 1,
          fallbackAllowed: false,
          descendantCount: 0,
          resultRefProtocol: "codex-app-server",
          resultRetention: "durable",
          parentDelivery: "acknowledged",
          workspaceEnforcement: "verified",
        },
      },
    },
    setup: {
      journey: { currentStep: "verify", dismissed: false },
      chatgpt: step,
      computer: {
        ...step,
        reachable: "reachable",
        verified: {
          profile: "farol",
          configRevision: 7,
          workspaceId,
          runtimeGeneration: "next-1",
          buildId,
          protocol: "next-1",
          verifiedAt: stamp,
        },
      },
      connect: step,
      hosts: step,
      verify: step,
    },
  });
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

  const inputs = new PrivateProductAgentStore({
    root: path.join(userData, "farol-state", "agent-inputs"),
  });
  const executeProductAgent = vi.fn();
  const routes = new Map<string, never>();
  const surface = createTaskSurface<
    Readonly<{ ok: boolean; error?: string; selectedTaskId?: string | null }>
  >({
    currentWindow: () => null,
    demoMode: false,
    channels: { tasksState: "tasks" },
    desktopAdmission: { closed: () => false },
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
      agentStartRolledBack: async (taskId) => {
        await inputs.remove(taskId).catch(() => undefined);
      },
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
    beginTurn: () => undefined,
    writable: () => true,
    liveTask: (taskId) => registry.get(taskId) !== null,
    markRunning: async (taskId) => {
      const task = owner.ref(taskId);
      return task !== null && (await owner.begin(task, 0)).status !== "refused";
    },
    mutationInFlight: () => false,
    admissionReady: () => true,
    admitTask: async () => ({ ok: false, code: "TASK_ROUTE_BUSY" }),
    removeAgentInput: async () => undefined,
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
    desktopAdmission: { closed: () => false },
    demoMode: false,
    taskMutations: new TaskMutationGate(),
    owner,
    writable: owner.writable,
    turnEpoch: () => 1,
    liveTaskRoutes: commandRoutes,
    selectedTaskId: () => "",
    setSelectedTaskId: () => undefined,
    setSection: () => undefined,
    setShellOverlay: () => undefined,
    setSetupOpen: () => undefined,
    persistedProductAgentExpiry: () => null,
    productAgentEnabled: true,
    activeProductAgentSession: () => null,
    pendingProductAgentTaskId: () => null,
    configuration: () => ({
      snapshot: () => ({ status: "ready", settings: agentSettings() }),
    }),
    productAgentStore: () => inputs,
    productAgentAssignmentBinding,
    executeProductAgent,
    buildId,
    now: () => Date.parse(stamp),
    chatGptRoute: () => ({}),
    routeBTaskLifecycle: close,
    randomUUID: () => "new-task",
    applyLayout: () => undefined,
    publishLayout: () => undefined,
    publishTasksState: surface.publishTasksState,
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
    inputs,
    executeProductAgent,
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

  it("admit of a Codex thread: nothing of it can block an update", async () => {
    const h = await started([]);
    h.fail(point);
    // What `admitRouteBTask` calls.
    await expect(
      h.owner.admit({ origin: "thread", threadId: "thread", epoch: 1 }),
    ).resolves.toMatchObject({ code: code(point) });
    expect(h.shown()).toEqual([]);
    expect(await h.disk()).toEqual([]);
    expect(await h.owes()).toEqual([]);
  });

  it("native Agent start: not started; its input goes only when nothing was stored", async () => {
    const h = await started([task("a")]);
    h.fail(point);
    await expect(
      h.commands.run({
        kind: "task.start-agent",
        taskId: "a",
        workspaceId,
        objective: "Find the marker.",
        scope: { mode: "workspace", excludedPaths: [] },
      }),
    ).resolves.toMatchObject({
      ok: false,
      error: unconfirmed(point)
        ? "TASK_OUTCOME_UNKNOWN"
        : "TASK_STATE_UNAVAILABLE",
    });
    expect(h.executeProductAgent).not.toHaveBeenCalled();
    await untouched(h);
    expect((await h.inputs.load("a")) === null).toBe(!unconfirmed(point));
  });

  // A begin that stored nothing stops the turn and leaves nothing to say.
  it("begin: the turn is not launched", async () => {
    const h = await started([task("a")]);
    const ref = h.owner.ref("a")!;
    h.fail(point);
    await expect(h.owner.begin(ref, 1)).resolves.toMatchObject({
      code: code(point),
    });
    expect((await h.owner.launch(ref, 1)).status).not.toBe("done");
    expect(h.shown()).toEqual([
      ["a", unconfirmed(point) ? "outcome_unknown" : "idle"],
    ]);
    expect(await h.disk()).toEqual([["a", "idle"]]);
  });

  it("settle: the ended turn shows an unknown outcome", async () => {
    const h = await started([task("a")]);
    await h.owner.begin(h.owner.ref("a")!, 1);
    h.fail(point);
    await expect(
      h.owner.settle(h.owner.ref("a")!, 1, "completed"),
    ).resolves.toMatchObject({ code: code(point) });
    expect(h.shown()).toEqual([["a", "outcome_unknown"]]);
    expect(await h.disk()).toEqual([["a", "running"]]);
    expect(await h.owes()).toEqual(["TASK_RUNNING:1"]);
  });

  it("Cancel: the receipt states the click", async () => {
    const h = await started([task("a")]);
    await h.owner.begin(h.owner.ref("a")!, 1);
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
    const quit = h.owner.seal(Date.now() + 5_000, Promise.resolve());
    await (unconfirmed(point)
      ? expect(quit).rejects.toThrow("LIVE_TASK_SAVE_UNCONFIRMED")
      : expect(quit).resolves.toBeUndefined());
  });
});
