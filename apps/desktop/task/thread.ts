import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import type { TaskOwner } from "./owner";
import { createTaskLifecycle } from "../runtime/lifecycle";
import { removeAgentInput } from "./input";

// What a task's close takes with it, an earlier version's private context
// included. The surrounding assembly lends their owners; nothing here starts a
// process.

export type ThreadAssemblyPorts = Readonly<{
  owner: Pick<TaskOwner, "close" | "steps" | "ref" | "deleteContext">;
  liveTaskRoutes: Map<string, ChatGptRoute>;
  // Where an earlier version kept the inputs of its Agents.
  agentInputs: () => string;
}>;

export function assembleTaskThread(ports: ThreadAssemblyPorts) {
  const { owner, liveTaskRoutes } = ports;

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
    deleteContext: (taskId) => owner.deleteContext(taskId),
    disposeRoute: (taskId) => {
      const route = liveTaskRoutes.get(taskId);
      liveTaskRoutes.delete(taskId);
      route?.dispose();
    },
  });

  return { taskLifecycle };
}
