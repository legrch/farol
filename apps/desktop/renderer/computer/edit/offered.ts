// What the results of a workspace edit offer to do, and how each result is
// named.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

type Held = Pick<WindowSnapshot, "status" | "intents">;

const unsettled = (intent: Intent | undefined): boolean =>
  intent?.state === "pending" || intent?.state === "unknown";

export function stateLabel(intent: Intent | undefined): string {
  return !intent
    ? "Not observed in this window"
    : intent.state === "unknown"
      ? "Outcome unknown"
      : intent.state === "pending"
        ? "Checking…"
        : intent.state === "refused"
          ? "Refused"
          : "Confirmed";
}

/** The edit may be read: nothing of this reading or its record is open. */
export function observable(held: Held, operationId: string): boolean {
  return (
    held.status === "current" &&
    !unsettled(held.intents[`observe:${operationId}`]) &&
    held.intents[`ack:${operationId}`]?.state !== "pending"
  );
}

/** Delivery may be recorded; an unknown record is never repeated. */
export function acknowledgeable(held: Held, operationId: string): boolean {
  return (
    held.status === "current" &&
    held.intents[`observe:${operationId}`]?.state !== "pending" &&
    !unsettled(held.intents[`ack:${operationId}`])
  );
}
