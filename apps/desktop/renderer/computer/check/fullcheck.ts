import { chatGptPreSubmitRemedy } from "../../../../../src/ui/remedy";
import type { Intent } from "../../../../../src/ui/renderer/contract";

const connect = "Use Connect this Mac in Setup, then choose Full check again.";
const reopen = "Quit and reopen Farol, then choose Full check again.";
// What stopped a Full check, and the one thing to do about it.
const causes: Readonly<Record<string, string>> = {
  CHATGPT_TASK_RESULT_UNREAD:
    "the result of an earlier ChatGPT task was never read. Clear it, then choose Full check again.",
  CHATGPT_TASK_IN_PROGRESS:
    "another ChatGPT task or check is still running. Try again when it finishes.",
  CONNECTION_CHECK_RUNTIME_NOT_RUNNING: `the connection to this Mac is not running. ${connect}`,
  CONNECTION_CHECK_CONNECTOR_NOT_SET_UP: `this Mac is not set up for ChatGPT yet. ${connect}`,
  CONNECTOR_APP_TARGET_REQUIRED:
    "no ChatGPT app is chosen yet. Add your app in Setup, then choose Full check again.",
  CONNECTION_CHECK_SETUP_UNRESOLVED:
    "a Setup step has an unconfirmed outcome. Resolve it in Setup first.",
  CHATGPT_ROUTE_UNAVAILABLE:
    "the ChatGPT page was not on screen. Open the ChatGPT page, then choose Full check again.",
  CONNECTOR_APP_VERIFICATION_STATE_CHANGED:
    "the page or the connection changed while it was being prepared. Choose Full check again.",
  CONNECTION_CHECK_HOST_NOT_READY:
    "Farol is not ready to send it right now, or its settings could not be read. Try again in a moment; if this keeps happening, open Setup.",
  CHATGPT_TASK_JOURNAL_FAILED: `Farol could not record it. ${reopen}`,
  SETTINGS_UNAVAILABLE: `Farol could not read its settings. ${reopen}`,
};

// A refused Full check sent nothing, so the owner can simply run it again.
export function fullCheckNotSent(code: string | null | undefined): string {
  const cause = code && Object.hasOwn(causes, code) ? causes[code] : undefined;
  if (cause) return `Full check was not sent: ${cause}`;
  const remedy = chatGptPreSubmitRemedy(code ?? null);
  return remedy
    ? `Full check was not sent. ${remedy}`
    : "Full check was not sent. You can try again.";
}

/** What became of the step over an earlier task's unread result. */
export type Earlier = "clearing" | "cleared" | "kept" | undefined;

/**
 * What the toolbar says of the last Full check asked for. Elsewhere is a chat
 * other than the one it was asked in, where "this chat" would name the wrong one.
 */
export function fullCheckSaid(
  intent: Intent | undefined,
  earlier: Earlier,
  elsewhere: boolean,
): string {
  if (!intent) return "";
  if (intent.state === "pending") return "Preparing Full check…";
  if (intent.state === "unknown")
    return elsewhere
      ? "Could not confirm whether the Full check in another chat was sent. Open that chat to check it."
      : "Could not confirm whether the Full check was sent. Check this chat; you can run it again.";
  if (earlier === "cleared")
    return "The earlier result is cleared. Choose Full check again.";
  if (earlier === "kept")
    return "The earlier result could not be cleared. Quit and reopen Farol, then choose Full check again.";
  if (intent.state === "refused") return fullCheckNotSent(intent.code);
  return elsewhere ? "" : "Full check sent. View ChatGPT.";
}

// Kept for this refusal only, and until the step has its answer.
export function clearOffered(
  intent: Intent | undefined,
  earlier: Earlier,
): boolean {
  return (
    intent?.state === "refused" &&
    intent.code === "CHATGPT_TASK_RESULT_UNREAD" &&
    (!earlier || earlier === "clearing")
  );
}
