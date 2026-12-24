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

export function localHostContractVerified(
  host: LocalHostContract | null,
): boolean {
  return host !== null && host.localVerification !== null;
}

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

// What the owner reads for a route, in the same order `routeReadiness`
// decides it.
//
// These two used to live in the retired shell and answered a different question from
// the state beside them. Both began `if (readiness.verified) return
// "Verified"`, so a route carrying an earlier proof read "Verified" while
// its own state was `outcome-unknown` — the one thing this product must
// never do — and a stale proof read "Verified" beside the amber border that
// `routeReadiness(..., { stale })` had already decided. The label and the
// state must come from the same order, so the order lives here once.
export function readinessLabel(
  readiness: Readiness,
  options: Readonly<{ stale?: boolean }> = {},
): string {
  if (readiness.outcomeUnknown) return "Outcome unknown";
  if (readiness.verified !== null && !options.stale) return "Verified";
  if (readiness.unavailable) return "Unavailable";
  if (readiness.reachable === "unreachable") return "Unreachable";
  if (readiness.needsAction) return "Needs action";
  // An earlier success that no longer matches the current workspace or
  // config generation. It is not a failure and not a fresh verification.
  if (readiness.verified !== null) return "Verify again";
  if (readiness.reachable === "reachable") return "Reachable · verify";
  if (readiness.configured) return "Configured · verify";
  return "Needs action";
}

export function readinessDetail(
  readiness: Readiness,
  options: Readonly<{ stale?: boolean }> = {},
): string {
  const verifiedAt = (verified: NonNullable<Readiness["verified"]>): string =>
    new Intl.DateTimeFormat(undefined, {
      dateStyle: "medium",
      timeStyle: "short",
    }).format(new Date(verified.verifiedAt));
  if (readiness.outcomeUnknown) {
    return readiness.verified !== null
      ? `The last attempt ended with an unknown outcome. The earlier verification of ${verifiedAt(readiness.verified)} does not describe it.`
      : "The last attempt ended with an unknown outcome.";
  }
  if (readiness.verified !== null && !options.stale) {
    return `Verified ${verifiedAt(readiness.verified)}`;
  }
  if (readiness.verified !== null) {
    return `Verified ${verifiedAt(readiness.verified)}, and that verification no longer matches the current setup. Verify it again.`;
  }
  return (
    readiness.needsAction ??
    readiness.unavailable ??
    (readiness.reachable === "unreachable"
      ? "The configured route could not be reached."
      : "No verification has been recorded.")
  );
}

// One prerequisite projection keeps the Start button and its explanation aligned.
// A configured connection can serve an empty catalogue without file access.
export function connectorStartPrerequisite(
  connector: Readonly<{
    tunnelClient: unknown | null;
    tunnelId: string | null;
    credential: "missing" | "stored";
    runtime: Readonly<{ state: string }> | null;
  }>,
  attachmentCheckPending: boolean,
): string | null {
  if (connector.tunnelClient === null) {
    return "Choose the tunnel client first.";
  }
  if (connector.tunnelId === null) {
    return "Enter the tunnel ID and save the route first.";
  }
  if (connector.credential !== "stored") {
    return "Save the runtime key for this tunnel first.";
  }
  if (connector.runtime?.state === "ready" && !attachmentCheckPending) {
    return "The connector is already running.";
  }
  return null;
}

export type SetupConnectPrimary = Readonly<{
  hidden: boolean;
  label: string;
  disabled: boolean;
  /** Why it is disabled, or null when it is not. */
  reason: string | null;
}>;

export type AgentVerifyStepPresentation = Readonly<{
  summary: string;
  label: string;
  disabled: boolean;
}>;

