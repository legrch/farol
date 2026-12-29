import type { WindowSnapshot } from "../../contract/snapshot";
import { pendingStarts } from "./cancel";
import {
  anyStopUnconfirmed,
  STOP_UNCONFIRMED,
} from "../../command/feedback/stop";
import { engineDown } from "../../../ipc/shell/runtime";
import { earlierClientSentence } from "./earlier";
import type { UnresolvedAction } from "../../command/controls/row";

/**
 * What the recorded row of an unconfirmed Stop says. Rows are kept for weeks,
 * so only the newest of the stops, starts and repairs still points at
 * Disconnect, only where the connection page offers it, and none does while the
 * engine that would stop is down.
 */
export function stopRowCause(
  snapshot: WindowSnapshot,
  row: Readonly<{ at: number }>,
  down = false,
): string {
  if (down) return "This Stop was not confirmed.";
  if (superseded(snapshot.activity, row))
    return "This earlier Stop was not confirmed. Check the current connection status.";
  if (
    snapshot.configuration?.status !== "ready" ||
    pendingStarts(snapshot).length > 0 ||
    anyStopUnconfirmed(snapshot) ||
    snapshot.configuration.settings.connectors.secureMcp.runtime !== null
  )
    return STOP_UNCONFIRMED;
  // A record that names no connector is not an observation that none runs.
  return snapshot.connectionStatus?.state === "stopped"
    ? "This Stop was not confirmed. Nothing is connected now."
    : "This Stop was not confirmed. Check the current connection status.";
}

const superseded = (
  activity: WindowSnapshot["activity"],
  row: Readonly<{ at: number }>,
) =>
  activity.some(
    (entry) =>
      entry.at > row.at &&
      /^connection\.(?:stop|start|repair)$/u.test(entry.kind),
  );

/**
 * What Go says now of an earlier connection's client, for the newest row of a
 * stop, start or repair that only waited for it; null for every other row.
 */
export function earlierClientRowCause(
  snapshot: WindowSnapshot,
  row: Readonly<{ at: number; kind: string; code: string | null }>,
): string | null {
  return engineDown(snapshot.engine) || superseded(snapshot.activity, row)
    ? null
    : earlierClientSentence(row.code, row.kind === "connection.stop", snapshot);
}

/** The connection whose saved state nobody confirmed. */
export function runtimeRows(snapshot: WindowSnapshot): UnresolvedAction[] {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  if (settings?.connectors.secureMcp.runtime?.state === "outcome_unknown")
    return [
      {
        id: "connection-runtime",
        label: "Local connection",
        state: "unknown",
        cause: engineDown(snapshot.engine)
          ? "The connection operation has no confirmed result."
          : "The connection operation has no confirmed result. Refresh status before taking another action.",
      },
    ];
  return [];
}
