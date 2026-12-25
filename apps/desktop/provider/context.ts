import type { ProductTaskContext } from "../../../src/modules/chat/contract/product-task";
import type {
  ContextSessionBridge,
  ContextSessionCallbacks,
} from "../bridge/session";
import type { ChatSessionView } from "../bridge/wire";

// The desktop's side of what an earlier version kept of a task's context: Go
// reads it back at a start and removes it with its task. Nothing is compacted.

export type CodexContextControllerOptions = Readonly<{
  ownerId: string;
  providerProfileId: string;
  // The bridge to Go's context owner; null without a Go core.
  connect: (callbacks: ContextSessionCallbacks) => ContextSessionBridge | null;
  onContextView?: (
    taskId: string,
    context: ProductTaskContext,
  ) => void | Promise<void>;
}>;

export function taskContextView(view: ChatSessionView): ProductTaskContext {
  return {
    epoch: Number(view.epoch),
    phase: view.phase as ProductTaskContext["phase"],
    source: (view.source ?? null) as ProductTaskContext["source"],
    code: view.code ?? null,
  };
}

export type CodexContextController = Readonly<{
  restore(
    tasks: readonly string[],
    loaded: boolean,
    model: string,
  ): ReturnType<ContextSessionBridge["restore"]>;
  delete(taskId: string, model: string): Promise<"deleted" | "failed">;
}>;

// Null where Go's context owner cannot be reached: nothing is read back or
// deleted then, and the connector stays closed.
export async function createCodexContextController(
  options: CodexContextControllerOptions,
): Promise<CodexContextController | null> {
  const session = options.connect({
    view: (view) => {
      void Promise.resolve(
        options.onContextView?.(view.task, taskContextView(view)),
      ).catch(() => undefined);
    },
  });
  if (!session) return null;
  void session.poll();
  const open = await session.open(options.ownerId, options.providerProfileId);
  if (open.status !== "done") return null;
  return {
    restore: (tasks, loaded, model) => session.restore(tasks, loaded, model),
    delete: async (taskId, model) => {
      const answer = await session.delete(taskId, model);
      return answer.status === "done" && answer.value.status === "done"
        ? "deleted"
        : "failed";
    },
  };
}
