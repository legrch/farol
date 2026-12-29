import type { ProductConfigurationService } from "../configuration/product";
import type { SecureMcpConnectorRuntime } from "./remote";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../ipc/configuration/contract";
import type {
  ComputerCustodyEvidence,
  ComputerCustodyScope,
} from "../bridge/wire";
import type { DesktopAdmission } from "../host/admission";

// Checking the attached connector: the attachment proof that publishes the
// Setup result. Main keeps every owner; each `let` there is a late getter here,
// read afresh across every await, and the admission reservations are the
// owner's own object.

export type ConnectorAppVerificationBinding = Readonly<{
  tunnelId: string;
  connectorGeneration: number;
  computerGeneration: number;
  runtimeGeneration: string;
  challengeSha256: string;
  buildId: string;
  workspaceId: string | null;
  appName?: string;
}>;

// The binding as Go's owner of the app verification reads it.
export function connectorAppScope(binding: ConnectorAppVerificationBinding) {
  return {
    tunnelId: binding.tunnelId,
    connectorGeneration: String(binding.connectorGeneration),
    computerGeneration: String(binding.computerGeneration),
    runtimeGeneration: binding.runtimeGeneration,
    challengeSha256: binding.challengeSha256,
    buildId: binding.buildId,
    ...(binding.workspaceId === null
      ? {}
      : { workspaceId: binding.workspaceId }),
    ...(binding.appName === undefined ? {} : { appName: binding.appName }),
  };
}

// The scope that Go names, as the desktop keeps it.
export function connectorAppBinding(
  scope: ComputerCustodyScope,
): ConnectorAppVerificationBinding {
  return {
    tunnelId: scope.tunnelId,
    connectorGeneration: Number(scope.connectorGeneration),
    computerGeneration: Number(scope.computerGeneration),
    runtimeGeneration: scope.runtimeGeneration,
    challengeSha256: scope.challengeSha256,
    buildId: scope.buildId,
    workspaceId: scope.workspaceId ?? null,
    ...(scope.appName === undefined ? {} : { appName: scope.appName }),
  };
}

// The attachment that Go recorded, as the window is told of it.
export function connectorAttached(
  result: ProductConfigurationResult,
  attached: ComputerCustodyEvidence,
): ProductConfigurationResult {
  return ProductConfigurationResultSchema.parse({
    ...result,
    evidence: {
      kind: "connector.attachment",
      runtimeGeneration: attached.runtimeGeneration,
      computerGeneration: Number(attached.computerGeneration),
      workspaceId: attached.workspaceId ?? null,
      challengeSha256: attached.challengeSha256,
      receiptSha256: attached.receiptSha256,
    },
  });
}

export type ConnectorCheckPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  secureMcpConnectorRuntime: () => SecureMcpConnectorRuntime | null;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "reserveAdmitted">;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
}>;

export function createConnectorCheck(ports: ConnectorCheckPorts) {
  const {
    configuration,
    secureMcpConnectorRuntime,
    desktopAdmission,
    configurationFailure,
  } = ports;

  // The command `connector.check-attachment`. Go records the attachment: it
  // reads the current slot's proof and writes the one change under its own rules.
  async function checkSecureMcpAttachment(): Promise<ProductConfigurationResult> {
    if (!configuration() || !secureMcpConnectorRuntime()) {
      return configurationFailure("SETTINGS_UNAVAILABLE");
    }
    if (desktopAdmission.occupied("connector-task")) {
      return configurationFailure("CONNECTOR_ALREADY_RUNNING");
    }
    const connectorAdmission =
      desktopAdmission.reserveAdmitted("connector-task");
    try {
      return await recordSecureMcpAttachment();
    } finally {
      connectorAdmission.release();
    }
  }

  async function recordSecureMcpAttachment(): Promise<ProductConfigurationResult> {
    const config = configuration();
    const runtime = secureMcpConnectorRuntime();
    if (!config || !runtime) {
      return configurationFailure("SETTINGS_UNAVAILABLE");
    }
    const { result, answer } = await config.custody("attach", {});
    if (!result.ok) return ProductConfigurationResultSchema.parse(result);
    const attached = answer.evidence;
    if (!attached) return configurationFailure("CONNECTOR_ATTACHMENT_INVALID");
    return connectorAttached(result, attached);
  }

  return { checkSecureMcpAttachment };
}
