// When the connection was last checked, as it is said.
import type { WindowSnapshot } from "../../contract/snapshot";

/** The time of the last local check, or that there is none to tell. */
export function checkedTime(snapshot: WindowSnapshot) {
  const at =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings.connectors.secureMcp.runtime?.observedAt
      : undefined;
  const date = at ? new Date(at) : null;
  return date && Number.isFinite(date.getTime())
    ? date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })
    : "time unavailable";
}
