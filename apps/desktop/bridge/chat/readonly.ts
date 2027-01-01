import { isDeepStrictEqual } from "node:util";
import type { Client } from "../client.ts";
import { askOnce, type LedgerAnswer } from "./operation.ts";
import type {
  ChatReadonlyApprove,
  ChatReadonlyDiscarded,
  ChatReadonlyPrepare,
  ChatReadonlyPrepared,
  ChatReadonlySubmit,
  ChatReadonlySubmitted,
  Empty,
  Json,
} from "../wire.ts";

// The turn that was started, or the reason why none was: an answer with both or
// with neither, or of a turn made for another model than the one it names,
// contradicts itself and nothing follows it.
function submitted(data: unknown): ChatReadonlySubmitted | null {
  const answer = data as ChatReadonlySubmitted;
  const { started, code, dropped } = answer;
  if (started === undefined) return code !== undefined ? answer : null;
  const { selection, resolution } = started;
  return code === undefined &&
    !dropped &&
    isDeepStrictEqual(selection, resolution.resolved)
    ? answer
    : null;
}

// task.Current and read.BeforeQueue are the only terminating verdicts.
const terminating = new Set([
  "CHATGPT_TASK_PREVIEW_EXPIRED",
  "CHATGPT_TASK_REQUIRES_REVIEW",
  "CHATGPT_CONNECTION_NOT_VERIFIED",
  "WORKSPACE_VERIFICATION_REQUIRED",
]);

// A refused envelope has no preview verdict. Only the answered command
// proves both that no turn was queued and that the preview still stands.
export function readSubmission(answer: LedgerAnswer<ChatReadonlySubmitted>) {
  if (answer.status !== "done") {
    if (answer.code === "CHATGPT_TASK_REQUIRES_REVIEW")
      return { next: "review", code: answer.code } as const;
    if (answer.status === "unknown") return { next: "unknown" } as const;
    return { next: "preserved", code: answer.code } as const;
  }
  const { started, code, dropped } = answer.value;
  if (started) return { next: "started", started } as const;
  if (!code) return { next: "unknown" } as const;
  if (dropped)
    return terminating.has(code)
      ? ({ next: "dropped", code } as const)
      : ({ next: "unknown" } as const);
  switch (code) {
    case "CHATGPT_TASK_REQUIRES_REVIEW":
      return { next: "review", code } as const;
    case "CHATGPT_CONVERSATION_BUSY":
      return { next: "busy", code } as const;
    case "CHATGPT_CONVERSATION_REFUSED":
      return { next: "send", code } as const;
    default:
      return { next: "preserved", code } as const;
  }
}

/**
 * The desktop's client of the Go owner of the read-only ChatGPT task: one
 * command each to preview a picked file, to approve the confirmed account, to
 * give the preview up and to send it. It keeps nothing: every call is sent once
 * and its answer classified as the ledger's are.
 */
export class ReadonlyTaskBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  prepare(
    command: ChatReadonlyPrepare,
  ): Promise<LedgerAnswer<ChatReadonlyPrepared>> {
    return this.send(
      "prepare",
      "ChatReadonlyPrepare",
      command as unknown as Json,
      "ChatReadonlyPrepared",
      "CHATGPT_TASK_REQUIRES_REVIEW",
    );
  }

  approve(command: ChatReadonlyApprove): Promise<LedgerAnswer<Empty>> {
    return this.send(
      "approve",
      "ChatReadonlyApprove",
      command as unknown as Json,
      "Empty",
      "CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED",
    );
  }

  discard(operationId: string): Promise<LedgerAnswer<ChatReadonlyDiscarded>> {
    return this.send(
      "discard",
      "ChatReadonlyDiscard",
      { operationId },
      "ChatReadonlyDiscarded",
      "CHATGPT_TASK_REQUIRES_REVIEW",
      (data) => {
        const answer = data as ChatReadonlyDiscarded;
        if (answer.operationId !== operationId) return null;
        switch (answer.next) {
          case "discarded":
            return answer.code === undefined ? answer : null;
          case "again":
            return answer.code === "CHATGPT_TASK_IN_PROGRESS" ||
              answer.code === "CHATGPT_TASK_REQUIRES_REVIEW"
              ? answer
              : null;
          case "blocked":
            return answer.code === "CHATGPT_CONVERSATION_REFUSED"
              ? answer
              : null;
        }
      },
    );
  }

  submit(
    command: ChatReadonlySubmit,
  ): Promise<LedgerAnswer<ChatReadonlySubmitted>> {
    return this.send(
      "submit",
      "ChatReadonlySubmit",
      command as unknown as Json,
      "ChatReadonlySubmitted",
      "CHATGPT_CONVERSATION_REFUSED",
      submitted,
      // It waits for two steps of the page.
      30_000,
    );
  }

  private send<T>(
    name: string,
    shape: string,
    body: Json,
    answerShape: string,
    failed: string,
    parse: (data: unknown) => T | null = (data) => data as T,
    timeoutMs = 16_000,
  ): Promise<LedgerAnswer<T>> {
    return askOnce(this.client, {
      method: `chat.readonly.${name}`,
      shape,
      body,
      answerShape,
      parse,
      effect: true,
      failed,
      timeoutMs,
    });
  }
}
