import {
  createServer,
  type IncomingMessage,
  type ServerResponse,
} from "node:http";
import { randomBytes, randomUUID } from "node:crypto";
import { once } from "node:events";
import type { Result } from "../../../src/pkg/kernel/domain/result";
import {
  HOST_CHECKPOINT_PREFIX,
  isHostCompactionRequestMetadata,
  type HostCompactionEndpoint,
  type HostCompactionErrorCode,
  type HostCompactionHandoff,
} from "../../../src/modules/chat/infra/client/codec";
import {
  canonicalJson,
  CodexNativeToolRegistry,
  type CodexNativeToolRequest,
  type ResolvedCodexNativeToolCall,
} from "./registry";
import type { VisibleOutputItem } from "../../../src/apps/desktop/chatgpt/output";
import {
  CHATGPT_MODEL_ID,
  FAROL_PROVIDER_ID,
} from "../../../src/pkg/model-route/contract";

import {
  deferred,
  digest,
  turnKey,
  turnTag,
  type Deferred,
} from "./identity.ts";
import { ResponseRound } from "./round.ts";
import {
  authorized,
  json,
  MAX_COMPACTION_BYTES,
  readBody,
  refusal,
  startStream,
  writeEvent,
} from "./http.ts";
import {
  compactionMetadataHeader,
  compactionEvents,
  compactionRefusal,
  streamedCompactionRequestWith,
} from "./compaction.ts";
import { callDigest, mentionsOf, outputOf, replayOf } from "./continuation.ts";
import type {
  OutputRefusal,
  RouteTurnOwner,
  RouteTurnSteps,
  RoundRef,
  TurnRef,
  Verdict,
} from "./owner.ts";
import { ANSWER_MS, ask, type Answer } from "./ask.ts";
import { continuationCode, toolCatalogueCode } from "./outcome.ts";
import {
  bindingFingerprint,
  identityFromRequest,
  responseRequestSchema,
  type ResponseRequest,
} from "./request.ts";
import { textDeltaSchema, visibleItemSchema } from "./stream.ts";
import { modelCatalogue } from "./catalogue.ts";
export { modelCatalogue };
import {
  MAX_PROMPT_CHARACTERS,
  promptFromInput,
  TypedMessages,
} from "./prompt.ts";
export { MAX_PROMPT_CHARACTERS };
import {
  compactionMarkerKind,
  compactionMarkerShape,
  inputContentKinds,
  inputKinds,
  inputRoles,
  metadataKeys,
  record,
  requestKindCompaction,
  requestKindShape,
  toolNames,
  turnMetadataKeys,
} from "./shape.ts";

// The longest prompt a Route B turn sends into one ChatGPT message.
export function streamedCompactionRequest(
  candidate: unknown,
  metadataHeader?: string,
): boolean {
  return streamedCompactionRequestWith(
    isHostCompactionRequestMetadata,
    candidate,
    metadataHeader,
  );
}

const TURN_LIFETIME_MS = 15 * 60 * 1_000;

export type CodexChatGptTextDelta = Readonly<{
  sequence: number;
  delta: string;
  text: string;
  observedCharacters: number;
}>;

export type CodexChatGptTurnInput = Readonly<{
  requestedModel: string;
  prompt: string;
  identity: Readonly<{
    sessionId: string;
    threadId: string;
    turnId: string;
    rootTurnId: string;
  }>;
  tools: readonly unknown[];
}>;

export type CodexChatGptConversationResult = Readonly<{
  state: "completed" | "failed_before_submit" | "outcome_unknown";
  code: string | null;
  outputText: string;
  observedProvider: string | null;
  observedModel: string | null;
  observedMode: string | null;
  // The conversation the turn ended in, when the page named it.
  conversation?: string | null;
}>;

export type CodexChatGptConversation = Readonly<{
  run(
    input: CodexChatGptTurnInput,
    observer: Readonly<{
      onTextDelta(delta: CodexChatGptTextDelta): void | Promise<void>;
      onVisibleItem?(item: VisibleOutputItem): void | Promise<void>;
      onToolCall(request: CodexNativeToolRequest): Promise<string>;
      // The prompt to type into the conversation the page has open, when it can
      // say which: what that conversation already holds is left out.
      // A named conversation is the only one that prompt may be sent into.
      promptFor?(
        conversation: string | null,
      ): Readonly<{ prompt: string; conversation: string | null }>;
      // The turn's place on its thread, taken around the task's admission.
      turn: RouteTurnSteps;
    }>,
  ): Promise<CodexChatGptConversationResult>;
}>;

export type CodexChatGptCompactionErrorCode =
  | HostCompactionErrorCode
  | "FAROL_COMPACTION_SOURCE_STORE_FAILED"
  | "FAROL_COMPACTION_SOURCE_UNAVAILABLE"
  | "FAROL_COMPACTION_SUMMARY_BLOCKED"
  | "FAROL_COMPACTION_SUMMARY_OUTCOME_UNKNOWN"
  | "FAROL_COMPACTION_STATE_FAILED"
  | "FAROL_COMPACTION_RECONCILIATION_FAILED"
  | "FAROL_COMPACTION_TURN_ACTIVE"
  | "TASK_STATE_UNAVAILABLE"
  | "TASK_CLOSING";

export type CodexChatGptCompaction = Readonly<{
  compact(
    input: Readonly<{
      endpoint: HostCompactionEndpoint;
      body: unknown;
      metadataHeader: string | undefined;
      // Called once the body has been read into its bounded form and is not
      // held any longer.
      parsed?: () => void;
    }>,
  ): Promise<Result<HostCompactionHandoff, CodexChatGptCompactionErrorCode>>;
  // `delivered` is called once the turn carrying `trustedContext` completed
  // in the conversation, so the same checkpoint is not sent again.
  prepareTurn?(
    input: Readonly<{ body: unknown }>,
  ): Promise<
    Result<
      Readonly<{ trustedContext: string | null; delivered?: () => void }>,
      CodexChatGptCompactionErrorCode
    >
  >;
}>;

export type CodexChatGptProviderRuntime = Readonly<{
  providerId: typeof FAROL_PROVIDER_ID;
  model: string;
  port: number;
  baseUrl: string;
  diagnostics(): Readonly<{
    modelRequests: number;
    responseRequests: number;
    unauthorizedRequests: number;
    failedRequests: number;
    activeTurns: number;
    toolCalls: number;
    compactionRequests: number;
    lastRefusalCode: string | null;
    lastInputKinds: readonly string[];
    lastInputRoles: readonly string[];
    lastInputContentKinds: readonly string[];
    lastToolNames: readonly string[];
    lastMetadataKeys: readonly string[];
    lastTurnMetadataKeys: readonly string[];
    lastCompactionMarkerKind: string;
    lastCompactionMarkerShape: readonly string[];
    lastRequestKindCompaction: boolean;
    lastRequestKindShape: readonly string[];
  }>;
  close(): Promise<void>;
}>;

type ProviderOptions = Readonly<{
  model: string;
  token: string;
  compaction?: CodexChatGptCompaction;
  // Farol's tasks are open. A new initial request is refused while they are
  // not, before anything is written for it.
  ready: () => boolean;
  conversation: CodexChatGptConversation;
  // Every decision about a turn of the conversation.
  owner: RouteTurnOwner;
  // How long one answer of the owner is waited for.
  answerMs?: number;
}>;

type IssuedToolCall = ResolvedCodexNativeToolCall & {
  callId: string;
  itemId: string;
  result: Deferred<string>;
};

type TurnEvent =
  // In the queue from the moment the page asks, so it keeps its place while
  // the owner answers; null when the owner did not issue it.
  | Readonly<{ kind: "tool"; call: Promise<IssuedToolCall | null> }>
  | Readonly<{
      kind: "visible";
      item: VisibleOutputItem;
      delivered: Deferred<void>;
    }>
  | Readonly<{ kind: "final"; verdict: Verdict }>;

// What the owner is told when an answer of it was lost.
const UNKNOWN = "FAROL_TURN_STATE_UNKNOWN";

class ActiveProviderTurn {
  private readonly tag: string;
  private readonly registry: CodexNativeToolRegistry;
  private readonly events: TurnEvent[] = [];
  private waiter: Deferred<TurnEvent> | null = null;
  private writer: ResponseRound | null = null;
  // The issued call whose output the page is waiting for.
  private awaited: IssuedToolCall | null = null;
  // Calls the owner has been asked for and has not answered.
  private asking = 0;
  private answering = false;
  private sequence = 0;
  private text = "";
  // The page answered or called a tool, so the prompt is in its conversation.
  private proven = false;
  private streamMode: "unset" | "text" | "visible" = "unset";
  private readonly visibleIds = new Set<string>();
  private readonly visibleDeliveries = new Set<Deferred<void>>();
  private visibleCharacters = 0;
  private streamFailure: Error | null = null;
  private state: "created" | "running" | "ended" = "created";
  // Why the host side ended before its response did.
  private endCode: string | null = null;
  // The facts the owner was told. The page's end is told after their answers,
  // so that it cannot overtake one.
  private told: Promise<unknown> = Promise.resolve();
  // Set once the page's end is told: nothing more of the page is asked, and an
  // output waits for the answer.
  private ending: Promise<unknown> | null = null;
  // Releases the output that the page's end waits for.
  private handOver: () => void = () => undefined;
  private claimed = false;
  private started = false;
  // Set when the owner ended the turn before it reached a page.
  private refused: Verdict | null = null;
  private lost = false;
  private readonly lifetime: NodeJS.Timeout;

  constructor(
    data: ResponseRequest,
    private readonly input: CodexChatGptTurnInput,
    private readonly conversation: CodexChatGptConversation,
    private readonly ref: TurnRef,
    // The response being served, when the owner counts them.
    private round: RoundRef | undefined,
    private readonly owner: RouteTurnOwner,
    private readonly answerMs: number,
    private readonly onToolCallObserved: () => void,
    private readonly onTerminal: () => void,
    private readonly acknowledge: () => void,
    private readonly promptFor: (
      conversation: string | null,
    ) => Readonly<{ prompt: string; conversation: string | null }>,
    // The page proved that the prompt reached a conversation.
    private readonly reached: (conversation: string | null) => void,
  ) {
    this.tag = turnTag(input.identity);
    this.registry = CodexNativeToolRegistry.parse(data.tools);
    this.lifetime = setTimeout(
      () => this.cancel("FAROL_TURN_EXPIRED", "expired"),
      TURN_LIFETIME_MS,
    );
    this.lifetime.unref?.();
  }

  async serveInitial(response: ServerResponse): Promise<boolean> {
    if (this.state !== "created") throw new Error("FAROL_TURN_STATE_INVALID");
    let writer: ResponseRound;
    try {
      writer = await this.attach(response);
    } catch (error) {
      // The host went away before the conversation run was started.
      await this.ask(this.owner.end(this.ref, "unstarted", this.round));
      throw error;
    }
    if (this.endCode === null) this.state = "running";
    void Promise.resolve()
      .then(() =>
        this.conversation.run(this.input, {
          onTextDelta: (delta) => this.observeDelta(delta),
          onVisibleItem: (item) => this.observeVisibleItem(item),
          onToolCall: (request) => this.requestTool(request),
          promptFor: this.promptFor,
          turn: this.steps(),
        }),
      )
      .then((result) => this.returned(result))
      .catch(() => this.runFailed());
    return this.finishRound(writer);
  }

  async serveContinuation(
    response: ServerResponse,
    data: ResponseRequest,
  ): Promise<
    | Readonly<{ kind: "served" }>
    | Readonly<{
        kind: "refused";
        code: "FAROL_CONTINUATION_INVALID" | typeof UNKNOWN;
        reason: OutputRefusal | "FAROL_CONTINUATION_INVALID" | typeof UNKNOWN;
      }>
  > {
    const invalid = {
      kind: "refused",
      code: "FAROL_CONTINUATION_INVALID",
      reason: "FAROL_CONTINUATION_INVALID",
    } as const;
    // One continuation at a time, and none for a call whose response is still
    // open: the owner does not know about responses.
    if (this.answering || (this.writer && this.awaited)) return invalid;
    this.answering = true;
    // Until the page has the output the owner may have taken, or the turn is
    // known to be lost, the page's end is not told.
    const handed = deferred<void>();
    this.handOver = () => handed.resolve();
    let taken = false;
    let writer: ResponseRound | null = null;
    let answered = false;
    try {
      if (this.ending) await this.ending;
      else this.told = Promise.all([this.told, handed.promise]);
      const reply = await this.ask(
        this.owner.output(this.ref, replayOf(data, this.tag)),
      );
      if (reply.lost) {
        // The owner may have taken the output; the page must not get one it
        // may not have, nor wait for it.
        this.lose();
        this.awaited?.result.reject(new Error(UNKNOWN));
        this.awaited = null;
        return { kind: "refused", code: UNKNOWN, reason: UNKNOWN };
      }
      if (reply.value.kind === "refused") {
        return { ...invalid, reason: reply.value.reason };
      }
      taken = true;
      this.round = reply.value.round ?? this.round;
      if (reply.value.verdict) this.hear(reply.value.verdict);
      const call = this.awaited;
      if (!call || call.callId !== reply.value.callId) return invalid;
      writer = await this.attach(response);
      if (this.awaited !== call) {
        this.detach(writer);
        return invalid;
      }
      this.awaited = null;
      call.result.resolve(outputOf(data, call.callId));
      answered = true;
    } finally {
      // Taken by the owner and not by the page: how the turn ends is unknown.
      if (taken && !answered) this.lose();
      this.answering = false;
      handed.resolve();
    }
    await this.finishRound(writer);
    return { kind: "served" };
  }

  // `cause` is the owner's to hear; a closing provider has told it already.
  cancel(code: string, cause?: "lost" | "expired"): void {
    if (this.state === "ended") return;
    this.state = "ended";
    this.endCode = code;
    clearTimeout(this.lifetime);
    this.handOver();
    this.awaited?.result.reject(new Error(code));
    this.awaited = null;
    for (const delivery of this.visibleDeliveries) {
      delivery.reject(new Error(code));
    }
    this.visibleDeliveries.clear();
    // A blocked stream may still be draining. No queued display or tool call
    // survives cancellation; completeTool also fences already-dequeued calls
    // after every awaited write before any further executable output.
    this.events.length = 0;
    this.onTerminal();
    const last: TurnEvent = {
      kind: "final",
      verdict: { kind: "failed", code },
    };
    if (!cause) {
      this.push(last);
      return;
    }
    // The slot is freed before the host hears the end.
    void this.tell(this.owner.end(this.ref, cause, this.round)).then(() =>
      this.push(last),
    );
  }

  // The owner ended the host side itself. News of an earlier response than the
  // one being served is late, and ends nothing.
  ended(round: RoundRef, code: string): void {
    if (this.round !== undefined && round < this.round) return;
    this.cancel(code);
  }

  close(closing: Promise<void>): void {
    void this.tell(closing);
    this.cancel("FAROL_PROVIDER_CLOSED");
  }

  private ask<T>(question: Promise<T>): Promise<Answer<T>> {
    return ask(question, this.answerMs);
  }

  // A fact the owner has to have before the page's end is told to it.
  private tell<T>(question: Promise<T>): Promise<Answer<T>> {
    const answer = this.ask(question).then((heard) => {
      if (heard.lost) this.lost = true;
      return heard;
    });
    this.told = Promise.all([this.told, answer]);
    return answer;
  }

  // An answer was lost: nothing more is taken from the page, and the turn can
  // only end unknown, which releases and acknowledges nothing.
  private lose(): void {
    this.lost = true;
    this.streamFailure ??= new Error(UNKNOWN);
  }

  private hear(verdict: Verdict): void {
    // A host side that ended has its own last word.
    if (this.endCode === null) this.push({ kind: "final", verdict });
  }

  // Why the host side ended, a connection that dropped unnoticed included.
  private over(): string | null {
    if (this.writer?.gone) this.cancel("FAROL_HOST_DELIVERY_LOST", "lost");
    return this.endCode;
  }

  // One step before the page runs. A host side that ended takes none, before
  // the owner is asked or after it answered: nothing was sent.
  private async step<T extends Readonly<{ kind: string }>>(
    ask: () => Promise<T>,
    taken: (answer: T) => void,
  ): Promise<T | Readonly<{ kind: "refused"; code: string }>> {
    const before = this.over();
    if (before !== null) return { kind: "refused", code: before };
    const answer = await this.tell(ask());
    if (answer.lost) {
      this.lose();
      return { kind: "refused", code: UNKNOWN };
    }
    taken(answer.value);
    const after = this.over();
    return after === null ? answer.value : { kind: "refused", code: after };
  }

  private steps(): RouteTurnSteps {
    return {
      claim: () =>
        this.step(
          () => this.owner.claim(this.ref),
          (answer) => {
            if (answer.kind === "claimed") this.claimed = true;
            else this.refused = { kind: "failed", code: answer.code };
          },
        ),
      start: () =>
        this.step(
          () => this.owner.start(this.ref),
          (answer) => {
            if (answer.kind === "started") this.started = true;
          },
        ),
      refuse: async (code) => {
        const answer = await this.tell(this.owner.refuse(this.ref, code));
        if (answer.lost) this.lose();
        else this.refused = { kind: "failed", code };
      },
    };
  }

  private async returned(
    result: CodexChatGptConversationResult,
  ): Promise<void> {
    if (this.refused) {
      this.hear(this.refused);
      return;
    }
    if (this.proven || result.state === "completed") {
      this.reached(result.conversation ?? null);
    }
    await this.settle(
      result.state === "failed_before_submit"
        ? "not_submitted"
        : result.state === "completed"
          ? "completed"
          : "unknown",
      result.code,
      // A source adapter may accidentally catch an observer rejection. That
      // cannot turn a damaged stream into successful durable state.
      result.outputText === this.text,
    );
  }

  private async runFailed(): Promise<void> {
    if (this.claimed && !this.started && !this.refused) {
      await this.tell(this.owner.start(this.ref));
    }
    await this.settle("unknown", "FAROL_CONVERSATION_FAILED", false);
  }

  private async settle(
    state: "completed" | "not_submitted" | "unknown",
    code: string | null,
    matches: boolean,
  ): Promise<void> {
    // Every fact the owner was told is answered first, also one told while this
    // waited for another.
    for (let seen: unknown = null; seen !== this.told;) {
      seen = this.told;
      await seen;
    }
    const ending = this.ask(
      this.owner.settle(
        this.ref,
        this.lost
          ? { state: "unknown", code: UNKNOWN, matches: false }
          : { state, code, matches },
      ),
    );
    this.ending = ending;
    const answer = await ending;
    if (answer.lost) {
      this.lose();
      this.hear({ kind: "failed", code: UNKNOWN });
      return;
    }
    const { host, acknowledge } = answer.value;
    if (acknowledge) this.acknowledge();
    if (host.kind === "completed" || host.kind === "failed") this.hear(host);
    // After a lost answer the owner may wait for the output of a call that the
    // host never got or can no longer answer: the host side ends here.
    else if (host.kind === "waiting" && this.lost && !this.awaited) {
      this.cancel(UNKNOWN, "lost");
    }
    // The owner ended the turn and the answer that said so was lost: a host
    // that still listens hears that once.
    else if (host.kind === "ended" && this.lost) {
      this.cancel(UNKNOWN);
    }
    // A run that failed is told so even after the turn was settled.
    else if (host.kind === "ended" && code === "FAROL_CONVERSATION_FAILED") {
      this.hear({ kind: "failed", code });
    }
  }

  private async attach(response: ServerResponse): Promise<ResponseRound> {
    if (this.writer || this.state === "ended") {
      throw new Error("FAROL_TURN_STATE_INVALID");
    }
    const writer = new ResponseRound(response, this.input.requestedModel);
    this.writer = writer;
    await writer.open();
    return writer;
  }

  private detach(writer: ResponseRound): void {
    if (this.writer === writer) this.writer = null;
  }

  private async finishRound(writer: ResponseRound): Promise<boolean> {
    const round = this.round;
    // The owner that counts responses hears that this one is written.
    const written = () => {
      if (round !== undefined) {
        void this.tell(this.owner.finish(this.ref, round));
      }
    };
    try {
      let event = await this.next();
      while (event.kind !== "final") {
        if (event.kind === "tool") {
          const call = await event.call;
          if (call) {
            await writer.completeTool(
              call,
              () =>
                this.state === "running" &&
                this.streamFailure === null &&
                this.awaited === call,
            );
            written();
            return false;
          }
        } else {
          try {
            if (this.state === "ended") {
              throw new Error("FAROL_HOST_DELIVERY_LOST");
            }
            await writer.visible(event.item);
            event.delivered.resolve();
          } catch (error) {
            event.delivered.reject(
              error instanceof Error
                ? error
                : new Error("FAROL_HOST_DELIVERY_LOST"),
            );
            throw error;
          } finally {
            this.visibleDeliveries.delete(event.delivered);
          }
        }
        event = await this.next();
      }
      const { verdict } = event;
      if (
        verdict.kind === "completed" &&
        this.state === "running" &&
        this.streamFailure === null
      ) {
        await writer.completeFinal();
      } else {
        await writer.fail(
          this.streamFailure?.message ??
            (verdict.kind === "failed"
              ? verdict.code
              : "FAROL_PROVIDER_RESULT_INVALID"),
        );
      }
      written();
      this.state = "ended";
      clearTimeout(this.lifetime);
      this.onTerminal();
      return true;
    } finally {
      this.detach(writer);
    }
  }

  private failStream(): never {
    if (!this.streamFailure) {
      this.streamFailure = new Error("FAROL_PROVIDER_STREAM_INVALID");
      void this.tell(this.owner.broken(this.ref));
    }
    throw this.streamFailure;
  }

  private async confirm(
    told: Promise<Answer<"delivered" | "broken">>,
  ): Promise<void> {
    const answer = await told;
    if (answer.lost) {
      this.lose();
      throw this.streamFailure!;
    }
    if (answer.value === "broken" && this.endCode === null) this.failStream();
  }

  private async observeDelta(input: CodexChatGptTextDelta): Promise<void> {
    if (this.streamFailure) throw this.streamFailure;
    if (this.ending) throw new Error("FAROL_PROVIDER_STREAM_INVALID");
    const parsed = textDeltaSchema.safeParse(input);
    if (!parsed.success) this.failStream();
    const delta = parsed.data;
    this.proven = true;
    if (
      this.state !== "running" ||
      this.streamMode === "visible" ||
      delta.sequence !== this.sequence + 1 ||
      delta.observedCharacters !== delta.text.length ||
      delta.text !== `${this.text}${delta.delta}` ||
      !this.writer
    ) {
      this.failStream();
    }
    this.streamMode = "text";
    this.sequence = delta.sequence;
    this.text = delta.text;
    const told = this.tell(this.owner.deliver(this.ref, this.text.length > 0));
    await this.writer.delta(delta.delta);
    await this.confirm(told);
  }

  private async observeVisibleItem(input: VisibleOutputItem): Promise<void> {
    if (this.streamFailure) throw this.streamFailure;
    if (this.ending) throw new Error("FAROL_PROVIDER_STREAM_INVALID");
    const parsed = visibleItemSchema.safeParse(input);
    if (!parsed.success) this.failStream();
    const item = parsed.data;
    this.proven = true;
    const separator = this.visibleIds.size > 0 ? 2 : 0;
    if (
      this.state !== "running" ||
      this.streamMode === "text" ||
      item.sequence !== this.sequence + 1 ||
      this.visibleIds.has(item.id) ||
      this.visibleIds.size >= 512 ||
      this.visibleCharacters + item.text.length + separator > 256 * 1_024
    ) {
      this.failStream();
    }
    this.streamMode = "visible";
    this.sequence = item.sequence;
    this.visibleIds.add(item.id);
    this.visibleCharacters += item.text.length + separator;
    if (item.channel === "answer") {
      this.text += `${this.text ? "\n\n" : ""}${item.text}`;
    }
    const told = this.tell(this.owner.deliver(this.ref, this.text.length > 0));
    // Display observations and actual tool requests share the same ordered
    // queue. A status arriving while Codex executes a tool waits for the next
    // response round; it cannot interleave SSE writes or execute that tool.
    const delivered = deferred<void>();
    this.visibleDeliveries.add(delivered);
    this.push({ kind: "visible", item, delivered });
    await delivered.promise;
    await this.confirm(told);
  }

  private async requestTool(request: CodexNativeToolRequest): Promise<string> {
    if (this.streamFailure) throw this.streamFailure;
    // Until the page has the output of its call, it gets no other one.
    if (this.state !== "running" || this.awaited || this.ending) {
      throw new Error("FAROL_TOOL_CALL_STATE_INVALID");
    }
    this.proven = true;
    let resolved: ResolvedCodexNativeToolCall;
    try {
      resolved = this.registry.resolve(request);
    } catch (error) {
      // A call made while another is asked for is refused as a second call,
      // whatever it asks.
      if (this.asking > 0) throw new Error("FAROL_TOOL_CALL_STATE_INVALID");
      throw error;
    }
    const issuing = this.issue(resolved);
    this.push({
      kind: "tool",
      call: issuing.then(
        (call) => call,
        () => null,
      ),
    });
    return (await issuing).result.promise;
  }

  private async issue(
    resolved: ResolvedCodexNativeToolCall,
  ): Promise<IssuedToolCall> {
    const itemId = `fc_${randomUUID()}`;
    this.asking += 1;
    const answer = await this.tell(
      this.owner.call(this.ref, {
        entropy: randomBytes(8).toString("hex"),
        digest: callDigest(
          itemId,
          resolved.name,
          resolved.encodedArguments,
          resolved.namespace,
        ),
      }),
    );
    this.asking -= 1;
    if (answer.lost) {
      this.lose();
      throw new Error(UNKNOWN);
    }
    if (answer.value.kind === "refused") throw new Error(answer.value.code);
    // The host side may have ended while the owner answered.
    if (this.endCode !== null) throw new Error(this.endCode);
    const call: IssuedToolCall = {
      ...resolved,
      callId: answer.value.callId,
      itemId,
      result: deferred<string>(),
    };
    this.awaited = call;
    this.onToolCallObserved();
    return call;
  }

  private push(event: TurnEvent): void {
    if (this.state === "ended" && event.kind !== "final") return;
    const waiter = this.waiter;
    if (waiter) {
      this.waiter = null;
      waiter.resolve(event);
    } else {
      this.events.push(event);
    }
  }

  private next(): Promise<TurnEvent> {
    const event = this.events.shift();
    if (event) return Promise.resolve(event);
    if (this.waiter) throw new Error("FAROL_TURN_STATE_INVALID");
    this.waiter = deferred<TurnEvent>();
    return this.waiter.promise;
  }
}

async function handleResponses(
  raw: unknown,
  response: ServerResponse,
  options: ProviderOptions,
  turns: Map<TurnRef, ActiveProviderTurn>,
  typed: TypedMessages,
  onToolCallObserved: () => void,
  onRefusal: (code: string) => void,
): Promise<void> {
  const parsed = responseRequestSchema.safeParse(raw);
  if (!parsed.success) {
    onRefusal("FAROL_REQUEST_INVALID");
    refusal(response, 400, "FAROL_REQUEST_INVALID");
    return;
  }
  if (parsed.data.model !== options.model) {
    refusal(response, 422, "FAROL_MODEL_UNAVAILABLE");
    return;
  }
  // An owner that is not there is asked nothing: its lost answer would leave
  // unknown what was certainly not done.
  if (!options.ready()) {
    onRefusal("TASK_STATE_UNAVAILABLE");
    refusal(response, 503, "TASK_STATE_UNAVAILABLE");
    return;
  }
  const identity = identityFromRequest(parsed.data);
  const key = turnKey(identity);
  const answerMs = options.answerMs ?? ANSWER_MS;
  const received = await ask(
    options.owner.receive({
      thread: identity.threadId,
      identity: key,
      key: digest(key),
      binding: bindingFingerprint(parsed.data),
      mentions: mentionsOf(parsed.data),
    }),
    answerMs,
  );
  if (received.lost) {
    onRefusal(UNKNOWN);
    refusal(response, 409, UNKNOWN);
    return;
  }
  const receipt = received.value;
  // The provider closed while the owner answered, and refused the request.
  if (response.writableEnded) {
    if (receipt.kind === "new") {
      await ask(options.owner.abandon(receipt.turn), answerMs);
    }
    return;
  }
  if (receipt.kind === "refused") {
    // A closing task reaches the host as a failed response, as where the
    // task's own admission refuses one.
    if (receipt.code === "TASK_CLOSING") {
      const round = new ResponseRound(response, options.model);
      await round.open();
      await round.fail(receipt.code);
      return;
    }
    refusal(
      response,
      receipt.code === "FAROL_PROVIDER_BUSY" ||
        receipt.code === "TASK_STATE_UNAVAILABLE"
        ? 503
        : 409,
      receipt.code,
    );
    return;
  }
  if (receipt.kind === "new") {
    await serveInitialRequest(
      raw,
      parsed.data,
      identity,
      receipt.turn,
      receipt.round,
      response,
      options,
      turns,
      typed,
      onToolCallObserved,
      onRefusal,
    );
    return;
  }
  const existing = turns.get(receipt.turn);
  // It ended while the owner answered.
  if (!existing) {
    refusal(response, 409, "FAROL_CONTINUATION_NOT_FOUND");
    return;
  }
  try {
    const served = await existing.serveContinuation(response, parsed.data);
    if (served.kind === "refused") {
      onRefusal(served.reason);
      refusal(response, 409, served.code);
    }
  } catch (error) {
    if (error instanceof Error && !response.headersSent) {
      onRefusal(continuationCode(error.message));
      refusal(response, 409, "FAROL_CONTINUATION_INVALID");
      return;
    }
    existing.cancel("FAROL_HOST_DELIVERY_LOST", "lost");
    throw error;
  }
}

// What a request is prepared to before it is admitted; null when `refuse`
// answered it.
async function prepareInput(
  raw: unknown,
  data: ResponseRequest,
  options: Pick<ProviderOptions, "compaction">,
  onRefusal: (code: string) => void,
  refuse: (
    status: number,
    code: string,
    message?: string,
  ) => void | Promise<void>,
): Promise<Readonly<{
  prompt: string;
  // The ids of the messages the last composed prompt carries.
  carried: () => readonly string[];
  // The prompt for a conversation that holds `held`.
  promptWithout: (held: ReadonlySet<string>) => string;
  completed?: () => void;
}> | null> {
  let trustedContext: string | null = null;
  let contextDelivered: (() => void) | undefined;
  if (options.compaction?.prepareTurn) {
    const prepared = await options.compaction.prepareTurn({
      body: structuredClone(raw),
    });
    if (!prepared.ok) {
      await refuse(409, prepared.error.code);
      return null;
    }
    trustedContext = prepared.value.trustedContext;
    contextDelivered = prepared.value.delivered;
  }
  let carried: readonly string[] = [];
  const compose = (held?: ReadonlySet<string>) =>
    promptFromInput(data.input, trustedContext, HOST_CHECKPOINT_PREFIX, {
      ...(held ? { held } : {}),
      carries: (ids) => {
        carried = ids;
      },
    });
  const prompt = compose();
  if (prompt === null) {
    await refuse(
      422,
      "FAROL_INPUT_UNSUPPORTED",
      `This turn has no text to send, or its newest message together with the restored task context is longer than the ${MAX_PROMPT_CHARACTERS} characters one ChatGPT turn takes.`,
    );
    return null;
  }
  try {
    CodexNativeToolRegistry.parse(data.tools);
  } catch (error) {
    onRefusal(toolCatalogueCode(error));
    await refuse(422, "FAROL_TOOL_CATALOGUE_INVALID");
    return null;
  }
  return {
    prompt,
    carried: () => carried,
    promptWithout: (held) => compose(held) ?? prompt,
    ...(contextDelivered ? { completed: contextDelivered } : {}),
  };
}

function intentOf(data: ResponseRequest): string {
  return digest(
    canonicalJson({
      model: data.model,
      input: data.input,
      tools: data.tools,
    }),
  );
}

// A host may repeat an initial request after a terminal answer, a lost stream
// or a restart. The logical request is recorded durably, with its immutable
// intent, after every local refusal and before anything reaches ChatGPT, so a
// repeat never starts a second conversation run and the same identity cannot
// carry a different request. A deliberately new identity with the same text is
// a new request.
async function serveInitialRequest(
  raw: unknown,
  data: ResponseRequest,
  identity: CodexChatGptTurnInput["identity"],
  ref: TurnRef,
  round: RoundRef | undefined,
  response: ServerResponse,
  options: ProviderOptions,
  turns: Map<TurnRef, ActiveProviderTurn>,
  typed: TypedMessages,
  onToolCallObserved: () => void,
  onRefusal: (code: string) => void,
): Promise<void> {
  const { owner, answerMs = ANSWER_MS } = options;
  // Before the record is asked for, the request is given up and then refused.
  const abandon = () => ask(owner.abandon(ref), answerMs);
  const refuse = async (status: number, code: string, message?: string) => {
    await abandon();
    refusal(response, status, code, message);
  };
  // Preparing writes the thread's private context, which a restart removes
  // for a task that was never stored.
  if (!options.ready()) {
    onRefusal("TASK_STATE_UNAVAILABLE");
    await refuse(503, "TASK_STATE_UNAVAILABLE");
    return;
  }
  let prepared;
  try {
    prepared = await prepareInput(raw, data, options, onRefusal, refuse);
  } catch (error) {
    await abandon();
    throw error;
  }
  if (!prepared) return;
  // Refused by a closing provider while it was prepared.
  if (response.writableEnded) {
    await abandon();
    return;
  }
  let intentSha256: string;
  try {
    intentSha256 = intentOf(data);
  } catch {
    onRefusal("FAROL_TURN_JOURNAL_UNAVAILABLE");
    await refuse(503, "FAROL_TURN_JOURNAL_UNAVAILABLE");
    return;
  }
  const admitted = await ask(owner.admit(ref, intentSha256), answerMs);
  // A lost answer may have left a record: nothing more is asked about it, and
  // nothing runs.
  if (admitted.lost) {
    onRefusal(UNKNOWN);
    refusal(response, 409, UNKNOWN);
    return;
  }
  if (admitted.value.kind === "refused") {
    const { code } = admitted.value;
    onRefusal(code);
    refusal(
      response,
      code === "FAROL_TURN_JOURNAL_UNAVAILABLE" ? 503 : 409,
      code,
    );
    return;
  }
  // Refused while the record was written: nothing runs, so the record goes.
  if (response.writableEnded) {
    await ask(owner.end(ref, "unstarted", round), answerMs);
    return;
  }
  const { prompt, carried, promptWithout, completed } = prepared;
  // The conversation the page had open when it asked for its prompt.
  let into: string | null = null;
  let turn: ActiveProviderTurn;
  try {
    turn = new ActiveProviderTurn(
      data,
      {
        requestedModel: data.model,
        prompt,
        identity,
        tools: structuredClone(data.tools),
      },
      options.conversation,
      ref,
      round,
      owner,
      answerMs,
      onToolCallObserved,
      () => turns.delete(ref),
      () => completed?.(),
      (conversation) => {
        into = conversation;
        const cut = promptWithout(typed.of(identity.threadId, conversation));
        return {
          prompt: cut,
          conversation: cut === prompt ? null : conversation,
        };
      },
      (conversation) =>
        typed.confirm(identity.threadId, conversation ?? into, carried()),
    );
  } catch (error) {
    onRefusal(toolCatalogueCode(error));
    await ask(
      owner.settle(ref, { state: "unknown", code: null, matches: false }),
      answerMs,
    );
    refusal(response, 422, "FAROL_TOOL_CATALOGUE_INVALID");
    return;
  }
  turns.set(ref, turn);
  try {
    await turn.serveInitial(response);
  } catch (error) {
    turn.cancel("FAROL_HOST_DELIVERY_LOST", "lost");
    throw error;
  }
}

async function handleCompaction(
  endpoint: HostCompactionEndpoint,
  // Holds the only reference to the request's body, which is taken from it.
  held: { value: unknown },
  request: IncomingMessage,
  response: ServerResponse,
  options: ProviderOptions,
  // The body is no longer held.
  done: () => void,
): Promise<void> {
  // Compaction is a new request on the selected route, even when it reads a
  // historical checkpoint. Never relabel a stale alias as the current model.
  if (!record(held.value) || held.value.model !== options.model) {
    refusal(response, 422, "FAROL_MODEL_UNAVAILABLE");
    return;
  }
  if (!options.compaction) {
    refusal(response, 501, "FAROL_COMPACTION_UNAVAILABLE");
    return;
  }
  const input = {
    endpoint,
    body: held.value as unknown,
    metadataHeader: compactionMetadataHeader(request),
    parsed: () => {
      input.body = undefined;
      done();
    },
  };
  held.value = undefined;
  const result = await options.compaction.compact(input);
  if (!result.ok) {
    const { code } = result.error;
    refusal(response, 422, code, compactionRefusal(code));
    return;
  }
  const handoff = result.value;
  if (
    (endpoint === "responses_compact" &&
      handoff.variant !== "unary_replacement_history") ||
    (endpoint === "responses" && handoff.variant !== "streamed_compaction_item")
  ) {
    refusal(response, 500, "FAROL_COMPACTION_RESULT_INVALID");
    return;
  }
  if (handoff.variant === "unary_replacement_history") {
    json(response, 200, handoff.response);
    return;
  }

  const responseId = `resp_${randomUUID()}`;
  startStream(response);
  for (const { event, data } of compactionEvents(
    responseId,
    options.model,
    handoff.item,
  )) {
    await writeEvent(response, event, data);
  }
  response.end();
}

// Codex reads `context_length_exceeded` as a full context window and compacts
// before its next turn; after any other word the same history comes back.
async function refuseTooLarge(
  response: ServerResponse,
  model: string,
): Promise<void> {
  const round = new ResponseRound(response, model);
  await round.open();
  await round.fail("context_length_exceeded");
}

async function readProviderBody(
  request: IncomingMessage,
  response: ServerResponse,
  tooLarge: () => Promise<void>,
  bound: Readonly<{ maximum?: number; enlarge?: () => boolean }> = {},
): Promise<Readonly<{ ok: true; value: unknown }> | Readonly<{ ok: false }>> {
  if (
    request.headers["content-type"]?.split(";", 1)[0] !== "application/json"
  ) {
    refusal(response, 415, "FAROL_CONTENT_TYPE_INVALID");
    return { ok: false };
  }
  try {
    return {
      ok: true,
      value: await readBody(request, bound.maximum, bound.enlarge),
    };
  } catch (error) {
    const code =
      error instanceof Error ? error.message : "FAROL_REQUEST_INVALID";
    if (code === "FAROL_REQUEST_TOO_LARGE") await tooLarge();
    else if (code === "FAROL_COMPACTION_BUSY") {
      refusal(response, 503, code, compactionRefusal(code));
    } else refusal(response, 400, code);
    return { ok: false };
  }
}

export async function startCodexChatGptProvider(
  options: ProviderOptions,
): Promise<CodexChatGptProviderRuntime> {
  if (
    // Historical low-level context fixtures keep their exact original IDs.
    // The production route supplies CHATGPT_MODEL_ID exclusively; its exact
    // request-model guard never treats these strings as aliases of chatgpt.
    (options.model !== CHATGPT_MODEL_ID &&
      options.model !== "legacy-route/mind" &&
      options.model !== "legacy-route/drive") ||
    !options.conversation ||
    !options.owner ||
    options.token.length < 16 ||
    options.token.length > 512 ||
    /[\r\n]/u.test(options.token)
  ) {
    throw new Error("FAROL_PROVIDER_OPTIONS_INVALID");
  }

  let modelRequests = 0;
  let responseRequests = 0;
  let unauthorizedRequests = 0;
  let failedRequests = 0;
  let toolCalls = 0;
  let compactionRequests = 0;
  let lastRefusalCode: string | null = null;
  // Whether a compaction above the ordinary bound is being held.
  let largeCompaction = false;
  let lastInputKinds: string[] = [];
  let lastInputRoles: string[] = [];
  let lastInputContentKinds: string[] = [];
  let lastToolNames: string[] = [];
  let lastMetadataKeys: string[] = [];
  let lastTurnMetadataKeys: string[] = [];
  let lastCompactionMarkerKind = "absent";
  let lastCompactionMarkerShape: string[] = [];
  let lastRequestKindCompaction = false;
  let lastRequestKindShape: string[] = [];
  const turns = new Map<TurnRef, ActiveProviderTurn>();
  const typed = new TypedMessages();
  options.owner.watch((ref, round, code) => turns.get(ref)?.ended(round, code));
  // Turn requests being handled; those without a response yet are refused by
  // a close.
  const requests = new Set<ServerResponse>();
  const server = createServer((request, response) => {
    void (async () => {
      const url = new URL(request.url ?? "/", "http://127.0.0.1");
      if (!authorized(request, options.token)) {
        unauthorizedRequests += 1;
        refusal(response, 401, "FAROL_PROVIDER_UNAUTHORIZED");
        return;
      }
      if (request.method === "GET" && url.pathname === "/v1/models") {
        modelRequests += 1;
        json(response, 200, {
          object: "list",
          data: [modelCatalogue(options.model)],
        });
        return;
      }
      if (
        request.method === "POST" &&
        (url.pathname === "/v1/responses" ||
          url.pathname === "/v1/responses/compact")
      ) {
        // The header names a compaction before its body is read.
        const compacting =
          url.pathname === "/v1/responses/compact" ||
          streamedCompactionRequest(null, compactionMetadataHeader(request));
        // Whether this request holds the one place for a large body.
        let large = false;
        const released = () => {
          if (large) largeCompaction = false;
          large = false;
        };
        const body = await readProviderBody(
          request,
          response,
          async () => {
            lastRefusalCode = "FAROL_REQUEST_TOO_LARGE";
            if (!compacting) {
              await refuseTooLarge(response, options.model);
              return;
            }
            const code = "FAROL_COMPACTION_HISTORY_TOO_LARGE";
            refusal(response, 422, code, compactionRefusal(code));
          },
          compacting
            ? {
                maximum: MAX_COMPACTION_BYTES,
                enlarge: () => {
                  if (largeCompaction) return false;
                  largeCompaction = true;
                  large = true;
                  return true;
                },
              }
            : {},
        );
        if (!body.ok || !server.listening) {
          released();
          if (body.ok) refusal(response, 409, "FAROL_PROVIDER_CLOSED");
          return;
        }
        lastInputKinds = inputKinds(body.value);
        lastInputRoles = inputRoles(body.value);
        lastInputContentKinds = inputContentKinds(body.value);
        lastToolNames = toolNames(body.value);
        lastMetadataKeys = metadataKeys(body.value);
        lastTurnMetadataKeys = turnMetadataKeys(body.value);
        lastCompactionMarkerKind = compactionMarkerKind(body.value);
        lastCompactionMarkerShape = compactionMarkerShape(body.value);
        lastRequestKindCompaction = requestKindCompaction(body.value);
        lastRequestKindShape = requestKindShape(body.value);
        const endpoint =
          url.pathname === "/v1/responses/compact"
            ? "responses_compact"
            : streamedCompactionRequest(
                  body.value,
                  compactionMetadataHeader(request),
                )
              ? "responses"
              : null;
        if (endpoint !== null) {
          compactionRequests += 1;
          try {
            await handleCompaction(
              endpoint,
              body,
              request,
              response,
              options,
              released,
            );
          } finally {
            released();
          }
          return;
        }
        responseRequests += 1;
        requests.add(response);
        try {
          await handleResponses(
            body.value,
            response,
            options,
            turns,
            typed,
            () => {
              toolCalls += 1;
            },
            (code) => {
              lastRefusalCode = code;
            },
          );
        } finally {
          requests.delete(response);
        }
        return;
      }
      refusal(response, 404, "FAROL_PROVIDER_NOT_FOUND");
    })().catch(() => {
      failedRequests += 1;
      if (!response.headersSent) {
        refusal(response, 500, "FAROL_PROVIDER_FAILED");
      } else if (!response.writableEnded) {
        response.end();
      }
    });
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (address === null || typeof address === "string") {
    server.close();
    throw new Error("FAROL_PROVIDER_BIND_FAILED");
  }
  const port = address.port;
  return {
    providerId: FAROL_PROVIDER_ID,
    model: options.model,
    port,
    baseUrl: `http://127.0.0.1:${port}`,
    diagnostics: () => ({
      modelRequests,
      responseRequests,
      unauthorizedRequests,
      failedRequests,
      activeTurns: turns.size,
      toolCalls,
      compactionRequests,
      lastRefusalCode,
      lastInputKinds: [...lastInputKinds],
      lastInputRoles: [...lastInputRoles],
      lastInputContentKinds: [...lastInputContentKinds],
      lastToolNames: [...lastToolNames],
      lastMetadataKeys: [...lastMetadataKeys],
      lastTurnMetadataKeys: [...lastTurnMetadataKeys],
      lastCompactionMarkerKind,
      lastCompactionMarkerShape: [...lastCompactionMarkerShape],
      lastRequestKindCompaction,
      lastRequestKindShape: [...lastRequestKindShape],
    }),
    close: async () => {
      // Nobody new is taken from here on.
      const stopped = server.listening ? once(server, "close") : null;
      server.close();
      for (const response of requests) {
        if (!response.headersSent) {
          refusal(response, 409, "FAROL_PROVIDER_CLOSED");
        }
      }
      // Nothing is awaited until the connections are gone, so no host of an
      // unfinished turn hears an end.
      const closing = options.owner.close();
      for (const turn of [...turns.values()]) turn.close(closing);
      turns.clear();
      server.closeAllConnections();
      await Promise.all([ask(closing, options.answerMs), stopped]);
    },
  };
}
