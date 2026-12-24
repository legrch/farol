// The pages of context summaries, driven as Go's context owner asks. This side
// types a prompt and reads an answer. What was stored, whether a prompt may
// still go out and what an outcome means are decided in Go.
import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../../src/apps/desktop/chatgpt/route";
import {
  UPLOAD_BYTES,
  type ContextLink,
  type ContextReply,
  type PageNote,
} from "../bridge/session";
import type { ChatSessionAsk, Json } from "../bridge/wire";
import { boundedHistory } from "../../../src/modules/chat/infra/client/codec";
import {
  summaryHistory,
  type HostCheckpointContent,
} from "../provider/continuity";
import { notSubmittedCode } from "./error";
import {
  DEFAULT_MAXIMUM_PROMPT_CHARACTERS,
  promptBudgetValid,
  promptWithinBudget,
} from "./limit";
import { parseSummaryOutput } from "./parse";
import { composeSummaryPrompt, type checkpointShape } from "./prompt";

export interface ContextSummaryRoute {
  runReadonlyTask(
    prompt: string,
    attachments?: readonly [],
    observer?: ChatGptTaskObserver,
  ): Promise<ChatGptReadonlyTaskResult>;
  observeReadonlyTask?(
    input: Readonly<{
      prompt: string;
      turnUserId: string;
      turnAssistantId: string | null;
    }>,
  ): Promise<ChatGptReadonlyTaskResult>;
  currentConversationUrl(): string | null;
  retainedConversationUrl(): string | null;
  resetConversation(): void;
  dispose(): void;
}

type Task = Readonly<{ taskId: string }>;

export interface ContextSummaryRoutes {
  retained(task: Task): ContextSummaryRoute | null;
  createFallback(task: Task): ContextSummaryRoute;
  recoverFallback?(
    task: Task,
    conversationUrl: string,
  ): ContextSummaryRoute | null;
  /** Clears a task's stored conversation address; false unless it is durable. */
  forget(task: Task): Promise<boolean>;
}

// The prompt names exactly the checkpoint fields: a field added to or removed
// from the checkpoint content fails the build here until the prompt follows.
type ShapeKeys = keyof ReturnType<typeof checkpointShape>;
type MustBeTrue<Check extends true> = Check;
export type CheckpointShapeIsExact = MustBeTrue<
  [
    Exclude<keyof HostCheckpointContent, ShapeKeys>,
    Exclude<ShapeKeys, keyof HostCheckpointContent>,
  ] extends [never, never]
    ? true
    : false
>;

// How much of its newest history a conversation that already holds it is sent.
const RETAINED_TAIL_CHARACTERS = 32 * 1_024;

// The checkpoint is in the prompt already, spelled out.
const CHECKPOINT_STANDS_HERE = {
  type: "message",
  role: "user",
  content: "[Farol: the previous checkpoint stands here.]",
};

function summaryPrompt(
  ask: ChatSessionAsk,
  history: readonly unknown[],
  contentBytes: number,
  budget: number,
): Readonly<{ prompt: string }> | Readonly<{ code: string }> {
  const carried = summaryHistory(history, contentBytes);
  if (carried.code) return { code: carried.code };
  const compose = (items: readonly unknown[]) =>
    composeSummaryPrompt({
      source: ask.source as Parameters<
        typeof composeSummaryPrompt
      >[0]["source"],
      sourceBoundary: ask.boundary ?? "",
      previousCheckpoint: carried.checkpoint?.content ?? null,
      history: items,
    });
  const retained = ask.source === "retained_agent";
  const room = budget - compose([]).length;
  const shown = boundedHistory(
    history.map((item) =>
      (item as { type?: unknown } | null)?.type === "compaction"
        ? CHECKPOINT_STANDS_HERE
        : item,
    ),
    retained ? Math.min(room, RETAINED_TAIL_CHARACTERS) : room,
    {
      measure: (item) => JSON.stringify(item).length,
      ...(retained
        ? {
            leftOut:
              "[Farol: earlier items are not repeated here. This conversation already holds them.]",
          }
        : {}),
    },
  );
  return shown
    ? { prompt: compose(shown) }
    : { code: "COMPACTION_BUDGET_EXCEEDED" };
}

const shownUrl = (route: ContextSummaryRoute): string | null =>
  route.currentConversationUrl() ?? route.retainedConversationUrl();

const present = <K extends string>(key: K, value: string | null | undefined) =>
  (value ? { [key]: value } : {}) as Partial<Record<K, string>>;

function completed(
  result: ChatGptReadonlyTaskResult,
  history: readonly unknown[],
  contentBytes: number,
): ContextReply {
  const parsed = parseSummaryOutput(result.outputText);
  const output = parsed.ok ? JSON.stringify(parsed.candidate) : "";
  const { checkpoint } = summaryHistory(history, contentBytes);
  const carried = checkpoint
    ? { checkpoint: checkpoint as unknown as Json }
    : {};
  // An answer one upload cannot hold is no checkpoint, whatever it says: it is
  // left out, and the turn counts as completed without one.
  const fits =
    Buffer.byteLength(JSON.stringify({ output, ...carried })) <= UPLOAD_BYTES;
  return {
    state: "completed",
    output: { output: fits ? output : "", ...carried },
    // What the page held as the turn ended, before anything more is awaited.
    ...present("url", result.conversationUrl),
    ...present("userId", result.turnUserId),
    ...present("assistantId", result.turnAssistantId),
  };
}

export type ContextSummaryPagesOptions = Readonly<{
  routes: ContextSummaryRoutes;
  // The bound of a checkpoint's content, once Go has named it.
  contentBytes: () => number;
  maximumPromptCharacters?: number;
}>;

export function createContextSummaryPages(options: ContextSummaryPagesOptions) {
  const budget =
    options.maximumPromptCharacters ?? DEFAULT_MAXIMUM_PROMPT_CHARACTERS;
  if (!promptBudgetValid(budget)) {
    throw new Error("CHATGPT_CONTEXT_SUMMARY_BUDGET_INVALID");
  }
  // The page of each operation. An owned one was made for it alone.
  const pages = new Map<
    string,
    Readonly<{ route: ContextSummaryRoute; owned: boolean }>
  >();

  function find(ask: ChatSessionAsk): ContextSummaryRoute | null {
    const operation = ask.operation ?? "";
    const held = pages.get(operation);
    if (held) return held.route;
    const task = { taskId: ask.task ?? "" };
    const retained = ask.source === "retained_agent";
    let route: ContextSummaryRoute | null = null;
    try {
      if (retained) route = options.routes.retained(task);
      else if (!operation) route = null;
      else if (ask.url === undefined) {
        route = options.routes.createFallback(task);
      } else {
        route = options.routes.recoverFallback?.(task, ask.url) ?? null;
      }
    } catch {
      route = null;
    }
    if (route && operation) {
      pages.set(operation, { route, owned: !retained });
    }
    return route;
  }

  async function check(
    ask: ChatSessionAsk,
    link: ContextLink,
  ): Promise<ContextReply> {
    const prepared = summaryPrompt(
      ask,
      await link.history(),
      options.contentBytes(),
      budget,
    );
    if ("code" in prepared) return { code: prepared.code };
    return promptWithinBudget(prepared.prompt, budget)
      ? {}
      : { code: "COMPACTION_BUDGET_EXCEEDED" };
  }

  async function submit(
    ask: ChatSessionAsk,
    link: ContextLink,
  ): Promise<ContextReply> {
    let history: unknown[];
    try {
      history = await link.history();
    } catch {
      // Nothing is typed before the history is read.
      return { state: "not_submitted", code: "SUMMARY_SOURCE_UNAVAILABLE" };
    }
    const route = pages.get(ask.operation ?? "")?.route;
    if (!route) {
      return { state: "not_submitted", code: "SUMMARY_SOURCE_UNAVAILABLE" };
    }
    // A prompt never goes into another conversation than the one named.
    if (shownUrl(route) !== (ask.url ?? null)) {
      return { state: "not_submitted", code: "SUMMARY_SOURCE_MOVED" };
    }
    const prepared = summaryPrompt(
      ask,
      history,
      options.contentBytes(),
      budget,
    );
    if ("code" in prepared) {
      return { state: "not_submitted", code: prepared.code };
    }
    const record = async (turn: PageNote): Promise<void> => {
      const url = present("url", shownUrl(route));
      if (!(await link.note({ ...url, ...turn }))) {
        throw new Error("CONTEXT_SUMMARY_RECORD_REFUSED");
      }
    };
    const result = await route.runReadonlyTask(prepared.prompt, [], {
      onDispatchIntent: () => record({}),
      // The last look before the click: the page may have moved while the
      // note was on its way.
      beforeSend: () => shownUrl(route) === (ask.url ?? null),
      onCorrelation: (turn) =>
        record({
          ...present("userId", turn.turnUserId),
          ...present("assistantId", turn.turnAssistantId),
        }),
    });
    switch (result.state) {
      case "failed_before_submit":
        return {
          state: "not_submitted",
          code: notSubmittedCode(result.code),
        };
      case "not_authenticated":
        return { state: "not_authenticated" };
      case "outcome_unknown":
        return {
          state: "outcome_unknown",
          ...present("code", result.code),
          ...present("userId", result.turnUserId),
          ...present("assistantId", result.turnAssistantId),
        };
      default:
        return completed(result, history, options.contentBytes());
    }
  }

  async function observe(
    ask: ChatSessionAsk,
    link: ContextLink,
  ): Promise<ContextReply> {
    const history = await link.history();
    const route = pages.get(ask.operation ?? "")?.route;
    const prepared = summaryPrompt(
      ask,
      history,
      options.contentBytes(),
      budget,
    );
    if (
      !route?.observeReadonlyTask ||
      !("prompt" in prepared) ||
      !promptWithinBudget(prepared.prompt, budget) ||
      !ask.userId
    ) {
      return { state: "outcome_unknown" };
    }
    const result = await route.observeReadonlyTask({
      prompt: prepared.prompt,
      turnUserId: ask.userId,
      turnAssistantId: ask.assistantId ?? null,
    });
    return result.state === "completed"
      ? completed(result, history, options.contentBytes())
      : {
          state: "outcome_unknown",
          ...present("userId", result.turnUserId),
          ...present("assistantId", result.turnAssistantId),
        };
  }

  return {
    async ask(ask: ChatSessionAsk, link: ContextLink): Promise<ContextReply> {
      switch (ask.kind) {
        case "check":
          return check(ask, link);
        case "submit":
          return submit(ask, link);
        case "observe":
          return observe(ask, link);
        case "open": {
          const route = find(ask);
          if (!route) return { found: false };
          return {
            found: true,
            ...present("current", route.currentConversationUrl()),
            ...present("retained", route.retainedConversationUrl()),
          };
        }
        case "reset": {
          const route =
            pages.get(ask.operation ?? "")?.route ??
            options.routes.retained({ taskId: ask.task ?? "" });
          if (!route) return { reset: false };
          const shown = shownUrl(route);
          // A conversation opened since is newer and is never touched.
          if (shown !== null && shown !== ask.url) return { reset: false };
          if (shown !== null) route.resetConversation();
          // The source is retired only once its stored address is gone: until
          // then a restart would open it again.
          if (!(await options.routes.forget({ taskId: ask.task ?? "" }))) {
            throw new Error("CONTEXT_SUMMARY_ADDRESS_KEPT");
          }
          pages.delete(ask.operation ?? "");
          return { reset: true };
        }
        case "dispose": {
          const held = pages.get(ask.operation ?? "");
          if (held?.owned) held.route.dispose();
          pages.delete(ask.operation ?? "");
          return {};
        }
        default:
          throw new Error("CONTEXT_SUMMARY_ASK_UNKNOWN");
      }
    },
  };
}
