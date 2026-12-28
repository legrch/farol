// Main's statement that the credential fence can still be settled, and the
// fence each retry named.
import { credentialRecoveryMatches } from "../../../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { Change } from "../../kit/change";
import type { Command } from "../../kit/steps";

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
  command: Command<"connector.save-and-connect">,
  intention: string,
): Change | null {
  if (command.recovery && state.recoveryRetries?.[intention] === undefined)
    return {
      recoveryRetries: {
        ...state.recoveryRetries,
        [intention]: command.recovery,
      },
    };
  return null;
}
