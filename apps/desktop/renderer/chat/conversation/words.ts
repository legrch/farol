// What the owner reads of a conversation.
import type { Intent } from "../../../../../src/ui/renderer/contract";

export const unknownResult =
  "The result is unknown. The preview may still exist. Do not repeat this action.";

/** What a settled conversation action says when it was not applied. */
export const unappliedSentence = (result: Intent): string =>
  result.state === "unknown"
    ? unknownResult
    : "The conversation action was refused. Its retained result remains available.";

export function phaseLabel(phase: string): string | null {
  switch (phase) {
    case "admitted":
      return "Turn admitted.";
    case "pending":
      return "Turn queued.";
    case "running":
      return "Turn in progress.";
    case "awaiting-owner":
      return "Turn awaiting owner action.";
    case "result-ready":
      return "Result ready.";
    case "delivered":
      return "Result delivered.";
    case "cancelled":
      return "Turn cancelled.";
    default:
      return null;
  }
}
