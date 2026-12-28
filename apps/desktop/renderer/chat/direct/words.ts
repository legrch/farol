// What the owner reads of the account check and the first send.
import type { Intent } from "../../../../../src/ui/renderer/contract";
import type { Outcome } from "../conversation/model";

type Sent = Exclude<Outcome, { kind: "skipped" }>;

const unconfirmedCheck =
  "Account inspection is unconfirmed. Sending is paused.";
const unconfirmedSend =
  "The send outcome is unconfirmed. Do not send this message again.";

const inspected = (result: Intent): string =>
  result.state === "applied"
    ? "The open account was observed. Confirm it before sending."
    : result.state === "unknown"
      ? unconfirmedCheck
      : "Account inspection is unavailable. Check the connection and supported model settings.";

export const inspectSentence = (outcome: Sent): string =>
  outcome.kind === "lost" ? unconfirmedCheck : inspected(outcome.result);

/** null where the message was sent and the conversation speaks for itself. */
export function startSentence(outcome: Sent): string | null {
  if (outcome.kind === "lost") return unconfirmedSend;
  if (outcome.result.state === "applied") return null;
  return outcome.result.state === "unknown"
    ? unconfirmedSend
    : "The message was refused. Review the current account and connection status.";
}
