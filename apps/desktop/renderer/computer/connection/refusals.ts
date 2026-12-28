import type { Intent } from "../../../../../src/ui/renderer/contract";
import { everyStepRefusal, NOT_CHANGED } from "../settings/refusals";

export const connectionChange =
  /^settings:connector\.(?:save-and-connect|start|repair|stop):/u;

/** A connection refused beside another change: it changes nothing itself. */
export function connectRefusal(
  result: Intent | null | undefined,
): string | null {
  return result?.state === "refused" &&
    result.code === "AUTHORITY_CHANGE_IN_PROGRESS" &&
    /^settings:connector\.(?:start|repair|save-and-connect):/u.test(result.id)
    ? "Not connected: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support."
    : null;
}

/**
 * Why a change of the connection was not made, where the window knows. A command
 * of the connection changes nothing and has its own words.
 */
export function connectionRefusal(
  result: Intent | null | undefined,
): string | null {
  if (result?.state !== "refused" || !connectionChange.test(result.id))
    return null;
  const changed = NOT_CHANGED[result.code ?? ""];
  if (!changed) return null;
  return everyStepRefusal(result) ?? connectRefusal(result) ?? changed;
}
