import type {
  ProductTask,
  ProductTaskContext,
  ProductTasksState,
} from "../../ipc/task/task";
import type {
  TaskRegistryCancellation,
  TaskRegistryCommand,
} from "../../engine/bridge/wire";

// The one owner of the live tasks: every change of a task goes through it. It is
// the Go registry, behind `remote.ts`, which orders the commands to its client
// (`engine/bridge/chat/registry.ts`). The owner is in another process: every command answers
// later, so each one decides and changes in one step, and nothing the caller read
// before an answer is still true after it.

/**
 * One command's answer. `refused` and `unavailable` certainly wrote nothing.
 * `unknown` may have: nothing repeats it or calls it refused, and `seen` is what
 * one later read answered, which proves nothing durable. `later` is there where
 * only the wait for the answer ended: how the call ended, once Go says so. It
 * never settles where the engine is gone first.
 */
export type RegistryAnswer<T> =
  | Readonly<{ status: "done"; value: T }>
  | Readonly<{ status: "refused"; code: string }>
  | Readonly<{ status: "unavailable"; code: string }>
  | Readonly<{
      status: "unknown";
      code: string;
      seen: ProductTasksState | null;
      later?: Promise<"done" | "refused" | "unavailable" | "unknown">;
    }>;

/** The task a command is about and the admission that made it. */
export type TaskRef = Readonly<Pick<ProductTask, "taskId" | "turnId">>;

/** One observed fact; `null` clears what the task holds. */
export type TaskFact =
  | Readonly<{ window: "opened" | "failed" }>
  | Readonly<{ activity: "idle" | "running" | "outcome_unknown" }>
  | Readonly<{ conversation: string | null }>
  | Readonly<{ context: ProductTaskContext | null }>;

export type TaskCancelResult = "cancelled" | "outcome_unknown";

export type TaskTicket = Readonly<{ revision: number; ticket: string }>;

type TaskEdit = Readonly<{ label: string }> | Readonly<{ pinned: boolean }>;

/** A command with what only the desktop knows of it. */
export type TaskQuery = TaskRegistryCommand;

type TaskSteps =
  | Readonly<{ ok: true; steps: readonly string[] }>
  | Readonly<{
      ok: false;
      code: string;
      // Go did not judge: no answer came, so nothing is known to be refused.
      unanswered: boolean;
    }>;

/**
 * Go's judgement of a command: the steps to take, or why none is taken. An
 * answer that did not come permits nothing; the question changed nothing.
 */
export async function taskSteps(
  owner: Pick<TaskOwner, "steps">,
  query: TaskQuery,
): Promise<TaskSteps> {
  const answer = await owner.steps(query);
  if (answer.status === "done") return { ok: true, steps: answer.value };
  return answer.status === "refused"
    ? { ok: false, code: answer.code, unanswered: false }
    : { ok: false, code: "TASK_STATE_UNAVAILABLE", unanswered: true };
}

export interface TaskOwner {
  /** The published tasks; `null` while none were read. */
  readonly state: ProductTasksState | null;
  /** What a command about a held task is sent with. */
  ref(taskId: string): TaskRef | null;
  conversationUrl(taskId: string): string | null;
  open(
    cancellations?: readonly TaskRegistryCancellation[],
  ): Promise<RegistryAnswer<ProductTasksState>>;
  read(): Promise<RegistryAnswer<ProductTasksState>>;
  /** What the desktop does for a command, in order; it changes nothing. */
  steps(query: TaskQuery): Promise<RegistryAnswer<readonly string[]>>;
  /** A new task of the owner. */
  admit(): Promise<RegistryAnswer<ProductTask>>;
  cancel(task: TaskRef): Promise<RegistryAnswer<TaskTicket>>;
  cancelled(
    ticket: string,
    result: TaskCancelResult,
  ): Promise<RegistryAnswer<ProductTask>>;
  observe(task: TaskRef, fact: TaskFact): Promise<RegistryAnswer<ProductTask>>;
  edit(task: TaskRef, change: TaskEdit): Promise<RegistryAnswer<ProductTask>>;
  close(task: TaskRef): Promise<RegistryAnswer<null>>;
  /**
   * Go recovers what earlier versions kept of the tasks' conversations, once an
   * engine, and shows each task what it found. A refusal gives no tasks; the
   * engine may still have recovered them, and keeps what it concluded.
   */
  recover(): Promise<RegistryAnswer<ProductTasksState>>;
  /** Removes that of a task that is gone. */
  deleteContext(taskId: string): Promise<"deleted" | "failed">;
  /** Quit: the revision everything stored is at. */
  drain(): Promise<RegistryAnswer<number>>;
}

type Route = Readonly<{ dispose: () => void }>;

// The Go registry's client. Once it is not usable what it holds is only shown.
// After giveUp it sends no request it could not send before.
export type TaskRegistryClient = TaskOwner &
  Readonly<{ usable: boolean; giveUp: () => void }>;

export type RemoteTaskOwnerPorts = Readonly<{
  // The Go registry's client; null while there is no Go core. A core started
  // after another is opened like the first.
  registry: () => TaskRegistryClient | null;
  // The routes of the tasks found at open, and the selected task: the first of
  // them at the start, and another once a new core holds it no longer.
  createLiveChatGptRoute: (
    taskId: string,
    label: string,
    initialUrl?: string,
  ) => Route;
  liveTaskRoutes: Map<string, Route>;
  chatGptHomeUrl: () => string;
  selectedTaskId: () => string;
  setSelectedTaskId: (value: string) => void;
  // The selection moved off a task that is gone: the window is laid out again.
  selectionMoved: () => void;
  publishTasksState: () => void;
}>;

/** The published tasks, none while the owner holds none. */
export function tasksOf(
  owner: Readonly<{ state: ProductTasksState | null }>,
): ProductTasksState {
  return owner.state ?? { revision: 0, tasks: [] };
}

/** The published task of an ID; what it holds, never who a command is about. */
export function taskOf(
  owner: Readonly<{ state: ProductTasksState | null }>,
  taskId: string,
): ProductTask | null {
  return tasksOf(owner).tasks.find((task) => task.taskId === taskId) ?? null;
}
