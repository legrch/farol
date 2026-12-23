// The host's compaction requests over Go's context owner. This side reads the
// host's wire shapes and writes its handoff; Go stores, judges and decides.
import { createHash } from "node:crypto";
import { z } from "zod";

import {
  failure,
  success,
  type Result,
} from "../../../src/pkg/kernel/domain/result";
import {
  authoritativeHistoryFacts,
  buildHostCompactionHandoff,
  parseHostCompactionRequest,
  renderTrustedCheckpointContext,
  replayHostCheckpoint,
  type HostCompactionHandoff,
  type ParsedHostCompaction,
} from "../../../src/modules/chat/infra/client/codec";
import type { ContextSessionBridge } from "../bridge/session";
import type { ChatSessionPrepare } from "../bridge/wire";
import { MAXIMUM_CHECKPOINT_CONTENT_BYTES } from "../chat/limit";
import {
  MAX_PROMPT_CHARACTERS,
  type CodexChatGptCompaction,
  type CodexChatGptCompactionErrorCode,
} from "./chatgpt";

// Room kept for what the next turn adds to a replacement: the new user
// message and the host-tool relay instruction.
const NEXT_TURN_RESERVE_CHARACTERS = 16 * 1_024;
export const HANDOFF_LIMITS = {
  maximumCheckpointContentBytes: MAXIMUM_CHECKPOINT_CONTENT_BYTES,
  retainedTailMaximumBytes: 64 * 1_024,
  // A conservative encoded transport ceiling, not a token estimate. The
  // ordinary provider enforces its complete prompt boundary separately.
  maximumHandoffBytes: 128 * 1_024,
  maximumNextPromptCharacters:
    MAX_PROMPT_CHARACTERS - NEXT_TURN_RESERVE_CHARACTERS,
} as const;

const preparedTurnSchema = z
  .object({
    model: z.string().min(1).max(160),
    input: z.array(z.unknown()),
    client_metadata: z
      .object({
        session_id: z.string().min(1).max(160),
        thread_id: z.string().min(1).max(160),
        turn_id: z.string().min(1).max(160),
      })
      .passthrough(),
  })
  .passthrough();

export type HostCheckpointContent = NonNullable<
  ReturnType<typeof summaryHistory>["previous"]
>;

// What a summary of a history starts from: why the history cannot be carried,
// the checkpoint it carries, and what the host's record itself proves.
export function summaryHistory(history: readonly unknown[]) {
  const replayed = replayHostCheckpoint(
    history,
    MAXIMUM_CHECKPOINT_CONTENT_BYTES,
  );
  const unreadable =
    !replayed.ok && replayed.error.code !== "HOST_CHECKPOINT_NOT_FOUND";
  return {
    code: unreadable ? replayed.error.code : null,
    previous: replayed.ok ? replayed.value.checkpoint.content : null,
    facts: () =>
      authoritativeHistoryFacts(history, MAXIMUM_CHECKPOINT_CONTENT_BYTES),
  };
}

// Go names a compaction by the same digest, which is how its handoff question
// finds the request here.
function operationId({
  identity,
  sourceBoundary,
}: ParsedHostCompaction): string {
  const spelled = JSON.stringify([
    identity.threadId,
    identity.turnId,
    sourceBoundary,
  ]);
  const digest = createHash("sha256").update(spelled).digest("hex");
  return `compact-${digest.slice(0, 40)}`;
}

const encoded = (value: unknown): string =>
  Buffer.from(JSON.stringify(value), "utf8").toString("base64");
const decoded = (value: string): unknown =>
  JSON.parse(Buffer.from(value, "base64").toString("utf8"));

export type CodexContextContinuityOptions = Readonly<{
  session: Pick<
    ContextSessionBridge,
    "compact" | "prepare" | "confirm" | "deliver"
  >;
  // Whether a task is live in the product right now. A thread that is not
  // has no epoch to continue.
  liveTask?: (taskId: string) => boolean;
}>;

export class CodexContextContinuity implements CodexChatGptCompaction {
  // The requests whose compaction is under way, for Go's handoff question.
  private readonly requests = new Map<
    string,
    { request: ParsedHostCompaction; calls: number }
  >();
  private readonly running = new Set<Promise<unknown>>();

  constructor(private readonly options: CodexContextContinuityOptions) {}

  /** Why the host could not take this checkpoint, or "". */
  handoff(operation: string, checkpoint: string): string {
    const held = this.requests.get(operation);
    if (!held) return "HOST_COMPACTION_REQUEST_INVALID";
    const built = buildHostCompactionHandoff(
      held.request,
      decoded(checkpoint),
      HANDOFF_LIMITS,
    );
    return built.ok ? "" : built.error.code;
  }

  /** Resolves when no call under way is left; one that fails ends too. */
  async idle(): Promise<void> {
    while (this.running.size > 0) await Promise.allSettled(this.running);
  }

  private tracked<T>(call: Promise<T>): Promise<T> {
    this.running.add(call);
    void call.finally(() => this.running.delete(call)).catch(() => undefined);
    return call;
  }

  compact(
    input: Parameters<CodexChatGptCompaction["compact"]>[0],
  ): Promise<Result<HostCompactionHandoff, CodexChatGptCompactionErrorCode>> {
    return this.tracked(this.replace(input));
  }

  private async replace(
    input: Parameters<CodexChatGptCompaction["compact"]>[0],
  ): Promise<Result<HostCompactionHandoff, CodexChatGptCompactionErrorCode>> {
    const parsed = parseHostCompactionRequest(
      input.endpoint,
      input.body,
      input.metadataHeader,
    );
    if (!parsed.ok) return parsed;
    const request = parsed.value;
    const operation = operationId(request);
    const held = this.requests.get(operation) ?? { request, calls: 0 };
    held.calls += 1;
    this.requests.set(operation, held);
    let answer;
    try {
      answer = await this.options.session.compact({
        thread: request.identity.threadId,
        turn: request.identity.turnId,
        model: request.identity.modelId,
        boundary: request.sourceBoundary,
        variant: request.variant,
        history: request.history,
      });
    } finally {
      held.calls -= 1;
      if (held.calls === 0) this.requests.delete(operation);
    }
    if (answer.status !== "done") {
      return failure(
        answer.status === "refused" && answer.code === "context_upload_refused"
          ? "FAROL_COMPACTION_SOURCE_STORE_FAILED"
          : "FAROL_COMPACTION_STATE_FAILED",
      );
    }
    const { code, checkpoint } = answer.value;
    if (code) return failure(code as CodexChatGptCompactionErrorCode);
    if (!checkpoint) return failure("HOST_CHECKPOINT_NOT_FOUND");
    const built = buildHostCompactionHandoff(
      request,
      decoded(checkpoint),
      HANDOFF_LIMITS,
    );
    return built.ok ? built : failure(built.error.code);
  }

  prepareTurn(
    input: Parameters<NonNullable<CodexChatGptCompaction["prepareTurn"]>>[0],
  ): ReturnType<NonNullable<CodexChatGptCompaction["prepareTurn"]>> {
    return this.tracked(this.prepared(input));
  }

  private async prepared(
    input: Readonly<{ body: unknown }>,
  ): ReturnType<NonNullable<CodexChatGptCompaction["prepareTurn"]>> {
    const parsed = preparedTurnSchema.safeParse(input.body);
    if (!parsed.success) {
      return failure("HOST_COMPACTION_REQUEST_INVALID");
    }
    const { model, client_metadata: metadata } = parsed.data;
    const replayed = replayHostCheckpoint(
      parsed.data.input,
      MAXIMUM_CHECKPOINT_CONTENT_BYTES,
    );
    const body: ChatSessionPrepare = {
      thread: metadata.thread_id,
      turn: metadata.turn_id,
      model,
      live: this.options.liveTask?.(metadata.thread_id) ?? true,
      ...(replayed.ok
        ? {
            origin: replayed.value.origin,
            checkpoint: encoded(replayed.value.checkpoint),
          }
        : { code: replayed.error.code }),
    };
    const answer = await this.options.session.prepare(body);
    if (answer.status !== "done") {
      return failure("FAROL_COMPACTION_RECONCILIATION_FAILED");
    }
    const { code, checkpointId, context } = answer.value;
    if (code) return failure(code as CodexChatGptCompactionErrorCode);
    // Go sends the context until a turn carrying it completed.
    return success({
      trustedContext: context
        ? renderTrustedCheckpointContext(
            decoded(context) as Parameters<
              typeof renderTrustedCheckpointContext
            >[0],
          )
        : null,
      ...(checkpointId
        ? {
            delivered: () => void this.options.session.deliver(checkpointId),
          }
        : {}),
    });
  }

  confirmHostCompaction(
    input: Readonly<{
      modelId: string;
      threadId: string;
      turnId: string;
      itemId: string | null;
      signal: "turn_completed" | "thread_compacted";
    }>,
  ): Promise<Result<null, CodexChatGptCompactionErrorCode>> {
    return this.tracked(this.confirmed(input));
  }

  private async confirmed(
    input: Parameters<CodexContextContinuity["confirmHostCompaction"]>[0],
  ): Promise<Result<null, CodexChatGptCompactionErrorCode>> {
    const answer = await this.options.session.confirm({
      thread: input.threadId,
      turn: input.turnId,
      model: input.modelId,
      signal: input.signal,
      ...(input.itemId === null ? {} : { item: input.itemId }),
    });
    if (answer.status !== "done") {
      return failure("FAROL_COMPACTION_RECONCILIATION_FAILED");
    }
    return answer.value.code
      ? failure(answer.value.code as CodexChatGptCompactionErrorCode)
      : success(null);
  }
}
