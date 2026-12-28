// A command about Farol's tasks: sent once, its new list adopted, and the task it
// selected shown where the window has not gone on since.
import {
  ProductTaskCommandResultSchema,
  ProductTaskCommandSchema,
  type ProductTaskCommand,
} from "../../../../../src/modules/chat/contract/product-task";
import type { Destination } from "../../contract/destination";
import type { Intent } from "../../contract/intent";
import type { PreloadApi } from "../../contract/preload";
import type { WindowSnapshot } from "../../contract/snapshot";
import { refused } from "../../kit/intent";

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

export type TaskPorts = Readonly<{
  api: Pick<PreloadApi, "task">;
  snapshot: () => WindowSnapshot;
  disposed: () => boolean;
  dispatch: (
    key: string,
    payload: unknown,
    run: () => Promise<Intent>,
  ) => Promise<Intent>;
  adoptTasks: (tasks: WindowSnapshot["tasks"]) => void;
  staleRevision: () => number;
  navigationRevision: () => number;
  navigate: (destination: Partial<Destination>) => void;
}>;

export function sendTask(
  ports: TaskPorts,
  value: ProductTaskCommand,
  intention: string,
): Promise<Intent> {
  const parsed = ProductTaskCommandSchema.safeParse(value);
  if (!parsed.success)
    return Promise.resolve(refused(intention, "TASK_COMMAND_INVALID"));
  // Bind validation, fingerprint and transport to the same owned values.
  const command = parsed.data;
  const navigation = ports.navigationRevision();
  return ports.dispatch(intention, command, async () => {
    const build = ports.snapshot().buildId;
    const stale = ports.staleRevision();
    const result = ProductTaskCommandResultSchema.safeParse(
      await ports.api.task(command),
    );
    if (!result.success) return taskReceiptUnknown(intention);
    const sameContext = () =>
      !ports.disposed() &&
      build === ports.snapshot().buildId &&
      stale === ports.staleRevision();
    // The operation receipt can settle without replacing a newer owner view.
    if (sameContext()) ports.adoptTasks(result.data.state);
    if (!result.data.ok) return taskFailure(result.data.error, intention);
    const selectedTaskId = result.data.selectedTaskId;
    const selected = result.data.state.tasks.find(
      (task) => task.taskId === selectedTaskId,
    );
    if (
      selected &&
      followsSelectedTask({
        sameContext: sameContext(),
        state: ports.snapshot(),
        selected,
        navigationUnchanged: navigation === ports.navigationRevision(),
      })
    )
      ports.navigate({ area: "chatgpt", taskId: selected.taskId });
    return { id: intention, state: "applied", code: null };
  });
}
