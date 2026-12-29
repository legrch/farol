import type { ProductTask, ProductTasksState } from "../ipc/task/task";
import { withinQuitDeadline } from "../quit/drain";
import type {
  RegistryAnswer,
  RemoteTaskOwnerPorts,
  TaskFact,
  TaskOwner,
  TaskRegistryClient,
  TaskRef,
} from "./owner";
import { createOpening } from "./opening";
import { createPages } from "./pages";

// The Go registry owns the tasks and their file. The desktop orders commands,
// publishes answers and keeps the current facts of surviving pages.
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
    /** Quit: drains, takes no more. */
    seal(deadlineAt: number): Promise<void>;
  }>;

const UNAVAILABLE = {
  status: "unavailable",
  code: "TASK_STATE_UNAVAILABLE",
} as const;

type About = Readonly<{
  taskId?: string | undefined;
  report?: boolean;
  page?: { task: TaskRef; fact: TaskFact };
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
  let quit: "accepting" | "draining" | "finished" = "accepting";
  const sealed = () => quit !== "accepting";
  const pages = createPages();
  const lost = new Set<string>();
  let offset = 0;
  const missed = new Set<string>();
  let pending = false;
  const opening = createOpening(ports, {
    sealed,
    shownRevision: () => view()?.revision ?? 0,
    ask: async (go) => {
      const answer = await ask(() => go.open(pages.snapshot()));
      if (answer.status === "done") pending = !!answer.storage;
      return answer;
    },
    unavailable: UNAVAILABLE,
    takeOver,
  });
  const { current, held, source } = opening;
  // A timed-out context request can still answer on its original pipe.
  const waiting = new WeakMap<TaskRegistryClient, Set<Promise<void>>>();
  function outstanding() {
    const go = ports.registry();
    return go ? [...(waiting.get(go) ?? [])] : [];
  }
  // Each task's latest Cancel ticket until its result is answered, to know
  // what that result is about. Go keeps one per task as well.
  const tickets = new Map<string, string>();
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
        (go) => go.cancel(task),
        { taskId: task.taskId },
        async (answer) => {
          if (answer.status === "done") {
            tickets.set(task.taskId, answer.value.ticket);
          }
        },
      ),
    cancelled: (ticket, result) => {
      // Known once the ticket was answered, which the caller waited for.
      const taskId = [...tickets].find(([, latest]) => latest === ticket)?.[0];
      return command(
        (go) => go.cancelled(ticket, result),
        { taskId, report: true },
        async () => {
          if (taskId !== undefined && tickets.get(taskId) === ticket) {
            tickets.delete(taskId);
            pages.clearActivity(taskId);
          }
        },
      );
    },
    observe: (task, fact) =>
      command((go) => observe(go, task, fact), {
        page: { task, fact },
        taskId: task.taskId,
        report: !("context" in fact),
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
          pages.remove(task.taskId);
          missed.delete(task.taskId);
          if (lost.delete(task.taskId)) offset++;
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
        const calls = waiting.get(go) ?? new Set<Promise<void>>();
        waiting.set(go, calls);
        const request = ask(() => go.recover());
        const ended = request.then(async (answer) => {
          const status =
            answer.status === "unknown" && answer.later
              ? await answer.later
              : answer.status;
          calls.delete(ended);
          if (ports.registry() !== go) return;
          if (status === "unknown") opening.doubt(go);
          if (answer.status === "unknown" && answer.later && !sealed())
            await published(() => ask(() => go.read()));
        });
        calls.add(ended);
        return request;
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
      if (!opening.reached)
        return !opening.unconfirmed && outstanding().length === 0;
      const answer = await command(async (go) => {
        const state = await go.read();
        return state.status === "done" && state.storage === "pending"
          ? go.open()
          : state;
      });
      if (answer.status === "done") pending = !!answer.storage;
      return (
        answer.status === "done" &&
        !answer.storage &&
        !opening.unconfirmed &&
        outstanding().length === 0 &&
        missed.size === 0
      );
    },
    seal: async (deadlineAt) => {
      const ended = async (): Promise<void> => {
        let last: Promise<unknown>;
        do {
          await (last = tail);
        } while (last !== tail);
        // In the tick the queue was seen idle: the drain is the last command.
        if (quit !== "finished") quit = "draining";
        const go = current();
        if (!go && pending) throw new Error("LIVE_TASK_SAVE_UNCONFIRMED");
        if (quit !== "finished" && go && held() !== null) {
          const drained = await ask(() => go.drain());
          if (drained.status !== "done") {
            throw new Error(
              drained.status === "refused" && !opening.unconfirmed
                ? "LIVE_TASK_SAVE_FAILED"
                : "LIVE_TASK_SAVE_UNCONFIRMED",
            );
          }
        }
        // The drain still lets a recovery store what it found.
        await Promise.all(outstanding());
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
      if (missed.size) {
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
      revision: state.revision + offset,
      tasks: state.tasks.map((task) =>
        lost.has(task.taskId)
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

  async function observe(
    go: TaskOwner,
    task: TaskRef,
    fact: TaskFact,
  ): Promise<RegistryAnswer<ProductTask>> {
    const known = held()?.tasks.find(
      (item) => item.taskId === task.taskId && item.turnId === task.turnId,
    );
    if (
      known &&
      "conversation" in fact &&
      current()?.usable &&
      pages.addresses.get(task.taskId) === fact.conversation
    )
      return { status: "done", value: known };
    const answer = await go.observe(task, fact);
    if (known && "conversation" in fact) {
      if (answer.status === "done")
        pages.addresses.set(task.taskId, fact.conversation);
      else pages.addresses.delete(task.taskId);
    }
    return answer;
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
        const page = about.page;
        const answer = await sendNow(send, late);
        if (
          !late &&
          answer.status !== "refused" &&
          page &&
          source()?.ref(page.task.taskId)?.turnId === page.task.turnId
        )
          pages.seen(page.task, page.fact);
        if (answer.status === "unknown") opening.loseAnswer();
        if (
          taskId !== undefined &&
          report &&
          (answer.status === "unknown" || answer.status === "unavailable")
        ) {
          if (!lost.has(taskId)) {
            lost.add(taskId);
            offset++;
          }
          pages.addresses.delete(taskId);
          if (!late && answer.status === "unavailable") missed.add(taskId);
        }
        await after?.(answer);
        if (
          answer.status === "done" &&
          answer.storage === "pending" &&
          report
        ) {
          pending = true;
          return { status: "refused", code: "TASK_STATE_UNAVAILABLE" } as const;
        }
        return answer;
      });
    // A late command waits for nothing: it is never sent.
    return late ? run() : enqueue(run);
  }

  function takeOver(
    kept: ReadonlyMap<string, string>,
    revision: number,
    shown: number,
  ) {
    pages.retain(kept);
    lost.clear();
    missed.clear();
    offset = Math.max(offset, shown - revision) + 1;
    tickets.clear();
    opening.confirm();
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
