import type { ProductSettings, SecureMcpConnector } from "./contract";

// An app label is a routing choice, not proof of attachment. The local MCP
// challenge receipt still has to match the current build/runtime/workspace.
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

// "Tested" needs a proof that is here now, for the chosen app on this tunnel.
// Go drops the proof when the app or the tunnel changes, so no mismatch is left
// to see: its absence is the answer.
export function connectorAppTested(connector: SecureMcpConnector): boolean {
  const proof = connector.attachment ?? connector.lastVerifiedAttachment;
  return (
    proof != null &&
    proof.tunnelId === connector.tunnelId &&
    connector.chatgptApp?.tunnelId === connector.tunnelId
  );
}
