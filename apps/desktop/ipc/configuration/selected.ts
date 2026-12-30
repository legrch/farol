import type { ProductSettings, SecureMcpConnector } from "./contract";

// The app is connected while the recorded call was made over the current tunnel
// with the current key, whatever restarted or changed since.
export function connectorConfirmed(settings: ProductSettings): boolean {
  const connector = settings.connectors.secureMcp;
  const confirmed = connector.confirmed;
  return (
    confirmed != null &&
    confirmed.tunnelId === connector.tunnelId &&
    confirmed.connectorGeneration === connector.generation
  );
}

// An app label is a routing choice, not a sign that ChatGPT reached Farol.
export function selectedConnectorApp(
  connector: SecureMcpConnector,
): string | null {
  const selected = connector.chatgptApp;
  return selected != null &&
    selected.tunnelId === connector.tunnelId &&
    selected.connectorGeneration === connector.generation
    ? selected.name
    : null;
}
