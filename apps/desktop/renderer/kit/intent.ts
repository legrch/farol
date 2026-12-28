import type { Intent } from "../../../../src/ui/renderer/contract";

/** Only bounded upper-case identifiers may reach the UI as a diagnostic code. */
export function displayCode(value: string): string {
  return /^[A-Z][A-Z0-9_]{0,119}$/u.test(value)
    ? value
    : "DIAGNOSTIC_CODE_UNAVAILABLE";
}

/** Nothing was done, and the code says why. */
export const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});

/** It may have been done: never sent again on its own. */
export const unknown = (id: string, code: string): Intent => ({
  id,
  state: "unknown",
  code,
});

/** The unknown intent for a reply that could not be confirmed. */
export const outcomeUnknown = (id: string): Intent =>
  unknown(id, "CONFIGURATION_OUTCOME_UNKNOWN");
