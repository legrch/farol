import type { ConnectionBridge } from "../bridge/connection";
import type { ConnectionRuntime } from "../renderer/status";

/** The change-detection body of a status view, blind to its revision. */
export function statusBody(view: object): string {
  return JSON.stringify({ ...view, revision: 0 });
}

/**
 * A core that is gone or was never observed runs nothing that can be said. Until
 * the launch has asked Go to resume, the saved connection is still being
 * restored.
 */
export function connectionRuntime(
  core: Readonly<{
    backendAvailable: boolean;
    connection: Pick<ConnectionBridge, "seen">;
  }> | null,
  startupChecking: boolean,
): ConnectionRuntime {
  const seen = core?.backendAvailable ? core.connection.seen : undefined;
  if (seen?.running) return "running";
  return startupChecking || seen?.starting || seen?.restoring
    ? "restoring"
    : "stopped";
}
