// The pure decisions around the check of a kept package and the handoff.
// Each function answers one question from values its caller already observed:
// it reads no file, runs no process, holds no clock and writes nothing. The
// runtime keeps every await, journal write and the handoff itself in place and
// calls these where the inline condition stood. An outcome that is unknown
// stays unknown here: no function turns it into a retryable refusal.

/** The refusal a handoff reports before or instead of an effect. */
export type HandoffRefusal = Readonly<{
  status: "blocked" | "unknown";
  code: string;
}>;

// ---------------------------------------------------------------------------
// Release ordering and package verification

/** An update strictly increases both the release order and the build number. */
export function increasingRelease(
  order: number | null,
  manifestBuildVersion: string,
  currentBuildVersion: string,
): boolean {
  return (
    order !== null &&
    order > 0 &&
    BigInt(manifestBuildVersion) > BigInt(currentBuildVersion)
  );
}

export type PackageVerification =
  | "verified"
  | "outcome_unknown"
  | "not_started"
  | "capacity"
  | "disk_full"
  | "invalid";

/**
 * Classify a physical package verification. `matchesRelease` is whether the
 * verified identity equals the manifest, and only matters for a clean check.
 * An unknown certainty outranks every other reason and is never "invalid".
 */
export function classifyPackageVerification(
  check: Readonly<{ ok: boolean; certainty?: string; reason?: string }>,
  matchesRelease: boolean,
): PackageVerification {
  if (!check.ok && check.certainty === "unknown") return "outcome_unknown";
  if (!check.ok && check.reason === "not_started") return "not_started";
  if (!check.ok && check.reason === "stage_capacity") return "capacity";
  if (!check.ok && check.reason === "disk_full") return "disk_full";
  if (!check.ok || !matchesRelease) return "invalid";
  return "verified";
}

/**
 * The code a refused verification reports. A caller never asks for a verified
 * package; if it did, the answer fails closed as an invalid package.
 */
export function verificationRefusalCode(
  verification: PackageVerification,
): string {
  if (verification === "not_started") return "UPDATE_PREPARE_FAILED";
  return verification === "outcome_unknown"
    ? "UPDATE_STAGING_OUTCOME_UNKNOWN"
    : verification === "capacity"
      ? "UPDATE_VERIFICATION_RECOVERY_REQUIRED"
      : verification === "disk_full"
        ? "UPDATE_DISK_FULL"
        : "UPDATE_RETAINED_PACKAGE_INVALID";
}

/** The handoff outcome of a refused verification. Only unknown stays unknown. */
export function verificationHandoff(
  verification: PackageVerification,
): HandoffRefusal {
  return {
    status: verification === "outcome_unknown" ? "unknown" : "blocked",
    code: verificationRefusalCode(verification),
  };
}

// ---------------------------------------------------------------------------
// Apply gates

/**
 * The first refusal that applies before an apply takes admission, in the
 * order the checks have always run. The engine already knows that the launcher
 * can keep the helper: it hands out no installation otherwise.
 */
export function applyEntryRefusal(
  input: Readonly<{
    releaseUnconfirmed: boolean;
    admissionHeld: boolean;
    retainedOperation: boolean;
    retainedPreparation: boolean;
    packageReady: boolean;
    goCoreRequired: boolean;
  }>,
): HandoffRefusal | null {
  if (input.releaseUnconfirmed)
    return { status: "blocked", code: "UPDATE_BROWSER_RELEASE_UNCONFIRMED" };
  if (
    input.admissionHeld ||
    input.retainedOperation ||
    input.retainedPreparation
  )
    return { status: "unknown", code: "UPDATE_HANDOFF_UNRECONCILED" };
  if (!input.packageReady)
    return { status: "blocked", code: "UPDATE_PACKAGE_NOT_READY" };
  if (input.goCoreRequired)
    return { status: "blocked", code: "UPDATE_HELPER_GO_CORE_REQUIRED" };
  return null;
}

/** A confirmation is stale unless it is the browser-interrupt for this ready update. */
export function confirmationStale(
  input: Readonly<{
    confirmation: Readonly<{ kind: string; version: string }>;
    quitApply: boolean;
    updateVersion: string;
    retainedVersion: string | null;
  }>,
): boolean {
  const { confirmation } = input;
  return (
    input.quitApply ||
    confirmation.kind !== "interrupt-browser" ||
    confirmation.version !== input.updateVersion ||
    input.retainedVersion === null ||
    input.retainedVersion !== confirmation.version
  );
}

// ---------------------------------------------------------------------------
// Quit deadline arithmetic (milliseconds since the epoch, `now` observed once)

/** A deadline or clock that is not finite and ahead has expired. */
export function quitDeadlineExpired(now: number, deadlineAt: number): boolean {
  return !Number.isFinite(now) || now >= deadlineAt;
}

/** The longest delay a timer may take, never below one millisecond. */
export function quitTimerDelayMs(now: number, deadlineAt: number): number {
  return Math.max(1, Math.min(2_147_483_647, deadlineAt - now));
}

/** A thrown quit apply: unknown once any effect may have started. */
export function quitFailureHandoff(keepAdmission: boolean): HandoffRefusal {
  return keepAdmission
    ? { status: "unknown", code: "UPDATE_QUIT_OUTCOME_UNKNOWN" }
    : { status: "blocked", code: "UPDATE_QUIT_DEADLINE_EXPIRED" };
}

/** A thrown apply that reached no known state: unknown while admission is kept. */
export function prepareFailureHandoff(keepAdmission: boolean): HandoffRefusal {
  return keepAdmission
    ? { status: "unknown", code: "UPDATE_HANDOFF_UNKNOWN" }
    : { status: "blocked", code: "UPDATE_PREPARE_FAILED" };
}

/** The code the admission gate reports when its attempt never settled. */
export function applyUnsettledCode(keepAdmission: boolean): string {
  return keepAdmission
    ? "UPDATE_HANDOFF_UNKNOWN"
    : "UPDATE_STAGING_OUTCOME_UNKNOWN";
}
