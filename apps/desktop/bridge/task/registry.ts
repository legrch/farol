import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import { z } from "zod";
import {
  ProductTaskSchema,
  ProductTasksStateSchema,
  type ProductTask,
  type ProductTaskContext,
  type ProductTasksState,
} from "../../ipc/task/task.ts";
import { behindSaveMillis } from "../call.ts";
import type { Client } from "../client.ts";
import { fenceAnswerMillis } from "../lane.ts";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../errors.ts";
import {
  validate,
  validUnicode,
  type Json,
  type Outcome,
  type TaskContextDeletion,
  type TaskRegistryPage,
  type TaskRegistryChange,
  type TaskRegistryCommand,
  type TaskRegistryDrained,
  type TaskRegistryState,
  type TaskRegistrySteps,
  type TaskRegistryTask,
  type TaskRegistryTicket,
} from "../wire.ts";

/**
 * One command's answer. `refused` and `unavailable` certainly wrote nothing.
 * `unknown` may have: nothing here repeats it or calls it refused, and `seen`
 * is what one later read answered, which proves nothing durable. `later` is
 * there where only the wait for the answer ended: how the call ended, once Go
 * says so. It never settles where the engine is gone first.
 */
export type RegistryAnswer<T> =
  | Readonly<{ status: "done"; value: T; storage?: "pending" | "unknown" }>
  | Readonly<{ status: "refused"; code: string }>
  | Readonly<{ status: "unavailable"; code: string }>
  | Readonly<{
      status: "unknown";
      code: string;
      seen: ProductTasksState | null;
      later?: Promise<"done" | "refused" | "unavailable" | "unknown">;
    }>;

/** The task a command is about and the admission that made it. */
export type TaskRef = Readonly<Pick<ProductTask, "taskId" | "turnId">>;

/** One observed fact; `null` clears what the task holds. */
export type TaskFact =
  | Readonly<{ window: "opened" | "failed" }>
  | Readonly<{ activity: "idle" | "running" | "outcome_unknown" }>
  | Readonly<{ conversation: string | null }>
  | Readonly<{ context: ProductTaskContext | null }>;

export type TaskTicket = Readonly<{ revision: number; ticket: string }>;

// Calls the client may make without an answer having taken them.
export const neverSent = new Set([
  "reserved_request_id",
  "duplicate_request_id",
  "invalid_deadline",
  "invalid_request",
  "oversized_request",
]);

const conversationAddressSchema = z.url().max(2048);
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
  close: [["remove", "context", "route"]],
  cancel: [["page"]],
};

/**
 * Whether what a query was sent with allows a plan of its command at all. Go
 * refuses a command over each of these facts, so a plan that passes one by is
 * no answer to this query.
 */
function allows(query: TaskRegistryCommand): boolean {
  if (query.closed || query.demo || query.pending) return false;
  if (query.command === "activate") return true;
  if (!query.writable) return false;
  switch (query.command) {
    case "create":
      return Boolean(query.ready && query.page);
    case "close":
      return !query.busy;
    case "cancel":
      return Boolean(query.route);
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

  open(
    pages: readonly TaskRegistryPage[] = [],
  ): Promise<RegistryAnswer<ProductTasksState>> {
    for (const page of pages) {
      const url = page.conversation?.url;
      if (
        url !== undefined &&
        (!validUnicode(url) ||
          !conversationAddressSchema.safeParse(url).success)
      )
        return refused("TASK_COMMAND_INVALID");
    }
    return this.afterUnknown(this.whole("task.registry.open", true, pages));
  }

  read(): Promise<RegistryAnswer<ProductTasksState>> {
    return this.whole("task.registry.read", false);
  }

  recover(): Promise<RegistryAnswer<ProductTasksState>> {
    return this.afterUnknown(
      this.roomy(() => this.whole("task.context.recover", true)),
    );
  }

  async deleteContext(taskId: string): Promise<"deleted" | "failed"> {
    const answer = await this.roomy(() =>
      this.send(
        "task.context.delete",
        "TaskContextDelete",
        { taskId },
        [taskId],
        "TaskContextDeletion",
        (data) => (data as TaskContextDeletion).status,
      ),
    );
    // Without an answer nothing shows the context is gone.
    return answer.status === "done" ? answer.value : "failed";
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
        ) && allows(query)
          ? steps
          : null;
      },
      false,
    );
  }

  /** A new task of the owner. */
  admit(): Promise<RegistryAnswer<ProductTask>> {
    return this.change("task.registry.admit", "Empty", {}, [], () => true);
  }

  async cancel(task: TaskRef): Promise<RegistryAnswer<TaskTicket>> {
    const answer = await this.afterUnknown(
      this.send(
        "task.registry.cancel",
        "TaskRegistryRef",
        { taskId: task.taskId, turnId: task.turnId },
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
    result: "cancelled" | "outcome_unknown",
  ): Promise<RegistryAnswer<ProductTask>> {
    return this.change(
      "task.registry.cancelled",
      "TaskRegistryCancelled",
      { ticket, result },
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
        "TaskRegistryRef",
        { taskId: task.taskId, turnId: task.turnId },
        [task.taskId, task.turnId],
        "TaskRegistryChange",
        (data) => {
          const change = parseChange(data);
          return change?.changed === null &&
            !(data as TaskRegistryChange).storage
            ? change
            : null;
        },
      ),
    );
    if (answer.status !== "done") return answer;
    await this.apply(answer.value, task.taskId);
    return { status: "done", value: null };
  }

  /** Quit: the revision everything stored is at. */
  async drain(): Promise<RegistryAnswer<number>> {
    const answer = await this.afterUnknown(
      this.send(
        "task.registry.drain",
        "Empty",
        {},
        [],
        "TaskRegistryDrained",
        (data) => {
          const { revision } = data as TaskRegistryDrained;
          return revisionSchema.safeParse(Number(revision)).data ?? null;
        },
      ),
    );
    if (answer.status === "done") await this.catchUp(answer.value);
    return answer;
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
          const storage = (data as TaskRegistryChange).storage;
          if (
            storage &&
            ((method !== "task.registry.cancelled" &&
              method !== "task.registry.observe") ||
              change?.changed?.task.lifecycle !== "outcome_unknown")
          )
            return null;
          return change?.changed && expected(change.changed.task)
            ? { revision: change.revision, changed: change.changed, storage }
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
      ...(answer.value.storage ? { storage: answer.value.storage } : {}),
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
    method:
      "task.registry.open" | "task.registry.read" | "task.context.recover",
    effect: boolean,
    pages: readonly TaskRegistryPage[] = [],
  ): Promise<RegistryAnswer<ProductTasksState>> {
    const answer = await this.send(
      method,
      method === "task.registry.open" ? "TaskRegistryOpen" : "Empty",
      pages.length
        ? {
            pages: pages.map(({ conversation, ...page }) => ({
              ...page,
              ...(conversation ? { conversation: { ...conversation } } : {}),
            })),
          }
        : {},
      [],
      "TaskRegistryState",
      (data) => {
        const value = data as TaskRegistryState;
        const parsed = parseTasks(value.revision, value.tasks);
        return parsed ? { ...parsed, storage: value.storage } : null;
      },
      effect,
    );
    if (answer.status !== "done") return answer;
    const { state, urls } = answer.value;
    const held = this.held?.state.revision ?? -1;
    if (method === "task.context.recover") {
      // Go answers it beside other requests, so an answer that came first may
      // show more: an older address too, which moves no revision. Only a newer
      // revision holds all of them.
      if (state.revision > held) this.held = { state, urls };
    } else if (state.revision >= held) {
      this.held = { state, urls };
      this.behind = false;
    }
    return {
      status: "done",
      value: this.state!,
      ...(answer.value.storage ? { storage: answer.value.storage } : {}),
    };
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

  // Go runs only so many calls beside each other. One it had no room for did
  // nothing, so it is asked for again as a new call.
  private async roomy<T>(
    call: () => Promise<RegistryAnswer<T>>,
  ): Promise<RegistryAnswer<T>> {
    for (const pause of roomPausesMs) {
      const answer = await call();
      if (
        answer.status !== "unavailable" ||
        answer.code !== "handler_backpressure"
      )
        return answer;
      await new Promise((resolve) => setTimeout(resolve, pause));
      if (this.givenUp) return answer;
    }
    return call();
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
  ): Promise<RegistryAnswer<T>> {
    if (identities.some((value) => !validUnicode(value)))
      return refused("TASK_IDENTITY_INVALID");
    if (!validate(shape, body)) return refused("TASK_COMMAND_INVALID");
    const waits = method.startsWith("task.context.");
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
    const judged = (out: Outcome): RegistryAnswer<T> => {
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
    };
    let answered: (status: RegistryAnswer<T>["status"]) => void;
    const later = new Promise<RegistryAnswer<T>["status"]>(
      (resolve) => (answered = resolve),
    );
    let out;
    try {
      out = await this.written(method, body, {
        id,
        ...(operationId === undefined ? {} : { operationId }),
        // Losing an effect ends the client (client.ts), so a save gets its time.
        // A call that may wait for the execution fence gets longer and ends
        // alone when its time is over; what it stored shows with the next read.
        timeoutMs: waits
          ? fenceAnswerMillis
          : effect
            ? 8_000
            : behindSaveMillis,
        ...(waits
          ? {
              late: (outcome: Outcome) => {
                this.behind = true;
                answered(judged(outcome).status);
              },
            }
          : {}),
      });
    } catch (error) {
      if (!(error instanceof BridgeError))
        return unknown("task_registry_request_failed");
      // Only the wait ended: Go may still be at it.
      if (error instanceof ReadExpiredError)
        return { ...unknown("task_registry_answer_late"), later };
      const { state, code } = error;
      if (error instanceof RequestNotSentError || neverSent.has(code))
        return { status: "unavailable", code };
      if (state === "unknown") return unknown(code);
      // A refusal that came back is the server's, before any owner ran.
      return state === "refused"
        ? { status: "refused", code }
        : { status: "unavailable", code };
    }
    return judged(out);
  }
}

const pipeWaitMs = 2_000;
const pipePollMs = 10;
const roomPausesMs = [100, 200, 400, 800];

const refused = (code: string): Promise<RegistryAnswer<never>> =>
  Promise.resolve({ status: "refused", code });

const revisionSchema = ProductTasksStateSchema.shape.revision;

// A wire task in today's shape; `null` where today's parsers would not take it.
function parseTask(task: TaskRegistryTask): Parsed | null {
  const { conversationUrl, context, ...rest } = task;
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
const stepped = ["label", "pinned", "lifecycle", "agent", "context"] as const;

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
