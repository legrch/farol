import type { GoChatResponses } from "../chat/responses.ts";
import { randomBytes } from "node:crypto";
import path from "node:path";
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
import {
  PrivateProviderTurnJournal,
  type ProviderTurnJournal,
} from "../provider/journal";
import { ask } from "../provider/ask";
import { localOwner } from "../provider/local";
import type { RouteTurnOwner } from "../provider/owner";
import { RouteBAdmission } from "../provider/threads";
import { failure } from "../../../src/pkg/kernel/domain/result";

// The ChatGPT conversation of one Farol task, as a Route B turn uses it.
export type RouteBConversationSurface = Readonly<{
  runReadonlyTask(
    prompt: string,
    attachments: readonly [],
    observer: ChatGptTaskObserver,
  ): Promise<ChatGptReadonlyTaskResult>;
}>;

export type RouteBSurfaceAdmission =
  | Readonly<{ ok: true; surface: RouteBConversationSurface }>
  | Readonly<{ ok: false; code: string }>;

// A Codex host thread runs in the Farol task with the same identity: the
// first turn admits that task (or is refused, for example at capacity or
// before ChatGPT is verified) and later turns reuse its conversation, which is
// also the retained source continuity summarizes.
export type RouteBTaskSurfaces = Readonly<{
  surfaceFor(threadId: string): Promise<RouteBSurfaceAdmission>;
  settled?(
    threadId: string,
    state: CodexChatGptConversationResult["state"],
  ): void | Promise<void>;
}>;

// The caller relay the Farol connector reaches: each turn that offers
// host tools opens one relay turn bound to exactly that tool catalogue.
export type RouteBToolRelay = Pick<CodexCallerRelayRuntime, "openTurn">;

export type RouteBRuntimeOptions = Readonly<{
  // Private Farol state directory; the provider's turn journal lives inside it.
  stateRoot: string;
  surfaces: RouteBTaskSurfaces;
  // Farol's tasks are open, so a new initial request may be taken.
  ready: () => boolean;
  // An explicit startup selection; never a fallback from a Go operation.
  goResponses?: GoChatResponses;
  compaction: CodexChatGptCompaction;
  relay?: RouteBToolRelay;
  // The durable journal of admitted initial requests: the private one under
  // the state root unless a test supplies one that stops at an exact point.
  journal?: ProviderTurnJournal;
  // Stands between the provider and its turn owner; a test uses it to make the
  // owner answer late.
  wrapOwner?: (owner: RouteTurnOwner) => RouteTurnOwner;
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
      const claim = await observer.turn.claim();
      if (claim.kind === "refused") return refusedBeforeSubmit(claim.code);
      return runClaimed(surfaces, relay, input, observer);
    },
  };
}

async function runClaimed(
  surfaces: RouteBTaskSurfaces,
  relay: RouteBToolRelay | undefined,
  input: Parameters<CodexChatGptConversation["run"]>[0],
  observer: Parameters<CodexChatGptConversation["run"]>[1],
): Promise<CodexChatGptConversationResult> {
  const threadId = input.identity.threadId;
  const admitted = await surfaces.surfaceFor(threadId);
  if (!admitted.ok) {
    await observer.turn.refuse(admitted.code);
    return refusedBeforeSubmit(admitted.code);
  }
  let toolTurn: ReturnType<RouteBToolRelay["openTurn"]> | null = null;
  // Every path after admission reports how the turn ended, so the task
  // never stays running after a refusal.
  const settle = async (result: CodexChatGptConversationResult) => {
    toolTurn?.close();
    await surfaces.settled?.(threadId, result.state);
    return result;
  };
  const started = await observer.turn.start();
  if (started.kind === "refused") {
    return settle(refusedBeforeSubmit(started.code));
  }
  let prompt = input.prompt;
  if (input.tools.length > 0) {
    if (!relay) {
      return settle(refusedBeforeSubmit("ROUTE_B_TOOL_RELAY_UNAVAILABLE"));
    }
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
      return settle(refusedBeforeSubmit("ROUTE_B_TOOL_RELAY_REFUSED"));
    }
    prompt = `${prompt}\n\n${toolRelayInstruction(toolTurn.ticket, toolTurn.binding)}`;
  }
  let result: CodexChatGptConversationResult;
  try {
    result = conversationResult(
      await admitted.surface.runReadonlyTask(prompt, [], {
        onTextDelta: (delta) => observer.onTextDelta(delta),
        onVisibleItem: async (item) => {
          if (!observer.onVisibleItem) {
            throw new Error("FAROL_VISIBLE_OUTPUT_UNSUPPORTED");
          }
          await observer.onVisibleItem(item);
        },
      }),
    );
  } catch {
    result = {
      state: "outcome_unknown",
      code: "CHATGPT_TASK_ERROR",
      outputText: "",
      observedProvider: "chatgpt-web",
      observedModel: null,
      observedMode: null,
    };
  }
  return settle(result);
}

export async function startRouteBRuntime(
  options: RouteBRuntimeOptions,
): Promise<RouteBRuntime> {
  if (!path.isAbsolute(options.stateRoot)) {
    throw new Error("ROUTE_B_STATE_ROOT_NOT_ABSOLUTE");
  }
  // A fresh token per start: only a host this process launched knows it.
  const token = randomBytes(32).toString("base64url");
  const journal =
    options.journal ??
    new PrivateProviderTurnJournal({
      root: path.join(options.stateRoot, "provider-turns"),
    });
  const admission = new RouteBAdmission();
  const local = localOwner({ journal, threads: admission });
  // Every Route B turn decision of this process is this owner's.
  const owner = options.wrapOwner?.(local) ?? local;
  // A summary writes the thread's private context too, so while Farol's tasks
  // are not open none is started.
  const inner = options.compaction;
  const compaction: CodexChatGptCompaction = {
    compact: async (input) =>
      options.ready()
        ? inner.compact(input)
        : failure("TASK_STATE_UNAVAILABLE"),
    ...(inner.prepareTurn
      ? { prepareTurn: (input) => inner.prepareTurn!(input) }
      : {}),
  };
  if (options.goResponses) {
    const transport = options.goResponses;
    const provider = await startCodexChatGptProvider({
      model: ROUTE_B_MODEL,
      token,
      goResponses: transport,
      ready: options.ready,
      compaction: admittedCompaction(
        {
          ...compaction,
          compact: (input) => {
            const threadId = compactionThread(input);
            if (threadId && transport.owns(threadId)) {
              return Promise.resolve(failure("FAROL_COMPACTION_TURN_ACTIVE"));
            }
            return compaction.compact(input);
          },
        },
        owner,
      ),
      threads: { hold: (identity) => admission.tryHold(identity.threadId) },
      turns: journal,
    });
    return {
      endpoint: { baseUrl: `${provider.baseUrl}/v1`, token },
      provider,
      owns: (threadId) => transport.owns(threadId) || owner.held(threadId),
      close: () => provider.close(),
    };
  }
  const provider = await startCodexChatGptProvider({
    model: ROUTE_B_MODEL,
    token,
    conversation: chatGptTaskConversation(options.surfaces, options.relay),
    owner,
    ready: options.ready,
    compaction: admittedCompaction(compaction, owner),
  });
  return {
    endpoint: { baseUrl: `${provider.baseUrl}/v1`, token },
    provider,
    owns: (threadId) => owner.held(threadId),
    close: () => provider.close(),
  };
}
