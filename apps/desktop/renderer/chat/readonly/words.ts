// What the owner reads of the preview of one file and of its send.
import { workspaceCheckRefusalReason } from "../../computer/folder/root";
import type { Intent } from "../../contract/intent";
import type { Outcome } from "../conversation/model";
import { unknownResult } from "../conversation/words";
import { sendableAgain } from "./model";
import type { Prepared } from "./prepare";

type Sent = Exclude<Outcome, { kind: "skipped" }>;

export const limitation =
  "This preview's current state is unavailable. Keep it on hold; preparing or discarding it again is unavailable here.";
const busySentence =
  "ChatGPT is busy with another request. Nothing was sent. You can send this preview again.";

export function submissionSentence(submission: Intent | undefined): string {
  if (!submission)
    return "Account confirmed for this preview. Nothing has been sent.";
  if (submission.state === "pending")
    return "Submission is pending. Do not send this preview again.";
  if (sendableAgain(submission))
    return submission.readPreview?.next === "send"
      ? "Nothing was queued. You can send this preview again."
      : busySentence;
  if (submission.readPreview?.next === "review")
    return "This preview needs review. Choose Discard preview to check its status.";
  return "Submission was attempted. Check its result before continuing.";
}

const undiscarded =
  "It is not known yet whether this preview was discarded. Choose Discard preview to check again. If this message stays, quit and reopen Farol.";
const unprepared =
  "It is not known whether the file was prepared. Preparing sends nothing to ChatGPT. Choose the file again. If this message stays, quit and reopen Farol.";

function feedback(result: Intent, action: "Prepare" | "Discard"): string {
  if (result.state === "unknown") return unknownResult;
  if (result.cancelled) return "Cancelled.";
  if (result.code === "CHATGPT_PROMPT_TOO_LARGE")
    return "The file and its context exceed the 8192-byte message limit. Choose a smaller text file.";
  if (result.code === "CONNECTOR_STOP_REQUIRED")
    return "Press Disconnect on Connect this Mac first, then choose the file again.";
  if (result.code === "CHATGPT_TASK_REQUIRES_REVIEW")
    return action === "Discard" ? undiscarded : unprepared;
  if (result.state !== "applied")
    return (
      (result.code === "WORKSPACE_PATH_EXCLUDED" &&
        workspaceCheckRefusalReason(result.code)) ||
      `${action} was refused. Check the current status before continuing.`
    );
  return action === "Discard"
    ? "The exact preview was discarded."
    : "Review the selected file metadata below.";
}

export const prepareSentence = (
  outcome: Exclude<Prepared, { kind: "skipped" }>,
): string =>
  outcome.kind === "lost"
    ? unknownResult
    : outcome.kind === "unbound"
      ? limitation
      : feedback(outcome.result, "Prepare");

export const discardSentence = (outcome: Sent): string =>
  outcome.kind === "lost" ? unknownResult : feedback(outcome.result, "Discard");

/** `applied` is what an applied command of this kind says. */
const account =
  (applied: string) =>
  (outcome: Sent): string =>
    outcome.kind === "lost" || outcome.result.state === "unknown"
      ? unknownResult
      : outcome.result.state !== "applied"
        ? "The account could not be confirmed. Discard this preview before starting again."
        : applied;

export const inspectSentence = account(
  "The current account was observed. Confirm it only if it is the account you intend to use.",
);
export const approveSentence = account("");

/** null where the conversation or the retained intention speaks for itself. */
export function sendSentence(outcome: Sent): string | null {
  if (outcome.kind === "lost") return unknownResult;
  const { result } = outcome;
  if (result.readPreview?.next === "dropped")
    return "This preview was discarded. Choose a file to start again.";
  if (
    result.state === "applied" ||
    sendableAgain(result) ||
    result.readPreview?.next === "review"
  )
    return null;
  return result.state === "unknown"
    ? unknownResult
    : "Send is unavailable for the current account and model route. The file has not been resent.";
}
