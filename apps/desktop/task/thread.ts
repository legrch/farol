import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { createCodexContextController } from "../provider/context";
import type { TaskOwner } from "./owner";
import { createTaskLifecycle } from "../runtime/lifecycle";
import { createContextHost, type ContextHostPorts } from "./context";
import { removeAgentInput } from "./input";

// What a task's close takes with it, and the context host that an earlier
// version's private context is removed through. The surrounding assembly lends
// their owners; nothing here starts a process.

export type ThreadAssemblyPorts = Omit<
  ContextHostPorts,
  "createCodexContextController"
> &
  Readonly<{
    owner: Pick<TaskOwner, "close" | "steps">;
    liveTaskRoutes: Map<string, ChatGptRoute>;
    // Where an earlier version kept the inputs of its Agents.
    agentInputs: () => string;
  }>;

export function assembleTaskThread(ports: ThreadAssemblyPorts) {
  const { contextModel, owner, liveTaskRoutes } = ports;

  // The last fence recovery is read by main through the cell the owner exposes.
  const contextHost = createContextHost({
    contextOwnerId: ports.contextOwnerId,
    contextProviderProfileId: ports.contextProviderProfileId,
    contextModel,
    owner,
    tasksLoaded: ports.tasksLoaded,
    publishTasksState: ports.publishTasksState,
    connectContextSession: ports.connectContextSession,
    observeLaunch: ports.observeLaunch,
    createCodexContextController,
  });

  const taskLifecycle = createTaskLifecycle({
    steps: (query) => owner.steps(query),
    removeTask: async (taskId) => {
      const task = owner.ref(taskId);
      if (!task) return { status: "refused", code: "TASK_NOT_FOUND" };
      const removed = await owner.close(task);
      if (removed.status === "done")
        await removeAgentInput(ports.agentInputs(), taskId);
      return removed;
    },
    deleteContext: async (taskId) => {
      // Without Go's context owner nothing shows the context is gone.
      const controller = await contextHost.contextOfClosedTask();
      return controller ? controller.delete(taskId, contextModel) : "failed";
    },
    disposeRoute: (taskId) => {
      const route = liveTaskRoutes.get(taskId);
      liveTaskRoutes.delete(taskId);
      route?.dispose();
    },
  });

  return { contextHost, taskLifecycle };
}
