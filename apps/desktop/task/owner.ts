import type {
  ProductTask,
  ProductTaskAgent,
  ProductTaskContext,
  ProductTasksState,
} from "../../../src/modules/chat/contract/product-task";

// The one owner of the live tasks: every change of a task goes through it. Today
// it is `local.ts`, in this process; the Go registry's client
// (`bridge/registry.ts`) has the same methods and answers, so that it can take
// its place. An owner may be in another process: every command answers later, so
// each one decides and changes in one step, and nothing the caller read before an
// answer is still true after it.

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

export type TaskAdmission =
  | Readonly<{ origin: "owner" }>
  | Readonly<{ origin: "thread"; threadId: string; epoch: number }>;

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

export interface TaskOwner {
  /** The published tasks; `null` while none were read. */
  readonly state: ProductTasksState | null;
  /** What a command about a held task is sent with. */
  ref(taskId: string): TaskRef | null;
  conversationUrl(taskId: string): string | null;
  open(): Promise<RegistryAnswer<ProductTasksState>>;
  read(): Promise<RegistryAnswer<ProductTasksState>>;
  admit(request: TaskAdmission): Promise<RegistryAnswer<ProductTask>>;
  begin(task: TaskRef, epoch: number): Promise<RegistryAnswer<ProductTask>>;
  launch(task: TaskRef, epoch: number): Promise<RegistryAnswer<ProductTask>>;
  settle(
    task: TaskRef,
    epoch: number,
    result: "completed" | "outcome_unknown",
  ): Promise<RegistryAnswer<ProductTask>>;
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

// A thread's first turn: its route is built after the task is admitted, and the
// first admission of a new route is epoch 1.
export const FIRST_TURN_EPOCH = 1;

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
