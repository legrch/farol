import { randomUUID } from "node:crypto";
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { liveTaskRecordSchemas } from "../../apps/desktop/task/record";
import type { TaskRegistryBridge } from "../../apps/desktop/bridge/registry";
import type {
  RegistryAnswer,
  TaskFact,
  TaskOwner,
  TaskQuery,
  TaskRef,
} from "../../apps/desktop/task/owner";
import {
  createRemoteTaskOwner,
  type RemoteTaskOwnerPorts,
} from "../../apps/desktop/task/remote";
import {
  createPromotionFence,
  PromotionLeaseLost,
  type PromotionFence,
  type PromotionLeaseFence,
} from "../../apps/desktop/host/fence";
import { orderAnswer, orderTable } from "./order";
import {
  ProductTaskSchema,
  ProductTasksStateSchema,
  type ProductTask,
  type ProductTaskAgent,
  type ProductTaskContext,
  type ProductTaskLifecycle,
  type ProductTasksState,
} from "../../src/modules/chat/contract/product-task";

// A fake of the Go task registry for tests of the desktop side: the same
// answers, refusals, revision steps and commit-after-save as
// `modules/task/{domain,app,desktop}/registry`. `tests/contract/task-registry`
// runs one script over it and over the built Go service and compares them.

// A turn of this run; it is never stored.
type Turn = {
  epoch: number;
  opened: boolean;
  settled: boolean;
  cancelled: boolean;
  cancelUnknown: boolean;
};

const newTurn = (epoch: number): Turn => ({
  epoch,
  opened: false,
  settled: false,
  cancelled: false,
  cancelUnknown: false,
});

type Held = Readonly<{
  revision: number;
  tasks: ProductTask[];
  urls: Map<string, string | null>;
  turns: Map<string, Turn>;
}>;

const pending = (agent: ProductTaskAgent | null | undefined): boolean =>
  agent?.phase === "running" ||
  (agent?.phase === "completed" && agent.parentDelivery !== "acknowledged");

const same = (a: unknown, b: unknown): boolean =>
  JSON.stringify(a) === JSON.stringify(b);

// What the file would hold.
const stored = (held: Held) => ({
  revision: held.revision,
  tasks: held.tasks.map(({ turnInFlight: _, ...task }) => ({
    ...task,
    provider: "chatgpt" as const,
    conversationUrl: held.urls.get(task.taskId) ?? null,
  })),
});

/** The tasks the fake holds; a test seeds and reads them directly. */
export class TestRegistry {
  held: Held = {
    revision: 0,
    tasks: [],
    urls: new Map(),
    turns: new Map(),
  };

  constructor(
    readonly capacity: number = 5,
    readonly promotion: PromotionFence = createPromotionFence(),
  ) {}

  admit(candidate: ProductTask) {
    const task = ProductTaskSchema.parse(candidate);
    if (this.held.tasks.length >= this.capacity)
      return { status: "capacity" as const };
    if (
      this.held.tasks.some(
        (current) =>
          current.taskId === task.taskId ||
          current.sessionId === task.sessionId ||
          current.turnId === task.turnId,
      )
    )
      return { status: "duplicate" as const };
    this.held = {
      ...this.held,
      revision: this.held.revision + 1,
      tasks: [...this.held.tasks, task],
    };
    return { status: "admitted" as const, task: { ...task } };
  }

  restore(state: ProductTasksState): void {
    const parsed = ProductTasksStateSchema.parse(state);
    this.held = {
      ...this.held,
      revision: parsed.revision,
      tasks: parsed.tasks,
    };
  }

  snapshot(): ProductTasksState {
    return ProductTasksStateSchema.parse({
      revision: this.held.revision,
      tasks: this.held.tasks,
    });
  }

  get(taskId: string): ProductTask | null {
    const task = this.held.tasks.find((item) => item.taskId === taskId);
    return task ? { ...task } : null;
  }

  private write(taskId: string, change: Partial<ProductTask>): boolean {
    const current = this.get(taskId);
    if (!current) return false;
    const next = ProductTaskSchema.parse({ ...current, ...change });
    if (same(current, next)) return true;
    this.held = {
      ...this.held,
      revision: this.held.revision + 1,
      tasks: this.held.tasks.map((item) =>
        item.taskId === taskId ? next : item,
      ),
    };
    return true;
  }

  setLifecycle(taskId: string, lifecycle: ProductTaskLifecycle): boolean {
    return this.write(taskId, { lifecycle });
  }
  setAgent(taskId: string, agent: ProductTaskAgent | null): boolean {
    return this.write(taskId, { agent });
  }
  setContext(taskId: string, context: ProductTaskContext | null): boolean {
    return this.write(taskId, { context });
  }
  rename(taskId: string, label: string): boolean {
    return this.write(taskId, { label });
  }
  setTurnInFlight(taskId: string, inFlight: boolean): boolean {
    const current = this.get(taskId);
    if (!current) return false;
    if ((current.turnInFlight === true) === inFlight) return false;
    return this.write(taskId, { turnInFlight: inFlight });
  }
  setPinned(taskId: string, pinned: boolean): boolean {
    if (!this.write(taskId, { pinned })) return false;
    this.held = {
      ...this.held,
      tasks: [...this.held.tasks].sort(
        (a, b) => Number(b.pinned) - Number(a.pinned),
      ),
    };
    return true;
  }
  remove(taskId: string): boolean {
    if (!this.get(taskId)) return false;
    this.held = {
      ...this.held,
      revision: this.held.revision + 1,
      tasks: this.held.tasks.filter((item) => item.taskId !== taskId),
    };
    return true;
  }
}

class Refused extends Error {
  constructor(readonly code: string) {
    super(code);
  }
}

const refuse = (code: string): never => {
  throw new Refused(code);
};

/** Thrown by a scripted save whose outcome Go could not confirm. */
export class Unconfirmed extends Error {}

/** What Go would write: the tasks with their stored addresses. */
export type Stored = ReturnType<typeof stored>;

export type FakeOptions = Readonly<{
  registry?: TestRegistry;
  // Stands for the file: it throws for a change proven not stored, or
  // `Unconfirmed`.
  save?: (state: Stored) => Promise<void>;
  // The identities Go makes.
  newId?: () => string;
  // Not opened yet: no state until `open`.
  closed?: boolean;
}>;

// What the registry's client also asks for. The desktop's owner does not: Go
// writes the task of a thread's turn in its own process.
export type WireTurns = Pick<
  TaskRegistryBridge,
  "admit" | "begin" | "launch" | "settle"
>;

export type FakeRegistry = Omit<TaskOwner, "admit"> &
  WireTurns &
  Readonly<{
    usable: boolean;
    giveUp: () => void;
    registry: TestRegistry;
    // Every command the desktop sent, in order.
    sent: string[];
    // The next command is applied and its answer is lost; the client is then
    // closed unless it is told to live on.
    loseNext(options?: Readonly<{ keepClient?: boolean }>): void;
  }>;

// What a query and the held task are called in the frozen table.
function judgedFacts(
  query: TaskQuery,
  task: ProductTask | null,
): Record<string, string> {
  const facts: Record<string, string> = {
    turn: query.turn ?? "none",
    task: !task
      ? "none"
      : task.agent?.phase === "running"
        ? "running"
        : pending(task.agent)
          ? "undelivered"
          : task.agent?.phase === "outcome_unknown"
            ? "unresolved"
            : "idle",
  };
  for (const name of [
    "closed",
    "demo",
    "pending",
    "writable",
    "busy",
    "ready",
    "page",
    "route",
    "closing",
    "surface",
  ] as const) {
    facts[name] = query[name] ? "1" : "0";
  }
  if (query.command === "thread") {
    const length = query.task?.length ?? 0;
    facts.identity = length >= 1 && length <= 120 ? "1" : "0";
    facts.live = task ? "1" : "0";
  }
  return facts;
}

const NAMED_STEPS: Readonly<Record<string, readonly string[]>> = {
  close: ["remove", "input", "context", "route"],
  clean: ["input", "context", "open"],
  create: [],
  activate: [],
  rename: [],
  pin: [],
  pass: [],
};
export const orderSteps = (
  command: string,
  answer: string,
): readonly string[] =>
  command === "agent" ? [] : (NAMED_STEPS[answer] ?? [answer]);

/**
 * Go's judgement of a command, answered from the frozen table over the tasks a
 * test holds.
 */
export function judge(
  held: (taskId: string) => ProductTask | null,
): TaskOwner["steps"] {
  return async (query) => {
    const answer = orderAnswer(
      orderTable(),
      query.command,
      judgedFacts(query, held(query.task ?? "")),
    );
    return /^[A-Z_]+$/.test(answer)
      ? { status: "refused", code: answer }
      : { status: "done", value: orderSteps(query.command, answer) };
  };
}

// As the wire carries a task: a cleared summary is left out.
const wired = (task: ProductTask): ProductTask => {
  const { agent, context, ...rest } = task;
  return {
    ...rest,
    ...(agent ? { agent } : {}),
    ...(context ? { context } : {}),
  };
};

export function fakeRegistry(options: FakeOptions = {}): FakeRegistry {
  const registry = options.registry ?? new TestRegistry();
  const newId = options.newId ?? randomUUID;
  const save = options.save ?? (async () => undefined);
  let opened = options.closed !== true;
  let fenced = false;
  let draining = false;
  let dead = false;
  let losing: Readonly<{ keepClient?: boolean }> | null = null;
  // What the client holds after a lost answer: what was answered before it.
  let frozen: ProductTasksState | null = null;
  const snapshot = (): ProductTasksState => {
    const { revision, tasks } = registry.snapshot();
    return { revision, tasks: tasks.map(wired) };
  };
  const published = () => frozen ?? snapshot();
  // Loses the answer of the command that began with `before`.
  function lose<T>(before: ProductTasksState, answer: T) {
    if (!losing) return answer;
    dead = losing.keepClient !== true;
    losing = null;
    if (dead) frozen = before;
    return {
      status: "unknown",
      code: "response_timeout",
      seen: null,
    } as const;
  }
  const sent: string[] = [];
  const tickets = new Map<
    string,
    Readonly<{
      name: string;
      turnId: string;
      epoch: number;
      inFlight: boolean;
      settled: boolean;
      after: number;
    }>
  >();
  let gate: Promise<unknown> = Promise.resolve();

  const copy = (held: Held): Held => ({
    revision: held.revision,
    tasks: held.tasks.map((task) => ({ ...task })),
    urls: new Map(held.urls),
    turns: new Map([...held.turns].map(([id, turn]) => [id, { ...turn }])),
  });

  type Draft = {
    -readonly [K in keyof Held]: Held[K];
  };

  const find = (draft: Draft, ref: TaskRef): number => {
    const index = draft.tasks.findIndex((task) => task.taskId === ref.taskId);
    if (index < 0) refuse("TASK_NOT_FOUND");
    if (draft.tasks[index]!.turnId !== ref.turnId) refuse("TASK_TURN_STALE");
    return index;
  };
  const patch = (
    draft: Draft,
    index: number,
    change: Partial<ProductTask>,
  ): void => {
    const current = draft.tasks[index]!;
    const next = { ...current, ...change };
    if (same(current, next)) return;
    draft.tasks[index] = next;
    draft.revision += 1;
  };
  const move = (draft: Draft, index: number, to: ProductTaskLifecycle) =>
    patch(draft, index, { lifecycle: to });
  const flight = (draft: Draft, index: number, on: boolean): void => {
    if ((draft.tasks[index]!.turnInFlight === true) === on) return;
    const { turnInFlight: _, ...rest } = draft.tasks[index]!;
    draft.tasks[index] = on ? { ...rest, turnInFlight: true } : rest;
    draft.revision += 1;
  };
  const turnOf = (draft: Draft, taskId: string): Turn =>
    draft.turns.get(taskId) ?? newTurn(0);
  const at = (turn: Turn, epoch: number): Turn =>
    turn.epoch === epoch ? turn : newTurn(epoch);

  function closed(): boolean {
    return !opened || fenced;
  }

  // One change: the next state, then the save, and only then the state.
  function change<T>(
    name: string,
    how: Readonly<{ leased?: boolean; drained?: boolean }>,
    transition: (draft: Draft) => (next: Held) => T,
    committed: () => void = () => undefined,
  ): Promise<RegistryAnswer<T>> {
    sent.push(name);
    const run = async (): Promise<RegistryAnswer<T>> => {
      if (dead) return { status: "unavailable", code: "backend_unavailable" };
      const apply = async (
        fence: PromotionLeaseFence,
      ): Promise<RegistryAnswer<T>> => {
        const draft = copy(registry.held) as Draft;
        const answer = transition(draft);
        if (!same(stored(draft), stored(registry.held))) {
          try {
            await fence();
            await save(stored(draft));
          } catch (error) {
            if (error instanceof PromotionLeaseLost) throw error;
            if (!(error instanceof Unconfirmed))
              return refuse("TASK_STATE_UNAVAILABLE");
            fenced = true;
            return {
              status: "unknown",
              code: "TASK_STATE_UNCONFIRMED",
              seen: snapshot(),
            };
          }
        }
        registry.held = draft;
        committed();
        return { status: "done", value: answer(draft) };
      };
      const before = snapshot();
      let result: RegistryAnswer<T>;
      try {
        if (closed()) refuse("TASK_STATE_UNAVAILABLE");
        if (draining && !how.drained) refuse("TASK_OPERATION_IN_PROGRESS");
        if (how.leased) {
          const held = await registry.promotion.withPromotionLease(apply);
          result = held.ok
            ? held.value
            : { status: "refused", code: "TASK_ROUTE_UNAVAILABLE" };
        } else result = await apply(async () => undefined);
      } catch (error) {
        if (!(error instanceof Refused)) throw error;
        result = { status: "refused", code: error.code };
      }
      return lose(before, result);
    };
    const result = gate.then(run);
    gate = result.catch(() => undefined);
    return result;
  }

  const answered = (taskId: string) => (next: Held) =>
    wired(next.tasks.find((task) => task.taskId === taskId)!);

  const lost = <T>(): RegistryAnswer<T> => ({
    status: "unavailable",
    code: "backend_unavailable",
  });

  function observe(ref: TaskRef, fact: TaskFact) {
    const start = "agentStart" in fact;
    return change("observe", { leased: start, drained: !start }, (draft) => {
      const index = find(draft, ref);
      const task = draft.tasks[index]!;
      const lifecycle = task.lifecycle;
      if ("window" in fact) {
        if (fact.window === "opened") {
          if (lifecycle === "failed") move(draft, index, "idle");
        } else if (
          lifecycle !== "running" &&
          lifecycle !== "outcome_unknown" &&
          lifecycle !== "completed"
        )
          move(draft, index, "failed");
      } else if ("activity" in fact) {
        const turn = turnOf(draft, ref.taskId);
        const open = turn.opened && !turn.settled && !turn.cancelled;
        if (fact.activity !== "idle") move(draft, index, fact.activity);
        else if (!open && lifecycle === "running")
          move(draft, index, "completed");
      } else if ("conversation" in fact) {
        draft.urls.set(ref.taskId, fact.conversation);
      } else if ("agentStart" in fact) {
        if (
          draft.tasks.some(
            (other) => other.taskId !== ref.taskId && pending(other.agent),
          )
        )
          refuse("AGENT_ALREADY_RUNNING");
        if (task.agent?.phase === "outcome_unknown")
          refuse("AGENT_ASSIGNMENT_OUTCOME_UNKNOWN");
        if (pending(task.agent)) refuse("AGENT_ALREADY_RUNNING");
        patch(draft, index, { agent: fact.agentStart });
      } else if ("agent" in fact) {
        if (fact.agent !== null || task.agent !== undefined)
          patch(draft, index, { agent: fact.agent });
      } else if (fact.context !== null || task.context !== undefined)
        patch(draft, index, { context: fact.context });
      return answered(ref.taskId);
    });
  }

  return {
    get usable() {
      return !dead;
    },
    giveUp: () => undefined,
    registry,
    sent,
    loseNext: (how = {}) => {
      losing = how;
    },
    get state() {
      return opened ? published() : null;
    },
    ref: (taskId) => {
      const task = opened ? registry.get(taskId) : null;
      return task ? { taskId, turnId: task.turnId } : null;
    },
    conversationUrl: (taskId) => registry.held.urls.get(taskId) ?? null,
    open: async () => {
      sent.push("open");
      if (dead) return lost();
      if (!opened) {
        const draft = copy(registry.held) as Draft;
        let reconciled = false;
        draft.tasks = draft.tasks.map((task) => {
          if (task.lifecycle !== "running") return task;
          reconciled = true;
          return { ...task, lifecycle: "outcome_unknown" };
        });
        if (reconciled) {
          draft.revision += 1;
          try {
            await save(stored(draft));
          } catch (error) {
            if (!(error instanceof Unconfirmed)) {
              return { status: "refused", code: "TASK_STATE_UNAVAILABLE" };
            }
            fenced = true;
            return {
              status: "unknown",
              code: "TASK_STATE_UNCONFIRMED",
              seen: null,
            };
          }
        }
        registry.held = draft;
        opened = true;
      }
      return lose(snapshot(), {
        status: "done",
        value: snapshot(),
      });
    },
    read: async () => {
      sent.push("read");
      if (dead) return lost();
      await gate;
      return lose<RegistryAnswer<ProductTasksState>>(
        published(),
        opened
          ? { status: "done", value: snapshot() }
          : { status: "refused", code: "TASK_STATE_UNAVAILABLE" },
      );
    },
    steps: async (query) =>
      dead ? lost() : judge((id) => registry.get(id))(query),
    admit: (request) => {
      const thread = request.origin === "thread" ? request : null;
      let taskId = "";
      return change("admit", { leased: true }, (draft) => {
        const ids = [newId(), newId(), newId()];
        const prefix = thread ? "Codex task " : "ChatGPT task ";
        let ordinal = 1;
        while (draft.tasks.some((task) => task.label === prefix + ordinal))
          ordinal += 1;
        if (draft.tasks.length >= registry.capacity)
          refuse("TASK_CAPACITY_REACHED");
        const task: ProductTask = {
          taskId: thread?.threadId ?? ids[0]!,
          sessionId: thread?.threadId ?? ids[1]!,
          turnId: ids[2]!,
          label: prefix + ordinal,
          provider: "chatgpt",
          requestedModel: "Account default",
          observedModel: null,
          requestedMode: "Account default",
          observedMode: null,
          hasComputer: false,
          pinned: false,
          lifecycle: thread ? "running" : "idle",
        };
        if (!ProductTaskSchema.safeParse(task).success)
          refuse("TASK_IDENTITY_INVALID");
        if (
          draft.tasks.some(
            (other) =>
              other.taskId === task.taskId ||
              other.sessionId === task.sessionId ||
              other.turnId === task.turnId,
          )
        )
          refuse("TASK_ROUTE_UNAVAILABLE");
        draft.tasks.push(task);
        draft.revision += 1;
        draft.urls.set(task.taskId, null);
        if (thread)
          draft.turns.set(task.taskId, {
            ...newTurn(thread.epoch),
            opened: true,
          });
        else draft.turns.delete(task.taskId);
        taskId = task.taskId;
        return answered(taskId);
      });
    },
    begin: (ref, epoch) =>
      change("begin", { leased: true }, (draft) => {
        const index = find(draft, ref);
        if (epoch === 0) refuse("TASK_COMMAND_INVALID");
        const turn = turnOf(draft, ref.taskId);
        if (epoch < turn.epoch) refuse("TASK_TURN_STALE");
        if (epoch === turn.epoch) turn.opened = true;
        else {
          draft.turns.set(ref.taskId, { ...newTurn(epoch), opened: true });
          move(draft, index, "running");
        }
        return answered(ref.taskId);
      }),
    launch: (ref, epoch) =>
      change("launch", {}, (draft) => {
        const index = find(draft, ref);
        const turn = turnOf(draft, ref.taskId);
        if (epoch === 0) refuse("TASK_COMMAND_INVALID");
        if (epoch !== turn.epoch || !turn.opened || turn.settled)
          refuse("TASK_TURN_STALE");
        flight(draft, index, true);
        return answered(ref.taskId);
      }),
    settle: (ref, epoch, result) =>
      change("settle", { drained: true }, (draft) => {
        const index = find(draft, ref);
        let turn = turnOf(draft, ref.taskId);
        if (epoch < turn.epoch) refuse("TASK_TURN_STALE");
        flight(draft, index, false);
        if (epoch !== 0) {
          turn = at(turn, epoch);
          turn.settled = true;
          draft.turns.set(ref.taskId, turn);
          if (turn.cancelled) return answered(ref.taskId);
        }
        move(
          draft,
          index,
          result === "outcome_unknown" || turn.cancelUnknown
            ? "outcome_unknown"
            : "idle",
        );
        return answered(ref.taskId);
      }),
    cancel: async (ref, epoch) => {
      sent.push("cancel");
      if (dead) return lost();
      await gate;
      const refused = (code: string) =>
        lose(published(), { status: "refused", code } as const);
      if (closed()) return refused("TASK_STATE_UNAVAILABLE");
      const task = registry.get(ref.taskId);
      if (!task) return refused("TASK_NOT_FOUND");
      if (task.turnId !== ref.turnId) return refused("TASK_TURN_STALE");
      const turn = registry.held.turns.get(ref.taskId) ?? newTurn(0);
      // A Cancel of no turn: an open turn has its own.
      const open = turn.opened && !turn.settled;
      if (epoch === 0 ? open : epoch < turn.epoch)
        return refused("TASK_TURN_STALE");
      const settled = epoch !== 0 && at(turn, epoch).settled;
      const inFlight = epoch !== 0 && !settled;
      if (pending(task.agent)) return refused("AGENT_ALREADY_RUNNING");
      if (
        task.lifecycle !== "running" &&
        !(task.lifecycle === "outcome_unknown" && inFlight)
      )
        return refused("TASK_NOT_RUNNING");
      const name = randomUUID();
      tickets.set(ref.taskId, {
        name,
        turnId: ref.turnId,
        epoch,
        inFlight,
        settled,
        after: turn.epoch,
      });
      return lose(published(), {
        status: "done",
        value: { revision: registry.held.revision, ticket: name },
      } as const);
    },
    cancelled: (name, epoch, result) => {
      let taskId = "";
      return change(
        "cancelled",
        { drained: true },
        (draft) => {
          const entry = [...tickets].find(([, kept]) => kept.name === name);
          if (!entry) refuse("TASK_TURN_STALE");
          const [id, ticket] = entry!;
          taskId = id;
          const index = draft.tasks.findIndex((task) => task.taskId === id);
          if (index < 0) refuse("TASK_NOT_FOUND");
          let turn = turnOf(draft, id);
          if (
            draft.tasks[index]!.turnId !== ticket.turnId ||
            epoch !== ticket.epoch ||
            (epoch === 0
              ? (turn.opened && !turn.settled) || turn.epoch !== ticket.after
              : epoch < turn.epoch) ||
            ticket.settled
          )
            refuse("TASK_TURN_STALE");
          if (ticket.inFlight) {
            turn = at(turn, epoch);
            draft.turns.set(id, turn);
            if (result === "cancelled") turn.cancelled = true;
            else if (turn.settled) refuse("TASK_TURN_STALE");
            else turn.cancelUnknown = true;
          }
          move(draft, index, result);
          return answered(id);
        },
        () => tickets.delete(taskId),
      );
    },
    observe,
    edit: (ref, edit) =>
      change("edit", {}, (draft) => {
        const index = find(draft, ref);
        if ("label" in edit) {
          const label = edit.label.trim();
          if (label.length < 1 || [...label].length > 80)
            refuse("TASK_COMMAND_INVALID");
          patch(draft, index, { label });
        } else if (draft.tasks[index]!.pinned !== edit.pinned) {
          draft.tasks[index] = { ...draft.tasks[index]!, pinned: edit.pinned };
          draft.tasks.sort((a, b) => Number(b.pinned) - Number(a.pinned));
          draft.revision += 1;
        }
        return answered(ref.taskId);
      }),
    close: (ref) =>
      change(
        "close",
        {},
        (draft) => {
          const index = find(draft, ref);
          if (pending(draft.tasks[index]!.agent))
            refuse("AGENT_ALREADY_RUNNING");
          draft.tasks.splice(index, 1);
          draft.urls.delete(ref.taskId);
          draft.turns.delete(ref.taskId);
          draft.revision += 1;
          return () => null;
        },
        () => tickets.delete(ref.taskId),
      ),
    drain: async () => {
      sent.push("drain");
      if (dead) return lost();
      await gate;
      if (!opened) return { status: "refused", code: "TASK_STATE_UNAVAILABLE" };
      draining = true;
      const { revision, tasks } = snapshot();
      return lose(published(), {
        status: "done",
        value: {
          revision,
          running: tasks.filter(
            (task) =>
              task.lifecycle === "running" ||
              task.turnInFlight === true ||
              task.agent?.phase === "running",
          ),
        },
      } as const);
    },
  };
}

// The desktop's task owner over the fake registry, opened and holding what the
// test seeded.
export function remoteOwner(
  options: FakeOptions &
    Readonly<{ ports?: Partial<RemoteTaskOwnerPorts> }> = {},
) {
  const go = fakeRegistry(options);
  const owner = createRemoteTaskOwner({
    registry: () => go,
    createLiveChatGptRoute: () => ({ dispose: () => undefined }),
    liveTaskRoutes: new Map(),
    chatGptHomeUrl: () => "https://chatgpt.com/",
    selectedTaskId: () => "",
    setSelectedTaskId: () => undefined,
    selectionMoved: () => undefined,
    publishTasksState: () => undefined,
    turnMark: () => 0,
    agentStartRolledBack: async () => undefined,
    ...options.ports,
  });
  return { owner, registry: go.registry, go };
}

// The live-task file in `root` as a previous run left it, in the bytes the Go
// owner writes (`infra/repos/registry` holds them to these).
export async function writeLiveTasks(
  root: string,
  state: Readonly<{ revision: number; tasks: readonly unknown[] }>,
): Promise<void> {
  const record = liveTaskRecordSchemas(ProductTaskSchema).record.parse({
    schema: 1,
    ...state,
    updatedAt: new Date().toISOString(),
  });
  await mkdir(root, { recursive: true, mode: 0o700 });
  await writeFile(
    path.join(root, "live-tasks.json"),
    `${JSON.stringify(record, null, 2)}\n`,
    { mode: 0o600 },
  );
}
