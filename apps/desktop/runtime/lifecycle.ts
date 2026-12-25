import { taskSteps, type RegistryAnswer, type TaskOwner } from "../task/owner";

export type TaskContextDeletion = "deleted" | "failed" | "none";

// A close either did not happen, or it happened and reports what became of
// the private state it then removed: a deletion that failed is named, never
// folded into an unqualified success.
export type TaskCloseResult =
  | Readonly<{ ok: true; contextDeletion: TaskContextDeletion }>
  | Readonly<{
      ok: false;
      code: TaskCloseRefusal;
    }>;

export type TaskCloseRefusal =
  | "TASK_OPERATION_IN_PROGRESS"
  | "TASKS_UNAVAILABLE"
  | "TASK_NOT_FOUND"
  | "TASK_STATE_UNAVAILABLE"
  | "AGENT_ALREADY_RUNNING"
  // The removal may be saved; private state is kept.
  | "TASK_OUTCOME_UNKNOWN";

// What a task command knows of the desktop as it asks for a close.
export type TaskCloseFacts = Readonly<{
  closed: boolean;
  demo: boolean;
  pending: boolean;
  writable: boolean;
}>;

// What the lifecycle needs from the product. The task registry, the task
// routes and the private stores stay where they are. Go says what is refused
// and names the steps in their order; the lifecycle takes them and holds the
// states that exclude each other.
export type TaskLifecyclePorts = Readonly<{
  // Go's judgement of a close.
  steps: TaskOwner["steps"];
  // Removes the task and saves that; anything but `done` keeps it.
  removeTask(taskId: string): Promise<RegistryAnswer<null>>;
  deleteContext(taskId: string): Promise<TaskContextDeletion>;
  disposeRoute(taskId: string): void;
}>;

export type TaskLifecycle = Readonly<{
  close(taskId: string, desktop: TaskCloseFacts): Promise<TaskCloseResult>;
}>;

/**
 * Closing a task removes it, its private context and its conversation surface,
 * in that order. A close enters its closing state before its first await, so
 * another one of the same task finds it busy.
 */
export function createTaskLifecycle(ports: TaskLifecyclePorts): TaskLifecycle {
  const closing = new Set<string>();
  return {
    close: async (taskId, desktop) => {
      const busy = closing.has(taskId);
      if (!busy) closing.add(taskId);
      try {
        const judged = await taskSteps(ports, {
          ...desktop,
          command: "close",
          task: taskId,
          busy,
        });
        if (!judged.ok) {
          return { ok: false, code: judged.code as TaskCloseRefusal };
        }
        let contextDeletion: TaskContextDeletion = "none";
        let removed = false;
        for (const step of judged.steps) {
          // Nothing private goes before the task itself is proven removed.
          if (step !== "remove" && !removed) {
            return { ok: false, code: "TASK_STATE_UNAVAILABLE" };
          }
          if (step === "remove") {
            const answer = await ports.removeTask(taskId);
            // A removal that is not proven stops the close here: the task and
            // its private state stay.
            if (answer.status !== "done") {
              return {
                ok: false,
                code:
                  answer.status === "unknown"
                    ? "TASK_OUTCOME_UNKNOWN"
                    : answer.code === "TASK_NOT_FOUND"
                      ? "TASK_NOT_FOUND"
                      : "TASK_STATE_UNAVAILABLE",
              };
            }
            removed = true;
          }
          // What fails from here on leaves private state of a task that is
          // already gone, and is named.
          if (step === "context") {
            contextDeletion = await ports.deleteContext(taskId);
          }
          if (step === "route") ports.disposeRoute(taskId);
        }
        return { ok: true, contextDeletion };
      } finally {
        if (!busy) closing.delete(taskId);
      }
    },
  };
}
