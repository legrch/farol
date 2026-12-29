import type { ProductTask, ProductTasksState } from "../ipc/task/task";
import { withinQuitDeadline } from "../quit/drain";
import type {
  RegistryAnswer,
  RemoteTaskOwnerPorts,
  TaskFact,
  TaskOwner,
  TaskRef,
} from "./owner";
import { createOpening } from "./opening";
import { createOutbox, type Report } from "./outbox";
import { createRecovery } from "./recovery";

// The Go registry owns the tasks and their file. The desktop orders commands,
// publishes answers and sends reports the registry could not store.
// Go serves requests concurrently, so one command is sent at a time, in call
// order. Nothing is changed here ahead of an answer, and nothing that may have
// been stored is sent twice.

export type { RemoteTaskOwnerPorts, TaskRegistryClient } from "./owner";

type RemoteTaskOwner = TaskOwner &
  Readonly<{
    /**
     * Takes the stored tasks into this run. Under another Go core than the one
     * that gave them it takes over: a task keeps its page, and until then the
     * last tasks are only shown.
     */
    open(): Promise<RegistryAnswer<ProductTasksState>>;
    /** The tasks were opened and Go is still there: a change can be asked for. */
    writable(): boolean;
    /** The stored tasks were read, so a task that is not held is gone. */
    loaded(): boolean;
    /**
     * Every command sent before this one ended and nothing is owed or unknown;
     * always so where open gave this run no tasks and was not unknown.
     */
    saved(): Promise<boolean>;
    /** Quit: repays, drains, takes no more. */
    seal(deadlineAt: number): Promise<void>;
  }>;

const UNAVAILABLE = {
  status: "unavailable",
  code: "TASK_STATE_UNAVAILABLE",
} as const;

type About = Readonly<{
  taskId?: string | undefined;
  report?: Report | undefined;
}>;

type NotSent = Extract<
  RegistryAnswer<never>,
  { status: "refused" | "unavailable" }
>;

// The answers that certainly stored nothing and may be asked for again.
const notStored = (answer: RegistryAnswer<unknown>): answer is NotSent =>
  answer.status === "unavailable" ||
  (answer.status === "refused" && answer.code === "TASK_STATE_UNAVAILABLE");

const classified = <T>(answer: RegistryAnswer<T>): RegistryAnswer<T> =>
  answer.status === "unavailable"
    ? UNAVAILABLE
    : answer.status === "unknown"
      ? { ...answer, code: "TASK_STATE_UNCONFIRMED" }
      : answer;

export function createRemoteTaskOwner(
  ports: RemoteTaskOwnerPorts,
): RemoteTaskOwner {
  let quit: "accepting" | "draining" | "finished" = "accepting";
  const sealed = () => quit !== "accepting";
  const outbox = createOutbox();
  const opening = createOpening(ports, {
    sealed,
    shownRevision: () => view()?.revision ?? 0,
    ask: async (go) => {
      const results = go === source() ? [] : outbox.cancellations();
      if (!results.length) return ask(() => go.open());
      const answer = await ask(() => go.open(results));
      if (answer.status === "done" || answer.status === "unknown")
        outbox.handedOver(answer.status === "unknown");
      return answer;
    },
    unavailable: UNAVAILABLE,
    takeOver,
  });
  const { current, held, source } = opening;
  const recovery = createRecovery(() => ports.registry(), opening.doubt);
  // Each task's latest Cancel ticket until its result is answered, to know
  // what that result is about. Go keeps one per task as well.
  const tickets = new Map<string, { ticket: string; task: TaskRef }>();
  let tail: Promise<unknown> = Promise.resolve();

  return {
    get state() {
      return view();
    },
    ref: (taskId) => (held() === null ? null : (source()?.ref(taskId) ?? null)),
    conversationUrl: (taskId) =>
      held() === null ? null : (source()?.conversationUrl(taskId) ?? null),
    open,
    read,
    // A judgement changes nothing, so it waits behind no command.
    steps: (query) => {
      // Nothing goes behind Quit's drain. A desktop that takes no command
      // says what Go would have said first.
      if (sealed()) {
        return Promise.resolve<RegistryAnswer<readonly string[]>>(
          query.closed
            ? { status: "refused", code: "TASK_OPERATION_IN_PROGRESS" }
            : UNAVAILABLE,
        );
      }
      openAgain();
      const go = current();
      return go
        ? ask(() => go.steps(query))
        : Promise.resolve<RegistryAnswer<readonly string[]>>(UNAVAILABLE);
    },
    admit: () => command((go) => go.admit()),
    cancel: (task) =>
      command(
        // A new ticket would make Go refuse the result still owed for the
        // older one, so none is asked for while one is owed.
        async (go) =>
          outbox.owes(task.taskId, "cancelled") ? UNAVAILABLE : go.cancel(task),
        { taskId: task.taskId },
        async (answer) => {
          if (answer.status === "done") {
            tickets.set(task.taskId, {
              ticket: answer.value.ticket,
              task: { ...task },
            });
          }
        },
      ),
    cancelled: (ticket, result) => {
      // Known once the ticket was answered, which the caller waited for.
      const task = [...tickets.values()].find(
        (latest) => latest.ticket === ticket,
      )?.task;
      const taskId = task?.taskId;
      return command(
        (go) => go.cancelled(ticket, result),
        { taskId, report: task && { kind: "cancelled", task, ticket, result } },
        async () => {
          if (taskId !== undefined && tickets.get(taskId)?.ticket === ticket) {
            tickets.delete(taskId);
          }
        },
      );
    },
    observe: (task, fact) =>
      command((go) => observe(go, task, fact), {
        taskId: task.taskId,
        report:
          "activity" in fact
            ? { kind: "activity", task, fact }
            : "window" in fact
              ? { kind: "window", task, fact }
              : "conversation" in fact
                ? { kind: "conversation", task, fact }
                : undefined,
      }),
    edit: (task, change) =>
      command((go) => go.edit(task, change), { taskId: task.taskId }),
    close: (task) =>
      command(
        (go) => go.close(task),
        { taskId: task.taskId },
        async (answer) => {
          if (answer.status !== "done") return;
          tickets.delete(task.taskId);
          outbox.close(task.taskId);
        },
      ),
    drain: () => command((go) => go.drain()),
    // Both may wait long for Go's execution fence, so they go behind no
    // command. A recovery is the engine's, also one whose tasks this run was
    // not given.
    recover: () =>
      published(async () => {
        const go = ports.registry();
        if (!go || sealed()) return UNAVAILABLE;
        const answer = await recovery.start(go, () => ask(() => go.recover()));
        if (answer.status === "unknown" && answer.later) {
          void published(async () => {
            await recovery.ended;
            if (!sealed()) await ask(() => go.read());
          });
        }
        return answer;
      }),
    deleteContext: async (taskId) => {
      const go = ports.registry();
      if (!go || sealed()) return "failed";
      try {
        return await go.deleteContext(taskId);
      } catch {
        return "failed";
      }
    },
    writable: () => held() !== null && current()?.usable === true,
    loaded: () => current() !== null && held() !== null && opening.restored,
    saved: async () => {
      // An open still running is waited for, like any command.
      await enqueue(async () => undefined);
      // A run that was never given the tasks sends no change, and an open that
      // was answered has ended its write, so nothing of it is being saved.
      if (!opening.reached) return !opening.unconfirmed && !recovery.underWay;
      await repayAll();
      // Go answers a read after the change it was running.
      return (
        (await command((go) => go.read())).status === "done" &&
        outbox.empty &&
        !opening.unconfirmed &&
        !recovery.underWay
      );
    },
    seal: async (deadlineAt) => {
      const ended = async (): Promise<void> => {
        let last: Promise<unknown>;
        do {
          void repayAll();
          await (last = tail);
        } while (last !== tail);
        // In the tick the queue was seen idle: the drain is the last command.
        if (quit !== "finished") quit = "draining";
        const go = current();
        if (quit !== "finished" && go && held() !== null) {
          const drained = await ask(() => go.drain());
          if (drained.status !== "done") {
            throw new Error(
              drained.status === "refused"
                ? "LIVE_TASK_SAVE_FAILED"
                : "LIVE_TASK_SAVE_UNCONFIRMED",
            );
          }
        }
        // The drain still lets a recovery store what it found.
        if (recovery.underWay) await recovery.ended;
      };
      try {
        await withinQuitDeadline(
          ended(),
          deadlineAt,
          "LIVE_TASK_SAVE_UNCONFIRMED",
        );
      } finally {
        quit = "finished";
        ports.registry()?.giveUp();
      }
      if (opening.unconfirmed) throw new Error("LIVE_TASK_SAVE_UNCONFIRMED");
      if (outbox.dueAtQuit) {
        throw new Error("LIVE_TASK_SAVE_FAILED");
      }
    },
  };

  // What Go last answered, with the doubted tasks shown as unknown. It is for
  // display only: nothing of it is sent back.
  function view(): ProductTasksState | null {
    const state = held();
    if (!state) return null;
    return {
      revision: state.revision + outbox.shownSteps,
      tasks: state.tasks.map((task) =>
        outbox.doubted(task.taskId)
          ? { ...task, lifecycle: "outcome_unknown" }
          : task,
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

  // One request, unless there is nowhere or no longer any leave to send it.
  // What waited while its core went runs before the next one's open, so
  // nothing of it reaches that one.
  async function sendNow<T>(
    send: (go: TaskOwner) => Promise<RegistryAnswer<T>>,
    late = false,
  ): Promise<RegistryAnswer<T>> {
    const go = current();
    return late || quit === "finished" || !go || held() === null
      ? UNAVAILABLE
      : ask(() => send(go));
  }

  // Sends what a task owes, in order; the answer that stopped it, if one did.
  async function repay(taskId: string): Promise<NotSent | null> {
    for (;;) {
      const item = outbox.first(taskId);
      if (!item) return null;
      // Quit's drain is the last request.
      if (sealed()) return UNAVAILABLE;
      const answer = await sendNow((go) => sendReport(go, item.report));
      if (notStored(answer)) return answer;
      // Stored, or refused as no longer of the task, or unknown.
      if (answer.status === "unknown") {
        opening.loseAnswer();
        outbox.lose(taskId);
      }
      outbox.remove(taskId, item);
    }
  }

  function repayAll() {
    return enqueue(() =>
      published(async () => {
        for (const taskId of outbox.tasks()) await repay(taskId);
      }),
    );
  }

  // A page reports its address four times a second. One Go already holds, with
  // none owed or unknown, is answered here while Go is there.
  function heldAddress(
    task: TaskRef,
    fact: TaskFact,
  ): RegistryAnswer<ProductTask> | null {
    const go = current();
    if (!("conversation" in fact) || outbox.lost(task.taskId) || !go?.usable)
      return null;
    const known = held()?.tasks.find(
      (item) => item.taskId === task.taskId && item.turnId === task.turnId,
    );
    return known &&
      !outbox.owes(task.taskId, "conversation") &&
      go.conversationUrl(task.taskId) === fact.conversation
      ? { status: "done", value: known }
      : null;
  }

  function sendReport(go: TaskOwner, report: Report) {
    return report.kind === "cancelled"
      ? go.cancelled(report.ticket, report.result)
      : observe(go, report.task, report.fact);
  }

  async function observe(go: TaskOwner, task: TaskRef, fact: TaskFact) {
    return heldAddress(task, fact) ?? go.observe(task, fact);
  }

  function command<T>(
    send: (go: TaskOwner) => Promise<RegistryAnswer<T>>,
    about: About = {},
    after?: (answer: RegistryAnswer<T>) => Promise<void>,
  ): Promise<RegistryAnswer<T>> {
    openAgain();
    const late = sealed();
    const run = () =>
      published(async () => {
        const { taskId, report } = about;
        const behind =
          taskId === undefined || late ? null : await repay(taskId);
        // Behind what is owed a report waits its turn.
        const answer: RegistryAnswer<T> =
          behind && report ? behind : await sendNow(send, late);
        if (answer.status === "unknown") opening.loseAnswer();
        if (taskId !== undefined) {
          if (answer.status === "unknown" && report) {
            outbox.lose(taskId);
          } else if (
            report &&
            notStored(answer) &&
            held()?.tasks.some((task) => task.taskId === taskId)
          ) {
            outbox.owe(taskId, report, late);
          }
        }
        await after?.(answer);
        return answer;
      });
    // A late command waits for nothing: it is never sent.
    return late ? run() : enqueue(run);
  }

  async function takeOver(
    kept: ReadonlyMap<string, ProductTask["lifecycle"]>,
    revision: number,
    shown: number,
  ): Promise<void> {
    outbox.takeOver(kept, revision, shown);
    tickets.clear();
    opening.confirm();
    for (const taskId of outbox.tasks()) await repay(taskId);
  }

  function open(): Promise<RegistryAnswer<ProductTasksState>> {
    const run = opening.request();
    return enqueue(() => published(run));
  }

  function openAgain(): void {
    if (!sealed() && opening.retryDue) void open();
  }

  // For display: it does not wait for the commands.
  function read(): Promise<RegistryAnswer<ProductTasksState>> {
    openAgain();
    return published(async () => {
      const go = current();
      return !go || held() === null ? UNAVAILABLE : ask(() => go.read());
    });
  }
}
