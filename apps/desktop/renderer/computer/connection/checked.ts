// When the connection and the ChatGPT app were last checked, as they are said.
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { connectorWorkspaceSelection } from "../../../../../src/pkg/product-settings/choice";
import { selectedConnectorApp } from "../../../../../src/pkg/product-settings/connector-app-selection";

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
/** The last ChatGPT verification, and whether it is of these settings. */
export function previousAppCheck(
  snapshot: WindowSnapshot,
): { when: string; currentSettings: boolean } | null {
  if (snapshot.configuration?.status !== "ready") return null;
  const settings = snapshot.configuration.settings;
  const connector = settings.connectors.secureMcp;
  const previous = connector.lastVerifiedAttachment;
  if (!previous) return null;
  const at = new Date(previous.verifiedAt);
  if (!Number.isFinite(at.getTime())) return null;
  return {
    when: at.toLocaleString(),
    currentSettings:
      previous.tunnelId === connector.tunnelId &&
      previous.connectorGeneration === connector.generation &&
      previous.computerGeneration === settings.computer.generation &&
      previous.workspaceId === connectorWorkspaceSelection(settings) &&
      selectedConnectorApp(connector) !== null,
  };
}
