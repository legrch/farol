// The fence Go offers and the identity each retry named.
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Intent } from "../../contract/intent";
import type { Change } from "../../kit/change";
import type { Command } from "../../kit/steps";
import type { RecoveryClaim } from "../../../ipc/configuration/uncertainty";
import { earlierClientClosed } from "./earlier";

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

/** Translate the assessment's decimal identity to the command claim. */
export function recoverableKeyFence(
  snapshot: Pick<WindowSnapshot, "configuration">,
): RecoveryClaim | null {
  const recovery =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.assessment?.recovery
      : undefined;
  if (!recovery) return null;
  const generation = Number(recovery.generation);
  const revision = Number(recovery.revision);
  // A rounded claim would name a different key change.
  if (
    !Number.isSafeInteger(generation) ||
    generation <= 0 ||
    !Number.isSafeInteger(revision) ||
    revision <= 0
  )
    return null;
  return {
    generation,
    revision,
    tunnelId: recovery.tunnelId ?? null,
  };
}

// Only a new key over the recovery Go offers may pass an earlier key receipt.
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
 *     a fence identity, which Go checks before admission;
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
    snapshot.configuration.assessment?.connectorUncertain !== false ||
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
