import { randomBytes } from "node:crypto";
import { CHATGPT_MODEL_ID as ROUTE_B_MODEL } from "../../../src/pkg/model-route/contract";

import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../../src/apps/desktop/chatgpt/route";
import type { CodexCallerRelayRuntime } from "../../../src/apps/desktop/codex-caller-relay";
import {
  startCodexChatGptProvider,
  type CodexChatGptCompaction,
  type CodexChatGptConversation,
  type CodexChatGptConversationResult,
  type CodexChatGptProviderRuntime,
} from "../provider/chatgpt";
import { ask } from "../provider/ask";
import type { RouteTurnOwner, Started } from "../provider/owner";
import { failure } from "../../../src/pkg/kernel/domain/result";

// The ChatGPT conversation of one Farol task, as a Route B turn uses it.
export type RouteBConversationSurface = Readonly<{
  runReadonlyTask(
    prompt: string,
    attachments: readonly [],
    observer: ChatGptTaskObserver,
  ): Promise<ChatGptReadonlyTaskResult>;
  // The conversation the next prompt goes into: the one shown, or the one the
  // page will open again. Null for a new one.
  currentConversationUrl?(): string | null;
  retainedConversationUrl?(): string | null;
}>;

export type RouteBSurfaceAdmission =
  | Readonly<{
      ok: true;
      surface: RouteBConversationSurface;
      // The turn is over, also one whose page was never asked to run.
      ended?(): void;
    }>
  | Readonly<{ ok: false; code: string }>;

// What the claim of a turn answered: the turn's number, which a Cancel of its
// page names, and the admission of the task it took.
export type RouteBTaskClaim = Readonly<{
  epoch?: number | undefined;
  admission?: string | undefined;
}>;

export type RouteBTaskAdmission =
  | Readonly<{
      ok: true;
      // After the claim: the task's page for that turn.
      open(claim: RouteBTaskClaim): Promise<RouteBSurfaceAdmission>;
      // Frees what the admission held. Called once, after `open` or without it.
      release(): void;
    }>
  | Readonly<{ ok: false; code: string }>;

// A Codex host thread runs in the Farol task with the same identity: the
// first turn admits that task (or is refused, for example at capacity or
// before ChatGPT is verified) and later turns reuse its conversation, which is
// also the retained source continuity summarizes.
export type RouteBTaskSurfaces = Readonly<{
  // Every check a turn can fail before it is claimed: the claim admits its
  // task, so a turn refused here leaves none.
  admit(threadId: string): Promise<RouteBTaskAdmission>;
}>;

// The caller relay the Farol connector reaches: each turn that offers
// host tools opens one relay turn bound to exactly that tool catalogue.
export type RouteBToolRelay = Pick<CodexCallerRelayRuntime, "openTurn">;

export type RouteBRuntimeOptions = Readonly<{
  surfaces: RouteBTaskSurfaces;
  // Farol's tasks are open, so a new initial request may be taken.
  ready: () => boolean;
  compaction: CodexChatGptCompaction;
  relay?: RouteBToolRelay;
  // Every Route B turn decision of the run is this owner's.
  owner: RouteTurnOwner;
}>;

export type RouteBRuntime = Readonly<{
  // What an isolated Codex host is launched with as its model provider.
  endpoint: Readonly<{ baseUrl: string; token: string }>;
  provider: CodexChatGptProviderRuntime;
  // True while this process is running a turn of the thread, summarizing it
  // or holding an initial request of it from its preparation until its turn
  // runs, so its private context is in use.
  owns(threadId: string): boolean;
  close(): Promise<void>;
}>;

// New tasks use the provider-local model ID. Historical compound IDs are
// never rebound: the provider's exact-model check refuses an old request.
export { CHATGPT_MODEL_ID as ROUTE_B_MODEL } from "../../../src/pkg/model-route/contract";

function conversationResult(
  result: ChatGptReadonlyTaskResult,
): CodexChatGptConversationResult {
  const state =
    result.state === "completed"
      ? "completed"
      : result.state === "outcome_unknown"
        ? "outcome_unknown"
        : "failed_before_submit";
  return {
    state,
    code:
      state === "completed"
        ? null
        : (result.code ??
          (result.state === "not_authenticated"
            ? "CHATGPT_SIGN_IN_REQUIRED"
            : "CHATGPT_TASK_ERROR")),
    outputText: result.outputText ?? "",
    conversation: result.conversationUrl ?? null,
    observedProvider: "chatgpt-web",
    // The page does not report the model or mode it used for this turn.
    observedModel: null,
    observedMode: null,
  };
}

function refusedBeforeSubmit(code: string): CodexChatGptConversationResult {
  return {
    state: "failed_before_submit",
    code,
    outputText: "",
    observedProvider: null,
    observedModel: null,
    observedMode: null,
  };
}

// ChatGPT reaches the host's own tools only through the Farol connector
// tool, bound to this one turn; the relay admits nothing else.
function toolRelayInstruction(ticket: string, binding: string): string {
  return [
    "This Codex task's native tools are available only through the Farol connector tool farol_host_tools,",
    `with ticket ${ticket} and binding ${binding}.`,
    'Describe them first with operation "describe". Invoke one tool at a time with operation "invoke" and a new stable operationId.',
    "Never repeat an invoke whose result you did not receive.",
  ].join(" ");
}

function compactionThread(
  input: Readonly<{
    metadataHeader: string | undefined;
    body: unknown;
  }>,
): string | null {
  const candidates: unknown[] = [];
  try {
    if (input.metadataHeader) candidates.push(JSON.parse(input.metadataHeader));
  } catch {
    // An unreadable header names no thread; the codec refuses it later.
  }
  const body = input.body as { client_metadata?: Record<string, unknown> };
  candidates.push(body?.client_metadata);
  const embedded = body?.client_metadata?.["x-codex-turn-metadata"];
  if (typeof embedded === "string") {
    try {
      candidates.push(JSON.parse(embedded));
    } catch {
      // The codec rejects malformed metadata before submitting a summary.
    }
  }
  for (const candidate of candidates) {
    const threadId = (candidate as { thread_id?: unknown } | undefined)
      ?.thread_id;
    if (typeof threadId === "string" && threadId.length > 0) return threadId;
  }
  return null;
}

// Host compaction for a thread owns that thread for the whole summary. Turn
// preparation needs no owner of its own: the turn owner holds the thread of an
// initial request from the moment it receives it.
export function admittedCompaction(
  inner: CodexChatGptCompaction,
  owner: Pick<RouteTurnOwner, "summarize" | "summarized">,
  answerMs?: number,
): CodexChatGptCompaction {
  return {
    compact: async (input) => {
      const threadId = compactionThread(input);
      if (!threadId) return inner.compact(input);
      const taken = await ask(owner.summarize(threadId), answerMs);
      if (taken.lost) return failure("FAROL_COMPACTION_STATE_FAILED");
      if (taken.value.kind === "refused") return failure(taken.value.code);
      try {
        return await inner.compact(input);
      } finally {
        // Unanswered, the thread stays held rather than freed by a guess.
        await ask(owner.summarized(threadId), answerMs);
      }
    },
    ...(inner.prepareTurn
      ? { prepareTurn: (input) => inner.prepareTurn!(input) }
      : {}),
  };
}

/**
 * Runs each Route B turn in its task's ChatGPT conversation and streams the
 * observed text back to the host. When the host offers tools, the turn opens
 * one relay turn for exactly that catalogue: a tool ChatGPT invokes through
 * the connector becomes a function call the host executes, and its output
 * returns the same way.
 */
export function chatGptTaskConversation(
  surfaces: RouteBTaskSurfaces,
  relay?: RouteBToolRelay,
): CodexChatGptConversation {
  return {
    run: async (input, observer) => {
      // Before anything is claimed: tools that cannot be relayed need no page.
      if (input.tools.length > 0 && !relay) {
        return refusedBeforeSubmit("ROUTE_B_TOOL_RELAY_UNAVAILABLE");
      }
      const admission = await surfaces.admit(input.identity.threadId);
      // Not claimed: there is no task of the turn to end.
      if (!admission.ok) return refusedBeforeSubmit(admission.code);
      let opened: RouteBSurfaceAdmission;
      try {
        const claim = await observer.turn.claim();
        if (claim.kind === "refused") return refusedBeforeSubmit(claim.code);
        try {
          opened = await admission.open(claim);
        } catch {
          opened = { ok: false, code: "TASK_STATE_UNAVAILABLE" };
        }
        if (!opened.ok) {
          // The claim admitted the task: refused, the turn leaves it idle.
          // Nothing is thrown on, or the run's end would start the turn.
          await observer.turn.refuse(opened.code);
          return refusedBeforeSubmit(opened.code);
        }
      } finally {
        admission.release();
      }
      try {
        const started = await observer.turn.start();
        if (started.kind === "refused") {
          return refusedBeforeSubmit(started.code);
        }
        return await runStarted(
          opened.surface,
          started.sends,
          relay,
          input,
          observer,
        );
      } finally {
        opened.ended?.();
      }
    },
  };
}

async function runStarted(
  surface: RouteBConversationSurface,
  sends: Extract<Started, { kind: "started" }>["sends"],
  relay: RouteBToolRelay | undefined,
  input: Parameters<CodexChatGptConversation["run"]>[0],
  observer: Parameters<CodexChatGptConversation["run"]>[1],
): Promise<CodexChatGptConversationResult> {
  let toolTurn: ReturnType<RouteBToolRelay["openTurn"]> | null = null;
  const shown = () =>
    surface.currentConversationUrl?.() ??
    surface.retainedConversationUrl?.() ??
    null;
  const chosen = observer.promptFor?.(shown());
  // A prompt cut for one conversation goes into no other.
  const pinned = chosen?.conversation ?? null;
  let prompt = chosen?.prompt ?? input.prompt;
  if (input.tools.length > 0 && relay) {
    try {
      toolTurn = relay.openTurn({
        identity: input.identity,
        tools: input.tools,
        invoke: (resolved) =>
          observer.onToolCall({
            name: resolved.name,
            ...(resolved.namespace === null
              ? {}
              : { namespace: resolved.namespace }),
            arguments: resolved.arguments,
          }),
      });
    } catch {
      return refusedBeforeSubmit("ROUTE_B_TOOL_RELAY_REFUSED");
    }
    prompt = `${prompt}\n\n${toolRelayInstruction(toolTurn.ticket, toolTurn.binding)}`;
  }
  try {
    return conversationResult(
      await surface.runReadonlyTask(prompt, [], {
        onTextDelta: (delta) => observer.onTextDelta(delta),
        onVisibleItem: async (item) => {
          if (!observer.onVisibleItem) {
            throw new Error("FAROL_VISIBLE_OUTPUT_UNSUPPORTED");
          }
          await observer.onVisibleItem(item);
        },
        ...(sends ? { grant: sends } : {}),
        ...(sends || pinned !== null
          ? {
              beforeSend: () =>
                sends?.open?.() !== false &&
                (pinned === null || shown() === pinned),
            }
          : {}),
      }),
    );
  } catch {
    return {
      state: "outcome_unknown",
      code: "CHATGPT_TASK_ERROR",
      outputText: "",
      observedProvider: "chatgpt-web",
      observedModel: null,
      observedMode: null,
    };
  } finally {
    toolTurn?.close();
  }
}

export async function startRouteBRuntime(
  options: RouteBRuntimeOptions,
): Promise<RouteBRuntime> {
  // A fresh token per start: only a host this process launched knows it.
  const token = randomBytes(32).toString("base64url");
  // A summary writes the thread's private context too, so while Farol's tasks
  // are not open none is started, nor asked of the turns' owner, who may be
  // gone.
  const whileReady = (
    inner: CodexChatGptCompaction,
  ): CodexChatGptCompaction => ({
    compact: async (input) =>
      options.ready()
        ? inner.compact(input)
        : failure("TASK_STATE_UNAVAILABLE"),
    ...(inner.prepareTurn
      ? { prepareTurn: (input) => inner.prepareTurn!(input) }
      : {}),
  });
  const { owner } = options;
  const provider = await startCodexChatGptProvider({
    model: ROUTE_B_MODEL,
    token,
    conversation: chatGptTaskConversation(options.surfaces, options.relay),
    owner,
    ready: options.ready,
    compaction: whileReady(
      admittedCompaction(whileReady(options.compaction), owner),
    ),
  });
  return {
    endpoint: { baseUrl: `${provider.baseUrl}/v1`, token },
    provider,
    owns: (threadId) => owner.held(threadId),
    close: () => provider.close(),
  };
}
