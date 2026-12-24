import type { ConnectionBridge } from "../bridge/connection";
import type { ConnectionRuntime } from "../renderer/status";

/** The change-detection body of a status view, blind to its revision. */
export function statusBody(view: object): string {
  return JSON.stringify({ ...view, revision: 0 });
}

/**
 * A core that is gone or was never observed runs nothing that can be said. Until
 * the launch has asked Go to resume, the saved connection is still to be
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
  // `running` says only that the client is this core's process: while a start is
  // under way it has not reported, and it is no connection yet.
  if (seen?.running && !seen.starting) return "running";
  // Go gives the connection back, which clears the saved runtime meanwhile.
  if (seen?.restoring) return "resuming";
  return startupChecking || seen?.starting ? "restoring" : "stopped";
}
