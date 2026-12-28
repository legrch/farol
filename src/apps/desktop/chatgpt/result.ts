import {
  isTaskDocumentUnavailable,
  taskThrowOutcome,
  type ReadinessRefusal,
  type SubmissionPhase,
} from "../../../../apps/desktop/chat/task";
import { taskScriptRefusalReason } from "../../../../apps/desktop/chat/observe";

// What one turn answers, and the record it is built from.

export type ChatGptReadonlyTaskResult = Readonly<{
  state:
    | "completed"
    | "not_authenticated"
    | "failed_before_submit"
    | "outcome_unknown";
  code:
    | "CHATGPT_TASK_IN_PROGRESS"
    | "CHATGPT_PAGE_UNREACHABLE"
    | "CHATGPT_SIGN_IN_REQUIRED"
    | "CHATGPT_UI_UNRECOGNIZED"
    | "CHATGPT_COMPOSER_UNAVAILABLE"
    | "CHATGPT_SUBMIT_UNAVAILABLE"
    | "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
    | "CHATGPT_APP_TARGET_INVALID"
    | "CHATGPT_APP_SELECTION_MISSING"
    | "CHATGPT_APP_SELECTION_AMBIGUOUS"
    | "CHATGPT_APP_SELECTION_CONFLICT"
    | "CHATGPT_APP_SELECTION_LOST"
    | "CHATGPT_COMPOSER_DRAFT_PRESENT"
    | "CHATGPT_TEMPORARY_CHAT_REQUIRED"
    | "CHATGPT_INSTANT_MODEL_REQUIRED"
    | "CHATGPT_TASK_PAGE_LOST"
    | "CHATGPT_TASK_CANCELLED"
    | "CHATGPT_TASK_ERROR"
    | "CHATGPT_USAGE_LIMITED"
    | "CHATGPT_TASK_OUTPUT_CHANGED"
    | "CHATGPT_TASK_TIMEOUT"
    | "CHATGPT_ATTACHMENT_CONTROL_UNAVAILABLE"
    | "CHATGPT_ATTACHMENT_UPLOAD_FAILED"
    | "CHATGPT_ATTACHMENT_UPLOAD_TIMEOUT"
    | null;
  deltaCount: number;
  observedCharacters: number;
  outputText?: string;
  turnUserId?: string | null;
  turnAssistantId?: string | null;
  // Of a completed turn: the conversation of the document it was read from. The
  // page may show another one by the time the result is used.
  conversationUrl?: string | null;
}>;

export type ChatGptConnectorCheckResult =
  | ChatGptReadonlyTaskResult
  | Readonly<
      Omit<ChatGptReadonlyTaskResult, "state"> & { state: "receipt_confirmed" }
    >;

export type ChatGptSubmissionResult = Readonly<
  Omit<ChatGptReadonlyTaskResult, "state"> & { state: "send_requested" }
>;

export type ChatGptTaskCode = NonNullable<ChatGptReadonlyTaskResult["code"]>;

/** A call refused by its own shape: nothing was looked at, so it has no text. */
export function refusedCall(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
  return {
    state: "failed_before_submit",
    code,
    deltaCount: 0,
    observedCharacters: 0,
  };
}

/**
 * What a turn has seen so far. One record for the whole turn, written by the
 * step that sees it, so that a throw in the middle of a step is judged by what
 * was true at that moment. Three results carry less than the others, each under
 * a name of its own.
 */
export class TurnSeen {
  // Whether the Send may have left. A throw is classified by nothing else.
  phase: SubmissionPhase = "not_attempted";
  deltaCount = 0;
  observedCharacters = 0;
  observedText = "";
  // The provider's own IDs of this turn's messages, once the page shows them.
  userId: string | null = null;
  assistantId: string | null = null;

  private seen() {
    return {
      deltaCount: this.deltaCount,
      observedCharacters: this.observedCharacters,
      outputText: this.observedText,
    };
  }

  private correlation() {
    return this.userId === null && this.assistantId === null
      ? {}
      : { turnUserId: this.userId, turnAssistantId: this.assistantId };
  }

  /** Nothing was sent. */
  refused(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
    return { state: "failed_before_submit", code, ...this.seen() };
  }

  /** Nothing was sent, and no composer was there to say anything about. */
  refusedWithoutText(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
    return {
      state: "failed_before_submit",
      code,
      deltaCount: this.deltaCount,
      observedCharacters: this.observedCharacters,
    };
  }

  /** The page is not signed in, or not readable: nothing was sent. */
  notReady(refusal: ReadinessRefusal): ChatGptReadonlyTaskResult {
    return { ...refusal, ...this.seen() };
  }

  /** It may have been sent. */
  unknown(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
    return {
      state: "outcome_unknown",
      code,
      ...this.seen(),
      ...this.correlation(),
    };
  }

  /** The same, without the messages the turn had seen as its own. */
  unknownWithoutTurn(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
    return { state: "outcome_unknown", code, ...this.seen() };
  }

  /** What a throw means: a refusal before the Send, unknown from it on. */
  thrown(error: unknown): ChatGptReadonlyTaskResult {
    return {
      ...taskThrowOutcome({
        phase: this.phase,
        documentChanged: isTaskDocumentUnavailable(error),
        notDispatched: taskScriptRefusalReason(error) !== null,
      }),
      ...this.seen(),
      ...this.correlation(),
    };
  }

  completed(conversationUrl: string | null): ChatGptReadonlyTaskResult {
    return {
      state: "completed",
      code: null,
      ...this.seen(),
      ...this.correlation(),
      conversationUrl,
    };
  }

  /** The connector's own receipt arrived. It says nothing about an answer. */
  receiptConfirmed(): ChatGptConnectorCheckResult {
    return {
      state: "receipt_confirmed",
      code: null,
      ...this.seen(),
      ...this.correlation(),
    };
  }

  /** A manual submission ends at its click and observes nothing. */
  sendRequested(): ChatGptSubmissionResult {
    return {
      state: "send_requested",
      code: null,
      deltaCount: 0,
      observedCharacters: 0,
    };
  }
}
