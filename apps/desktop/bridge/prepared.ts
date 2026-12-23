import type { Client } from "./client.ts";
import {
  askOnce,
  retainedRecord,
  type LedgerAnswer,
  type OperationRecord,
} from "./operation.ts";
import { coherent, type RetainedAnswer } from "./retained.ts";
import type {
  ChatTaskCancelled,
  ChatTaskCurrent,
  ChatTaskFinish,
  ChatTaskFinished,
  ChatTaskPrepare,
  ChatTaskPrepared,
  ChatTaskRecovered,
  ChatTaskSubmit,
  ChatTaskSubmitted,
  ChatTaskVerdict,
  Json,
} from "./wire.ts";

/**
 * What became of the three things a finished task leaves: its copies, its
 * conversation (null where it was not to be changed) and its result.
 */
export type TaskFinished = Readonly<{
  removed: boolean;
  saved: RetainedAnswer | null;
  record: LedgerAnswer<OperationRecord>;
}>;

const failed = "CHATGPT_TASK_JOURNAL_FAILED";

// A permit without a message, or that also drops or gives a reason, and a denial
// that gives none contradict themselves: that is no answer, so nothing follows.
function judged(data: unknown): ChatTaskSubmitted | null {
  const verdict = data as ChatTaskSubmitted;
  const { granted, send, code, dropped } = verdict;
  return (
    granted
      ? send !== undefined && code === undefined && dropped === undefined
      : send === undefined && code !== undefined
  )
    ? verdict
    : null;
}

// One of the three: what was kept, or why not. Anything else proves nothing.
function part<T>(
  kept: T | null | undefined,
  failure: "refused" | "unknown" | undefined,
  code: string,
): LedgerAnswer<T> {
  if (kept === undefined && failure !== undefined)
    return { status: failure, code };
  return kept === undefined || kept === null || failure !== undefined
    ? { status: "unknown", code }
    : { status: "done", value: kept };
}

function ended(
  command: ChatTaskFinish,
  data: ChatTaskFinished,
): TaskFinished | null {
  const { removed, saved, savedFailure, record, recordFailure } = data;
  if (!command.page && (saved || savedFailure)) return null;
  return {
    removed,
    saved: command.page
      ? part(
          saved && coherent("retain", saved),
          savedFailure,
          "CHATGPT_CONVERSATION_STATE_FAILED",
        )
      : null,
    record: part(
      record &&
        retainedRecord(record, null, command.operationId, command.state),
      recordFailure,
      failed,
    ),
  };
}

// The question is answered in turn, behind a command that may take the eight
// seconds of its own, and a timeout ends the whole client.
const questionLimitMs = 15_000;
// Three things are kept one after another, each of which had eight.
const finishLimitMs = 24_000;

/**
 * The desktop's client of the Go owner of the prepared ChatGPT task. It keeps
 * nothing: every call is sent once and its answer classified as the ledger's
 * are.
 */
export class PreparedTaskBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  recover(): Promise<LedgerAnswer<ChatTaskRecovered>> {
    return this.send(
      "recover",
      "ChatTaskRecover",
      {},
      "ChatTaskRecovered",
      true,
    );
  }

  /** May a preview be made, and what is the named one worth. It writes nothing. */
  current(query: ChatTaskCurrent): Promise<LedgerAnswer<ChatTaskVerdict>> {
    return this.send(
      "current",
      "ChatTaskCurrent",
      query as unknown as Json,
      "ChatTaskVerdict",
      false,
      undefined,
      questionLimitMs,
    );
  }

  prepare(command: ChatTaskPrepare): Promise<LedgerAnswer<ChatTaskPrepared>> {
    return this.send(
      "prepare",
      "ChatTaskPrepare",
      command as unknown as Json,
      "ChatTaskPrepared",
      true,
    );
  }

  submit(command: ChatTaskSubmit): Promise<LedgerAnswer<ChatTaskSubmitted>> {
    return this.send(
      "submit",
      "ChatTaskSubmit",
      command as unknown as Json,
      "ChatTaskSubmitted",
      true,
      judged,
    );
  }

  finish(command: ChatTaskFinish): Promise<LedgerAnswer<TaskFinished>> {
    return this.send(
      "finish",
      "ChatTaskFinish",
      command as unknown as Json,
      "ChatTaskFinished",
      true,
      (data) => ended(command, data as ChatTaskFinished),
      finishLimitMs,
    );
  }

  cancel(
    operationId: string,
    keepRecord: boolean,
  ): Promise<LedgerAnswer<ChatTaskCancelled>> {
    return this.send(
      "cancel",
      "ChatTaskCancel",
      { operationId, keepRecord },
      "ChatTaskCancelled",
      true,
    );
  }

  private send<T>(
    name: string,
    shape: string,
    body: Json,
    answerShape: string,
    effect: boolean,
    // askOnce has checked the answer's closed shape.
    parse: (data: unknown) => T | null = (data) => data as T,
    timeoutMs?: number,
  ): Promise<LedgerAnswer<T>> {
    return askOnce<T>(this.client, {
      method: `chat.task.${name}`,
      shape,
      body,
      answerShape,
      parse,
      effect,
      failed,
      ...(timeoutMs === undefined ? {} : { timeoutMs }),
    });
  }
}
