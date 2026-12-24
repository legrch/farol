import type {
  ProductTask,
  ProductTasksState,
} from "../../../src/modules/chat/contract/product-task";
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
// their file. This file only orders the commands, publishes what Go answered,
// classifies what did not end as done and keeps the reports Go did not store.
// Go serves requests concurrently, so one command is sent at a time, in call
// order. Nothing is changed here ahead of an answer, and nothing that may have
// been stored is sent twice.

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
  // Changes when a turn of Go's begins or ends on the task.
  turnMark: (taskId: string) => number;
  // Go refused a native Agent's start: what the caller saved for it goes.
  agentStartRolledBack: (taskId: string) => Promise<void>;
}>;

// What says that the tasks another writer of the same registry wrote to, Go's
// Route B turns, have ended.
export type WritersEnded = Readonly<{
  // The tasks of the turns claimed in this run.
  tasks: ReadonlySet<string>;
  // The end of one of them was not confirmed.
  unconfirmed: boolean;
}>;

export type RemoteTaskOwner = TaskOwner &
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
    /**
     * Go may have changed the tasks with no command of this process: they are
     * read again and published. One read at a time, and one more where this was
     * called meanwhile; none once Quit has sealed.
     */
    refresh(): void;
    /**
     * Quit: waits for `writers`, repays, drains, takes no more. A task of an
     * ended turn that Go still reports as running has a write it owes, so the
     * saves are not confirmed.
     */
    seal(deadlineAt: number, writers: Promise<WritersEnded>): Promise<void>;
  }>;

const UNAVAILABLE = {
  status: "unavailable",
  code: "TASK_STATE_UNAVAILABLE",
} as const;

// How long after an open that gave no tasks the next one is asked for.
const openPauseMs = 5_000;

// What a Cancel or a page reports. One Go provably did not store is owed to it,
// and is sent again before anything else about its task.
type Report = "cancelled" | "activity" | "window" | "conversation";
// A page's activity or window, after which Go's result depends on it alone.
const decisive: readonly string[] = ["running", "outcome_unknown", "failed"];

type Owed = Readonly<{
  report: Report;
  // What a page or a window showed.
  value?: string | undefined;
  // Reported after Quit had taken the last command.
  late: boolean;
  send: (go: TaskOwner) => Promise<RegistryAnswer<unknown>>;
}>;

// What a command reports about which task.
type About = Readonly<{
  taskId?: string | undefined;
  report?: Report;
  value?: string | undefined;
}>;

// An observation a turn has passed: neither sent nor owed.
const PASSED = {
  status: "refused",
  code: "TASK_OBSERVATION_PASSED",
} as const;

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
  // Open did not give this run the tasks.
  let closedOff = false;
  // The client whose open gave them. Once its core is gone what it holds is
  // shown until the next one has read the file.
  let given: TaskRegistryClient | null = null;
  // From when an open that gave no tasks may be asked for again. Null while none
  // is wanted: none was asked, one is under way, or the last one gave the tasks
  // or is unknown, which is never repeated.
  let openAgainAt: number | null = null;
  // An open has been asked for, so no later one is the start's.
  let asked = false;
  // The client whose open was answered unknown.
  let doubtedBy: TaskRegistryClient | null = null;
  // A change may still be unsaved: open was unknown, or gave this run the tasks.
  let reached = false;
  let restored = false;
  // Quit: no command is taken, and then none that still waits is sent.
  let sealed = false;
  let gaveUp = false;
  // An answer was unknown: what the file holds is not known to this run.
  let unconfirmed = false;
  // The reports each task owes, and the tasks of which one was answered
  // unknown: that is never sent again.
  const owed = new Map<string, readonly Owed[]>();
  const lost = new Set<string>();
  const doubted = (taskId: string): boolean =>
    owed.has(taskId) || lost.has(taskId);
  // The renderer takes a changed state only under a higher revision, so every
  // change of what is shown as doubted adds one to Go's.
  let shownSteps = 0;
  // Each task's latest Cancel ticket until its result is answered, to know
  // what that result is about. Go keeps one per task as well.
  const tickets = new Map<string, string>();
  let tail: Promise<unknown> = Promise.resolve();

  const source = (): TaskRegistryClient | null => given ?? ports.registry();
  const held = (): ProductTasksState | null =>
    closedOff ? null : (source()?.state ?? null);
  // Where a request may go: the core that gave the tasks, or the one there is
  // while none gave any. Another one is sent nothing before its open.
  const current = (): TaskRegistryClient | null => {
    const go = ports.registry();
    return given === null || given === go ? go : null;
  };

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

  const shown = (taskId: string): boolean =>
    held()?.tasks.some((task) => task.taskId === taskId) === true;

  // A change of what is owed, counted where it changes what is shown.
  function mark(taskId: string, change: () => void): void {
    const was = doubted(taskId);
    change();
    if (was !== doubted(taskId)) shownSteps += 1;
  }

  function keep(taskId: string, list: readonly Owed[]): void {
    mark(taskId, () => {
      if (list.length > 0) owed.set(taskId, list);
      else owed.delete(taskId);
    });
  }

  // Which owed reports a new one makes say nothing. Cancels keep theirs. An
  // address is only where it is now. A page's activity and window count in
  // order with the Cancels' results, so none is replaced across one: there a
  // decisive report stands for all of its kind, an idle or an opened one only
  // for an earlier one like it.
  function replaced(list: readonly Owed[], item: Owed): ReadonlySet<Owed> {
    if (item.report === "cancelled") return new Set();
    const address = item.report === "conversation";
    const turned = list.map((other) => other.report === "cancelled");
    return new Set(
      list
        .slice(address ? 0 : turned.lastIndexOf(true) + 1)
        .filter(
          (other) =>
            other.report === item.report &&
            (address ||
              decisive.includes(item.value!) ||
              other.value === item.value),
        ),
    );
  }

  // Only a task that is shown can owe anything.
  function owe(taskId: string, item: Owed): void {
    if (!shown(taskId)) return;
    const list = owed.get(taskId) ?? [];
    const dropped = replaced(list, item);
    // A late report takes nothing from what Quit still has to answer for.
    const late = item.late && [...dropped].every((other) => other.late);
    keep(taskId, [
      ...list.filter((other) => !dropped.has(other)),
      { ...item, late },
    ]);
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
    return late || gaveUp || !go || held() === null
      ? UNAVAILABLE
      : ask(() => send(go));
  }

  // Sends what a task owes, in order; the answer that stopped it, if one did.
  async function repay(taskId: string): Promise<NotSent | null> {
    for (;;) {
      const item = owed.get(taskId)?.[0];
      if (!item) return null;
      // Quit's drain is the last request, also beside an update that waits.
      if (sealed) return UNAVAILABLE;
      const answer = await sendNow(item.send);
      if (notStored(answer)) return answer;
      // Stored, or refused as no longer of the task, or unknown.
      if (answer.status === "unknown") {
        unconfirmed = true;
        mark(taskId, () => lost.add(taskId));
      }
      keep(taskId, owed.get(taskId)?.filter((other) => other !== item) ?? []);
    }
  }

  const repayAll = () =>
    enqueue(() =>
      published(async () => {
        for (const taskId of [...owed.keys()]) await repay(taskId);
      }),
    );

  // A page reports its address four times a second. One Go already holds, with
  // none owed or unknown, is answered here while Go is there.
  function heldAddress(
    task: TaskRef,
    fact: TaskFact,
  ): RegistryAnswer<ProductTask> | null {
    const go = current();
    if (!("conversation" in fact) || lost.has(task.taskId) || !go?.usable)
      return null;
    const known = held()?.tasks.find(
      (item) => item.taskId === task.taskId && item.turnId === task.turnId,
    );
    return known &&
      !owed.get(task.taskId)?.some((item) => item.report === "conversation") &&
      go.conversationUrl(task.taskId) === fact.conversation
      ? { status: "done", value: known }
      : null;
  }

  function command<T>(
    send: (go: TaskOwner) => Promise<RegistryAnswer<T>>,
    about: About = {},
    after?: (answer: RegistryAnswer<T>) => Promise<void>,
  ): Promise<RegistryAnswer<T>> {
    openAgain();
    const late = sealed;
    const run = () =>
      published(async () => {
        const { taskId, report, value } = about;
        const behind =
          taskId === undefined || late ? null : await repay(taskId);
        // Behind what is owed a report waits its turn.
        const answer: RegistryAnswer<T> =
          behind && report ? behind : await sendNow(send, late);
        if (answer.status === "unknown") unconfirmed = true;
        if (taskId !== undefined) {
          if (answer.status === "unknown" && report) {
            mark(taskId, () => lost.add(taskId));
          } else if (report && notStored(answer)) {
            owe(taskId, { report, value, late, send });
          }
        }
        await after?.(answer);
        return answer;
      });
    // A late command waits for nothing: it is never sent.
    return late ? run() : enqueue(run);
  }

  // A route for every task that has none, or no new one.
  function restore(
    go: TaskOwner,
    state: ProductTasksState,
    start: boolean,
  ): void {
    const staged = new Map<string, Route>();
    try {
      for (const { taskId, label } of state.tasks) {
        if (ports.liveTaskRoutes.has(taskId)) continue;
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
    // A file that was never written has revision 0 and no task. Only the open
    // of the start selects: a later one leaves the selection as the owner has
    // it, who may be on the home page.
    restored = state.revision > 0 || state.tasks.length > 0;
    if (restored && start) {
      ports.setSelectedTaskId(state.tasks[0]?.taskId ?? "");
    }
  }

  // Another core has read the file, which decides what the last one did not
  // answer, so the doubts of the run end. Of what was owed, certainly not
  // stored, an address is still sent, and what a page did unless the file holds
  // the task's outcome as unknown: a turn's unknown outcome stays unknown.
  async function takeOver(
    state: ProductTasksState,
    before: ProductTasksState | null,
    shown: number,
  ): Promise<void> {
    const kept = new Map(
      state.tasks.map((task) => [task.taskId, task.lifecycle]),
    );
    for (const { taskId } of before?.tasks ?? []) {
      if (kept.has(taskId)) continue;
      ports.liveTaskRoutes.get(taskId)?.dispose();
      ports.liveTaskRoutes.delete(taskId);
    }
    const selected = ports.selectedTaskId();
    if (selected !== "" && !kept.has(selected)) {
      ports.setSelectedTaskId(state.tasks[0]?.taskId ?? "");
      ports.selectionMoved();
    }
    for (const [taskId, list] of owed) {
      const lifecycle = kept.get(taskId);
      const still = list.filter(
        (item) =>
          item.report === "conversation" ||
          (item.report === "activity" && lifecycle !== "outcome_unknown"),
      );
      if (lifecycle !== undefined && still.length > 0) owed.set(taskId, still);
      else owed.delete(taskId);
    }
    lost.clear();
    tickets.clear();
    unconfirmed = false;
    // A changed view is taken only under a higher revision than the one shown.
    shownSteps = Math.max(shownSteps, shown - state.revision) + 1;
    for (const taskId of [...owed.keys()]) await repay(taskId);
  }

  async function opening(
    start: boolean,
  ): Promise<RegistryAnswer<ProductTasksState>> {
    const go = ports.registry();
    // Nothing of the tasks is shown before their routes exist.
    if (given === null) closedOff = true;
    if (!go || sealed) return UNAVAILABLE;
    const shown = view()?.revision ?? 0;
    const answer = await ask(() => go.open());
    reached ||= answer.status === "unknown";
    if (answer.status === "unknown") {
      unconfirmed = true;
      doubtedBy = go;
    }
    if (answer.status !== "done") return answer;
    try {
      restore(go, answer.value, start);
    } catch {
      return UNAVAILABLE;
    }
    const last = given;
    given = go;
    closedOff = false;
    reached = true;
    if (last === null) {
      // What another core's open left unknown, this one has read.
      if (doubtedBy !== null && doubtedBy !== go) unconfirmed = false;
    } else if (last !== go) {
      await takeOver(answer.value, last.state, shown);
    }
    return answer;
  }

  function open(): Promise<RegistryAnswer<ProductTasksState>> {
    openAgainAt = null;
    const start = !asked;
    asked = true;
    return enqueue(() =>
      published(async () => {
        const answer = await opening(start);
        if (answer.status === "refused" || answer.status === "unavailable") {
          openAgainAt = performance.now() + openPauseMs;
        }
        return answer;
      }),
    );
  }

  // A refusal at open may pass, so a later read or command asks for the tasks
  // again, ahead of itself in the queue.
  function openAgain(): void {
    if (!sealed && openAgainAt !== null && performance.now() >= openAgainAt) {
      void open();
    }
  }

  // For display: it does not wait for the commands.
  const read = (): Promise<RegistryAnswer<ProductTasksState>> => {
    openAgain();
    return published(async () => {
      const go = current();
      return !go || held() === null ? UNAVAILABLE : ask(() => go.read());
    });
  };
  let reading = false;
  let raised = false;
  const refresh = (): void => {
    raised = true;
    if (reading) return;
    reading = true;
    void (async () => {
      while (raised && !sealed) {
        raised = false;
        await read();
      }
      reading = false;
    })();
  };

  return {
    get state() {
      return view();
    },
    ref: (taskId) => (held() === null ? null : (source()?.ref(taskId) ?? null)),
    conversationUrl: (taskId) =>
      held() === null ? null : (source()?.conversationUrl(taskId) ?? null),
    open,
    read,
    refresh,
    // A judgement changes nothing, so it waits behind no command.
    steps: (query) => {
      // Nothing goes behind Quit's drain. A desktop that takes no command
      // says what Go would have said first.
      if (sealed || gaveUp) {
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
    admit: (request: TaskAdmission) => command((go) => go.admit(request)),
    cancel: (task: TaskRef, epoch) =>
      command(
        // A new ticket would make Go refuse the result still owed for the
        // older one, so none is asked for while one is owed.
        async (go) =>
          owed.get(task.taskId)?.some((item) => item.report === "cancelled")
            ? UNAVAILABLE
            : go.cancel(task, epoch),
        { taskId: task.taskId },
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
        { taskId, report: "cancelled" },
        async () => {
          if (taskId !== undefined && tickets.get(taskId) === ticket) {
            tickets.delete(taskId);
          }
        },
      );
    },
    observe: (task, fact: TaskFact) => {
      // What a page or a window showed may be sent late, queued or owed. Once a
      // turn has begun or ended since, it would undo what Go wrote then.
      const seen =
        "activity" in fact || "window" in fact
          ? ports.turnMark(task.taskId)
          : null;
      return command(
        async (go) =>
          seen !== null && seen !== ports.turnMark(task.taskId)
            ? PASSED
            : (heldAddress(task, fact) ?? go.observe(task, fact)),
        {
          taskId: task.taskId,
          ...("activity" in fact
            ? { report: "activity", value: fact.activity }
            : "window" in fact
              ? { report: "window", value: fact.window }
              : "conversation" in fact
                ? { report: "conversation" }
                : {}),
        },
        // Only a proven refusal: an unknown or unsent start keeps what was
        // saved for it.
        async (answer) => {
          if ("agentStart" in fact && answer.status === "refused") {
            await ports
              .agentStartRolledBack(task.taskId)
              .catch(() => undefined);
          }
        },
      );
    },
    edit: (task, change: TaskEdit) =>
      command((go) => go.edit(task, change), { taskId: task.taskId }),
    close: (task) =>
      command(
        (go) => go.close(task),
        { taskId: task.taskId },
        async (answer) => {
          if (answer.status !== "done") return;
          tickets.delete(task.taskId);
          mark(task.taskId, () => {
            owed.delete(task.taskId);
            lost.delete(task.taskId);
          });
        },
      ),
    drain: () => command((go) => go.drain()),
    writable: () => held() !== null && current()?.usable === true,
    loaded: () => current() !== null && held() !== null && restored,
    saved: async () => {
      // An open still running is waited for, like any command.
      await enqueue(async () => undefined);
      // A run that was never given the tasks sends no change, and an open that
      // was answered has ended its write, so nothing of it is being saved.
      // Holding an update here would keep a build that cannot open them from
      // being replaced.
      if (!reached) return true;
      await repayAll();
      // Go answers a read after the change it was running.
      return (
        (await command((go) => go.read())).status === "done" &&
        owed.size + lost.size === 0 &&
        !unconfirmed
      );
    },
    seal: async (deadlineAt, writers) => {
      const ended = async (): Promise<void> => {
        const written = await writers;
        if (written.unconfirmed) unconfirmed = true;
        let last: Promise<unknown>;
        do {
          void repayAll();
          await (last = tail);
        } while (last !== tail);
        // In the tick the queue was seen idle: the drain is the last command.
        sealed = true;
        const go = current();
        if (gaveUp || !go || held() === null) return;
        const drained = await ask(() => go.drain());
        if (drained.status === "done") {
          unconfirmed ||= drained.value.running.some(
            (task) =>
              written.tasks.has(task.taskId) &&
              (task.lifecycle === "running" || task.turnInFlight === true),
          );
          return;
        }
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
        ports.registry()?.giveUp();
      }
      if (unconfirmed) throw new Error("LIVE_TASK_SAVE_UNCONFIRMED");
      if ([...owed.values()].flat().some((item) => !item.late)) {
        throw new Error("LIVE_TASK_SAVE_FAILED");
      }
    },
  };
}
