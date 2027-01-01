import type { ProductConfigurationService } from "../../settings/product";
import type { SecureMcpConnectorRuntime } from "./remote";
import type { ComputerConnectorBinding } from "../../engine/bridge/wire";
import type { DesktopGoCore } from "../../engine/host";

export type ConnectorHealthCapture = Readonly<{
  owner: ProductConfigurationService;
  connector: SecureMcpConnectorRuntime;
  core: DesktopGoCore;
  binding: Readonly<ComputerConnectorBinding>;
  runtimeGeneration: string;
  computerGeneration: number;
  connectorGeneration: number;
}>;

/** The session the owner's Stop closed, while its view still holds. */
export type OwnerStoppedCapture = Omit<
  ConnectorHealthCapture,
  "runtimeGeneration"
>;
export type ConnectionStatusCapture =
  | Readonly<{ kind: "running"; original: ConnectorHealthCapture }>
  | Readonly<{ kind: "owner-stopped"; original: OwnerStoppedCapture }>;

/** Whether every field of the original binding still holds in the current one. */
export function bindingMatches(
  original: Readonly<ComputerConnectorBinding>,
  current: Readonly<ComputerConnectorBinding>,
): boolean {
  return Object.entries(original).every(
    ([key, value]) => current[key as keyof ComputerConnectorBinding] === value,
  );
}
