import type { ProductTaskContext } from "../../../src/modules/chat/contract/product-task";
import type {
  ContextSessionBridge,
  ContextSessionCallbacks,
} from "../bridge/session";
import type { ChatSessionView } from "../bridge/wire";
import {
  createContextSummaryPages,
  type ContextSummaryRoutes,
} from "../chat/summary";
import { CodexContextContinuity, type HandoffLimits } from "./continuity";

// Ordinary Computer tools are fenced while a summary-only phase runs. Go says
// when; the records are the connector's.
export type ContextFence = Readonly<{
  raise(
    input: Readonly<{ operationId: string; taskId: string }>,
  ): Promise<void>;
  lower(operationId: string): Promise<void>;
  release(taskId: string): Promise<void>;
  reconcile(
    unresolved: ReadonlyArray<
      Readonly<{ operationId: string; taskId: string }>
    >,
  ): Promise<void>;
}>;

export type CodexContextControllerOptions = Readonly<{
  ownerId: string;
  providerProfileId: string;
  // The bridge to Go's context owner; null without a Go core.
  connect: (callbacks: ContextSessionCallbacks) => ContextSessionBridge | null;
  summaryRoutes: ContextSummaryRoutes;
  fence?: ContextFence;
  // Whether a task is live in the product; a thread that is not starts
  // under first-turn rules and never receives the residue of a closed task.
  liveTask?: (taskId: string) => boolean;
  maximumSummaryPromptCharacters?: number;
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
  continuity: CodexContextContinuity;
  restore(
    tasks: readonly string[],
    loaded: boolean,
    model: string,
  ): ReturnType<ContextSessionBridge["restore"]>;
  delete(taskId: string, model: string): Promise<"deleted" | "failed">;
  // No compaction starts from here on; resolves when the open ones ended.
  drain(): Promise<void>;
  // Resolves once every view heard so far was taken by its task.
  viewed(): Promise<void>;
}>;

// Null where Go's context owner cannot be reached: nothing is compacted,
// prepared or deleted then, and the connector stays closed.
export async function createCodexContextController(
  options: CodexContextControllerOptions,
): Promise<CodexContextController | null> {
  // Go names them as it opens, and asks for no page before that.
  let limits: HandoffLimits | null = null;
  const pages = createContextSummaryPages({
    routes: options.summaryRoutes,
    contentBytes: () => {
      if (!limits) throw new Error("CONTEXT_NOT_OPEN");
      return limits.maximumCheckpointContentBytes;
    },
    ...(options.maximumSummaryPromptCharacters === undefined
      ? {}
      : { maximumPromptCharacters: options.maximumSummaryPromptCharacters }),
  });
  let continuity: CodexContextContinuity | null = null;
  let viewed: Promise<unknown> = Promise.resolve();
  const session = options.connect({
    ask: async (ask, link) => {
      const operationId = ask.operation ?? "";
      const taskId = ask.task ?? "";
      switch (ask.kind) {
        case "handoff": {
          const code = continuity?.handoff(operationId, ask.checkpoint ?? "");
          if (code === undefined) throw new Error("CONTEXT_NOT_OPEN");
          return code ? { code } : {};
        }
        case "raise":
          await options.fence?.raise({ operationId, taskId });
          return {};
        case "lower":
          await options.fence?.lower(operationId);
          return {};
        case "release":
          await options.fence?.release(taskId);
          return {};
        case "reconcile":
          await options.fence?.reconcile(
            (ask.fenced ?? []).map((item) => ({
              operationId: item.operation,
              taskId: item.task,
            })),
          );
          return {};
        default:
          return pages.ask(ask, link);
      }
    },
    view: (view) => {
      const taken = Promise.resolve(
        options.onContextView?.(view.task, taskContextView(view)),
      ).catch(() => undefined);
      viewed = viewed.then(() => taken);
    },
    // Every open call answers as lost by itself.
    lost: () => undefined,
  });
  if (!session) return null;
  void session.poll();
  const open = await session.open(options.ownerId, options.providerProfileId);
  if (open.status !== "done") return null;
  limits = open.value;
  const opened = new CodexContextContinuity({
    session,
    limits,
    ...(options.liveTask === undefined ? {} : { liveTask: options.liveTask }),
  });
  continuity = opened;
  return {
    continuity: opened,
    restore: (tasks, loaded, model) => session.restore(tasks, loaded, model),
    delete: async (taskId, model) => {
      const answer = await session.delete(taskId, model);
      return answer.status === "done" && answer.value.status === "done"
        ? "deleted"
        : "failed";
    },
    drain: async () => {
      await session.drain();
      await opened.idle();
    },
    viewed: async () => void (await viewed),
  };
}
