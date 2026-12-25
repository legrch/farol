import { isDeepStrictEqual } from "node:util";
import {
  taskContextView,
  type CodexContextController,
  type CodexContextControllerOptions,
  type createCodexContextController,
} from "../provider/context";
import { taskOf, tasksOf, type TaskOwner } from "./owner";
import type { SummaryFenceRecovery } from "../recovery/fence";
import type { ChatSessionRestored } from "../bridge/wire";
import { createCell } from "../host/cell";

// The context-controller host: the private context controller and the restart
// reconciliation in which Go brings the execution fence in line with its context
// store before any work is admitted.
// The connector start reads the last fence recovery, so the owner exposes it as
// a cell. Main keeps every other owner; the concrete constructor is a port.

export type ContextHostPorts = Readonly<{
  contextOwnerId: string;
  contextProviderProfileId: string;
  contextModel: string;
  owner: Pick<TaskOwner, "state" | "ref" | "read" | "observe">;
  // The stored tasks were read, so a task that is not held is gone.
  tasksLoaded: () => boolean;
  publishTasksState: () => void;
  // The bridge to Go's context owner; null without a Go core.
  connectContextSession: CodexContextControllerOptions["connect"];
  // Go's launch root as it stands; null without a Go core.
  observeLaunch: () => Promise<Readonly<{ fenced: boolean }>> | null;
  createCodexContextController: typeof createCodexContextController;
}>;

export function createContextHost(ports: ContextHostPorts) {
  const {
    contextOwnerId,
    contextProviderProfileId,
    contextModel,
    owner,
    tasksLoaded,
    publishTasksState,
    connectContextSession,
    observeLaunch,
    createCodexContextController,
  } = ports;

  const contextController = createCell<CodexContextController | null>(null);
  // What the last start's fence recovery concluded; the Computer connector is
  // not started while it holds nothing (or never ran).
  const summaryFenceRecovery = createCell<SummaryFenceRecovery | null>(null);

  // A record may stand wherever Go does not say that none does.
  async function fenceRecorded(): Promise<boolean> {
    try {
      return (await observeLaunch())?.fenced !== false;
    } catch {
      return true;
    }
  }

  // With no record in the fence there is nothing to reconcile, so the store is
  // not opened: what an earlier run left in it is neither read nor changed.
  let openedForClose: Promise<unknown> | null = null;
  function leaveContextStore(): void {
    contextController.set(null);
    openedForClose = null;
    summaryFenceRecovery.set({ status: "untouched" });
  }

  // The context owner a closed task is deleted through. A store this launch
  // left alone is opened for it, once: what the task held there goes with it.
  async function contextOfClosedTask(): Promise<CodexContextController | null> {
    if (
      !contextController.get() &&
      summaryFenceRecovery.get()?.status === "untouched"
    ) {
      await (openedForClose ??= initializeCodexContextController().catch(
        () => undefined,
      ));
    }
    return contextController.get();
  }

  async function initializeCodexContextController(): Promise<void> {
    // A summary a crash interrupted under an earlier version may still be running
    // on its page, so the fence it raised is never cleared here:
    // reconcileContextAfterRestart has Go bring it in line with its context
    // store before any work is admitted.
    contextController.set(
      await createCodexContextController({
        ownerId: contextOwnerId,
        providerProfileId: contextProviderProfileId,
        connect: connectContextSession,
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

  // The core is gone: its fence is not known to hold until the next one said so.
  function forgetController(): void {
    summaryFenceRecovery.set(null);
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

  // Before IPC can admit work, Go brings its context store, the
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
    // Go keeps the record of it in the state directory.
    summaryFenceRecovery.set(fenceRecovery(answer.value));
  }

  return {
    recovery: summaryFenceRecovery,
    fenceRecorded,
    leaveContextStore,
    contextOfClosedTask,
    forgetController,
    initializeCodexContextController,
    reconcileContextAfterRestart,
  };
}
