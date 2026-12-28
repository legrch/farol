import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";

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
        /^settings:connector\.(?:verify-app|verify-separate-app):(?:[a-f0-9]{64})?$/u.test(
          intent.id,
        ) &&
        intent.state === "pending" &&
        intent.inFlight === true,
    )
  );
}
