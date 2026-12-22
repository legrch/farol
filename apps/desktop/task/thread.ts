import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { createCodexContextController } from "../../../src/apps/desktop/codex-context-runtime";
import type { LiveTaskRegistry } from "../../../src/apps/desktop/live-task-registry";
import {
  startRouteBRuntime,
  type RouteBTaskSurfaces,
} from "../../../src/apps/desktop/route-b-runtime";
import { createRouteBTaskLifecycle } from "../../../src/apps/desktop/route-b-task-lifecycle";
import { deleteTaskContext } from "../../../src/apps/desktop/task-context-cleanup";
import type { TaskMutationGate } from "../../../src/apps/desktop/task-mutation-gate";
import type { ProductTask } from "../../../src/modules/chat/contract/product-task";
import type { agentCells, taskCells } from "../host/state";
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
  | "persistLiveTaskState"
  | "publishTasksState"
  | "openLiveTaskSurface"
  | "createLiveChatGptRoute"
  | "createContextSummaryFallbackRoute"
> &
  Readonly<{
    taskMutations: TaskMutationGate;
    liveTaskRegistry: LiveTaskRegistry;
    liveTaskRoutes: Map<string, ChatGptRoute>;
    liveTaskConversationUrls: Map<string, string | null>;
    taskState: ReturnType<typeof taskCells>;
    agent: ReturnType<typeof agentCells>;
    markRunning: (taskId: string) => Promise<boolean>;
    admissionReady: () => boolean;
    setLiveTaskLifecycle: (
      taskId: string,
      lifecycle: ProductTask["lifecycle"],
    ) => void;
  }>;

export function assembleTaskThread(ports: ThreadAssemblyPorts) {
  const {
    statePaths,
    contextOwnerId,
    contextProviderProfileId,
    contextModel,
    taskMutations,
    liveTaskRegistry,
    liveTaskRoutes,
    liveTaskConversationUrls,
    taskState,
    agent,
    persistLiveTaskState,
    publishTasksState,
    openLiveTaskSurface,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
  } = ports;

  const routeBTaskLifecycle = createRouteBTaskLifecycle({
    owns: (taskId) => contextHost.routeB.get()?.owns(taskId) ?? false,
    existingSurface: (taskId) => liveTaskRoutes.get(taskId) ?? null,
    beginTurn: (taskId) => liveTaskRoutes.get(taskId)?.admitRouteBTurn(),
    liveTask: (taskId) => liveTaskRegistry.get(taskId) !== null,
    markRunning: ports.markRunning,
    mutationInFlight: () => taskMutations.inFlight(),
    admissionReady: ports.admissionReady,
    admitTask: (threadId) => contextHost.admitRouteBTask(threadId),
    removeAgentInput: async (taskId) => {
      await agent.store.get()?.remove(taskId);
    },
    snapshotTasks: () => liveTaskRegistry.snapshot(),
    removeTask: (taskId) => liveTaskRegistry.remove(taskId) !== null,
    rollbackTasks: (before, mutated) =>
      liveTaskRegistry.rollback(before, mutated),
    persist: () => persistLiveTaskState(),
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
      liveTaskConversationUrls.delete(taskId);
      routeBTurns.forget(taskId);
      route?.dispose();
    },
  });

  // Each admitted turn of a Codex host thread is told apart, so a turn's end
  // and a Cancel of that turn settle the task in one order whichever comes
  // first.
  const routeBTurns = createTurnLifecycle({
    surfaceFor: (threadId) => routeBTaskLifecycle.surfaceFor(threadId),
    apply: (threadId, lifecycle) => {
      ports.setLiveTaskLifecycle(threadId, lifecycle);
    },
    epoch: (taskId) => liveTaskRoutes.get(taskId)?.pageTurnEpoch() ?? null,
    endAdmission: (taskId) => liveTaskRoutes.get(taskId)?.endRouteBAdmission(),
    inFlight: (taskId, value) => {
      if (liveTaskRegistry.setTurnInFlight(taskId, value)) publishTasksState();
    },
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
    liveTaskRegistry,
    liveTaskRoutes,
    liveTaskConversationUrls,
    liveTaskStore: taskState.store.get,
    liveTaskRegistryRestored: taskState.registryRestored.get,
    routeBTaskSurfaces,
    callerRelay: ports.callerRelay,
    persistLiveTaskState,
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
