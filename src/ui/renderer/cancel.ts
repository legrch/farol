import type { ProductConfigurationCommand } from "../../pkg/product-settings/contract";
import type { Intent, WindowSnapshot } from "./contract";

/*
 * What the window remembers of the starts a Stop overtakes.
 */

const startIntent =
  /^settings:connector\.(?:start:|repair:|save-and-connect:[^:]+)$/u;

/** The starts this window still waits for. */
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
 * under the generation already raised. Every other save raises it, a retry that
 * only releases the fence included, and is compared with the present one.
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
    (command.recovery?.tunnelId ?? null) !== null;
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
