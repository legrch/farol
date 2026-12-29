import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

/**
 * The automatic-check key a fresh sign-in attempt must forget: the previous
 * check, only while it still belongs to this build and its verification was
 * applied. Null when nothing is stale.
 */
export function staleAutomaticSignInCheck(
  state: WindowSnapshot,
): string | null {
  const prior = state.setupSignInCheck;
  if (
    prior &&
    prior.buildId === state.buildId &&
    state.intents["settings:chatgpt.verify:"]?.state === "applied"
  )
    return `${prior.buildId}:${prior.binding.documentGeneration}`;
  return null;
}

/**
 * The sign-in check a settled verification may retain: only an applied,
 * authenticated readiness that matches an authenticated, settled observation
 * of this very build. Null retains nothing.
 */
export function signInCheckToRetain(
  result: Intent,
  observed: WindowSnapshot["signInObservation"],
  buildId: string | null,
): NonNullable<WindowSnapshot["setupSignInCheck"]> | null {
  if (
    result.state === "applied" &&
    result.chatGptReadiness?.state === "authenticated" &&
    observed?.state === "authenticated" &&
    !observed.pending &&
    observed.binding !== null &&
    observed.buildId === buildId
  )
    return { buildId: observed.buildId, binding: observed.binding };
  return null;
}

/**
 * General configuration publication cannot overwrite this independent read.
 * Navigation retires pending reads. A settled document sample remains visible
 * across Setup/Settings until loss of its document/runtime context.
 */
export function endsSignInReads(
  state: WindowSnapshot,
  change: Partial<WindowSnapshot>,
): boolean {
  return (
    (change.destination !== undefined &&
      state.signInObservation?.pending === true &&
      JSON.stringify(change.destination) !==
        JSON.stringify(state.destination)) ||
    (change.status !== undefined && change.status !== "current") ||
    (change.configuration !== undefined &&
      change.configuration?.status !== "ready") ||
    (change.buildId !== undefined && change.buildId !== state.buildId) ||
    (change.runtime !== undefined && change.runtime !== state.runtime) ||
    change.update?.phase === "applying"
  );
}
