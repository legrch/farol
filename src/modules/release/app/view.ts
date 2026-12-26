import type { InstalledUpdateView } from "../domain/installed";
import { updateOutcomeUnresolved } from "../domain/installed";

type Failure = Readonly<{
  code: string;
  recoveryRequired?: boolean;
  retryAt?: number;
}>;

type Recovered =
  | Readonly<{
      ok: true;
      update: Readonly<{
        manifest: Readonly<{ version: string }>;
        notes?: string;
      }> | null;
    }>
  | (Failure & Readonly<{ ok: false }>);

/** Only a known producer refusal before retention can preserve the admitted Ready. */
export function readyPreservedByRefusal(
  failure: Failure,
  knownReady: boolean,
): boolean {
  return (
    knownReady &&
    !failure.recoveryRequired &&
    !updateOutcomeUnresolved(failure.code)
  );
}

/** Failure after a producer or retention step; a replacement can never be known. */
export function preparationFailureView(
  failure: Failure,
  knownReady: boolean,
): InstalledUpdateView {
  return {
    phase: "failed",
    code: failure.code,
    recoveryRequired: knownReady ? true : (failure.recoveryRequired ?? false),
    ...(failure.retryAt === undefined ? {} : { retryAt: failure.retryAt }),
  };
}

/** The view that startup recovery publishes, or null when it found nothing. */
export function recoveredView(restored: Recovered): InstalledUpdateView | null {
  if (!restored.ok)
    return {
      phase: "failed",
      code: restored.code,
      recoveryRequired: restored.recoveryRequired ?? true,
    };
  if (restored.update)
    return {
      phase: "ready",
      version: restored.update.manifest.version,
      deferred: true,
      blockedBy: null,
      ...(restored.update.notes ? { notes: restored.update.notes } : {}),
    };
  return null;
}
