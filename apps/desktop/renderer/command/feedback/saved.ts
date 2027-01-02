// What a read of the saved settings answers.
import type { Intent } from "../../contract/intent";
import { outcomeUnconfirmed, toMakeAgain } from "./unconfirmed";
import { savedWhole } from "../../computer/settings/shown";

// The saved document answers these choices after an interrupted write.
const documentWrites = new Set([
  "settings:general.update:",
  "settings:claude:",
]);

/**
 * A write nobody confirmed that a read of the saved settings answers: what it
 * left is what the read shows. Its own outcome stays as recorded.
 */
export function answeredByRead(intent: Intent): boolean {
  return !intent.savedValueRead && shownByRead(intent);
}

/** Whether what such a write left is in the saved settings at all. */
export function shownByRead(intent: Intent): boolean {
  if (documentWrites.has(intent.id)) return outcomeUnconfirmed(intent);
  const [scope, kind] = intent.id.split(":");
  return (
    scope === "settings" &&
    savedWhole(kind) &&
    (intent.code === "SETTINGS_WRITE_FAILED" ||
      (intent.state === "unknown" &&
        intent.code === "CONFIGURATION_OUTCOME_UNKNOWN") ||
      toMakeAgain(intent))
  );
}
