import type { ProductSettings } from "../ipc/configuration/contract";
import { connectorWorkspaceSelection } from "../ipc/configuration/choice";

// A successful check consumes its one-time challenge. Subsequent read-only
// checks use the already validated attachment, scoped to the live runtime and
// Computer authority, rather than asking for a challenge that no longer exists.
export function currentConnectorAttachment(
  settings: ProductSettings,
  expectedBuildId: string,
  expectedWorkspaceId?: string | null,
): NonNullable<
  ProductSettings["connectors"]["secureMcp"]["attachment"]
> | null {
  const connector = settings.connectors.secureMcp;
  const runtime = connector.runtime;
  const attachment = connector.attachment;
  const verified = settings.setup.connect.verified;
  return attachment !== null &&
    connector.challenge === null &&
    runtime?.state === "ready" &&
    connector.tunnelId === attachment.tunnelId &&
    connector.generation === attachment.connectorGeneration &&
    runtime.runtimeGeneration === attachment.runtimeGeneration &&
    runtime.computerGeneration === attachment.computerGeneration &&
    runtime.buildId === attachment.buildId &&
    runtime.buildId === expectedBuildId &&
    settings.computer.generation === attachment.computerGeneration &&
    connectorWorkspaceSelection(settings) === attachment.workspaceId &&
    verified?.workspaceId === attachment.workspaceId &&
    verified.runtimeGeneration === attachment.runtimeGeneration &&
    !settings.setup.connect.outcomeUnknown &&
    (expectedWorkspaceId === undefined ||
      expectedWorkspaceId === attachment.workspaceId)
    ? attachment
    : null;
}
