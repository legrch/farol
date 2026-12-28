// Main's statement that the credential fence can still be settled, and the
// fence each retry named.
import type {
  WindowSnapshot,
  Intent,
} from "../../../../../src/ui/renderer/contract";
import type { Change } from "../../kit/change";
import type { Command } from "../../kit/steps";
import type { CredentialRecovery } from "../../../../../src/pkg/product-settings/uncertainty";
import { credentialFenced } from "../../../../../src/pkg/product-settings/uncertainty";
import { earlierClientClosed } from "./earlier";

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

/**
 * Whether main's retained credential recovery names exactly the fenced
 * document this window holds. Advisory presentation, never owner authority:
 * main re-validates generation, revision, key digest and tunnel on every retry.
 */
export function credentialRecoveryMatches(snapshot: WindowSnapshot): boolean {
  const recovery = snapshot.credentialRecovery;
  if (!recovery || snapshot.configuration?.status !== "ready") return false;
  const settings = snapshot.configuration.settings;
  return (
    settings.setup.connect.outcomeUnknown &&
    settings.connectors.secureMcp.generation === recovery.generation &&
    settings.revision === recovery.revision
  );
}
/**
 * What a key entered now can settle: the recovery main retains, or the bare
 * fence of a change that nobody can finish any more, which any new key settles.
 * Go judges the name either way, so one that main could not tell in time is
 * refused there.
 */
export function recoverableKeyFence(
  snapshot: WindowSnapshot,
): CredentialRecovery | null {
  if (snapshot.credentialRecovery && credentialRecoveryMatches(snapshot))
    return snapshot.credentialRecovery;
  if (
    snapshot.configuration?.status !== "ready" ||
    !credentialFenced(snapshot.configuration.settings)
  )
    return null;
  const { connectors, revision } = snapshot.configuration.settings;
  return {
    generation: connectors.secureMcp.generation,
    revision,
    tunnelId: null,
  };
}
// The failed attempt of the one command that may recover the fence. Its
// receipt is the uncertainty main holds the recovery for; it stops fencing only
// that command, and only while the exact recovery is retained.
const recoverableAttempt = /^settings:connector\.save-and-connect:/u;

/** Whether this is an attempt that a retry may recover. */
export function recoverable(intent: Intent): boolean {
  return recoverableAttempt.test(intent.id);
}

/**
 * An uncertain save-and-connect receipt the current document has outgrown.
 * The receipt itself is never rewritten: it keeps its recorded outcome in
 * Activity. It stops fencing only when all of these hold:
 *   - a later save-and-connect of this window was a recovery retry that named
 *     a fence identity, which main admits only over exactly that retained
 *     recovery;
 *   - that retry's own receipt says the credential step saved the key and the
 *     retry ended known (applied, or refused after the save, such as a Start
 *     refusal), so a refusal that saved nothing never counts;
 *   - the snapshot now shows the fence settled past that identity and the key
 *     stored.
 */
export function attemptOutgrown(
  intent: Intent,
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  if (earlierClientClosed(intent, snapshot)) return true;
  if (
    !recoverable(intent) ||
    intent.state === "pending" ||
    (intent.state !== "unknown" && intent.code !== "SETTINGS_WRITE_FAILED") ||
    snapshot.configuration?.status !== "ready"
  )
    return false;
  const settings = snapshot.configuration.settings;
  const order = snapshot.setupCheckOrder?.[intent.id];
  if (
    settings.setup.connect.outcomeUnknown ||
    settings.connectors.secureMcp.credential !== "stored" ||
    !order
  )
    return false;
  return [...Object.values(snapshot.intents), ...local].some((receipt) => {
    const retry = snapshot.recoveryRetries?.[receipt.id];
    return (
      retry !== undefined &&
      receipt.id !== intent.id &&
      recoverable(receipt) &&
      (receipt.state === "applied" || receipt.state === "refused") &&
      receipt.connectorSetup?.credentials === "saved" &&
      (snapshot.setupCheckOrder?.[receipt.id] ?? 0) > order &&
      settings.revision > retry.revision
    );
  });
}
