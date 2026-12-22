import type { ProductTasksState } from "../../../src/modules/chat/contract/product-task";
import { withinQuitDeadline } from "../quit/drain";
import type {
  RegistryAnswer,
  TaskAdmission,
  TaskEdit,
  TaskFact,
  TaskOwner,
  TaskRef,
} from "./owner";

// The task owner over the Go registry, which holds the tasks, their rules and
// their file. This file only orders the commands, publishes what Go answered and
// classifies what did not end as done. Go serves requests concurrently, so one
// command is sent at a time, in call order. Nothing is changed here ahead of an
// answer and nothing is sent twice.

type Route = Readonly<{ dispose: () => void }>;

export type RemoteTaskOwnerPorts = Readonly<{
  // The Go registry's client; null while there is no Go core.
  registry: () => TaskOwner | null;
  // The routes of the tasks found at open, and the first of them as selected.
  createLiveChatGptRoute: (
    taskId: string,
    label: string,
    initialUrl?: string,
  ) => Route;
  liveTaskRoutes: Map<string, Route>;
  chatGptHomeUrl: () => string;
  setSelectedTaskId: (value: string) => void;
  publishTasksState: () => void;
  // Go refused a native Agent's start: what the caller saved for it goes.
  agentStartRolledBack: (taskId: string) => Promise<void>;
}>;

export type RemoteTaskOwner = TaskOwner &
  Readonly<{
    /** The tasks were opened: a change can be asked for. */
    writable(): boolean;
    /** The stored tasks were read, so a task that is not held is gone. */
    loaded(): boolean;
    /**
     * Every command sent before this one ended, and no task is in doubt; always
     * so where open gave this run no tasks and was not unknown.
     */
    saved(): Promise<boolean>;
    /** Quit: waits for `writers` and the queue, drains, takes no more. */
    seal(deadlineAt: number, writers: Promise<void>): Promise<void>;
  }>;

const UNAVAILABLE = {
  status: "unavailable",
  code: "TASK_STATE_UNAVAILABLE",
} as const;

// What can be in doubt about a task, each ended by its own later reports.
type Doubt = "lifecycle" | "conversation";

// What a command reports about which task, and whether it takes the task away.
type About = Readonly<{
  taskId?: string | undefined;
  reports?: Doubt;
  // A window report: Go changes nothing by one while the task runs.
  window?: boolean;
  closes?: boolean;
}>;

const classified = <T>(answer: RegistryAnswer<T>): RegistryAnswer<T> =>
  answer.status === "unavailable"
    ? UNAVAILABLE
    : answer.status === "unknown"
      ? { ...answer, code: "TASK_STATE_UNCONFIRMED" }
      : answer;

export function createRemoteTaskOwner(
  ports: RemoteTaskOwnerPorts,
): RemoteTaskOwner {
  // Open did not give this run the tasks.
  let closedOff = false;
  // A change may still be unsaved: open was unknown, or gave this run the tasks.
  let reached = false;
  let restored = false;
  // Quit: no command is taken, and then none that still waits is sent.
  let sealed = false;
  let gaveUp = false;
  // An answer was unknown: what the file holds is not known to this run.
  let unconfirmed = false;
  // Tasks whose last reported fact may not be stored; true for one reported
  // after Quit had taken the last command.
  const doubts: Readonly<Record<Doubt, Map<string, boolean>>> = {
    lifecycle: new Map(),
    conversation: new Map(),
  };
  const doubted = (taskId: string): boolean =>
    doubts.lifecycle.has(taskId) || doubts.conversation.has(taskId);
  // The renderer takes a changed state only under a higher revision, so every
  // change of what is shown as doubted adds one to Go's.
  let shownSteps = 0;
  // Each task's latest Cancel ticket until its result is answered, to know
  // what that result is about. Go keeps one per task as well.
  const tickets = new Map<string, string>();
  let tail: Promise<unknown> = Promise.resolve();

  const held = (): ProductTasksState | null =>
    closedOff ? null : (ports.registry()?.state ?? null);

  // What Go last answered, with the doubted tasks shown as unknown. It is for
  // display only: nothing of it is sent back.
  function view(): ProductTasksState | null {
    const state = held();
    if (!state) return null;
    return {
      revision: state.revision + shownSteps,
      tasks: state.tasks.map((task) =>
        doubted(task.taskId) ? { ...task, lifecycle: "outcome_unknown" } : task,
      ),
    };
  }

  async function published<T>(work: () => Promise<T>): Promise<T> {
    const before = JSON.stringify(view());
    const result = await work();
    if (before !== JSON.stringify(view())) {
      try {
        ports.publishTasksState();
      } catch {
        // A window that cannot be told does not change the answer.
      }
    }
    return result;
  }

  // A lifecycle report that is stored ends both doubts of its task, a stored
  // address only its own; no other answer about the task says either. A window
  // report of a task Go still holds as running says nothing of its lifecycle.
  function note<T>(
    answer: RegistryAnswer<T>,
    about: About,
    late: boolean,
  ): void {
    if (answer.status === "unknown") unconfirmed = true;
    const { taskId, reports, closes } = about;
    if (taskId === undefined) return;
    const was = doubted(taskId);
    if (answer.status === "done") {
      const running =
        about.window &&
        held()?.tasks.find((task) => task.taskId === taskId)?.lifecycle ===
          "running";
      if (closes || (reports === "lifecycle" && !running)) {
        doubts.lifecycle.delete(taskId);
      }
      if (closes || reports) doubts.conversation.delete(taskId);
    } else if (
      reports &&
      (answer.status !== "refused" || answer.code === "TASK_STATE_UNAVAILABLE")
    ) {
      // Only a task that is shown can be in doubt.
      if (!held()?.tasks.some((task) => task.taskId === taskId)) return;
      if (!doubts[reports].has(taskId)) doubts[reports].set(taskId, late);
    }
    if (was !== doubted(taskId)) shownSteps += 1;
  }

  async function ask<T>(
    send: () => Promise<RegistryAnswer<T>>,
  ): Promise<RegistryAnswer<T>> {
    try {
      return classified(await send());
    } catch {
      // The client classifies its own failures; anything else may have been
      // sent.
      return {
        status: "unknown",
        code: "TASK_STATE_UNCONFIRMED",
        seen: null,
      };
    }
  }

  function enqueue<T>(work: () => Promise<T>): Promise<T> {
    const result = tail.then(work);
    tail = result.catch(() => undefined);
    return result;
  }

  function command<T>(
    send: (go: TaskOwner) => Promise<RegistryAnswer<T>>,
    about: About = {},
    after?: (answer: RegistryAnswer<T>) => Promise<void>,
  ): Promise<RegistryAnswer<T>> {
    const late = sealed;
    const run = () =>
      published(async () => {
        const go = ports.registry();
        const answer =
          late || gaveUp || !go || held() === null
            ? UNAVAILABLE
            : await ask(() => send(go));
        note(answer, about, late);
        await after?.(answer);
        return answer;
      });
    // A late command waits for nothing: it is never sent.
    return late ? run() : enqueue(run);
  }

  // The routes of every task, or none.
  function restore(go: TaskOwner, state: ProductTasksState): void {
    const staged = new Map<string, Route>();
    try {
      for (const { taskId, label } of state.tasks) {
        staged.set(
          taskId,
          ports.createLiveChatGptRoute(
            taskId,
            label,
            go.conversationUrl(taskId) ?? ports.chatGptHomeUrl(),
          ),
        );
      }
    } catch (error) {
      for (const route of staged.values()) route.dispose();
      throw error;
    }
    for (const [taskId, route] of staged) {
      ports.liveTaskRoutes.set(taskId, route);
    }
    // A file that was never written has revision 0 and no task.
    restored = state.revision > 0 || state.tasks.length > 0;
    if (restored) ports.setSelectedTaskId(state.tasks[0]?.taskId ?? "");
  }

  return {
    get state() {
      return view();
    },
    ref: (taskId) =>
      held() === null ? null : (ports.registry()?.ref(taskId) ?? null),
    conversationUrl: (taskId) =>
      held() === null
        ? null
        : (ports.registry()?.conversationUrl(taskId) ?? null),
    open: () =>
      enqueue(() =>
        published<RegistryAnswer<ProductTasksState>>(async () => {
          const go = ports.registry();
          // Nothing of the tasks is shown before their routes exist.
          closedOff = true;
          if (!go || sealed) return UNAVAILABLE;
          const answer = await ask(() => go.open());
          reached ||= answer.status === "unknown";
          note(answer, {}, false);
          if (answer.status !== "done") return answer;
          try {
            restore(go, answer.value);
          } catch {
            return UNAVAILABLE;
          }
          closedOff = false;
          reached = true;
          return answer;
        }),
      ),
    // For display: it does not wait for the commands.
    read: () =>
      published(async () => {
        const go = ports.registry();
        return !go || held() === null ? UNAVAILABLE : ask(() => go.read());
      }),
    admit: (request: TaskAdmission) => command((go) => go.admit(request)),
    begin: (task: TaskRef, epoch) =>
      command((go) => go.begin(task, epoch), {
        taskId: task.taskId,
        reports: "lifecycle",
      }),
    launch: (task, epoch) => command((go) => go.launch(task, epoch)),
    settle: (task, epoch, result) =>
      command((go) => go.settle(task, epoch, result), {
        taskId: task.taskId,
        reports: "lifecycle",
      }),
    cancel: (task, epoch) =>
      command(
        (go) => go.cancel(task, epoch),
        {},
        async (answer) => {
          if (answer.status === "done") {
            tickets.set(task.taskId, answer.value.ticket);
          }
        },
      ),
    cancelled: (ticket, epoch, result) => {
      // Known once the ticket was answered, which the caller waited for.
      const taskId = [...tickets].find(([, latest]) => latest === ticket)?.[0];
      return command(
        (go) => go.cancelled(ticket, epoch, result),
        { taskId, reports: "lifecycle" },
        async () => {
          if (taskId !== undefined && tickets.get(taskId) === ticket) {
            tickets.delete(taskId);
          }
        },
      );
    },
    observe: (task, fact: TaskFact) =>
      command(
        (go) => go.observe(task, fact),
        "window" in fact || "activity" in fact
          ? {
              taskId: task.taskId,
              reports: "lifecycle",
              window: "window" in fact,
            }
          : "conversation" in fact
            ? { taskId: task.taskId, reports: "conversation" }
            : {},
        // Only a proven refusal: an unknown or unsent start keeps what was
        // saved for it.
        async (answer) => {
          if ("agentStart" in fact && answer.status === "refused") {
            await ports
              .agentStartRolledBack(task.taskId)
              .catch(() => undefined);
          }
        },
      ),
    edit: (task, change: TaskEdit) => command((go) => go.edit(task, change)),
    close: (task) =>
      command(
        (go) => go.close(task),
        { taskId: task.taskId, closes: true },
        async (answer) => {
          if (answer.status === "done") tickets.delete(task.taskId);
        },
      ),
    drain: () => command((go) => go.drain()),
    writable: () => held() !== null,
    loaded: () => held() !== null && restored,
    saved: async () => {
      // An open still running is waited for, like any command.
      await enqueue(async () => undefined);
      // A run that was never given the tasks sends no change, and an open that
      // was answered has ended its write, so nothing of it is being saved. Holding an update here would keep a build that
      // cannot open them from being replaced.
      if (!reached) return true;
      // Go answers a read after the change it was running.
      return (
        (await command((go) => go.read())).status === "done" &&
        doubts.lifecycle.size + doubts.conversation.size === 0
      );
    },
    seal: async (deadlineAt, writers) => {
      const ended = async (): Promise<void> => {
        await writers;
        let last: Promise<unknown>;
        do await (last = tail);
        while (last !== tail);
        // In the tick the queue was seen idle: the drain is the last command.
        sealed = true;
        const go = ports.registry();
        if (gaveUp || !go || held() === null) return;
        const drained = await ask(() => go.drain());
        if (drained.status === "done") return;
        throw new Error(
          drained.status === "refused"
            ? "LIVE_TASK_SAVE_FAILED"
            : "LIVE_TASK_SAVE_UNCONFIRMED",
        );
      };
      try {
        await withinQuitDeadline(
          ended(),
          deadlineAt,
          "LIVE_TASK_SAVE_UNCONFIRMED",
        );
      } finally {
        sealed = true;
        gaveUp = true;
      }
      if (unconfirmed) throw new Error("LIVE_TASK_SAVE_UNCONFIRMED");
      const { lifecycle, conversation } = doubts;
      if ([...lifecycle.values(), ...conversation.values()].includes(false)) {
        throw new Error("LIVE_TASK_SAVE_FAILED");
      }
    },
  };
}
