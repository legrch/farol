import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { createCodexContextController } from "../provider/context";
import { FIRST_TURN_EPOCH, type TaskOwner } from "./owner";
import { startRouteBRuntime, type RouteBTaskSurfaces } from "../runtime/route";
import { createRouteBTaskLifecycle } from "../runtime/lifecycle";
import { deleteTaskContext } from "./cleanup";
import type { TaskMutationGate } from "./gate";
import type { agentCells } from "../host/state";
import { createContextHost, type ContextHostPorts } from "./context";
import { createTurnLifecycle } from "./turns";

// The Codex host thread side of the task state: the Route B task lifecycle, the
// turn lifecycle that settles its turns and the context host, built in the
// order each one reads the previous. The surrounding assembly lends their
// owners; nothing here starts a process or touches a file.

export type ThreadAssemblyPorts = Pick<
  ContextHostPorts,
  | "statePaths"
  | "contextOwnerId"
  | "contextProviderProfileId"
  | "contextModel"
  | "callerRelay"
  | "createExecutionFence"
  | "publishTasksState"
  | "openLiveTaskSurface"
  | "createLiveChatGptRoute"
  | "createContextSummaryFallbackRoute"
> &
  Readonly<{
    taskMutations: TaskMutationGate;
    owner: Pick<
      TaskOwner,
      | "state"
      | "ref"
      | "admit"
      | "begin"
      | "launch"
      | "settle"
      | "observe"
      | "close"
    >;
    tasksLoaded: () => boolean;
    writable: () => boolean;
    liveTaskRoutes: Map<string, ChatGptRoute>;
    agent: ReturnType<typeof agentCells>;
    admissionReady: () => boolean;
  }>;

export function assembleTaskThread(ports: ThreadAssemblyPorts) {
  const {
    statePaths,
    contextOwnerId,
    contextProviderProfileId,
    contextModel,
    taskMutations,
    owner,
    tasksLoaded,
    liveTaskRoutes,
    agent,
    publishTasksState,
    openLiveTaskSurface,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
  } = ports;

  // The epoch each thread's latest admission took. A turn is launched and ended
  // under it: Quit may have disposed its route by then, and Go refuses any other
  // epoch.
  const admitted = new Map<string, number>();

  const routeBTaskLifecycle = createRouteBTaskLifecycle({
    owns: (taskId) => contextHost.routeB.get()?.owns(taskId) ?? false,
    existingSurface: (taskId) => liveTaskRoutes.get(taskId) ?? null,
    beginTurn: (taskId) => liveTaskRoutes.get(taskId)?.admitRouteBTurn(),
    writable: ports.writable,
    liveTask: (taskId) => owner.ref(taskId) !== null,
    // A mark that is not done stops the turn, one that was not saved included:
    // Go launches only a turn it marked.
    markRunning: async (taskId) => {
      const task = owner.ref(taskId);
      const epoch = liveTaskRoutes.get(taskId)?.pageTurnEpoch() ?? 0;
      if (!task) return true;
      admitted.set(taskId, epoch);
      const begun = await owner.begin(task, epoch);
      return begun.status === "done" || begun.code === "TASK_NOT_FOUND";
    },
    mutationInFlight: () => taskMutations.inFlight(),
    admissionReady: ports.admissionReady,
    admitTask: (threadId) => {
      admitted.set(threadId, FIRST_TURN_EPOCH);
      return contextHost.admitRouteBTask(threadId);
    },
    removeAgentInput: async (taskId) => {
      await agent.store.get()?.remove(taskId);
    },
    removeTask: (taskId) => {
      const task = owner.ref(taskId);
      return task
        ? owner.close(task)
        : Promise.resolve({ status: "refused", code: "TASK_NOT_FOUND" });
    },
    deleteContext: (taskId) => {
      const controller = contextHost.controller.get();
      return controller
        ? deleteTaskContext(
            controller.store,
            contextHost.binding(taskId),
            contextHost.fence.get() ?? undefined,
          )
        : Promise.resolve("none");
    },
    disposeRoute: (taskId) => {
      const route = liveTaskRoutes.get(taskId);
      liveTaskRoutes.delete(taskId);
      route?.dispose();
    },
  });

  // Each admitted turn of a Codex host thread is told apart, so a turn's end
  // and a Cancel of that turn settle the task in one order whichever comes
  // first.
  const routeBTurns = createTurnLifecycle({
    surfaceFor: (threadId) => routeBTaskLifecycle.surfaceFor(threadId),
    owner,
    epoch: (taskId) => admitted.get(taskId) ?? null,
    ended: (taskId) => admitted.delete(taskId),
    endAdmission: (taskId) => liveTaskRoutes.get(taskId)?.endRouteBAdmission(),
  });
  const routeBTaskSurfaces: RouteBTaskSurfaces = {
    surfaceFor: (threadId) => routeBTurns.surfaces.surfaceFor(threadId),
    settled: (threadId, state) =>
      routeBTurns.surfaces.settled?.(threadId, state),
  };

  // The context controller, its execution fence, the last fence recovery and
  // the Route B runtime own their handles; main reads and clears them through
  // the cells the owner exposes.
  const contextHost = createContextHost({
    statePaths,
    contextOwnerId,
    contextProviderProfileId,
    contextModel,
    taskMutations,
    owner,
    tasksLoaded,
    writable: ports.writable,
    liveTaskRoutes,
    routeBTaskSurfaces,
    callerRelay: ports.callerRelay,
    publishTasksState,
    openLiveTaskSurface,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
    createExecutionFence: ports.createExecutionFence,
    createCodexContextController,
    startRouteBRuntime,
  });

  return { contextHost, routeBTaskLifecycle, routeBTurns };
}
