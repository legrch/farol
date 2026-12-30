import type { ProductSettings } from "../configuration/contract";
import {
  connectorConfirmed,
  selectedConnectorApp,
} from "../configuration/selected";

// The tunnel light and retained folder edits need the saved connection even
// while an edit or an uncertain outcome holds the setup steps.
export function onboardingFacts(
  settings: ProductSettings | null,
  buildId: string,
) {
  if (!settings)
    return {
      connectionIdentity: "unavailable",
      runtimeCurrent: false,
      confirmed: false,
    };
  const connector = settings.connectors.secureMcp;
  const runtime = connector.runtime;
  const runtimeCurrent =
    connector.tunnelClient !== null &&
    connector.tunnelId !== null &&
    connector.credential === "stored" &&
    runtime !== null &&
    runtime.state === "ready" &&
    runtime.buildId === buildId &&
    runtime.computerGeneration === settings.computer.generation &&
    runtime.connectorGeneration === connector.generation;
  return {
    runtimeCurrent,
    confirmed: connectorConfirmed(settings),
    connectionIdentity: JSON.stringify([
      connector.generation,
      connector.tunnelId,
      connector.credential,
      connector.tunnelClient?.executableSha256 ?? null,
      selectedConnectorApp(connector),
    ]),
  };
}
