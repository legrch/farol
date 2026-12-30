import {
  isTaskDocumentUnavailable,
  taskThrowOutcome,
  type ReadinessRefusal,
  type SubmissionPhase,
} from "./task";
import { taskScriptRefusalReason } from "../observation/observe";

// What one turn answers, and the record it is built from.

export type ChatGptReadonlyTaskResult = Readonly<{
  state: "not_authenticated" | "failed_before_submit" | "outcome_unknown";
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
    | "CHATGPT_TASK_PAGE_LOST"
    | "CHATGPT_TASK_CANCELLED"
    | "CHATGPT_TASK_ERROR"
    | "CHATGPT_ATTACHMENT_CONTROL_UNAVAILABLE"
    | "CHATGPT_ATTACHMENT_UPLOAD_FAILED"
    | "CHATGPT_ATTACHMENT_UPLOAD_TIMEOUT"
    | null;
}>;

export type ChatGptSubmissionResult = Readonly<
  Omit<ChatGptReadonlyTaskResult, "state"> & { state: "send_requested" }
>;

type ChatGptTaskCode = NonNullable<ChatGptReadonlyTaskResult["code"]>;

export function refusedCall(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
  return {
    state: "failed_before_submit",
    code,
  };
}

// The dispatch phase decides whether a throw can prove a non-send.
export class TurnSeen {
  // The runner updates this before handover and after each page acknowledgement.
  phase: SubmissionPhase = "not_attempted";

  /** Nothing was sent. */
  refused(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
    return { state: "failed_before_submit", code };
  }

  /** The page is not signed in, or not readable: nothing was sent. */
  notReady(refusal: ReadinessRefusal): ChatGptReadonlyTaskResult {
    return refusal;
  }

  /** It may have been sent. */
  unknown(code: ChatGptTaskCode): ChatGptReadonlyTaskResult {
    return { state: "outcome_unknown", code };
  }

  interruption(error: unknown) {
    return {
      phase: this.phase,
      documentChanged: isTaskDocumentUnavailable(error),
      notDispatched: taskScriptRefusalReason(error) !== null,
    };
  }

  thrown(error: unknown): ChatGptReadonlyTaskResult {
    return taskThrowOutcome(this.interruption(error));
  }

  sendRequested(): ChatGptSubmissionResult {
    return {
      state: "send_requested",
      code: null,
    };
  }
}
