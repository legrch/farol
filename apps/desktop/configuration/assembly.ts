import { chmod, lstat, mkdtemp, realpath, rm } from "node:fs/promises";
import { captureChatStartupProfile } from "../chat/startup";
import { AccountObservationConfirmation } from "../chat/confirmation";
import { ReadAccountConfirmation } from "../chat/verification";
import type { BrowserWindow } from "electron";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import type { ProductConfigurationService } from "./product";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import type { DesktopAuthority } from "../host/authority";
import { changesComputerAuthority, type AuthorityCommands } from "./authority";
import type { desktopStatePaths } from "../host/paths";
import type { OperationsStore } from "../operations/store";
import { ReadConversationClient } from "../bridge/conversation";
import { connectorAppBindingCurrent } from "../connector/check";
import type { ConnectorHost } from "../connector/assembly";
import { ConnectorSetupReplies } from "../connector/setup";
import type { connectorCells } from "../host/state";
import type { recoveryCells, signInCells } from "../host/state";
import { runCodexChatGptHostRoute } from "../provider/route";
import { recordedCodexProbe } from "../operations/codex";
import { probeCodexHost } from "../provider/probe";
import { runCodexNativeAgentCheck } from "../../../src/apps/desktop/codex-native-agent-check";
import { CodexAgentWorkspaceProbe } from "../task/probe";
import { launchCodexAppServer } from "../provider/process";
import { answeredCommands } from "../connector/launch";
import { createConnectorStops } from "../connector/stops";
import { createConfigurationReplyFault } from "./fault";
import { currentConnectorAttachment } from "../connector/wait";
import { discoverExecutables } from "../host/discovery";
import {
  applyFarolModelConfigBlock,
  applyFarolModelProviderSelection,
  previewFarolModelConfigBlock,
  previewFarolModelProviderSelection,
  rollbackFarolModelConfigBlock,
  rollbackFarolModelProviderSelection,
} from "../model/block";
import { runRouteBHostCheck } from "../runtime/check";
import { ROUTE_B_MODEL } from "../runtime/route";
import { computerConnectorAdmission } from "../recovery/fence";
import { channels } from "../../../src/pkg/ipc/channels";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import { selectedConnectorApp } from "../../../src/pkg/product-settings/connector-app-selection";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import { connectorWorkspaceSelection } from "../../../src/pkg/product-settings/choice";
import { createConfigurationChatgpt } from "./chatgpt";
import { createConfigurationComputer } from "./computer";
import { createConfigurationConnector } from "./connector";
import { createConfigurationDeep } from "./deep";
import { createConfigurationDispatch } from "./dispatch";
import { createFolderCommands, type FolderCommandPorts } from "./folder";
import { createConfigurationHost } from "./host";
import { createConfigurationModel } from "./model";
import { createConfigurationObserved } from "./observed";
import { createConfigurationRequest } from "./request";
import { createConfigurationSupport } from "./support";

// The configuration host: the product command pipeline and every command
// family behind it. Each part is built once, on first use; only the E2E reply
// fault and the setup replies exist from the start. Main keeps every owner and
// lends its `let`s as getters and setters, and the concrete module classes,
// which application code does not import.

type PortsOf<Factory extends (ports: never) => unknown> =
  Parameters<Factory>[0];

type Chatgpt = PortsOf<typeof createConfigurationChatgpt>;
type Computer = PortsOf<typeof createConfigurationComputer>;
type Connector = PortsOf<typeof createConfigurationConnector>;
type Deep = PortsOf<typeof createConfigurationDeep>;
type Host = PortsOf<typeof createConfigurationHost>;
type Model = PortsOf<typeof createConfigurationModel>;
type Observed = PortsOf<typeof createConfigurationObserved>;
type Support = PortsOf<typeof createConfigurationSupport>;

type Constants = { SIGN_IN_WINDOW_TITLE: string };

export type ConfigurationAssemblyPorts = Readonly<
  Constants &
    Pick<
      Chatgpt,
      | "chatGptE2eOrigin"
      | "goChatStartupProfile"
      | "setDirectChatStart"
      | "setGoReadonlyConversation"
      | "setPendingChatGptReadonlyTask"
      | "setPendingChatGptAttachmentTask"
      | "chatGptSignInBlocked"
      | "readonlyAccountConfirmations"
      | "applyLayout"
      | "chatGptConversationContinuity"
      | "retainChatGptConversation"
      | "chatGptJournalObservation"
      | "chatGptAppPreSubmitObservation"
      | "chatGptAttachmentTaskPreview"
      | "chatGptReadonlyTaskPreview"
      | "discardPreparedReadonlyTask"
      | "readonlyAccountCurrent"
      | "selectedChatGptAttachmentPaths"
      | "operationLedger"
      | "preparedTasks"
      | "retainedConversation"
    > &
    Pick<
      Computer,
      | "verifiedProductWorkspace"
      | "compiledGoCore"
      | "verificationWorkspaceAction"
      | "workspaceCommandFailure"
    > &
    Pick<
      FolderCommandPorts,
      | "selectedWorkspace"
      | "pickedWorkspaceFile"
      | "getPreviewedEdit"
      | "setPreviewedEdit"
    > &
    Pick<Chatgpt, "selectedWorkspaceFile" | "workspaceReadFailure"> &
    Pick<
      Host,
      | "activeCodexAgentCheck"
      | "setActiveCodexAgentCheck"
      | "activeProductAgentSession"
      | "pendingProductAgentTaskId"
      | "hostCheckClients"
      | "selectedCodexExecutable"
      | "e2eCodexExecutable"
      | "verifyCodexExecutable"
      | "reverifyDiscoveredCandidate"
      | "codexHostRuntimeRoot"
      | "codexHostProcessHomePath"
      | "codexHostHomeOption"
      | "codexAgentCheckWorkspace"
      | "tempPath"
      | "SharedCodexProxyHost"
      | "ReadCodexModelCatalogue"
      | "PhysicalCodexHandoffAuthority"
      | "exactProject"
      | "CodexNativeAgentHost"
      | "PrivateAssignmentStore"
      | "writeStderr"
    > &
    Pick<
      Connector,
      | "selectedTunnelClientExecutable"
      | "e2eTunnelClientExecutable"
      | "verifyTunnelClientExecutable"
      | "directory"
    > &
    Pick<
      Model,
      | "modelLifecycle"
      | "farolModelProviderSpec"
      | "farolModelCodexConfigPath"
      | "farolModelCodexHostPresence"
    > &
    Pick<
      Support,
      | "selectedSupportExportTarget"
      | "productTasksState"
      | "runtime"
      | "runtimeState"
      | "productAgentCapabilityAvailable"
      | "taskSurfaceFailures"
      | "openExternal"
    > &
    Pick<Deep, "section" | "shellOverlay" | "currentSurfaceLayout"> &
    Pick<
      Observed,
      | "deepTestAcknowledgements"
      | "deepTestRequests"
      | "readonlyAccountCommands"
      | "lostChat"
    > & {
      /** The connector host this one drives; see connector/assembly. */
      connector: ConnectorHost;
      connectorState: ReturnType<typeof connectorCells>;
      desktopAuthority: DesktopAuthority;
      authorityCommands: AuthorityCommands;
      recovery: ReturnType<typeof recoveryCells>;
      signIn: ReturnType<typeof signInCells>;
      env: NodeJS.ProcessEnv;
      configuration: () => ProductConfigurationService | null;
      desktopGoCore: () => DesktopGoCore | null;
      supportWithoutCore: Support["supportWithoutCore"];
      supportHostFacts: Support["hostFacts"];
      window: () => BrowserWindow | null;
      chatGptRoute: () => ChatGptRoute | null;
      directChatStart: () => ReturnType<Chatgpt["directChatStart"]>;
      goReadonlyConversation: () => ReturnType<
        Chatgpt["goReadonlyConversation"]
      >;
      pendingChatGptReadonlyTask: () => ReturnType<
        Chatgpt["pendingChatGptReadonlyTask"]
      >;
      pendingChatGptAttachmentTask: () => ReturnType<
        Chatgpt["pendingChatGptAttachmentTask"]
      >;
      selectedTaskId: () => string;
      browserHomeSurfaceOpen: () => boolean;
      setBrowserHomeSurfaceOpen: (value: boolean) => void;
      summaryFenceRecovery: () => ReturnType<Deep["summaryFenceRecovery"]>;
      routeBRuntime: () => ReturnType<Host["routeBRuntime"]> &
        ReturnType<Support["routeBRuntime"]>;
      desktopAdmission: DesktopAdmission;
      liveTaskRoutes: Map<string, ChatGptRoute>;
      buildIdentity: Chatgpt["buildIdentity"] &
        ReturnType<Host["buildIdentity"]> &
        Support["buildIdentity"];
      runtimeEnvironment: Chatgpt["runtimeEnvironment"];
      activeDesktopIdentity: Chatgpt["activeDesktopIdentity"];
      operationsStore: () => OperationsStore;
      statePaths: () => ReturnType<typeof desktopStatePaths>;
      configurationFailure: (
        code: Extract<ProductConfigurationResult, { ok: false }>["error"],
        connectorAttempt?: Extract<
          ProductConfigurationResult,
          { ok: false }
        >["connectorAttempt"],
      ) => ProductConfigurationResult;
      codexAgentOperationActive: () => boolean;
      chatGptTaskAdmissionReady: () => boolean;
      embeddedBrowserEnabled: () => boolean;
      chatGptConversationAdmissionFailure: () => ProductConfigurationResult | null;
    }
>;

export function assembleConfiguration(ports: ConfigurationAssemblyPorts) {
  const { connector, connectorState, recovery, signIn } = ports;
  const { configuration, desktopGoCore, configurationFailure } = ports;
  const { desktopAdmission, operationsStore, statePaths } = ports;
  const secureMcpConnectorRuntime = connectorState.runtime.get;
  const connectorStartInFlight = connectorState.startInFlight.get;
  const buildIdentity = () => ports.buildIdentity;

  // The E2E reply fault: one process-wide budget of dropped replies, built once
  // from the environment and lent to the dispatch by reference.
  const configurationReplyFault = createConfigurationReplyFault(ports.env);
  const connectorSetupReplies = new ConnectorSetupReplies();

  // Once a command was answered Go looks again, and over an unknown file mark
  // the reply says what Go does about it.
  const around = answeredCommands(() => desktopGoCore()?.connection ?? null);
  const connectorStops = createConnectorStops(
    changesComputerAuthority,
    desktopGoCore,
  );
  function configureProduct(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    return around(() =>
      connectorStops.around(value, () =>
        configurationDispatch().configureProduct(value),
      ),
    );
  }

  function configurationRequest() {
    return (configurationRequestCache ??= createConfigurationRequest({
      configuration,
      desktopAdmission,
      configurationFailure,
      configureAdmittedProduct,
      deliverConfigurationReply,
    }));
  }
  let configurationRequestCache: ReturnType<
    typeof createConfigurationRequest
  > | null = null;

  function folderCommands() {
    return (folderCommandsCache ??= createFolderCommands({
      configuration,
      configurationFailure,
      folderLink: () => desktopGoCore()?.documents ?? null,
      authority: ports.desktopAuthority,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      desktopAdmission,
      runtime: ports.runtime,
      selectedWorkspace: ports.selectedWorkspace,
      pickedWorkspaceFile: ports.pickedWorkspaceFile,
      getPreviewedEdit: ports.getPreviewedEdit,
      setPreviewedEdit: ports.setPreviewedEdit,
    }));
  }
  let folderCommandsCache: ReturnType<typeof createFolderCommands> | null =
    null;

  function configurationComputer() {
    return (configurationComputerCache ??= createConfigurationComputer({
      configuration,
      configurationFailure,
      folders: folderCommands(),
      authority: ports.authorityCommands,
      verifiedProductWorkspace: ports.verifiedProductWorkspace,
      compiledGoCore: ports.compiledGoCore,
      verificationWorkspaceAction: ports.verificationWorkspaceAction,
      workspaceCommandFailure: ports.workspaceCommandFailure,
    }));
  }
  let configurationComputerCache: ReturnType<
    typeof createConfigurationComputer
  > | null = null;

  function configurationConnector() {
    return (configurationConnectorCache ??= createConfigurationConnector({
      authority: ports.desktopAuthority,
      connectorCommands: connector.commands,
      deliverConfigurationReply,
      configuration,
      secureMcpConnectorRuntime,
      desktopGoCore,
      buildIdentity,
      desktopAdmission,
      configurationFailure,
      selectedTunnelClientExecutable: ports.selectedTunnelClientExecutable,
      e2eTunnelClientExecutable: ports.e2eTunnelClientExecutable,
      directory: ports.directory,
      verifyTunnelClientExecutable: ports.verifyTunnelClientExecutable,
      checkSecureMcpAttachment: (...args) =>
        connector.check().checkSecureMcpAttachment(...args),
      verifySecureMcpApp: connector.verifySecureMcpApp,
      observedConnectorHealth: connector.observedConnectorHealth,
      // The retained recovery changed or was dropped: the window re-reads it.
      credentialRecoveryChanged: () => {
        const window = ports.window();
        if (window && !window.isDestroyed())
          window.webContents.send(channels.configurationChanged);
      },
    }));
  }
  let configurationConnectorCache: ReturnType<
    typeof createConfigurationConnector
  > | null = null;

  const connectorRunning = () =>
    secureMcpConnectorRuntime()?.isRunning() === true;
  // From its start on a connector serves the publication it began with. A start
  // of this window is in flight; one that Go runs by itself is seen.
  const connectorServing = () =>
    connectorRunning() ||
    connectorStartInFlight() !== null ||
    desktopGoCore()?.connection.seen?.starting === true;

  function configurationHost() {
    return (configurationHostCache ??= createConfigurationHost({
      configuration,
      desktopGoCore,
      compiledGoCore: ports.compiledGoCore,
      routeBRuntime: ports.routeBRuntime,
      activeCodexAgentCheck: ports.activeCodexAgentCheck,
      setActiveCodexAgentCheck: ports.setActiveCodexAgentCheck,
      activeProductAgentSession: ports.activeProductAgentSession,
      pendingProductAgentTaskId: ports.pendingProductAgentTaskId,
      hostCheckClients: ports.hostCheckClients,
      buildIdentity,
      desktopAdmission,
      authority: ports.desktopAuthority,
      authorityCommands: ports.authorityCommands,
      connectorRunning,
      configurationFailure,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      selectedCodexExecutable: ports.selectedCodexExecutable,
      e2eCodexExecutable: ports.e2eCodexExecutable,
      verifyCodexExecutable: ports.verifyCodexExecutable,
      reverifyDiscoveredCandidate: ports.reverifyDiscoveredCandidate,
      discoverExecutables,
      probeCodexHost: recordedCodexProbe(operationsStore, probeCodexHost),
      statePaths,
      chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
      runRouteBHostCheck,
      runCodexChatGptHostRoute,
      runCodexNativeAgentCheck,
      launchCodexAppServer,
      codexHostRuntimeRoot: ports.codexHostRuntimeRoot,
      codexHostProcessHomePath: ports.codexHostProcessHomePath,
      codexHostHomeOption: ports.codexHostHomeOption,
      codexAgentCheckWorkspace: ports.codexAgentCheckWorkspace,
      tempPath: ports.tempPath,
      ROUTE_B_MODEL,
      SharedCodexProxyHost: ports.SharedCodexProxyHost,
      ReadCodexModelCatalogue: ports.ReadCodexModelCatalogue,
      PhysicalCodexHandoffAuthority: ports.PhysicalCodexHandoffAuthority,
      exactProject: ports.exactProject,
      CodexNativeAgentHost: ports.CodexNativeAgentHost,
      CodexAgentWorkspaceProbe,
      PrivateAssignmentStore: ports.PrivateAssignmentStore,
      fileSystem: { chmod, lstat, mkdtemp, realpath, rm },
      writeStderr: ports.writeStderr,
    }));
  }
  let configurationHostCache: ReturnType<
    typeof createConfigurationHost
  > | null = null;

  function configurationModel() {
    return (configurationModelCache ??= createConfigurationModel({
      configuration,
      modelLifecycle: ports.modelLifecycle,
      configurationFailure,
      farolModelProviderSpec: ports.farolModelProviderSpec,
      farolModelCodexConfigPath: ports.farolModelCodexConfigPath,
      farolModelCodexHostPresence: ports.farolModelCodexHostPresence,
      previewFarolModelConfigBlock,
      previewFarolModelProviderSelection,
      applyFarolModelConfigBlock,
      applyFarolModelProviderSelection,
      rollbackFarolModelConfigBlock,
      rollbackFarolModelProviderSelection,
    }));
  }
  let configurationModelCache: ReturnType<
    typeof createConfigurationModel
  > | null = null;

  function configurationSupport() {
    return (configurationSupportCache ??= createConfigurationSupport({
      configuration,
      configurationFailure,
      openExternal: ports.openExternal,
      selectedSupportExportTarget: ports.selectedSupportExportTarget,
      productTasksState: ports.productTasksState,
      operationsStore,
      desktopGoCore,
      supportWithoutCore: ports.supportWithoutCore,
      hostFacts: ports.supportHostFacts,
      buildIdentity: ports.buildIdentity,
      runtimeState: ports.runtimeState,
      runtime: ports.runtime,
      productAgentCapabilityAvailable: ports.productAgentCapabilityAvailable,
      routeBRuntime: ports.routeBRuntime,
      taskSurfaceFailures: ports.taskSurfaceFailures,
      chatGptRoute: ports.chatGptRoute,
      setupSignInCheck: signIn.check.get,
      desktopAdmission,
      authorityChanging: ports.desktopAuthority.changing,
    }));
  }
  let configurationSupportCache: ReturnType<
    typeof createConfigurationSupport
  > | null = null;

  function configurationDeep() {
    return (configurationDeepCache ??= createConfigurationDeep({
      authority: ports.desktopAuthority,
      configuration,
      desktopGoCore,
      secureMcpConnectorRuntime,
      chatGptRoute: ports.chatGptRoute,
      liveTaskRoutes: ports.liveTaskRoutes,
      selectedTaskId: ports.selectedTaskId,
      section: ports.section,
      shellOverlay: ports.shellOverlay,
      browserHomeSurfaceOpen: ports.browserHomeSurfaceOpen,
      setBrowserHomeSurfaceOpen: ports.setBrowserHomeSurfaceOpen,
      deepTestRecoveryReady: recovery.deepTestsReady.get,
      setDeepTestRecoveryReady: recovery.deepTestsReady.set,
      recoverableDeepTests: recovery.deepTests.get,
      setRecoverableDeepTests: recovery.deepTests.set,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      pendingChatGptAttachmentTask: ports.pendingChatGptAttachmentTask,
      recoverableChatGptTask: recovery.task.get,
      connectorStartInFlight,
      summaryFenceRecovery: ports.summaryFenceRecovery,
      desktopAdmission,
      operationLedger: ports.operationLedger,
      buildIdentity: ports.buildIdentity,
      configurationFailure,
      chatGptConversationAdmissionFailure:
        ports.chatGptConversationAdmissionFailure,
      currentSurfaceLayout: ports.currentSurfaceLayout,
      connectorRuntimeUncertain,
      computerConnectorAdmission,
      currentConnectorAttachment,
      selectedConnectorApp,
      connectorWorkspaceSelection,
      connectorAppBindingCurrent,
    }));
  }
  let configurationDeepCache: ReturnType<
    typeof createConfigurationDeep
  > | null = null;

  function configurationChatgpt() {
    return (configurationChatgptCache ??= createConfigurationChatgpt({
      configuration,
      chatGptRoute: ports.chatGptRoute,
      connectorServing,
      chatGptE2eOrigin: ports.chatGptE2eOrigin,
      desktopGoCore,
      goChatStartupProfile: ports.goChatStartupProfile,
      directChatStart: ports.directChatStart,
      setDirectChatStart: ports.setDirectChatStart,
      goReadonlyConversation: ports.goReadonlyConversation,
      setGoReadonlyConversation: ports.setGoReadonlyConversation,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      setPendingChatGptReadonlyTask: ports.setPendingChatGptReadonlyTask,
      pendingChatGptAttachmentTask: ports.pendingChatGptAttachmentTask,
      setPendingChatGptAttachmentTask: ports.setPendingChatGptAttachmentTask,
      recoverableChatGptTask: recovery.task.get,
      setRecoverableChatGptTask: recovery.task.set,
      recoverableChatGptObservationPersisted: recovery.observationPersisted.get,
      setRecoverableChatGptObservationPersisted:
        recovery.observationPersisted.set,
      retainedConversation: ports.retainedConversation,
      operationLedger: ports.operationLedger,
      preparedTasks: ports.preparedTasks,
      chatGptSignInGeneration: signIn.generation.get,
      setChatGptSignInGeneration: signIn.generation.set,
      chatGptSignInOpenGeneration: signIn.openGeneration.get,
      setChatGptSignInOpenGeneration: signIn.openGeneration.set,
      setChatGptSignInOutcome: signIn.outcome.set,
      selectedTaskId: ports.selectedTaskId,
      browserHomeSurfaceOpen: ports.browserHomeSurfaceOpen,
      setBrowserHomeSurfaceOpen: ports.setBrowserHomeSurfaceOpen,
      setSetupSignInCheck: signIn.check.set,
      desktopAdmission,
      chatGptSignInBlocked: ports.chatGptSignInBlocked,
      liveTaskRoutes: ports.liveTaskRoutes,
      readonlyAccountConfirmations: ports.readonlyAccountConfirmations,
      buildIdentity: ports.buildIdentity,
      activeDesktopIdentity: ports.activeDesktopIdentity,
      runtimeEnvironment: ports.runtimeEnvironment,
      SIGN_IN_WINDOW_TITLE: ports.SIGN_IN_WINDOW_TITLE,
      configurationFailure,
      embeddedBrowserEnabled: ports.embeddedBrowserEnabled,
      applyLayout: ports.applyLayout,
      chatGptConversationContinuity: ports.chatGptConversationContinuity,
      chatGptConversationAdmissionFailure:
        ports.chatGptConversationAdmissionFailure,
      retainChatGptConversation: ports.retainChatGptConversation,
      chatGptJournalObservation: ports.chatGptJournalObservation,
      chatGptAppPreSubmitObservation: ports.chatGptAppPreSubmitObservation,
      chatGptAttachmentTaskPreview: ports.chatGptAttachmentTaskPreview,
      chatGptReadonlyTaskPreview: ports.chatGptReadonlyTaskPreview,
      discardPreparedReadonlyTask: ports.discardPreparedReadonlyTask,
      readonlyAccountCurrent: ports.readonlyAccountCurrent,
      selectedChatGptAttachmentPaths: ports.selectedChatGptAttachmentPaths,
      selectedWorkspaceFile: ports.selectedWorkspaceFile,
      workspaceReadFailure: ports.workspaceReadFailure,
      captureChatStartupProfile,
      ReadConversationClient,
      AccountObservationConfirmation,
      ReadAccountConfirmation,
    }));
  }
  let configurationChatgptCache: ReturnType<
    typeof createConfigurationChatgpt
  > | null = null;

  function configurationObserved() {
    return (configurationObservedCache ??= createConfigurationObserved({
      deepTestAcknowledgements: ports.deepTestAcknowledgements,
      deepTestRequests: ports.deepTestRequests,
      configureNewProductRequest,
      configurationFailure,
      cancelStartupConnectorResume: () => {
        connectorState.startupResumeCancelled.set(true);
      },
      connectorSetupReplies,
      configureSaveAndConnect: (command) =>
        configurationConnector().configureSaveAndConnect(command),
      connectorSetupRefusal: (command, code) =>
        configurationConnector().connectorSetupRefusal(command, code),
      directChatStart: ports.directChatStart,
      goReadonlyConversation: ports.goReadonlyConversation,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      readonlyAccountCommands: ports.readonlyAccountCommands,
      lostChat: ports.lostChat,
    }));
  }
  let configurationObservedCache: ReturnType<
    typeof createConfigurationObserved
  > | null = null;

  async function configureNewProductRequest(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    return configurationRequest().configureNewProductRequest(value);
  }

  function deliverConfigurationReply(
    commandKind: string,
    result: ProductConfigurationResult,
  ): ProductConfigurationResult | Promise<ProductConfigurationResult> {
    return configurationDispatch().deliverConfigurationReply(
      commandKind,
      result,
    );
  }

  async function configureAdmittedProduct(
    command: ProductConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    return configurationDispatch().configureAdmittedProduct(command);
  }

  function configurationDispatch() {
    return (configurationDispatchCache ??= createConfigurationDispatch({
      configuration,
      configurationFailure,
      configureProductObserved: (value) =>
        configurationObserved().configureProductObserved(value),
      operationsStore,
      configurationReplyFault,
      connectorCheck: () => connector.check(),
      configurationDeep: () => configurationDeep(),
      configurationComputer: () => configurationComputer(),
      configurationChatgpt: () => configurationChatgpt(),
      configurationSupport: () => configurationSupport(),
      configurationConnector: () => configurationConnector(),
      configurationHost: () => configurationHost(),
      configurationModel: () => configurationModel(),
    }));
  }
  let configurationDispatchCache: ReturnType<
    typeof createConfigurationDispatch
  > | null = null;

  return {
    configureProduct,
    /** What the restart of a lost engine asks before the connector resumes. */
    connectorStops,
    /** Read by the bootstrap: nothing is retained before the owner exists. */
    credentialRecovery: () =>
      configurationConnectorCache?.credentialRecovery() ?? null,
  };
}
