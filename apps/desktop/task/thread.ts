import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { createCodexContextController } from "../provider/context";
import type { TaskOwner } from "./owner";
import { startRouteBRuntime } from "../runtime/route";
import { createRouteBTaskLifecycle } from "../runtime/lifecycle";
import type { TaskMutationGate } from "./gate";
import type { agentCells } from "../host/state";
import { createContextHost, type ContextHostPorts } from "./context";
import { createRouteTurns, type RouteTurnsPorts } from "./turns";

// The Codex host thread side of the task state: the Route B task lifecycle, the
// turns Go decides and the context host, built in the order each one reads the
// previous. The surrounding assembly lends their owners; nothing here starts a
// process or touches a file.

export type ThreadAssemblyPorts = Pick<
  ContextHostPorts,
  | "contextOwnerId"
  | "contextProviderProfileId"
  | "contextModel"
  | "callerRelay"
  | "publishTasksState"
  | "openLiveTaskSurface"
  | "createLiveChatGptRoute"
  | "createContextSummaryFallbackRoute"
  | "connectContextSession"
> &
  Readonly<{
    taskMutations: TaskMutationGate;
    owner: Pick<
      TaskOwner,
      "state" | "ref" | "read" | "observe" | "close" | "steps"
    >;
    // The one bridge to Go's Route B turns; null while there is no Go core.
    connectRouteTurns: RouteTurnsPorts["connect"];
    // Go may have changed the tasks: read them again and publish.
    tasksChanged: () => void;
    tasksLoaded: () => boolean;
    writable: () => boolean;
    liveTaskRoutes: Map<string, ChatGptRoute>;
    agent: ReturnType<typeof agentCells>;
    admissionReady: () => boolean;
  }>;

export function assembleTaskThread(ports: ThreadAssemblyPorts) {
  const {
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
    connectContextSession,
  } = ports;

  const routeBTaskLifecycle = createRouteBTaskLifecycle({
    owns: (taskId) => contextHost.routeB.get()?.owns(taskId) ?? false,
    existingSurface: (taskId) => liveTaskRoutes.get(taskId) ?? null,
    holdsTask: (taskId) => owner.ref(taskId) !== null,
    beginTurn: (taskId, epoch) =>
      liveTaskRoutes.get(taskId)?.admitRouteBTurn(epoch),
    endTurn: (taskId) => liveTaskRoutes.get(taskId)?.endRouteBAdmission(),
    writable: ports.writable,
    steps: (query) => owner.steps(query),
    holdMutations: () => taskMutations.tryEnter(),
    admissionReady: ports.admissionReady,
    openTask: (threadId, claim) => contextHost.openRouteBTask(threadId, claim),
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
      // A store this launch left alone keeps what it holds.
      if (contextHost.recovery.get()?.status === "untouched") {
        return Promise.resolve("none");
      }
      // Without Go's context owner nothing shows the context is gone.
      const controller = contextHost.controller.get();
      return controller
        ? controller.delete(taskId, contextModel)
        : Promise.resolve("failed");
    },
    disposeRoute: (taskId) => {
      const route = liveTaskRoutes.get(taskId);
      liveTaskRoutes.delete(taskId);
      route?.dispose();
    },
  });

  // Go decides each turn of a Codex host thread and asks this process to stop
  // the page of one it cancels, on the route that runs it.
  const routeTurns = createRouteTurns({
    connect: ports.connectRouteTurns,
    closeUnderWay: (thread) => routeBTaskLifecycle.closeUnderWay(thread),
    leftSummary: (thread) => contextHost.leftSummary(thread),
    desktop: {
      stop: async (thread, epoch, bound) =>
        (await liveTaskRoutes
          .get(thread)
          ?.cancelActiveTask({ owner: epoch }, bound)) ?? "outcome_unknown",
      tasksChanged: ports.tasksChanged,
    },
  });

  // The context controller, its execution fence, the last fence recovery and
  // the Route B runtime own their handles; main reads and clears them through
  // the cells the owner exposes.
  const contextHost = createContextHost({
    contextOwnerId,
    contextProviderProfileId,
    contextModel,
    owner,
    tasksLoaded,
    writable: ports.writable,
    liveTaskRoutes,
    routeBTaskSurfaces: routeBTaskLifecycle,
    routeTurnOwner: routeTurns.owner,
    callerRelay: ports.callerRelay,
    publishTasksState,
    openLiveTaskSurface,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
    connectContextSession,
    createCodexContextController,
    startRouteBRuntime,
  });

  return {
    // Main also moves the turns to a Go core that replaced another, once the
    // context controller is that core's; the runtime keeps its address and
    // token.
    contextHost: { ...contextHost, replaceRouteTurns: routeTurns.replace },
    routeBTaskLifecycle,
    routeTurns,
  };
}
