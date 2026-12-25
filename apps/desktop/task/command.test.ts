import { randomUUID } from "node:crypto";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createAgentRecords } from "./agent";
import { TaskMutationGate } from "./gate";
import type {
  ShellOverlay,
  SurfaceSection,
} from "../../../src/apps/desktop/surface-layout";
import {
  ProductTaskCommandResultSchema,
  ProductTaskCommandSchema,
  type ProductTask,
} from "../../../src/modules/chat/contract/product-task";
import type { RouteCancellation } from "../provider/remote";
import { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { scriptedLink } from "../../../tests/support/link";
import { remoteOwner, TestRegistry } from "../../../tests/support/tasks";
import {
  createTaskCommands,
  type TaskCommandError,
  type TaskCommandsPorts,
} from "./command";
import { taskSteps } from "./owner";
import { createRouteTurns } from "./turns";
import { BridgeError } from "../bridge/client";
import { TaskRegistryBridge } from "../bridge/registry";
import type { Context, Outcome } from "../bridge/wire";
import type { TaskCloseRefusal } from "../runtime/lifecycle";

// Only the cases over the real route need it; no window is opened.
vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: vi.fn() },
}));

// The `task.*` command switch over the local task owner and a real registry and
// the real command schema. Main's owners are scripted: each `let` is a field the
// ports read afresh and write through the setters, and every effect appends to
// one ordered log. No window, route, provider or installed profile runs.
type Result =
  | Readonly<{ ok: true; selectedTaskId: string | null }>
  | Readonly<{ ok: false; error: TaskCommandError }>;
type Ports = TaskCommandsPorts<Result>;
type Route = Ports["liveTaskRoutes"] extends Map<string, infer R> ? R : never;

afterEach(() => vi.restoreAllMocks());

const WORKSPACE_ID = "00000000-0000-4000-8000-000000000001";

function task(
  index: number,
  overrides: Partial<ProductTask> = {},
): ProductTask {
  return {
    taskId: randomUUID(),
    sessionId: randomUUID(),
    turnId: randomUUID(),
    label: `ChatGPT task ${index}`,
    provider: "chatgpt",
    requestedModel: "Account default",
    observedModel: null,
    requestedMode: "Account default",
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "idle",
    ...overrides,
  };
}

function agentOf(
  phase: "running" | "completed" | "outcome_unknown" | "cancelled",
  parentDelivery:
    "not_applicable" | "pending" | "acknowledged" = "not_applicable",
): NonNullable<ProductTask["agent"]> {
  return {
    assignmentBindingSha256: "a".repeat(64),
    phase,
    workspaceId: WORKSPACE_ID,
    parentDelivery,
    workspaceEnforcement: "verified",
    resultAvailable: parentDelivery === "pending",
  };
}

function deferred<T = void>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((yes) => (resolve = yes));
  return { promise, resolve };
}

// The hold of a scripted route, which has no Send to hold back.
const holdSend = () => () => undefined;

// Every answer already given has been taken.
const answered = () => new Promise((resolve) => setImmediate(resolve));

async function build(
  options: Readonly<{
    tasks?: ProductTask[];
    withStore?: boolean;
    overrides?: Partial<Ports>;
  }> = {},
) {
  const events: string[] = [];
  const registry = new TestRegistry(5, {
    withPromotionLease: async (work) =>
      state.leaseBusy
        ? { ok: false }
        : { ok: true, value: await work(async () => undefined) },
  });
  for (const seeded of options.tasks ?? [])
    expect(registry.admit(seeded).status).toBe("admitted");
  const routes = new Map<string, Route>();
  const gate = new TaskMutationGate();
  const state = {
    selected: options.tasks?.[0]?.taskId ?? "",
    section: "settings" as SurfaceSection,
    overlay: "task-menu" as ShellOverlay,
    setupOpen: true,
    admissionClosed: false,
    engineDown: false,
    admissionReady: true,
    route: {} as unknown,
    persistFails: false,
    // A promotion holds the lease new work takes.
    leaseBusy: false,
    surfaceOpens: true,
  };
  const log = (event: string) => events.push(event);
  const fakeRoute = (id: string): Route => ({
    setTitle: (title) => log(`title:${id}:${title}`),
    holdSend,
    cancelActiveTask: vi.fn(async () => "cancelled" as const),
  });
  // The route's page-turn epoch, which its admission of a turn advances.
  const epochs = new Map<string, number>();
  const turnEpoch = (taskId: string) => epochs.get(taskId) ?? 0;
  // What Go runs for each thread, and its Cancel of one.
  const threads = new Map<string, "admitting" | "left" | number>();
  const goCancel = vi.fn(
    async (_taskId: string, _epoch: number): Promise<RouteCancellation> =>
      "cancelled",
  );
  // The real owner: it logs what a command saves and publishes.
  const { owner, go } = remoteOwner({
    registry,
    // The save of the live tasks: it logs and fails where the case says so.
    save: async () => {
      events.push("persist");
      if (state.persistFails) throw new Error("PERSIST_FAILED");
    },
    ports: {
      publishTasksState: () => log("publishTasks"),
    },
  });
  const unhurried = vi.fn();
  const hurry = vi.fn(() => unhurried);
  const ports: Ports = {
    parseCommand: (value) => ProductTaskCommandSchema.safeParse(value),
    taskFailure: (error) => ({ ok: false, error }),
    taskSuccess: (taskId) => ({ ok: true, selectedTaskId: taskId }),
    desktopAdmission: {
      closed: () => {
        log("admission");
        return state.admissionClosed;
      },
      engineDown: () => state.engineDown,
      hurry,
    },
    demoMode: false,
    taskMutations: gate,
    owner,
    writable: options.withStore === false ? () => false : owner.writable,
    turnEpoch,
    routeTurns: {
      turn: (taskId) => threads.get(taskId) ?? "none",
      cancel: goCancel,
    },
    liveTaskRoutes: routes,
    selectedTaskId: () => state.selected,
    setSelectedTaskId: (value) => {
      log(`selected:${value}`);
      state.selected = value;
    },
    setSection: (value) => {
      log(`section:${value}`);
      state.section = value;
    },
    setShellOverlay: (value) => {
      log(`overlay:${value}`);
      state.overlay = value;
    },
    setSetupOpen: (value) => {
      log(`setup:${value}`);
      state.setupOpen = value;
    },
    chatGptRoute: () => state.route,
    routeBTaskLifecycle: {
      // As the lifecycle does: Go judges the close, then the task goes.
      close: async (taskId, desktop) => {
        const judged = await taskSteps(owner, {
          ...desktop,
          command: "close",
          task: taskId,
          busy: false,
        });
        if (!judged.ok)
          return { ok: false, code: judged.code as TaskCloseRefusal };
        log(`close:${taskId}`);
        registry.remove(taskId);
        return { ok: true, contextDeletion: "deleted" };
      },
    },
    applyLayout: () => log("applyLayout"),
    publishLayout: () => log("publishLayout"),
    publishTasksState: () => log("publishTasks"),
    openLiveTaskSurface: async (taskId) => {
      log(`open:${taskId}`);
      return state.surfaceOpens;
    },
    chatGptTaskAdmissionReady: () => state.admissionReady,
    createLiveChatGptRoute: (taskId, label) => {
      log(`route:${label}`);
      return fakeRoute(taskId);
    },
    recordAgentUnknown: async (target) => {
      log(`agent-unknown:${target.taskId}`);
    },
    ...options.overrides,
  };
  const commands = createTaskCommands<Result>(ports);
  const failure = (error: TaskCommandError) => ({ ok: false, error });
  return {
    commands,
    hurry,
    unhurried,
    events,
    registry,
    routes,
    owner,
    go,
    gate,
    state,
    epochs,
    threads,
    goCancel,
    failure,
    run: (value: unknown) => commands.run(value),
  };
}

// The real route over a scripted page, so that what a Cancel holds back is the
// real Send loop. `sends` counts the Send scripts that reached the page, and the
// answer to one cannot be read, which ends the turn right there.
function sendingRoute() {
  const route = new ChatGptRoute({
    homeUrl: "https://chatgpt.com/",
    initialUrl: "https://chatgpt.com/",
    e2eOrigin: null,
    parent: () => null,
  });
  vi.spyOn(route, "open").mockResolvedValue({ status: "opened" });
  const page = { sends: 0 };
  let prepared = false;
  Reflect.set(route, "load", "loaded");
  Reflect.set(route, "routeWindow", {
    isDestroyed: () => false,
    webContents: {
      isDestroyed: () => false,
      getURL: () => "https://chatgpt.com/",
      executeJavaScript: async (script: string) => {
        if (script.includes("return { composerVisible: composer,"))
          return { composerVisible: true, signInVisible: false };
        if (script.includes("const running = [")) return { running: false };
        if (
          script.includes("farol.cancel.turn") &&
          !script.includes("navigated")
        )
          return true;
        if (!prepared) {
          prepared = true;
          return {
            ready: true,
            baselineAssistantCount: 0,
            baselineUserCount: 0,
            baselineMessageIds: [],
          };
        }
        page.sends += 1;
        return "unreadable";
      },
    },
  });
  return { route, page };
}

describe("the refusal guards at the top", () => {
  it("refuses an invalid command before it reads anything else", async () => {
    const h = await build();
    expect(await h.run({ kind: "task.nothing" })).toEqual(
      h.failure("TASK_COMMAND_INVALID"),
    );
    expect(await h.run(null)).toEqual(h.failure("TASK_COMMAND_INVALID"));
    expect(h.events).toEqual([]);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("checks admission, then demo mode, then a mutation in flight, in that order", async () => {
    const claimed = new TaskMutationGate();
    claimed.tryEnter();
    const command = { kind: "task.create-chatgpt" };
    const all = await build({
      overrides: { demoMode: true, taskMutations: claimed },
    });
    all.state.admissionClosed = true;
    expect(await all.run(command)).toEqual(
      all.failure("TASK_OPERATION_IN_PROGRESS"),
    );
    all.state.admissionClosed = false;
    expect(await all.run(command)).toEqual(all.failure("TASKS_UNAVAILABLE"));
    const busy = await build({ overrides: { taskMutations: claimed } });
    expect(await busy.run(command)).toEqual(
      busy.failure("TASK_OPERATION_IN_PROGRESS"),
    );
    expect(busy.events).toEqual(["admission"]);
  });

  it("holds nothing after a refusal", async () => {
    const h = await build({ overrides: { demoMode: true } });
    await h.run({ kind: "task.create-chatgpt" });
    expect(h.gate.inFlight()).toBe(false);
  });

  it("refuses a command that needs the store when the store is gone, holding nothing", async () => {
    const h = await build({ withStore: false, tasks: [task(1)] });
    for (const command of [
      { kind: "task.create-chatgpt" },
      { kind: "task.pin", taskId: "x", pinned: true },
      { kind: "task.cancel", taskId: "x" },
    ])
      expect(await h.run(command)).toEqual(h.failure("TASK_STATE_UNAVAILABLE"));
    expect(h.gate.inFlight()).toBe(false);
  });

  it("refuses the second of two commands that race, and the first goes on", async () => {
    const h = await build({ tasks: [task(1), task(2)] });
    const [first, second] = h.registry.snapshot().tasks;
    const asked = vi.spyOn(h.owner, "steps");
    const answers = await Promise.all([
      h.run({ kind: "task.pin", taskId: first!.taskId, pinned: true }),
      h.run({ kind: "task.close", taskId: second!.taskId }),
    ]);
    expect(answers).toEqual([
      { ok: true, selectedTaskId: first!.taskId },
      h.failure("TASK_OPERATION_IN_PROGRESS"),
    ]);
    // Go judged both, the second told that the first one holds the mutation.
    expect(asked.mock.calls.map(([query]) => query.pending)).toEqual([
      false,
      true,
    ]);
    expect(h.registry.get(second!.taskId)).not.toBeNull();
    expect(h.gate.inFlight()).toBe(false);
  });

  it.each(["unavailable", "unknown"] as const)(
    "takes no step where Go's judgement is %s",
    async (status) => {
      const h = await build({ tasks: [task(1)] });
      vi.spyOn(h.owner, "steps").mockResolvedValue(
        status === "unknown"
          ? { status, code: "TASK_STATE_UNCONFIRMED", seen: null }
          : { status, code: "TASK_STATE_UNAVAILABLE" },
      );
      const id = h.state.selected;
      for (const command of [
        { kind: "task.activate", taskId: "nope" },
        { kind: "task.pin", taskId: id, pinned: true },
        { kind: "task.cancel", taskId: id },
        { kind: "task.close", taskId: id },
        { kind: "task.create-chatgpt" },
      ])
        expect(await h.run(command)).toEqual(
          h.failure("TASK_STATE_UNAVAILABLE"),
        );
      expect(h.events.filter((event) => event !== "admission")).toEqual([]);
      expect(h.gate.inFlight()).toBe(false);
    },
  );

  it.each(["unavailable", "unknown"] as const)(
    "shows a held task's page where Go's judgement is %s",
    async (status) => {
      const [first, second] = [task(1), task(2)];
      const h = await build({ tasks: [first, second], withStore: false });
      vi.spyOn(h.owner, "steps").mockResolvedValue(
        status === "unknown"
          ? { status, code: "TASK_STATE_UNCONFIRMED", seen: null }
          : { status, code: "TASK_STATE_UNAVAILABLE" },
      );
      await expect(
        h.run({ kind: "task.activate", taskId: second.taskId }),
      ).resolves.toEqual({ ok: true, selectedTaskId: second.taskId });
      // The page is shown and nothing is stored.
      expect(h.events).toContain(`open:${second.taskId}`);
      expect(h.events).not.toContain("persist");
      expect(h.gate.inFlight()).toBe(false);
    },
  );

  it("refuses every command itself while the engine is not there", async () => {
    const h = await build({ tasks: [task(1)] });
    const steps = vi.spyOn(h.owner, "steps");
    h.state.engineDown = true;
    const taskId = h.state.selected;
    for (const command of [
      { kind: "task.create-chatgpt" },
      { kind: "task.activate", taskId },
      { kind: "task.cancel", taskId },
      { kind: "task.close", taskId },
    ])
      await expect(h.run(command)).resolves.toEqual(
        h.failure("TASK_OPERATION_IN_PROGRESS"),
      );
    expect(steps).not.toHaveBeenCalled();
    expect(h.events).toEqual([]);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("shows no page over a lost judgement where the desktop takes no command", async () => {
    const h = await build({ tasks: [task(1)] });
    vi.spyOn(h.owner, "steps").mockResolvedValue({
      status: "unavailable",
      code: "TASK_STATE_UNAVAILABLE",
    });
    const activate = { kind: "task.activate", taskId: h.state.selected };
    h.state.admissionClosed = true;
    await expect(h.run(activate)).resolves.toEqual(
      h.failure("TASK_STATE_UNAVAILABLE"),
    );
    h.state.admissionClosed = false;
    const held = h.gate.tryEnter()!;
    await expect(h.run(activate)).resolves.toEqual(
      h.failure("TASK_STATE_UNAVAILABLE"),
    );
    held.release();
    expect(h.events.filter((event) => event !== "admission")).toEqual([]);
  });

  // Over the real bridge of the registry, whose core answers `steps` this way.
  async function judgedBy(
    said: (
      reply: Readonly<{ status: "ok"; requestId: string; context: Context }>,
      lose: () => never,
    ) => object,
  ) {
    const context = { profileId: "profile", backendGeneration: "1" };
    let gone = false;
    const lose = (): never => {
      gone = true;
      throw new BridgeError("unknown", "backend_unavailable");
    };
    const bridge = new TaskRegistryBridge({
      get verifiedContext() {
        if (gone) throw new BridgeError("unavailable", "backend_unavailable");
        return context;
      },
      request: async (method, _body, options = {}) => {
        const reply = {
          status: "ok",
          requestId: options.id!,
          context,
        } as const;
        if (method !== "task.registry.open")
          return said(reply, lose) as Outcome;
        return {
          ...reply,
          operationId: options.operationId!,
          data: {
            revision: "1",
            tasks: [
              {
                taskId: "held",
                sessionId: "held",
                turnId: "turn",
                label: "Codex task 1",
                hasComputer: false,
                pinned: false,
                lifecycle: "idle",
                turnInFlight: false,
              },
            ],
          },
        };
      },
    });
    const { owner } = remoteOwner({ ports: { registry: () => bridge } });
    await expect(owner.open()).resolves.toMatchObject({ status: "done" });
    const h = await build({ overrides: { owner, writable: owner.writable } });
    return { h, activate: { kind: "task.activate", taskId: "held" } };
  }

  it.each([
    [
      "a plan the command has not",
      (reply: object) => ({ ...reply, data: { steps: ["remove"] } }),
    ],
    [
      "a reply to another request",
      (reply: object) => ({
        ...reply,
        requestId: "another",
        data: { steps: [] },
      }),
    ],
  ])("shows no page over %s from a live core", async (_name, said) => {
    const { h, activate } = await judgedBy(said);
    await expect(h.run(activate)).resolves.toEqual(
      h.failure("TASK_STATE_UNAVAILABLE"),
    );
    expect(h.events.filter((event) => event !== "admission")).toEqual([]);
  });

  it("shows a held task's page where the core is lost in the judgement", async () => {
    const { h, activate } = await judgedBy((_reply, lose) => lose());
    await expect(h.run(activate)).resolves.toEqual({
      ok: true,
      selectedTaskId: "held",
    });
    expect(h.events).toContain("open:held");
  });

  it("shows no page that Go refused", async () => {
    const h = await build({ tasks: [task(1)] });
    vi.spyOn(h.owner, "steps").mockResolvedValue({
      status: "refused",
      code: "TASK_NOT_FOUND",
    });
    await expect(
      h.run({ kind: "task.activate", taskId: h.state.selected }),
    ).resolves.toEqual(h.failure("TASK_NOT_FOUND"));
    expect(h.events.filter((event) => event !== "admission")).toEqual([]);
  });

  it("answers a code no command answers with as unavailable state", async () => {
    let parsed = 0;
    const h = await build({
      tasks: [task(1)],
      overrides: {
        // As the product does: the result goes through the contract's parser.
        taskFailure: (error) => {
          ProductTaskCommandResultSchema.parse({
            ok: false,
            error,
            state: h.owner.state,
          });
          parsed += 1;
          return { ok: false, error };
        },
      },
    });
    // The real client refuses a malformed identity before anything is sent,
    // under a code that is a thread admission's, not a command's.
    const bridge = new TaskRegistryBridge({
      verifiedContext: { profileId: "profile", backendGeneration: "1" },
      request: async () => {
        throw new Error("nothing is sent");
      },
    });
    vi.spyOn(h.owner, "steps").mockImplementation((query) =>
      bridge.steps(query),
    );
    const taskId = "x\ud800";
    for (const command of [
      { kind: "task.activate", taskId },
      { kind: "task.rename", taskId, label: "x" },
      { kind: "task.cancel", taskId },
      { kind: "task.close", taskId },
    ])
      await expect(h.run(command)).resolves.toEqual(
        h.failure("TASK_STATE_UNAVAILABLE"),
      );
    expect(parsed).toBe(4);
  });

  it("refuses when the claim itself is lost between the check and the entry", async () => {
    const lost = { tryEnter: () => null };
    const h = await build({
      tasks: [task(1)],
      overrides: { taskMutations: lost },
    });
    const id = h.state.selected;
    for (const command of [
      { kind: "task.activate", taskId: id },
      { kind: "task.rename", taskId: id, label: "x" },
      { kind: "task.create-chatgpt" },
    ])
      expect(await h.run(command)).toEqual(
        h.failure("TASK_OPERATION_IN_PROGRESS"),
      );
    expect(h.events.filter((event) => event !== "admission")).toEqual([]);
  });
});

describe("task.activate", () => {
  it("refuses an unknown task and frees the gate", async () => {
    const h = await build({ withStore: false });
    expect(await h.run({ kind: "task.activate", taskId: "nope" })).toEqual(
      h.failure("TASK_NOT_FOUND"),
    );
    expect(h.gate.inFlight()).toBe(false);
    expect(h.state.section).toBe("settings");
  });

  it("selects the task, shows the browser, clears the overlay and opens its surface in order", async () => {
    const [first, second] = [task(1), task(2)];
    const h = await build({ tasks: [first, second], withStore: false });
    expect(
      await h.run({ kind: "task.activate", taskId: second.taskId }),
    ).toEqual({ ok: true, selectedTaskId: second.taskId });
    expect(h.state).toMatchObject({
      selected: second.taskId,
      section: "browser",
      overlay: "none",
    });
    expect(h.events).toEqual([
      "admission",
      `selected:${second.taskId}`,
      "section:browser",
      "overlay:none",
      "applyLayout",
      "publishLayout",
      `open:${second.taskId}`,
    ]);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("reports an unreachable surface after the selection has already moved", async () => {
    const [first, second] = [task(1), task(2)];
    const h = await build({ tasks: [first, second], withStore: false });
    h.state.surfaceOpens = false;
    expect(
      await h.run({ kind: "task.activate", taskId: second.taskId }),
    ).toEqual(h.failure("TASK_SURFACE_UNREACHABLE"));
    expect(h.state.selected).toBe(second.taskId);
    expect(h.events).toContain(`open:${second.taskId}`);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("holds the gate while the surface opens and frees it when opening throws", async () => {
    const only = task(1);
    const opening = deferred<boolean>();
    let heldWhileOpening = false;
    const h = await build({
      tasks: [only],
      withStore: false,
      overrides: {
        openLiveTaskSurface: async () => {
          heldWhileOpening = true;
          return opening.promise;
        },
      },
    });
    const pending = h.run({ kind: "task.activate", taskId: only.taskId });
    await vi.waitFor(() => expect(heldWhileOpening).toBe(true));
    expect(h.gate.inFlight()).toBe(true);
    opening.resolve(true);
    await pending;
    expect(h.gate.inFlight()).toBe(false);

    const throwing = await build({
      tasks: [only],
      withStore: false,
      overrides: {
        openLiveTaskSurface: async () => {
          throw new Error("SURFACE_THREW");
        },
      },
    });
    await expect(
      throwing.run({ kind: "task.activate", taskId: only.taskId }),
    ).rejects.toThrow("SURFACE_THREW");
    expect(throwing.gate.inFlight()).toBe(false);
  });
});

describe("task.rename and task.pin", () => {
  it("rename refuses an unknown task before saving anything", async () => {
    const h = await build();
    expect(
      await h.run({ kind: "task.rename", taskId: "nope", label: "New" }),
    ).toEqual(h.failure("TASK_NOT_FOUND"));
    expect(h.events).toEqual(["admission"]);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("rename saves, retitles the live route with the trimmed label and publishes", async () => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    h.routes.set(only.taskId, {
      setTitle: (title) => h.events.push(`title:${title}`),
      holdSend,
      cancelActiveTask: async () => "cancelled",
    });
    expect(
      await h.run({
        kind: "task.rename",
        taskId: only.taskId,
        label: "  Renamed  ",
      }),
    ).toEqual({ ok: true, selectedTaskId: only.taskId });
    expect(h.registry.get(only.taskId)?.label).toBe("Renamed");
    expect(h.events).toEqual([
      "admission",
      "persist",
      "publishTasks",
      "title:Renamed · Farol",
      "publishTasks",
    ]);
  });

  it("rename succeeds for a task that has no live route", async () => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    expect(
      await h.run({ kind: "task.rename", taskId: only.taskId, label: "Quiet" }),
    ).toEqual({ ok: true, selectedTaskId: only.taskId });
    expect(h.events).toEqual([
      "admission",
      "persist",
      "publishTasks",
      "publishTasks",
    ]);
  });

  it("rename changes and publishes nothing when the save fails", async () => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    h.state.persistFails = true;
    h.routes.set(only.taskId, {
      setTitle: () => h.events.push("title"),
      holdSend,
      cancelActiveTask: async () => "cancelled",
    });
    expect(
      await h.run({ kind: "task.rename", taskId: only.taskId, label: "Lost" }),
    ).toEqual(h.failure("TASK_STATE_UNAVAILABLE"));
    expect(h.registry.get(only.taskId)?.label).toBe("ChatGPT task 1");
    expect(h.events).toEqual(["admission", "persist"]);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("pin refuses an unknown task", async () => {
    const h = await build();
    expect(
      await h.run({ kind: "task.pin", taskId: "nope", pinned: true }),
    ).toEqual(h.failure("TASK_NOT_FOUND"));
    expect(h.events).toEqual(["admission"]);
  });

  it("pin saves and publishes", async () => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    expect(
      await h.run({ kind: "task.pin", taskId: only.taskId, pinned: true }),
    ).toEqual({ ok: true, selectedTaskId: only.taskId });
    expect(h.registry.get(only.taskId)?.pinned).toBe(true);
    expect(h.events).toEqual([
      "admission",
      "persist",
      "publishTasks",
      "publishTasks",
    ]);
  });

  it("pin changes and publishes nothing when the save fails", async () => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    h.state.persistFails = true;
    expect(
      await h.run({ kind: "task.pin", taskId: only.taskId, pinned: true }),
    ).toEqual(h.failure("TASK_STATE_UNAVAILABLE"));
    expect(h.registry.get(only.taskId)?.pinned).toBe(false);
    expect(h.events).toEqual(["admission", "persist"]);
  });
});

describe("task.close", () => {
  it.each([
    ["running", agentOf("running")],
    ["completed and not yet acknowledged", agentOf("completed", "pending")],
  ])("refuses a task whose agent is %s", async (_name, agent) => {
    const only = task(1, { agent });
    const h = await build({ tasks: [only] });
    expect(await h.run({ kind: "task.close", taskId: only.taskId })).toEqual(
      h.failure("AGENT_ALREADY_RUNNING"),
    );
    expect(h.events).toEqual(["admission"]);
    expect(h.registry.get(only.taskId)).not.toBeNull();
    expect(h.gate.inFlight()).toBe(false);
  });

  it("closes a completed, acknowledged agent's task", async () => {
    const only = task(1, { agent: agentOf("completed", "acknowledged") });
    const h = await build({ tasks: [only] });
    expect((await h.run({ kind: "task.close", taskId: only.taskId })).ok).toBe(
      true,
    );
  });

  it("returns the lifecycle's own refusal and leaves the selection alone", async () => {
    const [first, second] = [task(1), task(2)];
    const h = await build({
      tasks: [first, second],
      overrides: {
        routeBTaskLifecycle: {
          close: async () => ({
            ok: false,
            code: "TASK_OPERATION_IN_PROGRESS",
          }),
        },
      },
    });
    expect(await h.run({ kind: "task.close", taskId: first.taskId })).toEqual(
      h.failure("TASK_OPERATION_IN_PROGRESS"),
    );
    expect(h.state.selected).toBe(first.taskId);
    expect(h.events).toEqual(["admission"]);
  });

  it("selects the first remaining task when the selected one closes, then re-lays out", async () => {
    const [first, second] = [task(1), task(2)];
    const h = await build({ tasks: [first, second] });
    expect(await h.run({ kind: "task.close", taskId: first.taskId })).toEqual({
      ok: true,
      selectedTaskId: second.taskId,
    });
    expect(h.events).toEqual([
      "admission",
      `close:${first.taskId}`,
      `selected:${second.taskId}`,
      "overlay:none",
      "publishTasks",
      "applyLayout",
      "publishLayout",
    ]);
    expect(h.state.overlay).toBe("none");
  });

  it("clears the selection and reports null when the last task closes", async () => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    expect(await h.run({ kind: "task.close", taskId: only.taskId })).toEqual({
      ok: true,
      selectedTaskId: null,
    });
    expect(h.state.selected).toBe("");
  });

  it("keeps the selection when another task closes", async () => {
    const [first, second] = [task(1), task(2)];
    const h = await build({ tasks: [first, second] });
    expect(await h.run({ kind: "task.close", taskId: second.taskId })).toEqual({
      ok: true,
      selectedTaskId: first.taskId,
    });
    expect(h.state.selected).toBe(first.taskId);
  });

  it("reads the selection after the awaited close, not before", async () => {
    const [first, second] = [task(1), task(2)];
    const closing = deferred();
    const h = await build({
      tasks: [first, second],
      overrides: {
        routeBTaskLifecycle: {
          close: async () => {
            await closing.promise;
            return { ok: true, contextDeletion: "deleted" };
          },
        },
      },
    });
    const pending = h.run({ kind: "task.close", taskId: first.taskId });
    await vi.waitFor(() => expect(h.events).toContain("admission"));
    h.state.selected = second.taskId;
    h.registry.remove(first.taskId);
    closing.resolve();
    expect(await pending).toEqual({ ok: true, selectedTaskId: second.taskId });
    expect(h.state.selected).toBe(second.taskId);
  });
});

describe("task.cancel", () => {
  it("hurries slow effects while it runs, and no other command does", async () => {
    const h = await build();
    await h.run({ kind: "task.rename", taskId: "nope", label: "x" });
    expect(h.hurry).not.toHaveBeenCalled();
    await h.run({ kind: "task.cancel", taskId: "nope" });
    expect(h.hurry).toHaveBeenCalledTimes(1);
    expect(h.unhurried).toHaveBeenCalledTimes(1);
  });

  it("refuses an unknown task", async () => {
    const h = await build();
    expect(await h.run({ kind: "task.cancel", taskId: "nope" })).toEqual(
      h.failure("TASK_NOT_FOUND"),
    );
  });

  it("records an earlier version's running agent as unknown, says so and does nothing else", async () => {
    const only = task(1, { agent: agentOf("running") });
    const h = await build({ tasks: [only] });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("AGENT_ASSIGNMENT_OUTCOME_UNKNOWN"),
    );
    expect(h.events).toEqual(["admission", `agent-unknown:${only.taskId}`]);
    expect(h.registry.get(only.taskId)?.lifecycle).toBe(only.lifecycle);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("on an idle chat records that agent unknown and permits Close, without the browser", async () => {
    const only = task(1, { agent: agentOf("running") });
    let records: ReturnType<typeof createAgentRecords> | undefined;
    const h = await build({
      tasks: [only],
      overrides: {
        recordAgentUnknown: (target) => records!.recordAgentUnknown(target),
      },
    });
    records = createAgentRecords({
      owner: h.owner,
      publishTasksState: () => undefined,
    });
    const release = vi.fn();
    const route = {
      setTitle: vi.fn(),
      holdSend: () => release,
      cancelActiveTask: vi.fn(async () => "cancelled" as const),
    };
    h.routes.set(only.taskId, route);

    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("AGENT_ASSIGNMENT_OUTCOME_UNKNOWN"),
    );
    expect(h.registry.get(only.taskId)?.agent?.phase).toBe("outcome_unknown");
    // Every Cancel holds the sends of its page until Go has judged it.
    expect(release).toHaveBeenCalledTimes(1);
    expect(route.cancelActiveTask).not.toHaveBeenCalled();
    expect(h.goCancel).not.toHaveBeenCalled();
    // Saved and shown; no surface is opened and no route is built.
    expect(h.events).toEqual(["admission", "persist", "publishTasks"]);

    expect(
      await h.run({ kind: "task.close", taskId: only.taskId }),
    ).toMatchObject({ ok: true });
    expect(h.registry.get(only.taskId)).toBeNull();
  });

  it("refuses a completed agent the parent has not taken", async () => {
    const only = task(1, { agent: agentOf("completed", "pending") });
    const h = await build({ tasks: [only] });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("AGENT_ALREADY_RUNNING"),
    );
  });

  it("refuses a task with no live route", async () => {
    const only = task(1, { lifecycle: "running" });
    const h = await build({ tasks: [only] });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_NOT_FOUND"),
    );
  });

  it("reports a turn that is not running without touching the registry", async () => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    h.routes.set(only.taskId, {
      setTitle: () => undefined,
      holdSend,
      cancelActiveTask: async () => "not_running",
    });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_NOT_RUNNING"),
    );
    expect(h.events).toEqual(["admission"]);
    expect(h.registry.get(only.taskId)?.lifecycle).toBe("idle");
  });

  it("reports a page that changed as a refusal, with nothing recorded, published or saved", async () => {
    const only = task(1, { lifecycle: "running" });
    const h = await build({ tasks: [only] });
    h.routes.set(only.taskId, {
      setTitle: () => undefined,
      holdSend,
      cancelActiveTask: async () => "page_changed",
    });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_CANCEL_PAGE_CHANGED"),
    );
    expect(h.events).toEqual(["admission"]);
    expect(h.registry.get(only.taskId)?.lifecycle).toBe("running");
    expect(h.gate.inFlight()).toBe(false);
  });

  it("reports a turn not yet bound to its conversation as a refusal, with nothing recorded, published or saved", async () => {
    const only = task(1, { lifecycle: "running" });
    const h = await build({ tasks: [only] });
    h.routes.set(only.taskId, {
      setTitle: () => undefined,
      holdSend,
      cancelActiveTask: async () => "not_yet_bound",
    });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_CANCEL_NOT_YET_BOUND"),
    );
    expect(h.events).toEqual(["admission"]);
    expect(h.registry.get(only.taskId)?.lifecycle).toBe("running");
    expect(h.gate.inFlight()).toBe(false);
  });

  it.each([
    ["cancelled", null],
    ["not_running", "TASK_NOT_RUNNING"],
    ["outcome_unknown", "TASK_CANCEL_FAILED"],
  ] as const)(
    "stops the page a Go core that is gone left, answered %s, and writes nothing",
    async (stopped, error) => {
      const only = task(1, { lifecycle: "outcome_unknown" });
      const h = await build({ tasks: [only] });
      const cancelActiveTask = vi.fn(async () => stopped);
      h.routes.set(only.taskId, {
        setTitle: () => undefined,
        holdSend,
        cancelActiveTask,
      });
      h.epochs.set(only.taskId, 3);
      h.threads.set(only.taskId, "left");
      expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
        error === null
          ? { ok: true, selectedTaskId: only.taskId }
          : h.failure(error),
      );
      expect(cancelActiveTask).toHaveBeenCalledExactlyOnceWith(3);
      expect(h.goCancel).not.toHaveBeenCalled();
      expect(h.events).toEqual(["admission"]);
      expect(h.registry.get(only.taskId)?.lifecycle).toBe("outcome_unknown");
    },
  );

  // The route ends only a turn its thread's admission began, never a summary.
  it("does not end a summary that a Go core that is gone left on a thread's page", async () => {
    const only = task(1, { lifecycle: "outcome_unknown" });
    const { route, page } = sendingRoute();
    let running = true;
    const go = scriptedLink();
    const turns = createRouteTurns({
      connect: () => go.link,
      closeUnderWay: () => null,
      leftSummary: () => running,
      desktop: {
        stop: async () => "outcome_unknown",
        tasksChanged: () => undefined,
      },
    });
    const h = await build({
      tasks: [only],
      overrides: {
        turnEpoch: () => route.pageTurnEpoch(),
        routeTurns: turns,
      },
    });
    h.routes.set(only.taskId, route);
    // The thread had a turn on this page before.
    route.admitRouteBTurn(1);
    route.endRouteBAdmission();
    const intent = deferred();
    const reached = deferred();
    const summary = route
      .runReadonlyTask("summary", [], {
        onDispatchIntent: () => {
          reached.resolve();
          return intent.promise;
        },
      })
      .finally(() => (running = false));
    await reached.promise;

    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_CANCEL_PAGE_CHANGED"),
    );
    expect(go.sent).toEqual([]);
    expect(page.sends).toBe(0);
    expect(h.events).toEqual(["admission"]);
    expect(h.registry.get(only.taskId)?.lifecycle).toBe("outcome_unknown");
    expect(turns.owner().held(only.taskId)).toBe(true);

    // The summary was not stopped: it goes on to its Send.
    intent.resolve();
    await summary;
    expect(page.sends).toBe(1);
    expect(turns.owner().held(only.taskId)).toBe(false);
  });

  it("refuses a second Cancel of the same task at once, cancelling once", async () => {
    const only = task(1, { lifecycle: "running" });
    const h = await build({ tasks: [only] });
    const stopping = deferred<"cancelled">();
    const cancelActiveTask = vi.fn(() => stopping.promise);
    h.routes.set(only.taskId, {
      setTitle: () => undefined,
      holdSend,
      cancelActiveTask,
    });
    const first = h.run({ kind: "task.cancel", taskId: only.taskId });
    // The route is reached as soon as the owner's ticket answers, before
    // anything else can happen.
    await answered();
    expect(cancelActiveTask).toHaveBeenCalledTimes(1);
    // Refused without waiting for the first one to settle.
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_OPERATION_IN_PROGRESS"),
    );
    expect(cancelActiveTask).toHaveBeenCalledTimes(1);
    expect(h.registry.get(only.taskId)?.lifecycle).toBe("running");
    stopping.resolve("cancelled");
    expect(await first).toEqual({ ok: true, selectedTaskId: only.taskId });
    expect(h.events.filter((event) => event === "persist")).toHaveLength(1);
    // Once it has settled the task is cancelled, not running: asking again
    // reaches no route.
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_NOT_RUNNING"),
    );
    expect(cancelActiveTask).toHaveBeenCalledTimes(1);
  });

  describe("of a turn that is not sent yet", () => {
    // A turn admitted on the real route and waiting for its dispatch intent to
    // be written, its last step before Send.
    async function unsent() {
      const only = task(1, { lifecycle: "running" });
      const { route, page } = sendingRoute();
      const h = await build({
        tasks: [only],
        overrides: { turnEpoch: () => route.pageTurnEpoch() },
      });
      h.routes.set(only.taskId, route);
      route.admitRouteBTurn();
      const intent = deferred();
      const reached = deferred();
      const turn = route.runReadonlyTask("hello", [], {
        onDispatchIntent: () => {
          reached.resolve();
          return intent.promise;
        },
      });
      await reached.promise;
      const cancel = () => h.run({ kind: "task.cancel", taskId: only.taskId });
      return { h, only, page, turn, intent, cancel };
    }

    const sent = { state: "outcome_unknown", code: "CHATGPT_TASK_ERROR" };
    const stoppedUnsent = {
      state: "failed_before_submit",
      code: "CHATGPT_TASK_CANCELLED",
    };

    it("sends nothing when the turn's last step is already queued", async () => {
      const { h, only, page, turn, intent, cancel } = await unsent();
      intent.resolve();
      expect(await cancel()).toEqual({
        ok: true,
        selectedTaskId: only.taskId,
      });
      expect(await turn).toMatchObject(stoppedUnsent);
      expect(page.sends).toBe(0);
      expect(h.registry.get(only.taskId)?.lifecycle).toBe("cancelled");
    });

    it("sends nothing while the owner's ticket takes a round trip", async () => {
      const { h, only, page, turn, intent, cancel } = await unsent();
      const ticket = h.owner.cancel;
      vi.spyOn(h.owner, "cancel").mockImplementation(async (ref, epoch) => {
        await new Promise((resolve) => setTimeout(resolve, 50));
        return ticket(ref, epoch);
      });
      intent.resolve();
      expect(await cancel()).toEqual({
        ok: true,
        selectedTaskId: only.taskId,
      });
      expect(await turn).toMatchObject(stoppedUnsent);
      expect(page.sends).toBe(0);
    });

    it.each([
      [{ status: "refused", code: "TASK_NOT_RUNNING" }, "TASK_NOT_RUNNING"],
      [{ status: "unavailable" }, "TASK_STATE_UNAVAILABLE"],
      [{ status: "unknown", seen: null }, "TASK_CANCEL_FAILED"],
    ] as const)(
      "sends once, after the answer, on a ticket answered %o",
      async (answer, error) => {
        const { h, page, turn, intent, cancel } = await unsent();
        const answering = deferred();
        vi.spyOn(h.owner, "cancel").mockImplementation(async () => {
          await answering.promise;
          return answer as never;
        });
        intent.resolve();
        const cancelling = cancel();
        await answered();
        expect(page.sends).toBe(0);
        answering.resolve();
        expect(await cancelling).toEqual(h.failure(error));
        expect(await turn).toMatchObject(sent);
        expect(page.sends).toBe(1);
      },
    );

    it("lets the Send go when the ticket throws", async () => {
      const { h, page, turn, intent, cancel } = await unsent();
      const answering = deferred();
      vi.spyOn(h.owner, "cancel").mockImplementation(async () => {
        await answering.promise;
        throw new Error("TICKET_LOST");
      });
      intent.resolve();
      const cancelling = cancel();
      await answered();
      expect(page.sends).toBe(0);
      answering.resolve();
      await expect(cancelling).rejects.toThrow("TICKET_LOST");
      expect(await turn).toMatchObject(sent);
      expect(page.sends).toBe(1);
    });
  });

  describe("of a Codex thread's turn, which Go runs", () => {
    async function thread(turn: "admitting" | number) {
      const only = task(1, { lifecycle: "running" });
      const h = await build({ tasks: [only] });
      h.epochs.set(only.taskId, 3);
      h.threads.set(only.taskId, turn);
      const release = vi.fn();
      const held = vi.fn((_epoch: number) => release);
      const cancelActiveTask = vi.fn(async () => "cancelled" as const);
      h.routes.set(only.taskId, {
        setTitle: () => undefined,
        holdSend: held,
        cancelActiveTask,
      });
      const ticket = vi.spyOn(h.owner, "cancel");
      const written = vi.spyOn(h.owner, "cancelled");
      const cancel = () => h.run({ kind: "task.cancel", taskId: only.taskId });
      return {
        h,
        only,
        held,
        release,
        cancelActiveTask,
        ticket,
        written,
        cancel,
      };
    }

    it("refuses a Cancel while the turn is being admitted and asks nothing", async () => {
      const t = await thread("admitting");
      expect(await t.cancel()).toEqual(
        t.h.failure("TASK_CANCEL_NOT_YET_BOUND"),
      );
      expect(t.h.goCancel).not.toHaveBeenCalled();
      expect(t.ticket).not.toHaveBeenCalled();
      expect(t.cancelActiveTask).not.toHaveBeenCalled();
      expect(t.held).toHaveBeenCalledExactlyOnceWith(3);
      expect(t.release).toHaveBeenCalledOnce();
      expect(t.h.gate.inFlight()).toBe(false);
    });

    it("asks Go once for its turn, holds the Send meanwhile and shows what Go wrote", async () => {
      const t = await thread(7);
      const answer = deferred<RouteCancellation>();
      t.h.goCancel.mockImplementation(() => answer.promise);
      const cancelling = t.cancel();
      // Both in the tick the command was admitted in.
      expect(t.held).toHaveBeenCalledExactlyOnceWith(3);
      // The turn is the one of that tick, whatever the page does while Go
      // judges the Cancel.
      t.h.threads.set(t.only.taskId, 8);
      await answered();
      expect(t.h.goCancel).toHaveBeenCalledExactlyOnceWith(t.only.taskId, 7);
      expect(t.release).not.toHaveBeenCalled();
      expect(await t.cancel()).toEqual(
        t.h.failure("TASK_OPERATION_IN_PROGRESS"),
      );
      // What Go wrote in its own process.
      t.h.registry.setLifecycle(t.only.taskId, "cancelled");
      answer.resolve("cancelled");
      expect(await cancelling).toEqual({
        ok: true,
        selectedTaskId: t.only.taskId,
      });
      expect(t.release).toHaveBeenCalledOnce();
      expect(t.h.go.sent.at(-1)).toBe("read");
      expect(t.ticket).not.toHaveBeenCalled();
      expect(t.written).not.toHaveBeenCalled();
      // Go stops the page over `desktop.stop`, not this command.
      expect(t.cancelActiveTask).not.toHaveBeenCalled();
    });

    it.each([
      ["not_running", "TASK_NOT_RUNNING"],
      ["page_changed", "TASK_CANCEL_PAGE_CHANGED"],
      ["not_yet_bound", "TASK_CANCEL_NOT_YET_BOUND"],
      ["outcome_unknown", "TASK_CANCEL_FAILED"],
      ["unavailable", "TASK_STATE_UNAVAILABLE"],
    ] as const)("answers Go's %s as %s", async (result, code) => {
      const t = await thread(7);
      t.h.goCancel.mockResolvedValue(result);
      expect(await t.cancel()).toEqual(t.h.failure(code));
      expect(t.h.goCancel).toHaveBeenCalledTimes(1);
      expect(t.release).toHaveBeenCalledOnce();
      expect(t.written).not.toHaveBeenCalled();
    });

    it("writes nothing for a page's Cancel once a turn advanced the page", async () => {
      const t = await thread(7);
      t.h.threads.delete(t.only.taskId);
      t.cancelActiveTask.mockImplementation(async () => {
        // The Codex host starts a turn while the Cancel runs.
        t.h.epochs.set(t.only.taskId, 4);
        return "cancelled";
      });
      expect(await t.cancel()).toEqual({
        ok: true,
        selectedTaskId: t.only.taskId,
      });
      expect(t.written).not.toHaveBeenCalled();
      expect(t.h.registry.get(t.only.taskId)?.lifecycle).toBe("running");
    });

    it("tickets a page's Cancel with no turn's epoch and names the page's own to the route", async () => {
      const t = await thread(7);
      t.h.threads.delete(t.only.taskId);
      expect(await t.cancel()).toEqual({
        ok: true,
        selectedTaskId: t.only.taskId,
      });
      expect(t.ticket).toHaveBeenCalledExactlyOnceWith(expect.anything(), 0);
      expect(t.cancelActiveTask).toHaveBeenCalledExactlyOnceWith(3);
      expect(t.written).toHaveBeenCalledExactlyOnceWith(
        expect.any(String),
        0,
        "cancelled",
      );
      expect(t.h.goCancel).not.toHaveBeenCalled();
    });

    it("refuses a Cancel of a task that is not running, reaching no route", async () => {
      for (const lifecycle of [
        "idle",
        "completed",
        "cancelled",
        "failed",
        "outcome_unknown",
      ] as const) {
        const only = task(1, { lifecycle });
        const h = await build({ tasks: [only] });
        const cancelActiveTask = vi.fn(async () => "cancelled" as const);
        h.routes.set(only.taskId, {
          setTitle: () => undefined,
          holdSend,
          cancelActiveTask,
        });
        expect(
          await h.run({ kind: "task.cancel", taskId: only.taskId }),
        ).toEqual(h.failure("TASK_NOT_RUNNING"));
        expect(cancelActiveTask).not.toHaveBeenCalled();
        expect(h.registry.get(only.taskId)?.lifecycle).toBe(lifecycle);
      }
    });
  });

  it("records a cancelled turn, publishes and saves", async () => {
    const only = task(1, { lifecycle: "running" });
    const h = await build({ tasks: [only] });
    h.routes.set(only.taskId, {
      setTitle: () => undefined,
      holdSend,
      cancelActiveTask: async () => "cancelled",
    });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual({
      ok: true,
      selectedTaskId: only.taskId,
    });
    expect(h.registry.get(only.taskId)?.lifecycle).toBe("cancelled");
    expect(h.events).toEqual(["admission", "persist", "publishTasks"]);
  });

  it("records an unknown outcome as a failed cancel", async () => {
    const only = task(1, { lifecycle: "running" });
    const h = await build({ tasks: [only] });
    h.routes.set(only.taskId, {
      setTitle: () => undefined,
      holdSend,
      cancelActiveTask: async () => "outcome_unknown",
    });
    expect(await h.run({ kind: "task.cancel", taskId: only.taskId })).toEqual(
      h.failure("TASK_CANCEL_FAILED"),
    );
    expect(h.registry.get(only.taskId)?.lifecycle).toBe("outcome_unknown");
  });

  it.each([
    ["a confirmed stop", "cancelled", "success"],
    ["a click that may have run", "outcome_unknown", "TASK_CANCEL_FAILED"],
  ] as const)(
    "shows the task unknown and still answers when the result of %s is not saved",
    async (_name, answer, receipt) => {
      const only = task(1, { lifecycle: "running" });
      const h = await build({ tasks: [only] });
      h.state.persistFails = true;
      h.routes.set(only.taskId, {
        setTitle: () => undefined,
        holdSend,
        cancelActiveTask: async () => answer,
      });
      const result = await h.run({ kind: "task.cancel", taskId: only.taskId });
      // The receipt is the click's own, never a refusal of the command: the
      // page was touched.
      expect(result).toEqual(
        receipt === "success"
          ? { ok: true, selectedTaskId: only.taskId }
          : h.failure(receipt),
      );
      // The ticket was taken; the result's save failed and nothing was
      // written: the task is shown unknown and its stored state stands.
      expect(h.events).toEqual(["admission", "persist", "publishTasks"]);
      expect(h.registry.get(only.taskId)?.lifecycle).toBe("running");
      expect(h.owner.state?.tasks[0]?.lifecycle).toBe("outcome_unknown");
      expect(h.owner.writable()).toBe(true);
    },
  );
});

describe("task.create-chatgpt", () => {
  it("refuses an unverified ChatGPT connection, then a missing route", async () => {
    const h = await build();
    h.state.admissionReady = false;
    expect(await h.run({ kind: "task.create-chatgpt" })).toEqual(
      h.failure("CHATGPT_CONNECTION_NOT_VERIFIED"),
    );
    h.state.admissionReady = true;
    h.state.route = null;
    expect(await h.run({ kind: "task.create-chatgpt" })).toEqual(
      h.failure("TASK_ROUTE_UNAVAILABLE"),
    );
    expect(h.registry.snapshot().tasks).toEqual([]);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("admits a task under the first free ordinal and opens it as the selection", async () => {
    const h = await build({
      tasks: [task(1), task(3)],
    });
    const result = await h.run({ kind: "task.create-chatgpt" });
    const created = h.registry
      .snapshot()
      .tasks.find((candidate) => candidate.label === "ChatGPT task 2");
    expect(created).toMatchObject({
      provider: "chatgpt",
      requestedModel: "Account default",
      requestedMode: "Account default",
      observedModel: null,
      observedMode: null,
      hasComputer: false,
      pinned: false,
      lifecycle: "idle",
    });
    expect(result).toEqual({ ok: true, selectedTaskId: created?.taskId });
    expect(h.owner.conversationUrl(created!.taskId)).toBeNull();
    expect(h.routes.has(created!.taskId)).toBe(true);
    expect(h.state).toMatchObject({
      selected: created!.taskId,
      section: "browser",
      setupOpen: false,
      overlay: "none",
    });
    expect(h.events).toEqual([
      "admission",
      "persist",
      "publishTasks",
      "route:ChatGPT task 2",
      `selected:${created!.taskId}`,
      "section:browser",
      "setup:false",
      "overlay:none",
      "publishTasks",
      "publishLayout",
      `open:${created!.taskId}`,
    ]);
    expect(h.gate.inFlight()).toBe(false);
  });

  it("keeps the created task when its surface is unreachable", async () => {
    const h = await build();
    h.state.surfaceOpens = false;
    const result = await h.run({ kind: "task.create-chatgpt" });
    expect(result).toEqual(h.failure("TASK_SURFACE_UNREACHABLE"));
    const [created] = h.registry.snapshot().tasks;
    expect(created?.label).toBe("ChatGPT task 1");
    expect(h.state.selected).toBe(created?.taskId);
    expect(h.routes.has(created!.taskId)).toBe(true);
  });

  it("reports the capacity and creates no route", async () => {
    const full = [1, 2, 3, 4, 5].map((index) => task(index));
    const h = await build({ tasks: full });
    expect(await h.run({ kind: "task.create-chatgpt" })).toEqual(
      h.failure("TASK_CAPACITY_REACHED"),
    );
    expect(h.routes.size).toBe(0);
    expect(h.events.some((event) => event.startsWith("route:"))).toBe(false);
  });

  it("refuses with an unavailable route when a promotion holds the lease", async () => {
    const h = await build();
    h.state.leaseBusy = true;
    expect(await h.run({ kind: "task.create-chatgpt" })).toEqual(
      h.failure("TASK_ROUTE_UNAVAILABLE"),
    );
    expect(h.routes.size).toBe(0);
  });

  it("returns a failed save as unavailable state with the admission rolled back", async () => {
    const h = await build();
    h.state.persistFails = true;
    expect(await h.run({ kind: "task.create-chatgpt" })).toEqual(
      h.failure("TASK_STATE_UNAVAILABLE"),
    );
    expect(h.registry.snapshot().tasks).toEqual([]);
    expect(h.routes.size).toBe(0);
    expect(h.state.selected).toBe("");
    expect(h.gate.inFlight()).toBe(false);
  });
});

describe("a change that may be stored", () => {
  it.each([
    { kind: "task.rename", label: "Renamed" },
    { kind: "task.pin", pinned: true },
    { kind: "task.create-chatgpt" },
  ])("$kind is not answered as refused", async (command) => {
    const only = task(1);
    const h = await build({ tasks: [only] });
    h.go.loseNext();
    expect(
      await h.run(
        command.kind === "task.create-chatgpt"
          ? command
          : { ...command, taskId: only.taskId },
      ),
    ).toEqual(h.failure("TASK_OUTCOME_UNKNOWN"));
  });
});
