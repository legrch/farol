import type { BrowserWindow, MessageBoxOptions, PowerMonitor } from "electron";
import { randomUUID } from "node:crypto";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { confirmSeparateAppVerificationAttempt } from "./attempt";
import { waitForConnectorAppReceipt } from "./wait";
import { connectorVerificationProof } from "./proof";
import type { ProductConfigurationService } from "../configuration/product";
import type {
  ProductConfigurationResult,
  SeparateAppVerificationScope,
} from "../../../src/pkg/product-settings/contract";
import { prepareConnectorCheckDocument } from "../bridge/readiness";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import type { connectorCells } from "../host/state";
import type { OperationsStore } from "../operations/store";
import { createConnectorCheck } from "./check";
import { createConnectorCommands } from "./command";
import { ComputerLifetime } from "./lifetime";
import { connectorSupervisor } from "./supervisor";
import { createConnectorVerify } from "./verify";

// The connector host: what the window shows of the one Secure MCP connector,
// the owner's commands over it, the attachment check and the app verification.
// Supervision is built with the assembly; each of the others is built once, on
// first use. Main keeps every owner; what it declares after this call arrives
// as a function.

/** The assembled host, as the configuration assembly takes it. */
export type ConnectorHost = ReturnType<typeof assembleConnector>;

export type ConnectorAssemblyPorts = Readonly<{
  state: ReturnType<typeof connectorCells>;
  configuration: () => ProductConfigurationService | null;
  desktopGoCore: () => DesktopGoCore | null;
  window: () => BrowserWindow | null;
  selectedTaskId: () => string;
  chatGptRoute: () => ChatGptRoute | null;
  liveTaskRoutes: () => Map<string, ChatGptRoute>;
  powerMonitor: () => Pick<PowerMonitor, "on" | "removeListener">;
  desktopAdmission: DesktopAdmission;
  buildIdentity: Readonly<{ buildId: string }>;
  runtimeEnvironment: string;
  isolatedE2EHome: string | undefined;
  operationsStore: () => OperationsStore;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
    connectorAttempt?: Extract<
      ProductConfigurationResult,
      { ok: false }
    >["connectorAttempt"],
  ) => ProductConfigurationResult;
  embeddedBrowserEnabled: () => boolean;
  chatGptTaskAdmissionReady: () => boolean;
  showMessageBox: (
    window: BrowserWindow,
    options: MessageBoxOptions,
  ) => Promise<Readonly<{ response: number }>>;
}>;

export function assembleConnector(ports: ConnectorAssemblyPorts) {
  const { state, desktopAdmission, buildIdentity } = ports;
  const { configurationFailure } = ports;
  const { operationsStore, embeddedBrowserEnabled } = ports;

  // Connector supervision reads each owner below when a predicate runs. It is
  // built with the assembly, where its status tracker always was.
  const supervisor = connectorSupervisor({
    configuration: ports.configuration,
    secureMcpConnectorRuntime: state.runtime.get,
    desktopGoCore: ports.desktopGoCore,
    window: ports.window,
    quitInProgress: () => desktopAdmission.quitInProgress,
    installedUpdateAdmission: () => desktopAdmission.installedUpdateAdmission,
    connectorTaskAdmission: () => desktopAdmission.occupied("connector-task"),
    connectorTaskAdmissionPurpose: () =>
      desktopAdmission.connectorTaskAdmissionPurpose,
    workspaceMutationAdmission: () =>
      desktopAdmission.occupied("workspace-mutation"),
    operationsStore,
    buildId: buildIdentity.buildId,
    isolatedE2EHome: ports.isolatedE2EHome,
    powerMonitor: ports.powerMonitor,
  });

  // The execution fence of the launch root, which an update holds alone.
  const lifetime = new ComputerLifetime(
    () => ports.desktopGoCore()?.lifetime ?? null,
  );

  function verifySecureMcpApp(
    separate?: SeparateAppVerificationScope,
  ): Promise<ProductConfigurationResult> {
    return connectorVerify().verifySecureMcpApp(separate);
  }

  function connectorCommands() {
    return (connectorCommandsCache ??= createConnectorCommands({
      connection: () => ports.desktopGoCore()?.connection ?? null,
      desktopAdmission,
      setStartInFlight: state.startInFlight.set,
      operationsStore,
      configurationFailure,
      observeStatus: (moment) => {
        if (moment === "stopping") supervisor.connectorConnection.invalidate();
        // The passive timer runs every 30 seconds; presentation must not wait
        // for its next tick.
        else
          void supervisor.connectorConnection
            .sample()
            .then(supervisor.currentConnectionStatus)
            .catch(() => undefined);
      },
    }));
  }
  let connectorCommandsCache: ReturnType<
    typeof createConnectorCommands
  > | null = null;

  function connectorCheck() {
    return (connectorCheckCache ??= createConnectorCheck({
      configuration: ports.configuration,
      secureMcpConnectorRuntime: state.runtime.get,
      desktopGoCore: ports.desktopGoCore,
      chatGptRoute: ports.chatGptRoute,
      window: ports.window,
      selectedTaskId: ports.selectedTaskId,
      liveTaskRoutes: ports.liveTaskRoutes(),
      desktopAdmission,
      buildIdentity,
      randomUUID,
      connectorVerificationProof,
      configurationFailure,
      embeddedBrowserEnabled,
      connectorConnection: supervisor.connectorConnection,
      currentConnectionStatus: supervisor.currentConnectionStatus,
    }));
  }
  let connectorCheckCache: ReturnType<typeof createConnectorCheck> | null =
    null;

  function connectorVerify() {
    return (connectorVerifyCache ??= createConnectorVerify({
      configuration: ports.configuration,
      chatGptRoute: ports.chatGptRoute,
      secureMcpConnectorRuntime: state.runtime.get,
      desktopGoCore: ports.desktopGoCore,
      window: ports.window,
      selectedTaskId: ports.selectedTaskId,
      desktopAdmission,
      buildIdentity,
      runtimeEnvironment: ports.runtimeEnvironment,
      randomUUID,
      configurationFailure,
      embeddedBrowserEnabled,
      chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
      showMessageBox: ports.showMessageBox,
      connectorCheck,
      connectorConnection: supervisor.connectorConnection,
      currentConnectionStatus: supervisor.currentConnectionStatus,
      connectorVerificationProof,
      confirmSeparateAppVerificationAttempt,
      prepareConnectorCheckDocument,
      waitForConnectorAppReceipt,
    }));
  }
  let connectorVerifyCache: ReturnType<typeof createConnectorVerify> | null =
    null;

  return {
    ...supervisor,
    lifetime,
    verifySecureMcpApp,
    commands: connectorCommands,
    check: connectorCheck,
  };
}
