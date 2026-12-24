import type { ProductConfigurationCommand } from "../../pkg/product-settings/contract";
import type { Intent, WindowSnapshot } from "./contract";

/*
 * The owner's Stop over a start that is still under way. It passes this
 * window's pending start and nothing else: an unknown outcome and every other
 * pending command keep their fence.
 */

const startIntent =
  /^settings:connector\.(?:start:|repair:|save-and-connect:[^:]+)$/u;
const saveIntent = /^settings:connector\.save-and-connect:/u;

/**
 * Whether the window's document says that the key of this save is written. A
 * Stop before that would meet the key fence and could not be confirmed.
 */
function keySaved(snapshot: WindowSnapshot, id: string): boolean {
  const before = snapshot.keySaves?.[id];
  if (before === undefined || snapshot.configuration?.status !== "ready")
    return false;
  const { setup, connectors } = snapshot.configuration.settings;
  return (
    !setup.connect.outcomeUnknown &&
    connectors.secureMcp.credential === "stored" &&
    connectors.secureMcp.generation > before
  );
}

/** A pending start that a Stop may pass. */
export function stoppableStart(
  snapshot: WindowSnapshot,
  intent: Intent,
): boolean {
  return (
    intent.state === "pending" &&
    startIntent.test(intent.id) &&
    (!saveIntent.test(intent.id) || keySaved(snapshot, intent.id))
  );
}

/** The starts this window still waits for, whether or not one can be stopped yet. */
export function pendingStarts(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): readonly string[] {
  return [...Object.values(snapshot.intents), ...local]
    .filter((item) => item.state === "pending" && startIntent.test(item.id))
    .map((item) => item.id);
}

/**
 * Before a save is sent: the connector generation its key write will pass. A
 * retry which completes a key that is already saved, naming its tunnel, writes
 * under the generation already raised, and so does a new key over a fence that
 * main retains nothing of. Every other save raises it, a retry that only
 * releases the fence included, and is compared with the present one.
 */
export function keySavePatch(
  state: WindowSnapshot,
  command: ProductConfigurationCommand,
  intention: string,
): Partial<WindowSnapshot> | null {
  if (
    command.kind !== "connector.save-and-connect" ||
    state.configuration?.status !== "ready"
  )
    return null;
  const { setup, connectors } = state.configuration.settings;
  const completes =
    setup.connect.outcomeUnknown &&
    command.recovery !== undefined &&
    (command.recovery.tunnelId !== null || !state.credentialRecovery);
  return {
    keySaves: {
      ...state.keySaves,
      [intention]: connectors.secureMcp.generation - (completes ? 1 : 0),
    },
  };
}

/**
 * The receipt of a start this window sent a Stop over. A confirmed Stop leaves
 * it cancelled, never a failure to repair; its recorded outcome stays. An
 * unknown outcome is never relabelled.
 */
export async function overtakenStart(
  result: Intent,
  stop: Promise<Intent> | undefined,
): Promise<Intent> {
  if (!stop || (result.state !== "applied" && result.state !== "refused"))
    return result;
  return (await stop).state === "applied"
    ? { ...result, cancelled: true }
    : result;
}
