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

/** Where the connection helper itself ended the action. */
export function helperRefusal(result: Intent | undefined): string | null {
  switch (result?.code) {
    case "CONNECTOR_CONFIGURE_FAILED":
      return "The connection helper could not write its settings. Try Connect again; if it keeps failing, reinstall Farol.";
    case "CONNECTOR_DOCTOR_FAILED":
      return "The connection helper’s own check failed. Confirm the tunnel ID and the key, then connect again.";
    case "CONNECTOR_RUNTIME_UNREACHABLE":
      return "The connection helper stopped or did not become ready. Try Connect again; if it keeps failing, restart Farol.";
    default:
      return null;
  }
}
export function keyRejected(result: Intent | undefined): string | null {
  return /(?:KEY_REJECTED|AUTHENTICATION_FAILED)/u.test(result?.code ?? "")
    ? "OpenAI did not accept this key. It may be revoked or belong to another tunnel."
    : null;
}
// When the start limit opens again, by the clock the owner reads. A minute is
// rounded up: the time named is one at which a start works.
function reconnectFrom(retryAtMillis: string | undefined): string {
  if (retryAtMillis === undefined)
    return "Wait up to ten minutes, then connect again.";
  const at = new Date(Math.ceil(Number(retryAtMillis) / 60_000) * 60_000);
  return `Connect again at ${at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })} or later.`;
}
export function startLimitRefusal(result: Intent | undefined): string | null {
  return result?.code === "CONNECTOR_START_LIMIT"
    ? `Farol has started the connection too many times in ten minutes, so it did not try again. ${reconnectFrom(result.retryAtMillis)}`
    : null;
}

/** What a refused connection change says where its code tells more. */
export function connectorRefusal(
  code: string | null | undefined,
): string | null {
  if (code === "CONNECTOR_CREDENTIAL_STORE_FAILED")
    return "Farol could not use the key storage on this Mac.";
  if (code === "CONNECTOR_POLLING_EXPIRED")
    return "The connection started, but its health check did not finish. The connection is not confirmed.";
  return null;
}
