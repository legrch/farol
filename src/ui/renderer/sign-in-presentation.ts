import { dependencyFences } from "../../../apps/desktop/renderer/command/fences";
import type { Intent } from "../../../apps/desktop/renderer/contract/intent";
import type { WindowSnapshot } from "../../../apps/desktop/renderer/contract/snapshot";

// The page as it was last read, whatever else is unconfirmed.
export function signedOutPage(snapshot: WindowSnapshot): boolean {
  const observation = snapshot.signInObservation;
  return (
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    snapshot.configuration?.status === "ready" &&
    snapshot.update.phase !== "applying" &&
    Boolean(snapshot.buildId) &&
    observation?.buildId === snapshot.buildId &&
    observation.state === "signed_out" &&
    observation.binding !== null
  );
}
/** Current page sign-in presentation; never account identity or effect authority. */
export function signInPresentation(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
) {
  const fences = dependencyFences(snapshot, "chat", local);
  const observation = snapshot.signInObservation;
  const current =
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    snapshot.configuration?.status === "ready" &&
    snapshot.update.phase !== "applying" &&
    Boolean(snapshot.buildId) &&
    observation?.buildId === snapshot.buildId;
  const signedIn =
    current &&
    !fences.unknown &&
    !fences.pending &&
    observation?.pending === false &&
    observation.state === "authenticated" &&
    observation.binding !== null;
  const pending = fences.pending || (current && observation?.pending === true);
  const unknown =
    fences.unknown || (!pending && !signedIn && !signedOutPage(snapshot));
  return {
    signedIn,
    pending,
    unknown,
    outcomeUnknown: fences.unknown,
    label: fences.unknown
      ? "Outcome unknown"
      : pending
        ? "Checking sign-in…"
        : signedIn
          ? "Signed in"
          : unknown
            ? "Sign-in not checked"
            : "Signed out",
  } as const;
}
