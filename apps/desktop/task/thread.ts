import type { ChatGptRoute } from "../chatgpt/route";
import type { TaskOwner } from "./owner";
import { createTaskLifecycle } from "../runtime/lifecycle";

export type ThreadAssemblyPorts = Readonly<{
  owner: Pick<TaskOwner, "close" | "steps" | "ref" | "deleteContext">;
  liveTaskRoutes: Map<string, ChatGptRoute>;
}>;

export function assembleTaskThread(ports: ThreadAssemblyPorts) {
  const { owner, liveTaskRoutes } = ports;

  const taskLifecycle = createTaskLifecycle({
    steps: (query) => owner.steps(query),
    removeTask: async (taskId) => {
      const task = owner.ref(taskId);
      if (!task) return { status: "refused", code: "TASK_NOT_FOUND" };
      return owner.close(task);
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
