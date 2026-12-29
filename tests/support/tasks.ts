import { randomUUID } from "node:crypto";
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { liveTaskRecordSchemas } from "./record";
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
} from "./fence";
import { orderAnswer, orderTable } from "./order";
import {
  ProductTaskSchema,
  ProductTasksStateSchema,
  type ProductTask,
  type ProductTaskContext,
  type ProductTaskLifecycle,
  type ProductTasksState,
} from "../../apps/desktop/ipc/task/task";

// A fake of the Go task registry for tests of the desktop side: the same
// answers, refusals, revision steps and commit-after-save as
// `apps/engine/modules/task/{domain,app,desktop}/registry`. `tests/contract/task-registry`
// runs one script over it and over the built Go service and compares them.

type Held = Readonly<{
  revision: number;
  tasks: ProductTask[];
  urls: Map<string, string | null>;
}>;

const same = (a: unknown, b: unknown): boolean =>
  JSON.stringify(a) === JSON.stringify(b);

// What the file would hold.
const stored = (held: Held) => ({
  revision: held.revision,
  tasks: held.tasks.map((task) => ({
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
  setContext(taskId: string, context: ProductTaskContext | null): boolean {
    return this.write(taskId, { context });
  }
  rename(taskId: string, label: string): boolean {
    return this.write(taskId, { label });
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

export type FakeRegistry = TaskOwner &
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
  const facts: Record<string, string> = { task: task ? "idle" : "none" };
  for (const name of [
    "closed",
    "demo",
    "pending",
    "writable",
    "busy",
    "ready",
    "page",
    "route",
  ] as const) {
    facts[name] = query[name] ? "1" : "0";
  }
  return facts;
}

const NAMED_STEPS: Readonly<Record<string, readonly string[]>> = {
  close: ["remove", "context", "route"],
  create: [],
  activate: [],
  rename: [],
  pin: [],
};
export const orderSteps = (answer: string): readonly string[] =>
  NAMED_STEPS[answer] ?? [answer];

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
      : { status: "done", value: orderSteps(answer) };
  };
}

type Agent = NonNullable<ProductTask["agent"]>;

// An Agent of an earlier version that runs, or whose result nobody took.
const owes = (agent: ProductTask["agent"]): boolean =>
  agent?.phase === "running" ||
  (agent?.phase === "completed" && agent.parentDelivery !== "acknowledged");

// What Go leaves of one: which it was and where it ran.
const abandoned = ({ observation: _observation, ...agent }: Agent): Agent => ({
  ...agent,
  phase: "outcome_unknown",
  parentDelivery: "not_applicable",
  workspaceEnforcement: "not_applicable",
  resultAvailable: false,
});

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
  // Only a single task is faulted in these adapter tests. Keep its projected
  // snapshot. The Go tests exercise ordering, coalescing and retry timers.
  let pending: { draft: Held; id: string; cancel: boolean } | null = null;
  let steps = 0;
  async function flush() {
    if (!pending || fenced) return;
    try {
      await save(stored(pending.draft));
    } catch (error) {
      if (error instanceof Unconfirmed) fenced = true;
      return;
    }
    registry.held = pending.draft;
    pending = null;
    steps++;
  }
  let opened = options.closed !== true;
  let fenced = false;
  let draining = false;
  let dead = false;
  let losing: Readonly<{ keepClient?: boolean }> | null = null;
  // What the client holds after a lost answer: what was answered before it.
  let frozen: ProductTasksState | null = null;
  const snapshot = (): ProductTasksState => {
    const { revision, tasks } = registry.snapshot();
    return {
      revision: revision + steps,
      tasks: tasks.map((t) =>
        t.taskId === pending?.id
          ? { ...wired(t), lifecycle: "outcome_unknown" }
          : wired(t),
      ),
    };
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
    }>
  >();
  let gate: Promise<unknown> = Promise.resolve();

  const copy = (held: Held): Held => ({
    revision: held.revision,
    tasks: held.tasks.map((task) => ({ ...task })),
    urls: new Map(held.urls),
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
  function closed(): boolean {
    return !opened || fenced;
  }

  // One change: the next state, then the save, and only then the state.
  function change<T>(
    name: string,
    how: Readonly<{
      leased?: boolean;
      drained?: boolean;
      report?: boolean;
      id?: string | undefined;
    }>,
    transition: (draft: Draft) => (next: Held) => T,
    committed: () => void = () => undefined,
  ): Promise<RegistryAnswer<T>> {
    sent.push(name);
    const run = async (): Promise<RegistryAnswer<T>> => {
      if (dead) return { status: "unavailable", code: "backend_unavailable" };
      const apply = async (
        fence: PromotionLeaseFence,
      ): Promise<RegistryAnswer<T>> => {
        if (pending && pending.id === how.id) await flush();
        const report =
          name === "cancelled" || (name === "observe" && how.report);
        const draft = copy(
          report && pending ? pending.draft : registry.held,
        ) as Draft;
        const answer = transition(draft);
        if (
          (report && pending) ||
          !same(stored(draft), stored(registry.held))
        ) {
          try {
            if (report && pending) throw new Error("pending");
            await fence();
            await save(stored(draft));
          } catch (error) {
            if (error instanceof PromotionLeaseLost) throw error;
            if (report && !(error instanceof Unconfirmed)) {
              const task = answer(draft) as ProductTask;
              if (!pending) steps++;
              pending = {
                draft,
                id: task.taskId,
                cancel: name === "cancelled" || !!pending?.cancel,
              };
              committed();
              return {
                status: "done",
                storage: "pending",
                value: answer(draft),
              };
            }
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
        if (pending && pending.id === how.id && (name === "close" || report))
          pending = null;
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
    return change(
      "observe",
      { drained: true, id: ref.taskId, report: !("context" in fact) },
      (draft) => {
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
          if (fact.activity !== "idle") move(draft, index, fact.activity);
          else if (lifecycle === "running") move(draft, index, "completed");
        } else if ("conversation" in fact) {
          draft.urls.set(ref.taskId, fact.conversation);
        } else if (fact.context !== null || task.context !== undefined)
          patch(draft, index, { context: fact.context });
        return answered(ref.taskId);
      },
    );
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
    open: async (pages = []) => {
      sent.push("open");
      if (dead) return lost();
      await flush();
      if (!opened) {
        const draft = copy(registry.held) as Draft;
        let reconciled = false;
        draft.tasks = draft.tasks.map((task) => {
          const owing = owes(task.agent);
          if (task.lifecycle !== "running" && !owing) return task;
          reconciled = true;
          return {
            ...task,
            ...(task.lifecycle === "running"
              ? { lifecycle: "outcome_unknown" as const }
              : {}),
            ...(owing ? { agent: abandoned(task.agent!) } : {}),
          };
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
        for (const p of pages) {
          const task = registry.get(p.taskId);
          if (!task || task.turnId !== p.turnId) continue;
          if (p.conversation)
            registry.held.urls.set(p.taskId, p.conversation.url ?? null);
          if (task.lifecycle !== "outcome_unknown" && p.activity) {
            if (p.activity !== "idle")
              registry.setLifecycle(p.taskId, p.activity);
            else if (p.before)
              registry.setLifecycle(
                p.taskId,
                p.before === "running" ? "completed" : "outcome_unknown",
              );
          }
        }
      }
      return lose(snapshot(), {
        status: "done",
        value: snapshot(),
        ...(pending ? { storage: "pending" as const } : {}),
      });
    },
    read: async () => {
      sent.push("read");
      if (dead) return lost();
      await gate;
      return lose<RegistryAnswer<ProductTasksState>>(
        published(),
        opened
          ? {
              status: "done",
              value: snapshot(),
              ...(pending ? { storage: "pending" as const } : {}),
            }
          : { status: "refused", code: "TASK_STATE_UNAVAILABLE" },
      );
    },
    steps: async (query) =>
      dead ? lost() : judge((id) => registry.get(id))(query),
    admit: () => {
      let taskId = "";
      return change("admit", { leased: true }, (draft) => {
        const ids = [newId(), newId(), newId()];
        const prefix = "ChatGPT task ";
        let ordinal = 1;
        while (draft.tasks.some((task) => task.label === prefix + ordinal))
          ordinal += 1;
        if (draft.tasks.length >= registry.capacity)
          refuse("TASK_CAPACITY_REACHED");
        const task: ProductTask = {
          taskId: ids[0]!,
          sessionId: ids[1]!,
          turnId: ids[2]!,
          label: prefix + ordinal,
          provider: "chatgpt",
          requestedModel: "Account default",
          observedModel: null,
          requestedMode: "Account default",
          observedMode: null,
          hasComputer: false,
          pinned: false,
          lifecycle: "idle",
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
        taskId = task.taskId;
        return answered(taskId);
      });
    },
    cancel: async (ref) => {
      sent.push("cancel");
      if (dead) return lost();
      await gate;
      const refused = (code: string) =>
        lose(published(), { status: "refused", code } as const);
      if (closed()) return refused("TASK_STATE_UNAVAILABLE");
      await flush();
      if (pending?.cancel) return refused("TASK_STATE_UNAVAILABLE");
      const task = registry.get(ref.taskId);
      if (!task) return refused("TASK_NOT_FOUND");
      if (task.turnId !== ref.turnId) return refused("TASK_TURN_STALE");
      if (task.lifecycle !== "running") return refused("TASK_NOT_RUNNING");
      const name = randomUUID();
      tickets.set(ref.taskId, {
        name,
        turnId: ref.turnId,
      });
      return lose(published(), {
        status: "done",
        value: { revision: registry.held.revision, ticket: name },
      } as const);
    },
    cancelled: (name, result) => {
      let taskId = "";
      return change(
        "cancelled",
        {
          drained: true,
          id: [...tickets].find(([, ticket]) => ticket.name === name)?.[0],
        },
        (draft) => {
          const entry = [...tickets].find(([, kept]) => kept.name === name);
          if (!entry) refuse("TASK_TURN_STALE");
          const [id, ticket] = entry!;
          taskId = id;
          const index = draft.tasks.findIndex((task) => task.taskId === id);
          if (index < 0) refuse("TASK_NOT_FOUND");
          if (draft.tasks[index]!.turnId !== ticket.turnId)
            refuse("TASK_TURN_STALE");
          move(draft, index, result);
          return answered(id);
        },
        () => tickets.delete(taskId),
      );
    },
    observe,
    edit: (ref, edit) =>
      change("edit", { id: ref.taskId }, (draft) => {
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
        { id: ref.taskId },
        (draft) => {
          const index = find(draft, ref);
          draft.tasks.splice(index, 1);
          draft.urls.delete(ref.taskId);
          draft.revision += 1;
          return () => null;
        },
        () => tickets.delete(ref.taskId),
      ),
    recover: async () => {
      sent.push("recover");
      if (dead) return lost();
      return opened
        ? { status: "done", value: published() }
        : { status: "refused", code: "TASK_STATE_UNAVAILABLE" };
    },
    deleteContext: async (taskId) => {
      sent.push("delete-context");
      return dead || registry.get(taskId) ? "failed" : "deleted";
    },
    drain: async () => {
      sent.push("drain");
      if (dead) return lost();
      await gate;
      if (!opened) return { status: "refused", code: "TASK_STATE_UNAVAILABLE" };
      draining = true;
      await flush();
      if (pending) return { status: "refused", code: "TASK_STATE_UNAVAILABLE" };
      return lose(published(), {
        status: "done",
        value: registry.held.revision,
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
