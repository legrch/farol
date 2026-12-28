import type {
  Intent,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";
import type { z } from "zod";

type Task = WindowSnapshot["tasks"]["tasks"][number];

/**
 * A rejected task receipt: only an explicit unknown marker stays unknown.
 */
export function taskFailure(error: string, intention: string): Intent {
  return {
    id: intention,
    state:
      error.includes("OUTCOME_UNKNOWN") || error === "TASK_CANCEL_FAILED"
        ? "unknown"
        : "refused",
    code: error,
  };
}

/** A malformed task receipt cannot prove the command was not applied. */
export function taskReceiptUnknown(intention: string): Intent {
  return { id: intention, state: "unknown", code: "TASK_OUTCOME_UNKNOWN" };
}

/** Whether a task receipt may move the window to the task it selected. */
export function followsSelectedTask(input: {
  sameContext: boolean;
  state: WindowSnapshot;
  selected: Task;
  navigationUnchanged: boolean;
}): boolean {
  const { state, selected } = input;
  return (
    input.sameContext &&
    state.status === "current" &&
    state.runtime === "ready" &&
    state.tasks.tasks.some(
      (task) =>
        task.taskId === selected.taskId &&
        task.sessionId === selected.sessionId &&
        task.turnId === selected.turnId,
    ) &&
    input.navigationUnchanged &&
    state.overlay === "none"
  );
}

/** Refusals that precede transport may rearm automatic setup completion. */
export function rearmsSetupCompletion(result: Intent): boolean {
  return (
    result.state === "refused" &&
    (result.code === "CURRENT_STATE_REQUIRED" ||
      result.code === "SETUP_INCOMPLETE")
  );
}

/** A shortcut reply that does not match the closed shape is unknown. */
export function shortcutsReply(
  reply: z.ZodSafeParseResult<{ ok: boolean }>,
): Intent {
  if (!reply.success)
    return {
      id: "shortcuts",
      state: "unknown",
      code: "SHORTCUTS_OUTCOME_UNKNOWN",
    };
  if (!reply.data.ok)
    return { id: "shortcuts", state: "refused", code: "SHORTCUTS_REFUSED" };
  return { id: "shortcuts", state: "applied", code: null };
}
