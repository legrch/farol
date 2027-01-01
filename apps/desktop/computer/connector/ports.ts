import type { BrowserWindow, PowerMonitor } from "electron";
import type { ProductConfigurationService } from "../../settings/product";
import type { SecureMcpConnectorRuntime } from "./remote";
import type { DesktopGoCore } from "../../engine/host";
import type { OperationsStore } from "../../operations/store";

/** Main-process state and owners, read at the moment a predicate runs. */
export type ConnectorSupervisorPorts = Readonly<{
  configuration(): ProductConfigurationService | null;
  secureMcpConnectorRuntime(): SecureMcpConnectorRuntime | null;
  desktopGoCore(): DesktopGoCore | null;
  window(): BrowserWindow | null;
  quitInProgress(): boolean;
  connectorTaskAdmission(): boolean;
  workspaceMutationAdmission(): boolean;
  operationsStore(): OperationsStore;
  /** `buildIdentity.buildId` of this process. */
  buildId: string;
  /** The isolated native-test home, absent from ordinary owner launches. */
  isolatedE2EHome: string | undefined;
  powerMonitor(): Pick<PowerMonitor, "on" | "removeListener">;
}>;
