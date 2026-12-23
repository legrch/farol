import type { Client } from "./client.ts";
import { askOnce, type LedgerAnswer } from "./operation.ts";
import type {
  ChatTaskCancelled,
  ChatTaskCurrent,
  ChatTaskPrepare,
  ChatTaskPrepared,
  ChatTaskRecovered,
  ChatTaskSubmit,
  ChatTaskSubmitted,
  ChatTaskVerdict,
  Json,
} from "./wire.ts";

// A permit that also drops or gives a reason, or a denial that gives none,
// contradicts itself: it is no answer, so nothing follows it.
function judged(data: unknown): ChatTaskSubmitted | null {
  const verdict = data as ChatTaskSubmitted;
  const { granted, drop, code } = verdict;
  return (granted ? !drop && code === undefined : code !== undefined)
    ? verdict
    : null;
}

// The question is answered in turn, behind a command that may take the eight
// seconds of its own, and a timeout ends the whole client.
const questionLimitMs = 15_000;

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
      failed: "CHATGPT_TASK_JOURNAL_FAILED",
      ...(timeoutMs === undefined ? {} : { timeoutMs }),
    });
  }
}
