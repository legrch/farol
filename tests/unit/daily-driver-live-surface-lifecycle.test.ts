import { admissionFixture } from "../support/desktop-admission";
import { taskSurfaces } from "../../apps/desktop/window/surface";
import { surfacePorts } from "../support/window-host";
import { channels as runtimeChannels } from "../../src/pkg/ipc/channels";
import fs from "node:fs";
import vm from "node:vm";
import { stripTypeScriptTypes } from "node:module";
import { parse } from "@babel/parser";
import { expect, it } from "vitest";
import { taskOf, tasksOf } from "../../apps/desktop/task/owner";
import { remoteOwner, TestRegistry } from "../support/tasks";
import { TaskSurfaceStatusSchema } from "../../src/pkg/ipc/surface";
import type {
  ProductTask,
  ProductTaskLifecycle,
  ProductTasksState,
} from "../../src/modules/chat/contract/product-task";

// Actual surface helpers and activity report over the local task owner and the
// real registry/schema. Route settlements, the owner's save and host
// presentation ports are controlled: no provider, native disposal or durable
// acceptance. The activity report is in the task route factory and the surface
// helpers in the task surface factory; what they write is the owner's.
const routeSource = fs.readFileSync(
  new URL("../../apps/desktop/task/route.ts", import.meta.url),
  "utf8",
);
const surfaceSource = fs.readFileSync(
  new URL("../../apps/desktop/task/surface.ts", import.meta.url),
  "utf8",
);
const routeTree = parse(routeSource, {
  sourceType: "module",
  plugins: ["typescript"],
});
const surfaceTree = parse(surfaceSource, {
  sourceType: "module",
  plugins: ["typescript"],
});
function factoryFunctionNode(
  factoryTree: typeof routeTree,
  factoryName: string,
  name: string,
) {
  const factory = factoryTree.program.body.find(
    (node) =>
      node.type === "ExportNamedDeclaration" &&
      node.declaration?.type === "FunctionDeclaration" &&
      node.declaration.id?.name === factoryName,
  );
  if (
    !factory ||
    factory.type !== "ExportNamedDeclaration" ||
    factory.declaration?.type !== "FunctionDeclaration"
  )
    throw new Error("LIVE_SURFACE_FUNCTION_MISSING:" + factoryName);
  const node = factory.declaration.body.body.find(
    (node) => node.type === "FunctionDeclaration" && node.id?.name === name,
  );
  if (!node || node.type !== "FunctionDeclaration" || !node.body)
    throw new Error("LIVE_SURFACE_FUNCTION_MISSING:" + name);
  return node;
}
function routeFunctionNode(name: string) {
  return factoryFunctionNode(routeTree, "createTaskRoutes", name);
}
function surfaceFunctionNode(name: string) {
  return factoryFunctionNode(surfaceTree, "createTaskSurface", name);
}
function bytes(
  node: { start?: number | null; end?: number | null },
  text: string,
) {
  if (node.start == null || node.end == null)
    throw new Error("LIVE_SURFACE_SOURCE_RANGE_MISSING");
  return text.slice(node.start, node.end);
}
const functions = ["openLiveTaskSurface", "publishTasksState"].map((name) =>
  bytes(surfaceFunctionNode(name), surfaceSource),
);
const activity = routeFunctionNode("createLiveChatGptRoute")
  .body.body.filter((node) => node.type === "VariableDeclaration")
  .flatMap((node) => node.declarations)
  .find(
    (node) =>
      node.id.type === "Identifier" && node.id.name === "recordTaskActivity",
  )?.init;
if (!activity) throw new Error("LIVE_SURFACE_ACTIVITY_CALLBACK_MISSING");
const activitySource = bytes(activity, routeSource);

type OpenResult = { status: "opened" | "unreachable" };
type Route = { open(): Promise<OpenResult> };
type Outcome = "opened" | "unreachable" | "rejected";
const taskId = "controlled-thread";
function candidate(
  lifecycle: ProductTaskLifecycle,
  turnId = "turn-one",
): ProductTask {
  return {
    taskId,
    // The re-admission cases below use the conditional Route B identity shape:
    // task/session retain the thread ID, and a new admission has a new turn.
    // Controlled registry admission is not native/provider reachability proof.
    sessionId: taskId,
    turnId,
    label: "Controlled surface",
    provider: "chatgpt",
    requestedModel: "Account default",
    observedModel: null,
    requestedMode: "Account default",
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle,
  };
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((done, fail) => {
    resolve = done;
    reject = fail;
  });
  return { promise, resolve, reject };
}

function host(lifecycle: ProductTaskLifecycle = "idle") {
  const registry = new TestRegistry(5);
  expect(registry.admit(candidate(lifecycle)).status).toBe("admitted");
  const pending = deferred<OpenResult>();
  const originalError = new Error("CONTROLLED_ORIGINAL_SURFACE_REJECTION");
  const originalOutcome = pending.promise.then(
    (value) => ({ status: "fulfilled" as const, value }),
    (error: unknown) => ({ status: "rejected" as const, error }),
  );
  let opens = 0;
  const route: Route = {
    open: () => {
      opens++;
      return pending.promise;
    },
  };
  let onSend: ((channel: string) => void) | undefined;
  const sends: { channel: string; value: unknown }[] = [];
  const persisted: ProductTasksState[] = [];
  const presentation: string[] = [];
  const streamController = new AbortController();
  const pendingCall = { callId: "CONTROLLED_EXISTING_COMPUTER_OBLIGATION" };
  let publish: () => void = () => undefined;
  let saveFails = false;
  const { owner } = remoteOwner({
    registry,
    save: async () => {
      if (saveFails) {
        saveFails = false;
        throw new Error("CONTROLLED_SAVE_FAILURE");
      }
      persisted.push(registry.snapshot());
    },
    ports: { publishTasksState: () => publish() },
  });
  const context = {
    taskId,
    owner,
    taskOf,
    tasksOf,
    liveTaskRoutes: new Map<string, Route>([[taskId, route]]),
    taskSurfaceFailures: new Map([[taskId, "CONTROLLED_SURFACE_FAILURE"]]),
    streamControllers: new Map([[taskId, streamController]]),
    pendingComputer: new Map([[taskId, pendingCall]]),
    quitInProgress: false,
    installedUpdateAdmission: false,
    demoMode: false,
    selectedTaskId: taskId,
    window: {
      webContents: {
        send(channel: string, value: unknown) {
          sends.push({ channel, value });
          onSend?.(channel);
        },
      },
    },
    channels: {
      tasksState: "controlled-tasks",
      taskSurfaceState: runtimeChannels.taskSurfaceState,
    },
    applyLayout: () => presentation.push("layout"),
    focusForLayoutAfterRendererCommit: () => presentation.push("focus-port"),
  };
  Object.assign(context, {
    publishTaskSurfaceStatus: taskSurfaces(surfacePorts(context))
      .publishTaskSurfaceStatus,
  });
  const api = vm.runInNewContext(
    stripTypeScriptTypes(
      // The factory reads the window through a late getter port; main binds
      // it as `() => window`, so the controlled context's window is read at
      // each call, never captured.
      "const currentWindow = () => window;\n" +
        functions.join("\n") +
        "\nconst recordTaskActivity = " +
        activitySource +
        ";\n({open:openLiveTaskSurface, activity:recordTaskActivity, publish:publishTasksState});",
    ),
    admissionFixture(context),
  ) as {
    open(id: string): Promise<boolean>;
    activity(state: "idle" | "running" | "outcome_unknown"): void;
    publish(): void;
  };
  publish = () => api.publish();
  // A write of the task whose save fails: the owner surfaces it as unknown.
  function persistenceFailure(id: string) {
    saveFails = true;
    void owner.observe(owner.ref(id)!, {
      conversation: "https://chatgpt.com/c/controlled",
    });
  }
  function settle(outcome: Outcome) {
    if (outcome === "rejected") pending.reject(originalError);
    else pending.resolve({ status: outcome });
  }
  function clearObservations() {
    sends.length = 0;
    persisted.length = 0;
    presentation.length = 0;
  }
  return {
    api,
    // Every command sent so far has been answered.
    answered: () => owner.saved(),
    // The lifecycle the renderer is shown.
    shown: () => owner.state?.tasks[0]?.lifecycle,
    persistenceFailure,
    context,
    registry,
    route,
    pending,
    originalError,
    originalOutcome,
    settle,
    clearObservations,
    sends,
    persisted,
    presentation,
    streamController,
    pendingCall,
    opens: () => opens,
    onSend: (callback: (channel: string) => void) => {
      onSend = callback;
    },
  };
}

async function expectOriginal(h: ReturnType<typeof host>, outcome: Outcome) {
  const original = await h.originalOutcome;
  if (outcome === "rejected") {
    expect(original.status).toBe("rejected");
    if (original.status === "rejected")
      expect(original.error).toBe(h.originalError);
  } else
    expect(original).toEqual({
      status: "fulfilled",
      value: { status: outcome },
    });
  expect(h.opens()).toBe(1);
}

function surfaceStatuses(h: ReturnType<typeof host>) {
  return h.sends
    .filter((send) => send.channel === runtimeChannels.taskSurfaceState)
    .map((send) => TaskSurfaceStatusSchema.parse(send.value));
}
const failedSurface = {
  taskId,
  state: "failed",
  error: "TASK_SURFACE_UNREACHABLE",
};
function expectPreservedStream(h: ReturnType<typeof host>) {
  expect(h.context.streamControllers.get(taskId)).toBe(h.streamController);
  expect(h.streamController.signal.aborted).toBe(false);
  expect(h.context.pendingComputer.get(taskId)).toBe(h.pendingCall);
}

it.each(
  (
    ["running-activity", "unknown-activity", "persistence-failure"] as const
  ).flatMap((origin) =>
    (["unreachable", "rejected"] as const).map((outcome) => ({
      origin,
      outcome,
    })),
  ),
)(
  "preserves the current $origin obligation after $outcome surface settlement",
  async ({ origin, outcome }) => {
    const h = host();
    const opening = h.api.open(taskId);
    if (origin === "persistence-failure") h.persistenceFailure(taskId);
    else
      h.api.activity(
        origin === "running-activity" ? "running" : "outcome_unknown",
      );
    await h.answered();
    const lifecycle =
      origin === "running-activity" ? "running" : "outcome_unknown";
    expect(h.shown()).toBe(lifecycle);
    // A failed save stores nothing: the task is shown unknown, and the report
    // is stored ahead of the next command about it.
    if (origin === "persistence-failure") {
      expect(h.registry.get(taskId)?.lifecycle).toBe("idle");
      h.clearObservations();
      h.settle(outcome);
      expect(await opening).toBe(false);
      await h.answered();
      await expectOriginal(h, outcome);
      expect(h.shown()).toBe("failed");
      // The owed address, then the failed window.
      expect(h.persisted).toHaveLength(2);
      expect(surfaceStatuses(h)).toEqual([failedSurface]);
      expectPreservedStream(h);
      return;
    }
    if (lifecycle === "outcome_unknown") {
      h.api.activity("idle");
      expect(h.registry.get(taskId)?.lifecycle).toBe("outcome_unknown");
    }
    h.clearObservations();
    h.settle(outcome);
    expect(await opening).toBe(false);
    await h.answered();
    await expectOriginal(h, outcome);
    await h.answered();
    expect(h.registry.get(taskId)?.lifecycle).toBe(lifecycle);
    expect(h.persisted).toHaveLength(0);
    expect(surfaceStatuses(h)).toEqual([failedSurface]);
    expect(h.context.taskSurfaceFailures.get(taskId)).toBe(
      "TASK_SURFACE_UNREACHABLE",
    );
    expectPreservedStream(h);
    // A later explicit controlled load result is separate surface observation,
    // not replay of an UNKNOWN task or a native/provider retry.
    h.route.open = () => Promise.resolve({ status: "opened" });
    expect(await h.api.open(taskId)).toBe(true);
    expect(h.registry.get(taskId)?.lifecycle).toBe(lifecycle);
    expect(h.context.taskSurfaceFailures.has(taskId)).toBe(false);
  },
);

it.each(["opened", "unreachable", "rejected"] as const)(
  "preserves genuine completed activity resolution before %s settlement",
  async (outcome) => {
    const h = host();
    h.api.activity("running");
    const opening = h.api.open(taskId);
    h.api.activity("idle");
    await h.answered();
    expect(h.registry.get(taskId)?.lifecycle).toBe("completed");
    h.clearObservations();
    h.settle(outcome);
    expect(await opening).toBe(outcome === "opened");
    await h.answered();
    await expectOriginal(h, outcome);
    expect(h.registry.get(taskId)?.lifecycle).toBe("completed");
    expect(h.persisted).toHaveLength(0);
    expect(surfaceStatuses(h)).toEqual(
      outcome === "opened"
        ? [{ taskId, state: "ready", error: null }]
        : [failedSurface],
    );
  },
);

it.each(["opened", "unreachable", "rejected"] as const)(
  "retains healthy idle surface %s classification",
  async (outcome) => {
    const h = host();
    const opening = h.api.open(taskId);
    h.settle(outcome);
    expect(await opening).toBe(outcome === "opened");
    await h.answered();
    await expectOriginal(h, outcome);
    expect(h.registry.get(taskId)?.lifecycle).toBe(
      outcome === "opened" ? "idle" : "failed",
    );
    expect(h.persisted).toHaveLength(outcome === "opened" ? 0 : 1);
    expect(h.presentation).toEqual(
      outcome === "opened" ? ["layout", "focus-port"] : [],
    );
  },
);

it("retains healthy failed-to-idle recovery with current shallow-copy registry values", async () => {
  const h = host("failed");
  expect(h.registry.get(taskId)).not.toBe(h.registry.get(taskId));
  const opening = h.api.open(taskId);
  h.registry.rename(taskId, "Updated label");
  h.registry.setPinned(taskId, true);
  h.context.selectedTaskId = "other-task";
  h.settle("opened");
  expect(await opening).toBe(true);
  await h.answered();
  expect(h.registry.get(taskId)).toMatchObject({
    lifecycle: "idle",
    label: "Updated label",
    pinned: true,
  });
  expect(h.persisted).toHaveLength(1);
  expect(h.context.taskSurfaceFailures.has(taskId)).toBe(false);
  expect(h.sends[0]).toMatchObject({
    channel: runtimeChannels.taskSurfaceState,
    value: { taskId, state: "ready", error: null },
  });
  expect(h.presentation).toEqual(["layout", "focus-port"]);
});

it.each(["quitInProgress", "installedUpdateAdmission"] as const)(
  "refuses new surface dispatch while %s holds admission",
  async (flag) => {
    const h = host();
    h.context[flag] = true;
    expect(await h.api.open(taskId)).toBe(false);
    expect(h.opens()).toBe(0);
    expect(h.persisted).toHaveLength(0);
    expect(h.sends).toHaveLength(0);
  },
);

it.each(["route", "task"] as const)(
  "refuses surface dispatch without the current %s owner",
  async (missing) => {
    const h = host();
    if (missing === "route") h.context.liveTaskRoutes.delete(taskId);
    else h.registry.remove(taskId);
    h.settle("opened");
    expect(await h.api.open(taskId)).toBe(false);
    expect(h.opens()).toBe(0);
    expect(h.sends).toHaveLength(0);
    expect(h.presentation).toHaveLength(0);
  },
);

it.each(
  (["removed", "route-replaced", "route-b-readmitted"] as const).flatMap(
    (change) =>
      (["opened", "unreachable", "rejected"] as const).map((outcome) => ({
        change,
        outcome,
      })),
  ),
)(
  "refuses stale $change projection after original $outcome settlement",
  async ({ change, outcome }) => {
    const h = host(outcome === "opened" ? "failed" : "idle");
    const opening = h.api.open(taskId);
    let replacementOpens = 0;
    if (change === "removed") h.registry.remove(taskId);
    else if (change === "route-replaced") {
      h.context.liveTaskRoutes.set(taskId, {
        open: () => {
          replacementOpens++;
          return Promise.resolve({ status: "opened" });
        },
      });
    } else {
      expect(h.registry.remove(taskId)).not.toBeNull();
      expect(
        h.registry.admit(candidate("outcome_unknown", "new-route-b-turn"))
          .status,
      ).toBe("admitted");
    }
    const before = h.registry.snapshot();
    h.settle(outcome);
    expect(await opening).toBe(false);
    await h.answered();
    await expectOriginal(h, outcome);
    expect(h.registry.snapshot()).toEqual(before);
    expect(h.persisted).toHaveLength(0);
    expect(h.sends).toHaveLength(0);
    expect(h.presentation).toHaveLength(0);
    expect(h.context.taskSurfaceFailures.get(taskId)).toBe(
      "CONTROLLED_SURFACE_FAILURE",
    );
    expect(replacementOpens).toBe(0);
  },
);

it("rechecks current route after a synchronous ready publication replaces it", async () => {
  const h = host("failed");
  const opening = h.api.open(taskId);
  h.onSend((channel) => {
    if (channel === runtimeChannels.taskSurfaceState)
      h.context.liveTaskRoutes.delete(taskId);
  });
  h.settle("opened");
  expect(await opening).toBe(false);
  await h.answered();
  expect(h.registry.get(taskId)?.lifecycle).toBe("failed");
  expect(h.persisted).toHaveLength(0);
  expect(h.presentation).toHaveLength(0);
  expect(h.sends).toHaveLength(1);
});

it.each(
  (["running", "outcome_unknown", "completed"] as const).flatMap((lifecycle) =>
    (["unreachable", "rejected"] as const).map((outcome) => ({
      lifecycle,
      outcome,
    })),
  ),
)(
  "publishes a separate $outcome surface failure after ready with current $lifecycle",
  async ({ lifecycle, outcome }) => {
    const h = host();
    const first = h.api.open(taskId);
    h.settle("opened");
    expect(await first).toBe(true);
    expect(surfaceStatuses(h)).toEqual([
      { taskId, state: "ready", error: null },
    ]);
    h.api.activity("running");
    if (lifecycle === "outcome_unknown") h.api.activity("outcome_unknown");
    if (lifecycle === "completed") h.api.activity("idle");
    await h.answered();
    expect(h.registry.get(taskId)?.lifecycle).toBe(lifecycle);
    const next = deferred<OpenResult>();
    const originalError = new Error("CONTROLLED_NEXT_SURFACE_REJECTION");
    let nextOpens = 0;
    h.route.open = () => {
      nextOpens++;
      return next.promise;
    };
    const original = next.promise.then(
      (value) => ({ status: "fulfilled" as const, value }),
      (error: unknown) => ({ status: "rejected" as const, error }),
    );
    h.clearObservations();
    const opening = h.api.open(taskId);
    if (outcome === "rejected") next.reject(originalError);
    else next.resolve({ status: outcome });
    expect(await opening).toBe(false);
    await h.answered();
    const result = await original;
    if (result.status === "rejected") expect(result.error).toBe(originalError);
    else expect(result.value.status).toBe("unreachable");
    expect(nextOpens).toBe(1);
    expect(h.registry.get(taskId)?.lifecycle).toBe(lifecycle);
    expect(surfaceStatuses(h)).toEqual([failedSurface]);
    expect(h.context.taskSurfaceFailures.get(taskId)).toBe(
      "TASK_SURFACE_UNREACHABLE",
    );
    expect(h.persisted).toHaveLength(0);
    expect(h.presentation).toHaveLength(0);
    expectPreservedStream(h);
  },
);

it("rechecks current binding after a failed surface publication withdraws its route", async () => {
  const h = host();
  const opening = h.api.open(taskId);
  h.onSend((channel) => {
    if (channel === runtimeChannels.taskSurfaceState)
      h.context.liveTaskRoutes.delete(taskId);
  });
  h.settle("unreachable");
  expect(await opening).toBe(false);
  await h.answered();
  expect(h.registry.get(taskId)?.lifecycle).toBe("idle");
  expect(h.persisted).toHaveLength(0);
  expect(surfaceStatuses(h)).toEqual([failedSurface]);
  expect(h.context.taskSurfaceFailures.get(taskId)).toBe(
    "TASK_SURFACE_UNREACHABLE",
  );
  expectPreservedStream(h);
});

it.each(
  (["idle", "running", "outcome_unknown", "completed"] as const).flatMap(
    (lifecycle) =>
      (["unreachable", "rejected"] as const).map((outcome) => ({
        lifecycle,
        outcome,
      })),
  ),
)(
  "contains a throwing failed-surface observer for $lifecycle/$outcome",
  async ({ lifecycle, outcome }) => {
    const h = host(lifecycle);
    const opening = h.api.open(taskId);
    const observerError = new Error("CONTROLLED_SURFACE_OBSERVER_FAILURE");
    h.onSend((channel) => {
      if (channel === runtimeChannels.taskSurfaceState) throw observerError;
    });
    h.settle(outcome);
    await expect(opening).resolves.toBe(false);
    await h.answered();
    await expectOriginal(h, outcome);
    expect(h.context.taskSurfaceFailures.get(taskId)).toBe(
      "TASK_SURFACE_UNREACHABLE",
    );
    expect(surfaceStatuses(h)).toEqual([failedSurface]);
    expect(h.registry.get(taskId)?.lifecycle).toBe(
      lifecycle === "idle" ? "failed" : lifecycle,
    );
    expectPreservedStream(h);
  },
);

it.each(["unreachable", "rejected"] as const)(
  "contains a throwing Task projection after classifying %s surface failure",
  async (outcome) => {
    const h = host();
    const opening = h.api.open(taskId);
    h.onSend((channel) => {
      if (channel === "controlled-tasks")
        throw new Error("CONTROLLED_TASK_OBSERVER_FAILURE");
    });
    h.settle(outcome);
    await expect(opening).resolves.toBe(false);
    await h.answered();
    await expectOriginal(h, outcome);
    expect(surfaceStatuses(h)).toEqual([failedSurface]);
    expect(h.context.taskSurfaceFailures.get(taskId)).toBe(
      "TASK_SURFACE_UNREACHABLE",
    );
    expect(h.registry.get(taskId)?.lifecycle).toBe("failed");
    // The failure is stored before anything is published, so the observer's
    // fault cannot interrupt the save.
    expect(h.persisted).toHaveLength(1);
    expectPreservedStream(h);
  },
);
