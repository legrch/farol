import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import type { RouteTurnOwner } from "../provider/owner";
import {
  taskContextView,
  type CodexContextController,
  type CodexContextControllerOptions,
  type ContextFence,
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
import type { startSavedChatBridge } from "../../../src/apps/desktop/saved-chat-bridge";
import type { SummaryFenceRecovery } from "../recovery/fence";
import type { ChatSessionRestored } from "../bridge/wire";
import { createCell } from "../host/cell";

// The Route B and context-controller host: the page of a Codex host thread's
// first turn, the private context controller with the connector's execution
// fence, the Route B runtime and the restart reconciliation that brings the
// fence in line with Go's context store before any work is admitted.
// The controller, the fence, the last fence recovery and the runtime are read
// or written by main as well (Quit closes the runtime, the connector start
// reads the recovery, the bridge and the task cleanup read the fence), so the
// owner exposes them as cells and main reads and writes through them at the
// same places it always did. Main keeps every other owner; each `let` there is
// a late getter here, and the concrete constructors are ports.

// What a summary's fence, the context controller and the saved-chat bridge
// each need from the connector's execution fence.
export type ExecutionFence = ContextFence &
  Readonly<{
    acquireAdmission: Parameters<typeof startSavedChatBridge>[1];
  }>;

export type ContextHostPorts = Readonly<{
  statePaths: () => Readonly<{
    state: string;
    summaryFenceRecovery: string;
    secureMcpLaunch: string;
  }>;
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
  createExecutionFence: (root: string) => ExecutionFence;
  createCodexContextController: typeof createCodexContextController;
  startRouteBRuntime: typeof startRouteBRuntime;
}>;

export function createContextHost(ports: ContextHostPorts) {
  const {
    statePaths,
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
    createExecutionFence,
    createCodexContextController,
    startRouteBRuntime,
  } = ports;

  const contextController = createCell<CodexContextController | null>(null);
  // The connector's execution fence for summary-only phases, shared with the
  // MCP process through the launch root; it exists once the controller does.
  const executionFence = createCell<ExecutionFence | null>(null);
  // What the last start's fence recovery concluded; the Computer connector is
  // not started while it holds nothing (or never ran).
  const summaryFenceRecovery = createCell<SummaryFenceRecovery | null>(null);
  const routeBRuntime = createCell<RouteBRuntime | null>(null);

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

  // What the start did with the connector's execution fence, kept privately
  // for diagnostics: whether the store was read and how many summaries it
  // still holds as possibly running.
  async function recordSummaryFenceRecovery(
    recovery: SummaryFenceRecovery,
  ): Promise<void> {
    const file = statePaths().summaryFenceRecovery;
    await mkdir(path.dirname(file), { recursive: true, mode: 0o700 });
    await writeFile(
      file,
      `${JSON.stringify({ schema: 1, at: new Date().toISOString(), ...recovery })}\n`,
      { mode: 0o600 },
    );
  }

  async function initializeRouteBRuntime(): Promise<void> {
    const controller = contextController.get();
    if (!controller || routeBRuntime.get()) return;
    const relay = callerRelay();
    try {
      routeBRuntime.set(
        await startRouteBRuntime({
          stateRoot: statePaths().state,
          owner: routeTurnOwner(),
          surfaces: routeBTaskSurfaces,
          ready: writable,
          compaction: controller.continuity,
          ...(relay ? { relay } : {}),
        }),
      );
    } catch {
      // Route B stays unavailable; ordinary Browser tasks are unaffected.
      routeBRuntime.set(null);
    }
  }

  async function initializeCodexContextController(): Promise<void> {
    // While a summary-only phase runs, the connector's Computer tools are
    // fenced through the launch root its MCP process reads. A summary a crash
    // interrupted may still be running on its page, so the fence a previous
    // process raised is never cleared here: reconcileContextAfterRestart has
    // Go bring it in line with its context store before any work is admitted.
    const fence = createExecutionFence(statePaths().secureMcpLaunch);
    executionFence.set(fence);
    contextController.set(
      await createCodexContextController({
        ownerId: contextOwnerId,
        providerProfileId: contextProviderProfileId,
        connect: connectContextSession,
        liveTask: (taskId) => owner.ref(taskId) !== null,
        fence,
        summaryRoutes: {
          retained: (task) => liveTaskRoutes.get(task.taskId) ?? null,
          createFallback: createContextSummaryFallbackRoute,
          recoverFallback: createContextSummaryFallbackRoute,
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
    const recovered = fenceRecovery(answer.value);
    summaryFenceRecovery.set(recovered);
    await recordSummaryFenceRecovery(recovered).catch(() => undefined);
  }

  return {
    controller: contextController,
    fence: executionFence,
    recovery: summaryFenceRecovery,
    routeB: routeBRuntime,
    openRouteBTask,
    initializeCodexContextController,
    reconcileContextAfterRestart,
    initializeRouteBRuntime,
  };
}
