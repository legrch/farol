// Main's statement that the credential fence can still be settled, and the
// fence each retry named.
import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import { credentialRecoveryMatches } from "../../../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { Change } from "../../kit/change";

/**
 * Main's recovery statement is advisory and describes one document. It is
 * dropped the moment the window's own document stops being that one.
 */
export function withoutForeignRecovery(
  state: WindowSnapshot,
  change: Change,
): Change {
  if (
    change.configuration === undefined &&
    change.credentialRecovery === undefined
  )
    return change;
  const next = { ...state, ...change };
  return next.credentialRecovery && !credentialRecoveryMatches(next)
    ? { ...change, credentialRecovery: null }
    : change;
}

/**
 * Remember which fence a retry named, by its own receipt id, so that only that
 * retry can later outgrow the attempt it recovered. Never replaces an identity
 * already recorded for the intention; null when nothing is to be recorded.
 */
export function recoveryRetryPatch(
  state: WindowSnapshot,
  command: ProductConfigurationCommand,
  intention: string,
): Change | null {
  if (
    command.kind === "connector.save-and-connect" &&
    command.recovery &&
    state.recoveryRetries?.[intention] === undefined
  )
    return {
      recoveryRetries: {
        ...state.recoveryRetries,
        [intention]: command.recovery,
      },
    };
  return null;
}
