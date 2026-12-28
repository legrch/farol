import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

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

/** Go gives a folder change nothing back: the owner stopped the connection. */
export const STOPPED_BY_OWNER = "CONNECTOR_STOPPED_BY_OWNER";

/**
 * The receipt of a start this window sent a Stop over, or of the folder flow's
 * (it resumes) that Go refused for a Stop before it: nothing failed that the
 * owner still wants. A confirmed Stop
 * leaves it cancelled, never a failure to repair; its recorded outcome stays. An
 * unknown outcome is never relabelled.
 */
export async function overtakenStart(
  result: Intent,
  stop: Promise<Intent> | undefined,
  resumes = false,
): Promise<Intent> {
  if (
    resumes &&
    result.id.startsWith("settings:connector.start:") &&
    result.state === "refused" &&
    result.code === STOPPED_BY_OWNER
  )
    return { ...result, cancelled: true };
  if (!stop || (result.state !== "applied" && result.state !== "refused"))
    return result;
  return (await stop).state === "applied"
    ? { ...result, cancelled: true }
    : result;
}
