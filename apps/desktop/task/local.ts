import { randomUUID } from "node:crypto";
import {
  LiveTaskRegistry,
  type LiveTaskAdmission,
} from "../../../src/apps/desktop/live-task-registry";
import type {
  ProductTask,
  ProductTaskAgent,
  ProductTasksState,
} from "../../../src/modules/chat/contract/product-task";
import type { PromotionFence } from "../host/fence";
import type {
  RegistryAnswer,
  TaskAdmission,
  TaskDrained,
  TaskEdit,
  TaskFact,
  TaskOwner,
  TaskRef,
} from "./owner";
import { createTaskPersist, type TaskPersistPorts } from "./persist";
import { createTurnTable, type CancelTicket } from "./turns";

// The task owner in this process: the registry, the two files' worth of state it
// is stored with, its save queue, the promotion lease and the turn table. Every
// method changes the state before its first await, except where the lease is
// taken first, so the order of a change's effects is fixed by the call. A save
// that failed or cannot be shown to have happened is answered `unknown`, one
// that was never started `unavailable`, and nothing here repeats either.

export type LocalTaskOwnerPorts = Pick<
  TaskPersistPorts,
  | "liveTaskStore"
  | "setLiveTaskStore"
  | "liveTaskPersistence"
  | "setLiveTaskPersistence"
  | "setLiveTaskRegistryRestored"
  // The routes of the tasks read at start are built before the registry takes
  // them, and the first of those tasks is selected.
  | "setSelectedTaskId"
  | "chatGptHomeUrl"
  | "liveTaskRoutes"
  | "createLiveChatGptRoute"
  | "statePaths"
  | "openStore"
  // The published state changed as part of a write.
  | "publishTasksState"
  | "env"
> &
  Readonly<{
    liveTaskRegistryRestored: () => boolean;
    promotion?: PromotionFence;
    // A native Agent's start was not kept: what the caller saved for it goes,
    // while the lease is still held.
    agentStartRolledBack: (taskId: string) => Promise<void>;
    // The identities of a new task; a test names them.
    newId?: () => string;
  }>;

export type LocalTaskOwner = TaskOwner &
  Readonly<{
    /** The file was opened: a change can be saved. */
    writable(): boolean;
    /** The stored tasks were read, so a task that is not held is gone. */
    loaded(): boolean;
    /** Quit: waits for `writers`, then drains and takes no more saves. */
    seal(deadlineAt: number, writers: Promise<void>): Promise<void>;
  }>;

type Refusal = Readonly<{ status: "refused"; code: string }>;

const refused = (code: string): Refusal => ({ status: "refused", code });

const done = <T>(value: T) => ({ status: "done", value }) as const;

// An Agent that runs, or whose result was not delivered, owes the task.
const pending = (agent: ProductTaskAgent | null | undefined): boolean =>
  agent?.phase === "running" ||
  (agent?.phase === "completed" && agent.parentDelivery !== "acknowledged");

export function createLocalTaskOwner(
  ports: LocalTaskOwnerPorts,
  // A test seeds the tasks it needs; the desktop starts with none.
  registry: LiveTaskRegistry = new LiveTaskRegistry(5, ports.promotion),
): LocalTaskOwner {
  const newId = ports.newId ?? randomUUID;
  const conversationUrls = new Map<string, string | null>();
  const turns = createTurnTable();
  // The latest Cancel of each task: one is admitted at a time.
  const tickets = new Map<
    string,
    Readonly<{ name: string; turnId: string; ticket: CancelTicket }>
  >();
  // Tasks whose running mark was not saved, until `begin` reads it.
  const lostMarks = new Set<string>();
  // The one save the contexts written in one tick share.
  let contextSave: Promise<void> | null = null;

  const publish = (): void => ports.publishTasksState();
  // A rollback restores the tasks as a new state: publish it wherever it runs.
  registry.onRollback(publish);

  // A change whose save failed is shown as unknown, not as saved.
  function surfaceFailure(taskId: string): void {
    if (!registry.get(taskId)) return;
    registry.setLifecycle(taskId, "outcome_unknown");
    publish();
  }

  const persist = createTaskPersist({
    ...ports,
    liveTaskRegistry: registry,
    liveTaskConversationUrls: conversationUrls,
    surfaceLiveTaskPersistenceFailure: (taskId) => {
      lostMarks.add(taskId);
      surfaceFailure(taskId);
    },
  });
  const save = (): Promise<void> => persist.persist();

  const unconfirmed = () =>
    ({
      status: "unknown",
      code: "TASK_STATE_UNCONFIRMED",
      seen: registry.snapshot(),
    }) as const;
  const unavailable = {
    status: "unavailable",
    code: "TASK_STATE_UNAVAILABLE",
  } as const;
  // The queue rejects with this word only for a save it never started.
  const lost = (error: unknown) =>
    error instanceof Error && error.message === "LIVE_TASK_STATE_UNAVAILABLE"
      ? unavailable
      : unconfirmed();

  // The change is made; the answer is what became of its save.
  async function saved<T>(
    value: T,
    onLost?: () => void,
    write: () => Promise<void> = save,
  ): Promise<RegistryAnswer<T>> {
    try {
      await write();
    } catch (error) {
      onLost?.();
      return lost(error);
    }
    return done(value);
  }

  // The task a command is about, while the admission it names still holds it.
  const held = (task: TaskRef): Refusal | Readonly<{ held: ProductTask }> => {
    const current = registry.get(task.taskId);
    if (!current) return refused("TASK_NOT_FOUND");
    if (current.turnId !== task.turnId) return refused("TASK_TURN_STALE");
    return { held: current };
  };

  // Writes a lifecycle a turn or a route reported; a failed save is surfaced.
  function move(
    taskId: string,
    lifecycle: ProductTask["lifecycle"],
  ): Promise<RegistryAnswer<ProductTask>> {
    const current = registry.get(taskId);
    if (current?.lifecycle === lifecycle) return Promise.resolve(done(current));
    if (!registry.setLifecycle(taskId, lifecycle))
      return Promise.resolve(refused("TASK_NOT_FOUND"));
    const written = registry.get(taskId)!;
    publish();
    return saved(written, () => surfaceFailure(taskId));
  }

  async function startAgent(
    task: ProductTask,
    agent: ProductTaskAgent,
  ): Promise<RegistryAnswer<ProductTask>> {
    const started = await registry.startAgentDurable(
      task.taskId,
      agent,
      save,
      () => ports.agentStartRolledBack(task.taskId),
    );
    if (started.ok) return done(registry.get(task.taskId) ?? task);
    return started.code === "TASK_STATE_UNAVAILABLE"
      ? unconfirmed()
      : refused(started.code);
  }

  function observe(
    ref: TaskRef,
    fact: TaskFact,
  ): Promise<RegistryAnswer<ProductTask>> {
    // Not an `async` function: a publication that throws does so in the
    // caller's own tick, where the caller catches it.
    const found = held(ref);
    if ("status" in found) return Promise.resolve(found);
    const { held: task } = found;
    const { taskId } = task;
    if ("window" in fact) {
      if (fact.window === "opened") {
        return task.lifecycle === "failed"
          ? move(taskId, "idle")
          : Promise.resolve(done(task));
      }
      // Loading a surface does not resolve an existing obligation or replace a
      // completion the activity reports already gave.
      return task.lifecycle === "running" ||
        task.lifecycle === "outcome_unknown" ||
        task.lifecycle === "completed"
        ? Promise.resolve(done(task))
        : move(taskId, "failed");
    }
    if ("activity" in fact) {
      return move(
        taskId,
        fact.activity !== "idle"
          ? fact.activity
          : task.lifecycle === "running"
            ? "completed"
            : task.lifecycle,
      );
    }
    if ("conversation" in fact) {
      if (conversationUrls.get(taskId) === fact.conversation)
        return Promise.resolve(done(task));
      conversationUrls.set(taskId, fact.conversation);
      return saved(task, () => surfaceFailure(taskId));
    }
    if ("agentStart" in fact) return startAgent(task, fact.agentStart);
    if ("agent" in fact) {
      if (!registry.setAgent(taskId, fact.agent))
        return Promise.resolve(refused("TASK_NOT_FOUND"));
      return saved(registry.get(taskId)!);
    }
    if (!registry.setContext(taskId, fact.context))
      return Promise.resolve(refused("TASK_NOT_FOUND"));
    contextSave ??= Promise.resolve().then(() => {
      contextSave = null;
      return save();
    });
    const shared = contextSave;
    return saved(registry.get(taskId)!, undefined, () => shared);
  }

  async function admit(
    request: TaskAdmission,
  ): Promise<RegistryAnswer<ProductTask>> {
    const thread = request.origin === "thread" ? request : null;
    const labels = new Set(registry.snapshot().tasks.map((task) => task.label));
    const kind = thread ? "Codex" : "ChatGPT";
    let ordinal = 1;
    while (labels.has(`${kind} task ${ordinal}`)) ordinal += 1;
    const task: ProductTask = {
      // A thread runs in the task with its own identity.
      taskId: thread?.threadId ?? newId(),
      sessionId: thread?.threadId ?? newId(),
      turnId: newId(),
      label: `${kind} task ${ordinal}`,
      provider: "chatgpt",
      requestedModel: "Account default",
      observedModel: null,
      requestedMode: "Account default",
      observedMode: null,
      hasComputer: false,
      pinned: false,
      lifecycle: thread ? "running" : "idle",
    };
    // S35-03/2: admits and persists under the same cross-process lease a
    // promotion holds, so this cannot land in the gap after a promotion's drain
    // check validated nothing running and before its placement.
    let admitted: LiveTaskAdmission;
    try {
      admitted = await registry.admitDurable(task, save);
    } catch (error) {
      return lost(error);
    }
    if (admitted.status === "capacity") return refused("TASK_CAPACITY_REACHED");
    if (admitted.status !== "admitted")
      return refused("TASK_ROUTE_UNAVAILABLE");
    if (thread) turns.open(task.taskId, thread.epoch);
    conversationUrls.set(task.taskId, null);
    return done(admitted.task);
  }

  return {
    get state(): ProductTasksState {
      return registry.snapshot();
    },
    ref: (taskId) => {
      const task = registry.get(taskId);
      return task ? { taskId, turnId: task.turnId } : null;
    },
    conversationUrl: (taskId) => conversationUrls.get(taskId) ?? null,
    open: async () => {
      const before = ports.liveTaskPersistence();
      await persist.initialize();
      if (ports.liveTaskStore()) return done(registry.snapshot());
      // A store dropped after a save began may have written.
      return ports.liveTaskPersistence() === before
        ? unavailable
        : unconfirmed();
    },
    read: async () => done(registry.snapshot()),
    admit,
    // S35-03: a later turn of an existing task takes the lease a first turn's
    // admission takes; a live promotion refuses it before submission.
    begin: async (ref) => {
      const found = held(ref);
      if ("status" in found) return found;
      lostMarks.delete(ref.taskId);
      if (!(await persist.markRunningDurable(ref.taskId)))
        return refused("TASK_ROUTE_UNAVAILABLE");
      return lostMarks.delete(ref.taskId)
        ? unconfirmed()
        : done(registry.get(ref.taskId) ?? found.held);
    },
    launch: async (ref, epoch) => {
      const found = held(ref);
      if ("status" in found) return found;
      turns.open(ref.taskId, epoch);
      if (registry.setTurnInFlight(ref.taskId, true)) publish();
      return done(registry.get(ref.taskId)!);
    },
    // Not `async`, for the reason `observe` is not.
    settle: (ref, epoch, result) => {
      const found = held(ref);
      if ("held" in found && registry.setTurnInFlight(ref.taskId, false))
        publish();
      const lifecycle = turns.settle(ref.taskId, epoch, result);
      if ("status" in found) return Promise.resolve(found);
      return lifecycle === null
        ? Promise.resolve(done(registry.get(ref.taskId)!))
        : move(ref.taskId, lifecycle);
    },
    cancel: async (ref, epoch) => {
      const found = held(ref);
      if ("status" in found) return found;
      const { held: task } = found;
      if (pending(task.agent)) return refused("AGENT_ALREADY_RUNNING");
      const ticket = turns.startCancel(ref.taskId, epoch);
      // Only work that is running is cancelled: a task that is idle or has
      // ended keeps its lifecycle, and a turn Farol runs on its route for
      // another purpose, a summary say, is not the task's to cancel. A task
      // left unknown by an earlier Cancel whose turn is still in flight is
      // still running, and the owner may ask again.
      if (
        task.lifecycle !== "running" &&
        task.lifecycle !== "event_driven" &&
        !(task.lifecycle === "outcome_unknown" && ticket.inFlight)
      )
        return refused("TASK_NOT_RUNNING");
      const name = randomUUID();
      tickets.set(ref.taskId, { name, turnId: ref.turnId, ticket });
      return done({ revision: registry.snapshot().revision, ticket: name });
    },
    cancelled: async (name, epoch, result) => {
      const entry = [...tickets].find(([, kept]) => kept.name === name);
      if (!entry) return refused("TASK_TURN_STALE");
      const [taskId, { turnId, ticket }] = entry;
      tickets.delete(taskId);
      // A turn that has settled on its own, or been replaced, keeps what it
      // has.
      if (
        "status" in held({ taskId, turnId }) ||
        !turns.finishCancel(ticket, epoch, result)
      )
        return refused("TASK_TURN_STALE");
      registry.setLifecycle(taskId, result);
      const written = registry.get(taskId)!;
      publish();
      return saved(written, () => {
        // The click has been answered and its result cannot be kept: no later
        // change is taken on a file that may not hold it.
        ports.setLiveTaskStore(null);
        surfaceFailure(taskId);
      });
    },
    observe,
    // A failed save reverts only what this call wrote: other writers run while
    // it waits.
    edit: async (ref, change: TaskEdit) => {
      const found = held(ref);
      if ("status" in found) return found;
      const before = registry.snapshot();
      const changed =
        "label" in change
          ? registry.rename(ref.taskId, change.label)
          : registry.setPinned(ref.taskId, change.pinned);
      if (!changed) return refused("TASK_NOT_FOUND");
      const mutated = registry.snapshot();
      return saved(registry.get(ref.taskId)!, () =>
        registry.rollback(before, mutated),
      );
    },
    close: async (ref) => {
      const found = held(ref);
      if ("status" in found) return found;
      const before = registry.snapshot();
      if (!registry.remove(ref.taskId)) return refused("TASK_NOT_FOUND");
      const mutated = registry.snapshot();
      const answer = await saved(null, () =>
        registry.rollback(before, mutated),
      );
      if (answer.status === "done") {
        conversationUrls.delete(ref.taskId);
        tickets.delete(ref.taskId);
        turns.forget(ref.taskId);
      }
      return answer;
    },
    drain: async (): Promise<RegistryAnswer<TaskDrained>> => {
      const kept = await persist.drain();
      if (!kept) return unconfirmed();
      const { revision, tasks } = registry.snapshot();
      return done({
        revision,
        running: tasks.filter((task) => task.lifecycle === "running"),
      });
    },
    writable: () => ports.liveTaskStore() !== null,
    loaded: () =>
      ports.liveTaskStore() !== null && ports.liveTaskRegistryRestored(),
    seal: (deadlineAt, writers) => persist.close(deadlineAt, writers),
  };
}
