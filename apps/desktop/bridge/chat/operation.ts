import { randomUUID } from "node:crypto";
import {
  ChatGptTaskJournalRecordSchema,
  type ChatGptTaskJournalRecord,
  type ChatGptTaskJournalResult,
} from "../../chatgpt/record.ts";
import { behindSaveMillis } from "../call.ts";
import type { Client } from "../client.ts";
import { BridgeError, RequestNotSentError } from "../errors.ts";
import { neverSent } from "../task/registry.ts";
import {
  validate,
  type ChatCheckBegin,
  type ChatCheckFinish,
  type ChatCheckFinished,
  type ChatCheckBegun,
  type ChatCheckIntended,
  type ChatOperationFound,
  type ChatOperationRecord,
  type ChatOperationRecovered,
  type Json,
} from "../wire.ts";

/**
 * One call's answer. `refused` certainly wrote nothing: Go said so, or the call
 * never left. `unknown` may have written; nothing here repeats it.
 */
export type LedgerAnswer<T> =
  | Readonly<{ status: "done"; value: T; observationUnknown?: true }>
  | Readonly<{ status: "refused"; code: string }>
  | Readonly<{ status: "unknown"; code: string }>;

export type OperationRecord = ChatGptTaskJournalRecord;
/** The deep-test attempt whose journal is meant; null is the shared journal. */
export type OperationAttempt = string | null;
/** Facts from the check's page. The wire spells the two counts in decimal. */
export type CheckPage = Readonly<
  Omit<
    ChatCheckFinish,
    "operationId" | "deltaCount" | "observedCharacters" | "intentRefused"
  > & { intentRefused?: boolean } & Pick<
      ChatGptTaskJournalResult,
      "deltaCount" | "observedCharacters"
    >
>;

const failed = "CHATGPT_TASK_JOURNAL_FAILED";
// How long a pipe that did not take a call is waited for.
const pipeWaitMs = 2_000;
const pipePollMs = 10;

/**
 * The desktop's client of the Go ledger of one-shot ChatGPT operations. It
 * keeps nothing: every call is sent once and its answer classified.
 */
export class OperationLedgerBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  /**
   * Records a check in a journal of its own, and only then has its message and
   * the app that the page is to pick. `appName` is the one the window shows.
   */
  begin(
    operationId: string,
    test: ChatCheckBegin["test"],
    { appName, unread }: Readonly<{ appName: string | null; unread: boolean }>,
  ): Promise<LedgerAnswer<ChatCheckBegun>> {
    return this.check(
      "begin",
      "ChatCheckBegin",
      { operationId, test, unread, ...(appName === null ? {} : { appName }) },
      "ChatCheckBegun",
      (data) => data as ChatCheckBegun,
    );
  }

  /** Only a done, granted answer permits the one Send of a check. */
  intent(operationId: string): Promise<LedgerAnswer<ChatCheckIntended>> {
    return this.check(
      "intent",
      "ChatCheckIntent",
      { operationId },
      "ChatCheckIntended",
      (data) => data as ChatCheckIntended,
    );
  }

  /** Go returns the retained record and, sometimes, a more specific cause. */
  finish(
    operationId: string,
    page: CheckPage,
  ): Promise<
    LedgerAnswer<Readonly<{ record: OperationRecord; cause?: string }>>
  > {
    return this.check(
      "finish",
      "ChatCheckFinish",
      {
        operationId,
        phase: page.phase,
        event: page.event,
        notDispatched: page.notDispatched,
        intentRefused: page.intentRefused ?? false,
        deltaCount: String(page.deltaCount),
        observedCharacters: String(page.observedCharacters),
      },
      "ChatCheckFinished",
      (data) => {
        const { record, cause } = data as ChatCheckFinished;
        const held = parseRecord(record, operationId, operationId);
        if (
          held?.phase !== "result_retained" ||
          !held.result ||
          held.result.deltaCount !== page.deltaCount ||
          held.result.observedCharacters !== page.observedCharacters
        )
          return null;
        const { state } = held.result;
        const unsent =
          state === "failed_before_submit" || state === "not_authenticated";
        const clickMayHaveLeft =
          page.phase === "submitted" ||
          (page.phase === "awaiting_acknowledgement" && !page.notDispatched);
        if (
          state === "completed" ||
          (unsent && clickMayHaveLeft) ||
          (cause !== undefined && !unsent) ||
          (page.event === "click") !== (state === "send_requested")
        )
          return null;
        return { record: held, ...(cause === undefined ? {} : { cause }) };
      },
    );
  }

  acknowledge(
    attempt: OperationAttempt,
    operationId: string,
  ): Promise<LedgerAnswer<OperationRecord>> {
    return this.record(
      "acknowledge",
      "ChatOperationKey",
      attempt,
      { operationId },
      (held) => held.phase === "delivery_acknowledged",
    );
  }

  /** What waits for delivery after the recovery a start asks for once. */
  async recover(
    deep: boolean,
    fresh: boolean,
    partition?: string,
  ): Promise<LedgerAnswer<readonly OperationRecord[]>> {
    const answer = await this.send(
      "recover",
      "ChatOperationRecover",
      { deep, fresh, ...(!deep && partition ? { partition } : {}) },
      "ChatOperationRecovered",
      (data) => {
        const held: OperationRecord[] = [];
        for (const item of (data as ChatOperationRecovered).records) {
          const record = parseRecord(item, deep ? item.operationId : null);
          if (record === null) return null;
          held.push(record);
        }
        return {
          held,
          unknown: (data as ChatOperationRecovered).observationUnknown,
        };
      },
    );
    if (answer.status !== "done") return answer;
    return answer.value.unknown
      ? { status: "done", value: answer.value.held, observationUnknown: true }
      : { status: "done", value: answer.value.held };
  }

  read(
    attempt: OperationAttempt,
  ): Promise<LedgerAnswer<OperationRecord | null>> {
    return this.send<{ record: OperationRecord | null }>(
      "read",
      "ChatOperationRead",
      journal(attempt),
      "ChatOperationFound",
      (data) => {
        const { record } = data as ChatOperationFound;
        if (record === undefined) return { record: null };
        const held = parseRecord(record, attempt);
        return held === null ? null : { record: held };
      },
      false,
    ).then((answer) =>
      answer.status === "done"
        ? { status: "done", value: answer.value.record }
        : answer,
    );
  }

  // A done answer whose record contradicts its command proves nothing: it is
  // taken as unknown, which permits nothing.
  private record(
    name: "acknowledge",
    shape: string,
    attempt: OperationAttempt,
    body: Readonly<{ operationId: string } & Record<string, Json>>,
    ends: (held: OperationRecord) => boolean,
  ): Promise<LedgerAnswer<OperationRecord>> {
    return this.send(
      name,
      shape,
      { ...journal(attempt), ...body },
      "ChatOperationRecord",
      (data) => {
        const held = parseRecord(
          data as ChatOperationRecord,
          attempt,
          body.operationId,
        );
        return held !== null && ends(held) ? held : null;
      },
    );
  }

  private check<T>(
    name: "begin" | "intent" | "finish",
    shape: string,
    body: Json,
    answerShape: string,
    parse: (data: unknown) => T | null,
  ): Promise<LedgerAnswer<T>> {
    return askOnce(this.client, {
      method: `chat.check.${name}`,
      shape,
      body,
      answerShape,
      parse,
      effect: true,
      failed,
    });
  }

  private send<T>(
    name: string,
    shape: string,
    body: Json,
    answerShape: string,
    parse: (data: unknown) => T | null,
    effect = true,
  ): Promise<LedgerAnswer<T>> {
    return askOnce(this.client, {
      method: `chat.operation.${name}`,
      shape,
      body,
      answerShape,
      parse,
      effect,
      failed,
    });
  }
}

type Sender = Pick<Client, "request" | "verifiedContext">;

// A full pipe took nothing, so the same call may be offered again.
async function written(
  client: Sender,
  ...request: Parameters<Client["request"]>
): ReturnType<Client["request"]> {
  const until = performance.now() + pipeWaitMs;
  for (;;) {
    try {
      return await client.request(...request);
    } catch (error) {
      if (
        !(error instanceof RequestNotSentError) ||
        error.code !== "backpressure" ||
        performance.now() >= until
      )
        throw error;
      await new Promise((resolve) => setTimeout(resolve, pipePollMs));
    }
  }
}

/**
 * Sends one call once and classifies what came of it. `failed` is the code of an
 * answer that has none of its own.
 */
export async function askOnce<T>(
  client: Sender,
  call: Readonly<{
    method: string;
    shape: string;
    body: Json;
    answerShape: string;
    parse: (data: unknown) => T | null;
    effect: boolean;
    failed: string;
    /** For a call that waits behind others for longer than its kind is given. */
    timeoutMs?: number;
  }>,
): Promise<LedgerAnswer<T>> {
  const { method, shape, body, answerShape, parse, effect, failed } = call;
  const refused = (code: string) => ({ status: "refused", code }) as const;
  const unknown = (code: string) => ({ status: "unknown", code }) as const;
  if (!validate(shape, body)) return refused(failed);
  const id = randomUUID();
  const operationId = effect ? randomUUID() : undefined;
  let context: Client["verifiedContext"];
  try {
    context = client.verifiedContext;
  } catch {
    return refused(failed);
  }
  let out;
  try {
    out = await written(client, method, body, {
      id,
      ...(operationId === undefined ? {} : { operationId }),
      // Losing an effect ends the client (client.ts), so a save gets its time.
      timeoutMs: call.timeoutMs ?? (effect ? 8_000 : behindSaveMillis),
    });
  } catch (error) {
    if (!(error instanceof BridgeError)) return unknown(failed);
    if (
      error instanceof RequestNotSentError ||
      neverSent.has(error.code) ||
      // A refusal that came back is the server's, before any owner ran.
      error.state !== "unknown"
    )
      return refused(failed);
    return unknown(failed);
  }
  if (
    !validate("Outcome", out) ||
    out.requestId !== id ||
    out.operationId !== operationId ||
    out.context.profileId !== context.profileId ||
    out.context.backendGeneration !== context.backendGeneration
  )
    return unknown(failed);
  if (out.status !== "ok") {
    const code = out.code ?? failed;
    return out.status === "unknown" ? unknown(code) : refused(code);
  }
  if (out.code !== undefined || !validate(answerShape, out.data))
    return unknown(failed);
  const value = parse(out.data);
  return value === null ? unknown(failed) : { status: "done", value };
}
/** The record that keeps how this operation ended; null where it is another. */
export function retainedRecord(
  record: ChatOperationRecord,
  attempt: OperationAttempt,
  operationId: string,
  state: ChatGptTaskJournalResult["state"],
): OperationRecord | null {
  const held = parseRecord(record, attempt, operationId);
  return held?.phase === "result_retained" && held.result?.state === state
    ? held
    : null;
}

const journal = (attempt: OperationAttempt) =>
  attempt === null ? {} : { attempt };

// A wire record in the file's shape; null where no reader would take it, or
// where it is not the one that was asked for.
function parseRecord(
  record: ChatOperationRecord,
  attempt: OperationAttempt,
  operationId?: string,
): OperationRecord | null {
  const { result } = record;
  const parsed = ChatGptTaskJournalRecordSchema.safeParse({
    schema: 1,
    operationId: record.operationId,
    kind: record.kind,
    phase: record.phase,
    createdAt: record.createdAt,
    updatedAt: record.updatedAt,
    result: result
      ? {
          state: result.state,
          code: result.code ?? null,
          deltaCount: Number(result.deltaCount),
          observedCharacters: Number(result.observedCharacters),
          attachmentCount: Number(result.attachmentCount),
          totalBytes: Number(result.totalBytes),
          stagingCleanup: result.stagingCleanup ?? null,
        }
      : null,
  });
  if (!parsed.success) return null;
  const held = parsed.data;
  if (operationId !== undefined && held.operationId !== operationId)
    return null;
  if (
    attempt !== null &&
    (held.operationId !== attempt || held.kind !== "readonly")
  )
    return null;
  return held;
}
