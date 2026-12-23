import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import {
  ProductTaskSchema,
  ProductTasksStateSchema,
  type ProductTask,
  type ProductTaskAgent,
  type ProductTaskContext,
  type ProductTasksState,
} from "../../../src/modules/chat/contract/product-task.ts";
import { conversationAddressSchema } from "../task/record.ts";
import type { Client } from "./client.ts";
import { BridgeError, RequestNotSentError } from "./errors.ts";
import {
  validate,
  validUnicode,
  type Json,
  type TaskRegistryChange,
  type TaskRegistryCommand,
  type TaskRegistryDrained,
  type TaskRegistryState,
  type TaskRegistrySteps,
  type TaskRegistryTask,
  type TaskRegistryTicket,
} from "./wire.ts";

/**
 * One command's answer. `refused` and `unavailable` certainly wrote nothing.
 * `unknown` may have: nothing here repeats it or calls it refused, and `seen`
 * is what one later read answered, which proves nothing durable.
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

// Calls the client may make without an answer having taken them.
export const neverSent = new Set([
  "reserved_request_id",
  "duplicate_request_id",
  "invalid_deadline",
  "invalid_request",
  "oversized_request",
]);

const unreadable = "task_registry_answer_unreadable";

/**
 * The whole plans `steps` may answer a command with, as Go gives them. An
 * answer that is none of them is unreadable and no step of it is taken: a step
 * missing, added or out of order could remove what is private to a task that
 * stays.
 */
export const taskPlans: Readonly<
  Record<TaskRegistryCommand["command"], readonly (readonly string[])[]>
> = {
  create: [[]],
  activate: [[]],
  rename: [[]],
  pin: [[]],
  close: [["remove", "input", "context", "route"]],
  cancel: [["agent"], ["turn"], ["page"]],
  agent: [[]],
  thread: [["surface"], ["open"], ["input", "context", "open"]],
};

/**
 * Whether what a query was sent with, and the tasks held here, allow one of its
 * command's plans, named by its first step. Go refuses a command over each of
 * these facts, so a plan that passes one by is no answer to this query.
 */
function allows(
  query: TaskRegistryCommand,
  step: string | undefined,
  held: ProductTasksState | null,
): boolean {
  const task = held?.tasks.find((item) => item.taskId === query.task);
  if (query.command === "thread") {
    if (query.closing || !query.writable) return false;
    if (query.surface) return step === "surface";
    if (step === "surface" || query.pending || !query.ready) return false;
    // Private state is cleared only for a thread no task is held for.
    return step !== "input" || (held !== null && !task);
  }
  if (query.closed || query.demo || query.pending) return false;
  if (query.command === "activate") return true;
  if (!query.writable) return false;
  const phase = task?.agent?.phase;
  if (step === "agent") return phase === "running";
  // An Agent still running, or whose result its parent has not taken.
  const owing =
    phase === "running" ||
    (phase === "completed" && task?.agent?.parentDelivery !== "acknowledged");
  switch (query.command) {
    case "create":
      return Boolean(query.ready && query.page);
    case "close":
      return !query.busy && !owing;
    case "cancel":
      return (
        !owing &&
        Boolean(query.route) &&
        query.turn === (step === "turn" ? "running" : undefined)
      );
    default:
      return true;
  }
}

type Held = Readonly<{
  state: ProductTasksState;
  urls: ReadonlyMap<string, string | null>;
}>;
type Parsed = Readonly<{ task: ProductTask; url: string | null }>;
type Change = Readonly<{ revision: number; changed: Parsed | null }>;

/**
 * The desktop's client of the Go task registry. It keeps the state Go last
 * answered, in the registry's order and never at an older revision, and reads
 * the whole state when an answer shows that it missed one.
 */
export class TaskRegistryBridge {
  private held: Held | null = null;
  // Quit gave up waiting: a request not sent yet stays unsent.
  private givenUp = false;
  // The held state may lack a change: the next answer is not applied onto it.
  private behind = false;

  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  get state(): ProductTasksState | null {
    return this.held === null ? null : structuredClone(this.held.state);
  }

  /** False once the client ended: what is held then is only shown. */
  get usable(): boolean {
    try {
      return this.client.verifiedContext !== undefined;
    } catch {
      return false;
    }
  }

  /** From now on a request a full pipe did not take is not asked for again. */
  giveUp(): void {
    this.givenUp = true;
  }

  /** What a command about a held task is sent with. */
  ref(taskId: string): TaskRef | null {
    const task = this.held?.state.tasks.find((item) => item.taskId === taskId);
    return task ? { taskId, turnId: task.turnId } : null;
  }

  conversationUrl(taskId: string): string | null {
    return this.held?.urls.get(taskId) ?? null;
  }

  open(): Promise<RegistryAnswer<ProductTasksState>> {
    return this.afterUnknown(this.whole("task.registry.open", true));
  }

  read(): Promise<RegistryAnswer<ProductTasksState>> {
    return this.whole("task.registry.read", false);
  }

  /** What the desktop does for a command, or why not; it changes nothing. */
  steps(
    query: TaskRegistryCommand,
  ): Promise<RegistryAnswer<readonly string[]>> {
    return this.send(
      "task.registry.steps",
      "TaskRegistryCommand",
      { ...query },
      query.task === undefined ? [] : [query.task],
      "TaskRegistrySteps",
      (data) => {
        const { steps } = data as TaskRegistrySteps;
        return taskPlans[query.command].some((plan) =>
          isDeepStrictEqual(plan, steps),
        ) && allows(query, steps[0], this.held?.state ?? null)
          ? steps
          : null;
      },
      false,
      // Go judges behind the effect in front of it, and a timeout ends the
      // client, so this limit outlasts a whole save.
      15_000,
    );
  }

  admit(request: TaskAdmission): Promise<RegistryAnswer<ProductTask>> {
    const thread = request.origin === "thread" ? request : null;
    return this.change(
      "task.registry.admit",
      "TaskRegistryAdmit",
      thread
        ? {
            origin: "thread",
            threadId: thread.threadId,
            epoch: String(thread.epoch),
          }
        : { origin: "owner" },
      thread ? [thread.threadId] : [],
      (task) => thread === null || task.taskId === thread.threadId,
    );
  }

  begin(task: TaskRef, epoch: number): Promise<RegistryAnswer<ProductTask>> {
    return this.turn("task.registry.begin", task, epoch);
  }

  launch(task: TaskRef, epoch: number): Promise<RegistryAnswer<ProductTask>> {
    return this.turn("task.registry.launch", task, epoch);
  }

  settle(
    task: TaskRef,
    epoch: number,
    result: "completed" | "outcome_unknown",
  ): Promise<RegistryAnswer<ProductTask>> {
    return this.about("task.registry.settle", "TaskRegistrySettle", task, {
      epoch: String(epoch),
      result,
    });
  }

  async cancel(
    task: TaskRef,
    epoch: number,
  ): Promise<RegistryAnswer<TaskTicket>> {
    const answer = await this.afterUnknown(
      this.send(
        "task.registry.cancel",
        "TaskRegistryTurn",
        { taskId: task.taskId, turnId: task.turnId, epoch: String(epoch) },
        [task.taskId, task.turnId],
        "TaskRegistryTicket",
        (data) => {
          const { revision, ticket } = data as TaskRegistryTicket;
          const at = revisionSchema.safeParse(Number(revision));
          return at.success ? { revision: at.data, ticket } : null;
        },
      ),
    );
    if (answer.status === "done") await this.catchUp(answer.value.revision);
    return answer;
  }

  cancelled(
    ticket: string,
    epoch: number,
    result: "cancelled" | "outcome_unknown",
  ): Promise<RegistryAnswer<ProductTask>> {
    return this.change(
      "task.registry.cancelled",
      "TaskRegistryCancelled",
      { ticket, epoch: String(epoch), result },
      [ticket],
      () => true,
    );
  }

  observe(task: TaskRef, fact: TaskFact): Promise<RegistryAnswer<ProductTask>> {
    let body: Json;
    const identities: string[] = [];
    if ("conversation" in fact) {
      const url = fact.conversation;
      if (url === null) body = { conversation: {} };
      else {
        if (!validUnicode(url)) return refused("TASK_IDENTITY_INVALID");
        const address = conversationAddressSchema.safeParse(url);
        if (!address.success) return refused("TASK_COMMAND_INVALID");
        body = { conversation: { url: address.data } };
      }
    } else if ("agentStart" in fact) {
      identities.push(fact.agentStart.workspaceId);
      body = { agentStart: present(fact.agentStart) };
    } else if ("agent" in fact) {
      if (fact.agent) identities.push(fact.agent.workspaceId);
      body = { agent: fact.agent ? { summary: present(fact.agent) } : {} };
    } else if ("context" in fact) {
      const context = fact.context;
      body = {
        context: context
          ? { summary: present({ ...context, epoch: String(context.epoch) }) }
          : {},
      };
    } else body = { ...fact };
    return this.about(
      "task.registry.observe",
      "TaskRegistryObserve",
      task,
      body,
      identities,
    );
  }

  edit(
    task: TaskRef,
    change: Readonly<{ label: string }> | Readonly<{ pinned: boolean }>,
  ): Promise<RegistryAnswer<ProductTask>> {
    return this.about("task.registry.edit", "TaskRegistryEdit", task, {
      ...change,
    });
  }

  async close(task: TaskRef): Promise<RegistryAnswer<null>> {
    const answer = await this.afterUnknown(
      this.send(
        "task.registry.close",
        "TaskRegistryClose",
        { taskId: task.taskId, turnId: task.turnId },
        [task.taskId, task.turnId],
        "TaskRegistryChange",
        (data) => {
          const change = parseChange(data);
          return change?.changed === null ? change : null;
        },
      ),
    );
    if (answer.status !== "done") return answer;
    await this.apply(answer.value, task.taskId);
    return { status: "done", value: null };
  }

  async drain(): Promise<RegistryAnswer<TaskDrained>> {
    const answer = await this.afterUnknown(
      this.send(
        "task.registry.drain",
        "Empty",
        {},
        [],
        "TaskRegistryDrained",
        (data) => {
          const value = data as TaskRegistryDrained;
          const running = parseTasks(value.revision, value.running);
          return running === null
            ? null
            : {
                revision: running.state.revision,
                running: running.state.tasks,
              };
        },
      ),
    );
    if (answer.status === "done") await this.catchUp(answer.value.revision);
    return answer;
  }

  private turn(
    method: "task.registry.begin" | "task.registry.launch",
    task: TaskRef,
    epoch: number,
  ): Promise<RegistryAnswer<ProductTask>> {
    return this.about(method, "TaskRegistryTurn", task, {
      epoch: String(epoch),
    });
  }

  // A command that names its task and admission, and answers that task.
  private about(
    method: string,
    shape: string,
    task: TaskRef,
    body: Json,
    identities: readonly string[] = [],
  ): Promise<RegistryAnswer<ProductTask>> {
    return this.change(
      method,
      shape,
      {
        ...(body as Record<string, Json>),
        taskId: task.taskId,
        turnId: task.turnId,
      },
      [task.taskId, task.turnId, ...identities],
      (answered) =>
        answered.taskId === task.taskId && answered.turnId === task.turnId,
    );
  }

  private async change(
    method: string,
    shape: string,
    body: Json,
    identities: readonly string[],
    expected: (task: ProductTask) => boolean,
  ): Promise<RegistryAnswer<ProductTask>> {
    const answer = await this.afterUnknown(
      this.send(
        method,
        shape,
        body,
        identities,
        "TaskRegistryChange",
        (data) => {
          const change = parseChange(data);
          return change?.changed && expected(change.changed.task)
            ? { revision: change.revision, changed: change.changed }
            : null;
        },
      ),
    );
    if (answer.status !== "done") return answer;
    await this.apply(answer.value);
    // The task the client now holds is not the caller's to change.
    return {
      status: "done",
      value: structuredClone(answer.value.changed.task),
    };
  }

  // One change answer onto the held state: only where its own task accounts for
  // every step the revision moved. Otherwise another change went unseen.
  private async apply(
    { revision, changed }: Change,
    closed?: string,
  ): Promise<void> {
    const held = this.held;
    if (held !== null && revision < held.state.revision) return;
    if (
      held === null ||
      this.behind ||
      revision - held.state.revision !==
        shownSteps(held.state.tasks, changed, closed)
    ) {
      this.behind = true;
      await this.read();
      return;
    }
    const urls = new Map(held.urls);
    let tasks = [...held.state.tasks];
    if (changed === null) {
      urls.delete(closed!);
      tasks = tasks.filter((task) => task.taskId !== closed);
    } else {
      const { taskId, pinned } = changed.task;
      urls.set(taskId, changed.url);
      const index = tasks.findIndex((task) => task.taskId === taskId);
      if (index === -1) tasks.push(changed.task);
      else {
        const repinned = tasks[index]!.pinned !== pinned;
        tasks[index] = changed.task;
        // The registry's pin order: pinned first, otherwise as they were.
        if (repinned) tasks.sort((a, b) => Number(b.pinned) - Number(a.pinned));
      }
    }
    this.held = { state: { revision, tasks }, urls };
  }

  // An answer that changes nothing still shows how far the state has moved.
  private async catchUp(revision: number): Promise<void> {
    if (this.held !== null && revision <= this.held.state.revision) return;
    this.behind = true;
    await this.read();
  }

  private async whole(
    method: "task.registry.open" | "task.registry.read",
    effect: boolean,
  ): Promise<RegistryAnswer<ProductTasksState>> {
    const answer = await this.send(
      method,
      "Empty",
      {},
      [],
      "TaskRegistryState",
      (data) => {
        const value = data as TaskRegistryState;
        return parseTasks(value.revision, value.tasks);
      },
      effect,
    );
    if (answer.status !== "done") return answer;
    const { state, urls } = answer.value;
    if (this.held === null || state.revision >= this.held.state.revision) {
      this.held = { state, urls };
      this.behind = false;
    }
    return { status: "done", value: this.state! };
  }

  // After an effect of unknown outcome: one read, never the command again.
  private async afterUnknown<T>(
    command: Promise<RegistryAnswer<T>>,
  ): Promise<RegistryAnswer<T>> {
    const answer = await command;
    if (answer.status !== "unknown") return answer;
    this.behind = true;
    const read = await this.read();
    return { ...answer, seen: read.status === "done" ? read.value : null };
  }

  // A request refused because the pipe is full was not written, so asking for
  // it again sends nothing twice. A closed client refuses in another way.
  private async written(
    ...request: Parameters<Client["request"]>
  ): ReturnType<Client["request"]> {
    // Monotonic: a wait that ends late must not send after its time.
    const until = performance.now() + pipeWaitMs;
    for (;;) {
      try {
        return await this.client.request(...request);
      } catch (error) {
        if (
          !(error instanceof RequestNotSentError) ||
          error.code !== "backpressure"
        )
          throw error;
        const left = until - performance.now();
        await new Promise((resolve) =>
          setTimeout(resolve, Math.min(pipePollMs, left)),
        );
        if (this.givenUp || performance.now() >= until) throw error;
      }
    }
  }

  // Sends one request once and classifies what came of it.
  private async send<T>(
    method: string,
    shape: string,
    body: Json,
    identities: readonly string[],
    answerShape: string,
    parse: (data: unknown) => T | null,
    effect = true,
    // A timeout ends the whole client, so a save is given its time.
    timeoutMs = effect ? 8_000 : 5_000,
  ): Promise<RegistryAnswer<T>> {
    if (identities.some((value) => !validUnicode(value)))
      return refused("TASK_IDENTITY_INVALID");
    if (!validate(shape, body)) return refused("TASK_COMMAND_INVALID");
    const id = randomUUID();
    const operationId = effect ? randomUUID() : undefined;
    const unknown = (code: string) =>
      ({ status: "unknown", code, seen: null }) as const;
    let context: Client["verifiedContext"];
    try {
      context = this.client.verifiedContext;
    } catch (error) {
      return {
        status: "unavailable",
        code: error instanceof BridgeError ? error.code : "backend_unavailable",
      };
    }
    let out;
    try {
      out = await this.written(method, body, {
        id,
        ...(operationId === undefined ? {} : { operationId }),
        timeoutMs,
      });
    } catch (error) {
      if (!(error instanceof BridgeError))
        return unknown("task_registry_request_failed");
      const { state, code } = error;
      if (error instanceof RequestNotSentError || neverSent.has(code))
        return { status: "unavailable", code };
      if (state === "unknown") return unknown(code);
      // A refusal that came back is the server's, before any owner ran.
      return state === "refused"
        ? { status: "refused", code }
        : { status: "unavailable", code };
    }
    if (
      !validate("Outcome", out) ||
      out.requestId !== id ||
      out.operationId !== operationId ||
      out.context.profileId !== context.profileId ||
      out.context.backendGeneration !== context.backendGeneration
    )
      return unknown("task_registry_answer_crossed");
    if (out.status !== "ok") {
      const code = out.code ?? "task_registry_failed";
      if (out.status === "unknown") return unknown(code);
      return out.status === "refused"
        ? { status: "refused", code }
        : { status: "unavailable", code };
    }
    if (out.code !== undefined || !validate(answerShape, out.data))
      return unknown(unreadable);
    const value = parse(out.data);
    return value === null ? unknown(unreadable) : { status: "done", value };
  }
}

const pipeWaitMs = 2_000;
const pipePollMs = 10;

const refused = (code: string): Promise<RegistryAnswer<never>> =>
  Promise.resolve({ status: "refused", code });

const revisionSchema = ProductTasksStateSchema.shape.revision;

// A wire task in today's shape; `null` where today's parsers would not take it.
function parseTask(task: TaskRegistryTask): Parsed | null {
  const { conversationUrl, context, turnInFlight, ...rest } = task;
  const address =
    conversationUrl === undefined
      ? null
      : conversationAddressSchema.safeParse(conversationUrl);
  if (address && !address.success) return null;
  const parsed = ProductTaskSchema.safeParse({
    requestedModel: null,
    observedModel: null,
    requestedMode: null,
    observedMode: null,
    ...rest,
    provider: "chatgpt",
    ...(turnInFlight ? { turnInFlight } : {}),
    ...(context
      ? {
          context: {
            source: null,
            code: null,
            ...context,
            epoch: Number(context.epoch),
          },
        }
      : {}),
  });
  return parsed.success
    ? { task: parsed.data, url: address?.data ?? null }
    : null;
}

function parseTasks(
  revision: string,
  tasks: readonly TaskRegistryTask[],
): Held | null {
  const parsed = tasks.map(parseTask).filter((task) => task !== null);
  if (parsed.length !== tasks.length) return null;
  const state = ProductTasksStateSchema.safeParse({
    revision: Number(revision),
    tasks: parsed.map((item) => item.task),
  });
  return state.success
    ? {
        state: state.data,
        urls: new Map(parsed.map((item) => [item.task.taskId, item.url])),
      }
    : null;
}

function parseChange(data: unknown): Change | null {
  const { revision, task } = data as TaskRegistryChange;
  const at = revisionSchema.safeParse(Number(revision));
  const changed = task === undefined ? null : parseTask(task);
  if (!at.success || (task !== undefined && changed === null)) return null;
  return { revision: at.data, changed };
}

// The published fields a command can change, one revision step each.
const stepped = [
  "label",
  "pinned",
  "lifecycle",
  "turnInFlight",
  "agent",
  "context",
] as const;

// The revision steps an answer shows against the held tasks: one for a task
// that appeared or went, else one for each field that differs. `null` where the
// held tasks cannot account for the answer at all.
function shownSteps(
  held: readonly ProductTask[],
  changed: Parsed | null,
  closed: string | undefined,
): number | null {
  if (changed === null)
    return held.some((task) => task.taskId === closed) ? 1 : null;
  const before = held.find((task) => task.taskId === changed.task.taskId);
  if (before === undefined) return 1;
  // Admitted again since it was read: not the same task.
  if (before.turnId !== changed.task.turnId) return null;
  return stepped.filter(
    (field) => !isDeepStrictEqual(before[field], changed.task[field]),
  ).length;
}

// The wire omits what the product shape holds as `null` or leaves unset.
const present = (value: object): Record<string, Json> =>
  Object.fromEntries(
    Object.entries(value).filter(
      ([, field]) => field !== undefined && field !== null,
    ),
  ) as Record<string, Json>;
