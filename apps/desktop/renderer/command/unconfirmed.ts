// What a receipt says of its own outcome.
import type { Intent } from "../../../../src/ui/renderer/contract";

/** An outcome nobody confirmed: lost, or a write that failed at an unknown point. */
export function outcomeUnconfirmed(intent: Intent | undefined): boolean {
  return (
    intent?.state === "unknown" || intent?.code === "SETTINGS_WRITE_FAILED"
  );
}

/**
 * A withdrawal of access that is neither known as saved nor marked for the next
 * start of Farol. Unlike other unknown outcomes it is to be made again.
 */
export function toMakeAgain(intent: Intent): boolean {
  return (
    intent.state === "unknown" &&
    intent.code === "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART"
  );
}
