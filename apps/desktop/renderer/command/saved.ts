// What a read of the saved settings answers.
import type { Intent } from "../../../../src/ui/renderer/contract";
import { outcomeUnconfirmed, toMakeAgain } from "./unconfirmed";
import { savedWhole } from "../computer/settings/shown";

/** A write of the general settings, which a read of the saved value answers. */
export const GENERAL_WRITE = "settings:general.update:";

/**
 * A write nobody confirmed that a read of the saved settings answers: what it
 * left is what the read shows. Its own outcome stays as recorded.
 */
export function answeredByRead(intent: Intent): boolean {
  return !intent.savedValueRead && shownByRead(intent);
}

/** Whether what such a write left is in the saved settings at all. */
export function shownByRead(intent: Intent): boolean {
  if (intent.id === GENERAL_WRITE) return outcomeUnconfirmed(intent);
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
