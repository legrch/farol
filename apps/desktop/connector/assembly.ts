import type { BrowserWindow, MessageBoxOptions, PowerMonitor } from "electron";
import { randomUUID } from "node:crypto";
import type { AuthorityTransitionReservation } from "../host/transition";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import {
  confirmSeparateAppVerificationAttempt,
  connectorAppVerificationAttemptExists,
  prepareConnectorAppVerificationAttempt,
} from "./attempt";
import { waitForConnectorAppReceipt } from "./wait";
import { connectorVerificationProof } from "./proof";
import type { ProductConfigurationService } from "../configuration/product";
import type { SummaryFenceRecovery } from "../recovery/fence";
import type {
  ProductConfigurationResult,
  SeparateAppVerificationScope,
} from "../../../src/pkg/product-settings/contract";
import { prepareConnectorCheckDocument } from "../bridge/readiness";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import type { connectorCells } from "../host/state";
import type { OperationsStore } from "../operations/store";
import type { createInstalledUpdateHost } from "../update/host";
import { createConnectorCheck } from "./check";
import { createConnectorStart, reportConnectorTransport } from "./start";
import {
  createConnectorStop,
  type ConnectorStopPorts,
  type StopLifecycle,
} from "./stop";
import { connectorSupervisor } from "./supervisor";
import { createConnectorVerify } from "./verify";

// The connector host: supervision, start, stop, the attachment check and the
// app verification of the one Secure MCP connector. Supervision is built with
// the assembly; each of the others is built once, on first use. Main keeps
// every owner; what it declares after this call arrives as a function. The
// concrete module lifecycle and receipt store are lent, because application
// code does not import a module's internals.

/** What this host and its consumers call on the private lifecycle. */
type ConnectorLifecycle = StopLifecycle &
  Readonly<{
    prepare: (launchContractSha256: string) => Promise<void>;
    hasUnconfirmedStop: () => Promise<boolean>;
    confirmedOriginalStop: () => Readonly<{
      lifecycleId: string;
      stopRevision: string;
      preparationRevision: string;
    }> | null;
  }>;

/** The assembled host, as the configuration assembly takes it. */
export type ConnectorHost = ReturnType<
  typeof assembleConnector<ConnectorLifecycle>
>;

export type ConnectorAssemblyPorts<L extends ConnectorLifecycle> = Readonly<{
  state: ReturnType<typeof connectorCells>;
  configuration: () => ProductConfigurationService | null;
  desktopGoCore: () => DesktopGoCore | null;
  window: () => BrowserWindow | null;
  selectedTaskId: () => string;
  chatGptRoute: () => ChatGptRoute | null;
  liveTaskRoutes: () => Map<string, ChatGptRoute>;
  summaryFenceRecovery: () => SummaryFenceRecovery | null;
  installedUpdates: () => ReturnType<typeof createInstalledUpdateHost>;
  savedChatBridge: () => ConnectorStopPorts<L>["saved"];
  powerMonitor: () => Pick<PowerMonitor, "on" | "removeListener">;
  desktopAdmission: DesktopAdmission;
  authorityTransitions: AuthorityTransitionReservation;
  buildIdentity: Readonly<{ buildId: string }>;
  directory: string;
  runtimeEnvironment: string;
  isolatedE2EHome: string | undefined;
  statePaths: () => Readonly<{ secureMcpLaunch: string }>;
  operationsStore: () => OperationsStore;
  codexAgentOperationActive: () => boolean;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
    connectorAttempt?: Extract<
      ProductConfigurationResult,
      { ok: false }
    >["connectorAttempt"],
  ) => ProductConfigurationResult;
  transitionRefusal: () => ProductConfigurationResult;
  e2eTunnelClientExecutable: () => string | "invalid" | undefined;
  verifyTunnelClientExecutable: (
    executablePath: string,
  ) => Promise<ProductConfigurationResult>;
  embeddedBrowserEnabled: () => boolean;
  chatGptTaskAdmissionReady: () => boolean;
  showMessageBox: (
    window: BrowserWindow,
    options: MessageBoxOptions,
  ) => Promise<Readonly<{ response: number }>>;
  createLifecycle: (secureMcpLaunch: string) => L;
  clearConnectorVerificationReceipt: (root: string) => Promise<void>;
}>;

export function assembleConnector<L extends ConnectorLifecycle>(
  ports: ConnectorAssemblyPorts<L>,
) {
  const { state, desktopAdmission, authorityTransitions, buildIdentity } =
    ports;
  const { configurationFailure, transitionRefusal, statePaths } = ports;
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
    reserveConnectorTask: () =>
      desktopAdmission.reserveAdmitted("connector-task"),
    connectorTaskAdmissionPurpose: () =>
      desktopAdmission.connectorTaskAdmissionPurpose,
    connectorStartInFlight: state.startInFlight.get,
    configurationRequests: () => desktopAdmission.configurationRequests,
    summaryFenceRecovery: ports.summaryFenceRecovery,
    workspaceMutationAdmission: () =>
      desktopAdmission.occupied("workspace-mutation"),
    codexAgentOperationActive: ports.codexAgentOperationActive,
    authorityTransitions: () => authorityTransitions,
    operationsStore,
    buildId: buildIdentity.buildId,
    isolatedE2EHome: ports.isolatedE2EHome,
    powerMonitor: ports.powerMonitor,
    computerMcpLifecycle,
    stopAndConfirmComputerMcp,
    observeConnectorStart: (work) =>
      connectorStart().observeConnectorStart(work),
    startAdmittedSecureMcpConnector: (...args) =>
      connectorStart().startAdmittedSecureMcpConnector(...args),
    recordConnectorRuntime: (...args) =>
      connectorStart().recordConnectorRuntime(...args),
    reportConnectorTransport,
    transitionRefusal,
    configurationFailure,
  });

  function computerMcpLifecycle(): L {
    return connectorStop().computerMcpLifecycle();
  }

  async function stopAndConfirmComputerMcp(
    ...args: Parameters<
      ReturnType<typeof connectorStop>["stopAndConfirmComputerMcp"]
    >
  ): Promise<void> {
    return connectorStop().stopAndConfirmComputerMcp(...args);
  }

  function verifySecureMcpApp(
    separate?: SeparateAppVerificationScope,
  ): Promise<ProductConfigurationResult> {
    return connectorVerify().verifySecureMcpApp(separate);
  }

  // Go confirms the saved file; without its runtime it is not trusted.
  async function verifySelectedTunnelClient(
    selection: Readonly<{ executablePath: string; executableSha256: string }>,
  ): Promise<void> {
    const runtime = state.runtime.get();
    if (!runtime) throw new Error("TUNNEL_CLIENT_EXECUTABLE_UNSAFE");
    await runtime.verify(selection);
  }

  function connectorStart() {
    return (connectorStartCache ??= createConnectorStart({
      configuration: ports.configuration,
      connectorCredentialStore: state.credentialStore.get,
      secureMcpConnectorRuntime: state.runtime.get,
      desktopGoCore: ports.desktopGoCore,
      summaryFenceRecovery: ports.summaryFenceRecovery,
      connectorStartCancellation: state.startCancellation.get,
      setConnectorStartCancellation: state.startCancellation.set,
      setConnectorStartInFlight: state.startInFlight.set,
      desktopAdmission,
      authorityTransitions,
      buildIdentity,
      randomUUID,
      directory: ports.directory,
      installedUpdates: ports.installedUpdates(),
      operationsStore,
      statePaths,
      configurationFailure,
      transitionRefusal,
      stopAndConfirmComputerMcp,
      computerMcpLifecycle,
      e2eTunnelClientExecutable: ports.e2eTunnelClientExecutable,
      verifyTunnelClientExecutable: ports.verifyTunnelClientExecutable,
      verifySelectedTunnelClient,
      clearConnectorVerificationReceipt:
        ports.clearConnectorVerificationReceipt,
      connectorAttemptGeneration: supervisor.connectorAttemptGeneration,
    }));
  }
  let connectorStartCache: ReturnType<typeof createConnectorStart> | null =
    null;

  function connectorStop() {
    return (connectorStopCache ??= createConnectorStop({
      secureMcpConnectorRuntime: state.runtime.get,
      desktopGoCore: ports.desktopGoCore,
      saved: ports.savedChatBridge(),
      operationsStore,
      statePaths,
      createLifecycle: ports.createLifecycle,
    }));
  }
  let connectorStopCache: ReturnType<typeof createConnectorStop<L>> | null =
    null;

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
      statePaths,
      configurationFailure,
      embeddedBrowserEnabled,
      connectorAppVerificationAttemptExists,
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
      statePaths,
      configurationFailure,
      embeddedBrowserEnabled,
      chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
      showMessageBox: ports.showMessageBox,
      connectorCheck,
      connectorConnection: supervisor.connectorConnection,
      currentConnectionStatus: supervisor.currentConnectionStatus,
      connectorVerificationProof,
      connectorAppVerificationAttemptExists,
      confirmSeparateAppVerificationAttempt,
      prepareConnectorAppVerificationAttempt,
      prepareConnectorCheckDocument,
      waitForConnectorAppReceipt,
    }));
  }
  let connectorVerifyCache: ReturnType<typeof createConnectorVerify> | null =
    null;

  return {
    ...supervisor,
    computerMcpLifecycle,
    stopAndConfirmComputerMcp,
    verifySecureMcpApp,
    start: connectorStart,
    check: connectorCheck,
  };
}
