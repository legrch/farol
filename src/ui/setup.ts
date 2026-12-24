import type { ProductSettings } from "../pkg/product-settings/contract";

type Readiness = ProductSettings["setup"]["verify"];
type Workspace = ProductSettings["computer"]["workspaces"][number];
// One source of truth for whether a route can be used right now. Before this
// existed, the header, the New task control, the Setup checklist and
// Settings each inlined their own predicate over `SetupReadiness`, and they
// drifted out of agreement (UX34-03/04: header said "ready for a new task"
// while Setup said "Complete Setup" and the sidebar still read its unrelated
// default text). Every caller that answers "can the owner use this route
// right now" must go through this function instead of re-deriving it.
export type RouteReadinessState =
  | "not-configured"
  | "action-required"
  | "checking"
  | "ready"
  | "failed"
  | "outcome-unknown";

// `checking` cannot be derived from a settings snapshot alone — it names an
// operation in flight, which is caller-owned UI state (e.g. the in-progress
// text shown while `configureProduct` awaits its IPC round trip). Every
// other state is a pure function of the persisted readiness record.
export function routeReadiness(
  readiness: Readiness,
  options: Readonly<{ checking?: boolean; stale?: boolean }> = {},
): RouteReadinessState {
  if (options.checking) return "checking";
  if (readiness.outcomeUnknown) return "outcome-unknown";
  if (readiness.verified !== null && !options.stale) return "ready";
  if (readiness.unavailable !== null) return "failed";
  if (readiness.reachable === "unreachable") return "failed";
  if (readiness.needsAction !== null) return "action-required";
  // A stale verification (the owner's earlier success no longer matches the
  // current build/workspace/config generation) still needs an explicit
  // recheck, exactly like an unconfirmed `needsAction` — never silently
  // "ready", and never demoted all the way back to "not-configured".
  if (readiness.verified !== null) return "action-required";
  if (readiness.reachable === "reachable" || readiness.configured) {
    return "action-required";
  }
  return "not-configured";
}

type LocalHostContract = Pick<
  NonNullable<ProductSettings["nativeHosts"]["codex"]>,
  "localVerification"
>;

type LocalHostSummary = Pick<
  NonNullable<ProductSettings["nativeHosts"]["codex"]>,
  "localVerification" | "protocol" | "version"
>;

// Whether the Computer verification on record still describes the workspace
// and config generation in front of the owner.
//
// One definition, because three surfaces must not disagree about it: the
// Settings row computed it, the Setup step did not, and the Setup progress
// dot did not either — so a verification the setup had outgrown showed an
// amber row in Settings and "Verified", with a completed dot, in Setup.
export function computerVerificationStale(
  computer: Readiness,
  workspaces: readonly Workspace[],
  generation: number,
): boolean {
  const verified = computer.verified;
  if (verified === null) return false;
  return (
    verified.configRevision !== generation ||
    !workspaces.some(
      (workspace) => workspace.workspaceId === verified.workspaceId,
    )
  );
}

// The staleness that applies to a given setup step. Steps with no staleness
// concept answer false rather than undefined, so a caller cannot silently
// forget to ask.
export function setupStepStale(
  settings: ProductSettings,
  stepId: string,
): boolean {
  return stepId === "computer"
    ? computerVerificationStale(
        settings.setup.computer,
        settings.computer.workspaces,
        settings.computer.generation,
      )
    : false;
}

