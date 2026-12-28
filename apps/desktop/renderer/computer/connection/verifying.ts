import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";

const verifyKey =
  /^settings:connector\.(?:verify-app|verify-separate-app):(?:[a-f0-9]{64})?$/u;

/** A Settings connector check, which never replays and rereads on success. */
export function isConnectorVerifyKey(key: string): boolean {
  return verifyKey.test(key);
}

/** Whether ChatGPT is being asked now whether it reaches this Mac. */
export function connectorVerificationInFlight(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  return (
    snapshot.activity.some(
      (entry) =>
        entry.kind === "connector.verify-app" &&
        entry.outcome === "pending" &&
        entry.inFlight === true,
    ) ||
    [...Object.values(snapshot.intents), ...local].some(
      (intent) =>
        isConnectorVerifyKey(intent.id) &&
        intent.state === "pending" &&
        intent.inFlight === true,
    )
  );
}
