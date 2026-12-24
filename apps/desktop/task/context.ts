import { isDeepStrictEqual } from "node:util";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { disposeEach } from "../chat/dispose";
import type { RouteTurnOwner } from "../provider/owner";
import {
  taskContextView,
  type CodexContextController,
  type CodexContextControllerOptions,
  type createCodexContextController,
} from "../provider/context";
import { taskOf, tasksOf, type TaskOwner } from "./owner";
import type {
  RouteBRuntime,
  RouteBSurfaceAdmission,
  RouteBTaskClaim,
  RouteBTaskSurfaces,
  RouteBToolRelay,
  startRouteBRuntime,
} from "../runtime/route";
import type { SummaryFenceRecovery } from "../recovery/fence";
import type { ChatSessionRestored } from "../bridge/wire";
import { createCell } from "../host/cell";
import { failure } from "../../../src/pkg/kernel/domain/result";
import type { CodexChatGptCompaction } from "../provider/chatgpt";
import type { ContextSummaryRoute } from "../chat/summary";

// The Route B and context-controller host: the page of a Codex host thread's
// first turn, the private context controller, the Route B runtime and the
// restart reconciliation in which Go brings the execution fence in line with its
// context store before any work is admitted.
// The controller, the last fence recovery and the runtime are read
// or written by main as well (Quit closes the runtime, the connector start
// reads the recovery, the bridge reads the controller), so the
// owner exposes them as cells and main reads and writes through them at the
// same places it always did. Main keeps every other owner; each `let` there is
// a late getter here, and the concrete constructors are ports.

export type ContextHostPorts = Readonly<{
  contextOwnerId: string;
  contextProviderProfileId: string;
  contextModel: string;
  owner: Pick<TaskOwner, "state" | "ref" | "read" | "observe">;
  // The stored tasks were read, so a task that is not held is gone.
  tasksLoaded: () => boolean;
  // The tasks are open, so a turn's task could be stored.
  writable: () => boolean;
  liveTaskRoutes: Map<string, ChatGptRoute>;
  routeBTaskSurfaces: RouteBTaskSurfaces;
  // The owner of the runtime's turns, asked for as the runtime starts.
  routeTurnOwner: () => RouteTurnOwner;
  callerRelay: () => RouteBToolRelay | null;
  publishTasksState: () => void;
  openLiveTaskSurface: (taskId: string) => Promise<boolean>;
  createLiveChatGptRoute: (
    taskId: string,
    label: string,
    initialUrl?: string,
  ) => ChatGptRoute;
  createContextSummaryFallbackRoute: (
    task: Readonly<{ taskId: string }>,
    recoveredConversationUrl?: string,
  ) => ChatGptRoute;
  // The bridge to Go's context owner; null without a Go core.
  connectContextSession: CodexContextControllerOptions["connect"];
  // Go's launch root as it stands; null without a Go core.
  observeLaunch: () => Promise<Readonly<{ fenced: boolean }>> | null;
  createCodexContextController: typeof createCodexContextController;
  startRouteBRuntime: typeof startRouteBRuntime;
}>;

export function createContextHost(ports: ContextHostPorts) {
  const {
    contextOwnerId,
    contextProviderProfileId,
    contextModel,
    owner,
    tasksLoaded,
    writable,
    liveTaskRoutes,
    routeBTaskSurfaces,
    routeTurnOwner,
    callerRelay,
    publishTasksState,
    openLiveTaskSurface,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
    connectContextSession,
    observeLaunch,
    createCodexContextController,
    startRouteBRuntime,
  } = ports;

  const contextController = createCell<CodexContextController | null>(null);
  // What the last start's fence recovery concluded; the Computer connector is
  // not started while it holds nothing (or never ran).
  const summaryFenceRecovery = createCell<SummaryFenceRecovery | null>(null);
  const routeBRuntime = createCell<RouteBRuntime | null>(null);

  // The summary pages that still run, by task, each with the start of the
  // controller that asked for it: a page runs on when the core it was asked by
  // has ended.
  const summaryPages = new Map<string, Set<Readonly<{ start: number }>>>();
  let controllerStarts = 0;
  // The pages opened for a summary alone. Their core asks for their end.
  const fallbacks = new Set<Pick<ChatGptRoute, "dispose">>();

  async function whilePageRuns<T>(
    taskId: string,
    start: number,
    page: Promise<T>,
  ): Promise<T> {
    const pages = summaryPages.get(taskId) ?? new Set();
    const running = { start };
    summaryPages.set(taskId, pages.add(running));
    try {
      return await page;
    } finally {
      pages.delete(running);
      if (pages.size === 0) summaryPages.delete(taskId);
    }
  }

  function summaryRoute(
    taskId: string,
    start: number,
    route: ChatGptRoute,
  ): ContextSummaryRoute {
    return {
      runReadonlyTask: (...input) =>
        whilePageRuns(taskId, start, route.runReadonlyTask(...input)),
      observeReadonlyTask: (input) =>
        whilePageRuns(taskId, start, route.observeReadonlyTask(input)),
      currentConversationUrl: () => route.currentConversationUrl(),
      retainedConversationUrl: () => route.retainedConversationUrl(),
      resetConversation: () => route.resetConversation(),
      dispose: () => route.dispose(),
    };
  }

  // Whether a summary page of a controller before the current one still runs
  // for the task. One of the current controller is its own core's to hold.
  const leftSummary = (taskId: string): boolean =>
    [...(summaryPages.get(taskId) ?? [])].some(
      ({ start }) => start < controllerStarts,
    );

  // The claim of a Codex host thread's first turn admitted its task in Go; here
  // it gets what a new Browser task gets: a route and an opened surface.
  async function openRouteBTask(
    threadId: string,
    claim: RouteBTaskClaim,
  ): Promise<RouteBSurfaceAdmission> {
    await owner.read();
    const task = taskOf(owner, threadId);
    // Nothing is built for a task that cannot be read, or for one that another
    // admission made.
    if (!task || owner.ref(threadId)?.turnId !== claim.admission) {
      return { ok: false, code: "TASK_STATE_UNAVAILABLE" };
    }
    const route = createLiveChatGptRoute(task.taskId, task.label);
    // Farol submits this thread's turns, so a Cancel binds the turn. The route
    // is Route B, and its epoch advanced, before anything opens a page: not
    // from its creation.
    route.admitRouteBTurn(claim.epoch);
    liveTaskRoutes.set(task.taskId, route);
    publishTasksState();
    if (!(await openLiveTaskSurface(task.taskId))) {
      return { ok: false, code: "TASK_SURFACE_UNREACHABLE" };
    }
    return { ok: true, surface: route };
  }

  // The runtime outlives a Go core and each core has its own controller, so the
  // controller is read at each call. Without one a call answers as for a core
  // that did not.
  const compaction: CodexChatGptCompaction = {
    compact: async (input) =>
      contextController.get()?.continuity.compact(input) ??
      failure("FAROL_COMPACTION_STATE_FAILED"),
    prepareTurn: async (input) =>
      contextController.get()?.continuity.prepareTurn(input) ??
      failure("FAROL_COMPACTION_RECONCILIATION_FAILED"),
  };

  async function initializeRouteBRuntime(): Promise<void> {
    if (!contextController.get() || routeBRuntime.get()) return;
    const relay = callerRelay();
    try {
      routeBRuntime.set(
        await startRouteBRuntime({
          owner: routeTurnOwner(),
          surfaces: routeBTaskSurfaces,
          ready: writable,
          compaction,
          ...(relay ? { relay } : {}),
        }),
      );
    } catch {
      // Route B stays unavailable; ordinary Browser tasks are unaffected.
      routeBRuntime.set(null);
    }
  }

  // A record may stand wherever Go does not say that none does.
  async function fenceRecorded(): Promise<boolean> {
    try {
      return (await observeLaunch())?.fenced !== false;
    } catch {
      return true;
    }
  }

  // With the model route off and no record in the fence there is nothing to
  // reconcile, so the store is not opened: what an earlier run left in it is
  // neither read nor changed.
  let openedForClose: Promise<unknown> | null = null;
  function leaveContextStore(): void {
    contextController.set(null);
    openedForClose = null;
    summaryFenceRecovery.set({ status: "untouched" });
  }

  // The context owner a closed task is deleted through. A store this launch
  // left alone is opened for it, once: what the task held there goes with it.
  async function contextOfClosedTask(): Promise<CodexContextController | null> {
    if (
      !contextController.get() &&
      summaryFenceRecovery.get()?.status === "untouched"
    ) {
      await (openedForClose ??= initializeCodexContextController().catch(
        () => undefined,
      ));
    }
    return contextController.get();
  }

  async function initializeCodexContextController(): Promise<void> {
    // While a summary-only phase runs, Go fences the connector's Computer
    // tools. A summary a crash interrupted may still be running on its page, so
    // the fence a previous run raised is never cleared here:
    // reconcileContextAfterRestart has Go bring it in line with its context
    // store before any work is admitted.
    const start = (controllerStarts += 1);
    const fallback = (task: Readonly<{ taskId: string }>, url?: string) => {
      const route = createContextSummaryFallbackRoute(task, url);
      fallbacks.add(route);
      return {
        ...summaryRoute(task.taskId, start, route),
        dispose: () => {
          fallbacks.delete(route);
          route.dispose();
        },
      };
    };
    contextController.set(
      await createCodexContextController({
        ownerId: contextOwnerId,
        providerProfileId: contextProviderProfileId,
        connect: connectContextSession,
        liveTask: (taskId) => owner.ref(taskId) !== null,
        summaryRoutes: {
          retained: (task) => {
            const route = liveTaskRoutes.get(task.taskId);
            return route ? summaryRoute(task.taskId, start, route) : null;
          },
          createFallback: fallback,
          recoverFallback: fallback,
          forget: async (task) => {
            const ref = owner.ref(task.taskId);
            // A task that is gone keeps no address.
            if (!ref) return true;
            const written = await owner.observe(ref, { conversation: null });
            return written.status === "done";
          },
        },
        onContextView: async (taskId, context) => {
          const ref = owner.ref(taskId);
          // A task that is gone has nothing to show.
          if (!ref) return;
          const written = await owner.observe(ref, { context });
          if (written.status === "done") publishTasksState();
        },
      }),
    );
  }

  // The core that opened these pages is gone and its request for their end never
  // comes. Its fence is not known to hold either, until the next one said so.
  function forgetController(): void {
    summaryFenceRecovery.set(null);
    const pages = [...fallbacks];
    fallbacks.clear();
    disposeEach(pages);
  }

  function fenceRecovery(restored: ChatSessionRestored): SummaryFenceRecovery {
    if (restored.status === "reconciled") {
      return { status: "reconciled", unresolved: restored.unresolved };
    }
    return restored.code === "CONTEXT_TASK_UNREADABLE" ||
      restored.code === "CONTEXT_STORE_UNREADABLE"
      ? { status: "kept", code: restored.code }
      : {
          status: "kept",
          code: "EXECUTION_FENCE_UNRECONCILED",
          held: restored.held,
        };
  }

  // Before Route B or IPC can admit work, Go brings its context store, the
  // execution fence and what each restored task shows in line with another.
  // A summary a crash interrupted may still be running on its page: only an
  // operation the store proves over, or a task the owner ended, loses its
  // fence. An answer that did not come proves nothing, and the connector then
  // stays closed.
  async function reconcileContextAfterRestart(): Promise<void> {
    const controller = contextController.get();
    if (!controller) return;
    // Each task is named before the store is read, so that what was read for
    // one cannot be written to another.
    const restored = tasksOf(owner).tasks.map((task) => task.taskId);
    const refs = new Map(restored.map((id) => [id, owner.ref(id)]));
    // Context a closed task left behind is removed only when the registry was
    // really read; an unreadable registry sweeps nothing.
    const answer = await controller.restore(
      restored,
      tasksLoaded(),
      contextModel,
    );
    const views = new Map(
      answer.status === "done"
        ? answer.value.views.map((view) => [view.task, taskContextView(view)])
        : [],
    );
    // Each context that changed is saved on its own.
    const written = [];
    for (const taskId of restored) {
      const current = taskOf(owner, taskId)?.context ?? null;
      // What Go could not say is never shown as the stale copy.
      const context =
        answer.status === "done"
          ? (views.get(taskId) ?? null)
          : current && {
              epoch: current.epoch,
              phase: "blocked" as const,
              source: null,
              code: "CONTEXT_STATE_UNREADABLE",
            };
      const ref = refs.get(taskId);
      if (!ref || isDeepStrictEqual(current, context)) continue;
      written.push(owner.observe(ref, { context }));
    }
    // A save that failed leaves the stored context shown and is not repeated:
    // the next start reads the store again.
    const answers = await Promise.all(written);
    if (answers.some((saved) => saved.status !== "refused")) {
      publishTasksState();
    }
    if (answer.status !== "done") return;
    // Go keeps the record of it in the state directory.
    summaryFenceRecovery.set(fenceRecovery(answer.value));
  }

  return {
    controller: contextController,
    recovery: summaryFenceRecovery,
    routeB: routeBRuntime,
    leftSummary,
    openRouteBTask,
    forgetController,
    fenceRecorded,
    leaveContextStore,
    contextOfClosedTask,
    initializeCodexContextController,
    reconcileContextAfterRestart,
    initializeRouteBRuntime,
  };
}
