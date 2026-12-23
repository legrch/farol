import type {
  ProductTask,
  ProductTaskAgent,
  ProductTaskContext,
  ProductTasksState,
} from "../../../src/modules/chat/contract/product-task";
import type { TaskRegistryCommand } from "../bridge/wire";

// The one owner of the live tasks: every change of a task goes through it. It is
// the Go registry, behind `remote.ts`, which orders the commands to its client
// (`bridge/registry.ts`). The owner is in another process: every command answers
// later, so each one decides and changes in one step, and nothing the caller read
// before an answer is still true after it. Go writes the tasks of the Route B
// turns it decides in its own process (`turns.ts`); here they are only read.

/**
 * One command's answer. `refused` and `unavailable` certainly wrote nothing.
 * `unknown` may have: nothing repeats it or calls it refused, and `seen` is what
 * one later read answered, which proves nothing durable.
 */
export type RegistryAnswer<T> =
  | Readonly<{ status: "done"; value: T }>
  | Readonly<{ status: "refused"; code: string }>
  | Readonly<{ status: "unavailable"; code: string }>
  | Readonly<{
      status: "unknown";
      code: string;
      seen: ProductTasksState | null;
    }>;

/** The task a command is about and the admission that made it. */
export type TaskRef = Readonly<Pick<ProductTask, "taskId" | "turnId">>;

// A thread's task is admitted by Go with its turn.
export type TaskAdmission = Readonly<{ origin: "owner" }>;

/** One observed fact; `null` clears what the task holds. */
export type TaskFact =
  | Readonly<{ window: "opened" | "failed" }>
  | Readonly<{ activity: "idle" | "running" | "outcome_unknown" }>
  | Readonly<{ conversation: string | null }>
  | Readonly<{ agentStart: ProductTaskAgent }>
  | Readonly<{ agent: ProductTaskAgent | null }>
  | Readonly<{ context: ProductTaskContext | null }>;

export type TaskTicket = Readonly<{ revision: number; ticket: string }>;

export type TaskDrained = Readonly<{
  revision: number;
  running: readonly ProductTask[];
}>;

export type TaskEdit =
  Readonly<{ label: string }> | Readonly<{ pinned: boolean }>;

/** A command with what only the desktop knows of it. */
export type TaskQuery = TaskRegistryCommand;

export type TaskSteps =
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
  open(): Promise<RegistryAnswer<ProductTasksState>>;
  read(): Promise<RegistryAnswer<ProductTasksState>>;
  /** What the desktop does for a command, in order; it changes nothing. */
  steps(query: TaskQuery): Promise<RegistryAnswer<readonly string[]>>;
  admit(request: TaskAdmission): Promise<RegistryAnswer<ProductTask>>;
  cancel(task: TaskRef, epoch: number): Promise<RegistryAnswer<TaskTicket>>;
  cancelled(
    ticket: string,
    epoch: number,
    result: "cancelled" | "outcome_unknown",
  ): Promise<RegistryAnswer<ProductTask>>;
  observe(task: TaskRef, fact: TaskFact): Promise<RegistryAnswer<ProductTask>>;
  edit(task: TaskRef, change: TaskEdit): Promise<RegistryAnswer<ProductTask>>;
  close(task: TaskRef): Promise<RegistryAnswer<null>>;
  drain(): Promise<RegistryAnswer<TaskDrained>>;
}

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
