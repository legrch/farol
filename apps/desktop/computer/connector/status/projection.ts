import type { ConnectionBridge } from "../../../engine/bridge/computer/connection";
import type { ConnectionRuntime } from "../../../ipc/computer/status";

/** The change-detection body of a status view, blind to its revision. */
export function statusBody(view: object): string {
  return JSON.stringify({ ...view, revision: 0 });
}

/**
 * A check or a command that ends by itself is under way: the launch's own, or
 * one that holds the connection's admission.
 */
export function connectionChecking(
  startupChecking: () => boolean,
  admission: () => boolean,
): boolean {
  return startupChecking() || admission();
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
