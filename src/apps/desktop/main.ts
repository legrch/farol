import "../../../apps/desktop/bridge/e2e-window-bootstrap.ts";
import { e2eDrainedExitObservation } from "../../../apps/desktop/bridge/e2e-window-bootstrap.ts";
import {
  createInstalledUpdateHost,
  withInstalledStartupFence,
} from "../../../apps/desktop/update/host";
import { createUpdateDockAttention } from "../../../apps/desktop/update/attention";
import { createStartup } from "../../../apps/desktop/host/startup";
import { connectGoSettings } from "../../../apps/desktop/core/settings";
import { createUpdateRelaunchObserver } from "../../../apps/desktop/update/relaunch";
import { createStartupStage } from "../../../apps/desktop/runtime/stage";
import type { RuntimeReady } from "../../../apps/desktop/runtime/ready";
import { controlSchema } from "../../../apps/desktop/shell/control";
import {
  nameDesktopApplication,
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "../../../apps/desktop/host/environment";
import { selectChatGptHome } from "../../../apps/desktop/chat/home";
import { chatStartupProfile } from "../../../apps/desktop/chat/profile";
import { cleanupAttachmentStaging } from "../../../apps/desktop/chat/staging";
import {
  recoverChatGptConversation,
  recoverChatGptTaskJournal,
  recoverDeepTests,
} from "../../../apps/desktop/chat/recover";
import {
  createModelEndpoint,
  startModelEndpoint,
} from "../../../apps/desktop/runtime/endpoint";
import { admissionLease } from "../../../apps/desktop/host/lease";
import { createConfigurationService } from "../../../apps/desktop/configuration/service";
import { UPDATE_IDLE_CHECK_MS } from "../../modules/release/app/installed-updater";
import { DesktopAdmission } from "../../../apps/desktop/host/admission";
import { desktopWindowState } from "../../../apps/desktop/shell/state";
import { mainWindow } from "../../../apps/desktop/window/main";
import { taskSurfaces } from "../../../apps/desktop/window/surface";
import { guardDiagnosticPipes } from "./diagnostic-pipes";
import { openStartupSplash } from "./startup-splash";
import { preventEmbeddedWindowDrag } from "./embedded-web-drag";
import { refuseProfileNewerThanBuild } from "../../../apps/desktop/bridge/profile-storage";
import { prepareConnectorCheckDocument } from "../../../apps/desktop/bridge/connector-check-readiness";
import type { SeparateAppVerificationScope } from "../../pkg/product-settings/contract";
import {
  recordedModelTurn,
  recordedCompaction,
} from "../../../apps/desktop/operations/model-turn";
import type {
  ProcessAuditCollector,
  ProcessAuditObserver,
} from "../../../apps/desktop/operations/process-audit-collector";
import { startProcessAudit } from "../../../apps/desktop/operations/audit";

import { UPDATES_PANEL_SIZE } from "../../../apps/desktop/updates-panel";
import { connectorRuntimeUncertain } from "../../pkg/product-settings/connector-uncertainty";

import { connectorWorkspaceSelection } from "../../pkg/product-settings/connector-workspace-selection";
import { connectorVerificationProof } from "./connector-verification-proof";
import { ConnectorSetupReplies } from "../../../apps/desktop/connector-setup-host";
import {
  startDesktopGoCore,
  type DesktopGoCore,
} from "../../../apps/desktop/go-core-host";
import { readonlyAccountCurrent as readonlyAccountCurrentCheck } from "../../../apps/desktop/chat/current";
import {
  chatGptAdmissionReady,
  signInOutcomeRecorder,
} from "../../../apps/desktop/chat/outcome";
import { createShellChrome } from "../../../apps/desktop/shell/chrome";
import { menuBarAttached } from "../../../apps/desktop/shell/attached";
import { AcknowledgeAgentResult } from "../../modules/agent/app/service/acknowledge-agent-result";
import { CancelAgentAssignment } from "../../modules/agent/app/service/cancel-agent-assignment";
import { PrivateExecutionFence } from "../../modules/computer/infra/mcp/execution-fence";
import { assembleTasks } from "../../../apps/desktop/task/assembly";
import { assembleChatTasks } from "../../../apps/desktop/chat/assembly";
import { assemblePreviewRuntime } from "../../../apps/desktop/runtime/assembly";
import { assembleQuit } from "../../../apps/desktop/host/quit";
import {
  agentCells,
  chatTaskCells,
  quitCells,
  recoveryCells,
  taskCells,
  signInCells,
} from "../../../apps/desktop/host/state";
import {
  connectorAppBindingCurrent,
  createConnectorCheck,
} from "../../../apps/desktop/connector/check";
import {
  createConnectorStart,
  reportConnectorTransport,
} from "../../../apps/desktop/connector/start";
import { startConnectorResume } from "../../../apps/desktop/connector/resume";
import { createConnectorStop } from "../../../apps/desktop/connector/stop";
import { createConnectorVerify } from "../../../apps/desktop/connector/verify";
import { createShellWorkspace } from "../../../apps/desktop/shell/workspace";
import { createExecutableHost } from "../../../apps/desktop/host/executable";
import { connectorSupervisor } from "../../../apps/desktop/connector/supervisor";
import { createCoreReporters } from "../../../apps/desktop/core/report";
import { createCoreBrowser } from "../../../apps/desktop/core/browser";
import { startGoCore } from "../../../apps/desktop/core/start";
import { createDesktopChatBrowser } from "../../../apps/desktop/go-chat-host";
import { GoChatBrowserDriver } from "../../../apps/desktop/go-chat-browser";
import { captureChatStartupProfile } from "../../../apps/desktop/go-chat-startup-profile";
import { ReadConversationClient } from "../../../apps/desktop/bridge/read-conversation";
import { readChatHistoryView } from "../../../apps/desktop/chat-history-view";
import { runSelfTestCommand } from "../../../apps/desktop/self-test-ipc";
import { recoverDeepTestAttempts } from "./deep-test-recovery";
import { readRetiredRepliesView } from "../../../apps/desktop/retired-replies-view";
import { NativeViewVisibility } from "../../../apps/desktop/bridge/native-view-visibility";

import { ReadAccountConfirmation } from "../../../apps/desktop/read-account-confirmation";
import { AccountObservationConfirmation } from "../../../apps/desktop/account-observation-confirmation";
import { ReadAccountCommands } from "../../../apps/desktop/read-account-commands";
import { createMenuBar } from "./menu-bar";
import { createBridge } from "../../../apps/desktop/runtime/bridge";
import { assembleModelHost } from "../../../apps/desktop/model/assembly";
import { createRuntimeStatus } from "../../../apps/desktop/runtime/status";
import { createContextFixture } from "../../../apps/desktop/dev/fixture";
import { startupEntry } from "../../../apps/desktop/shell/entry";
import { startMenuBar } from "../../../apps/desktop/shell/menubar";
import { createIpc } from "../../../apps/desktop/shell/ipc";
import { createInstance } from "../../../apps/desktop/host/instance";
import { runPrimaryStartup } from "../../../apps/desktop/host/primary";
import { surfaceNavigation } from "../../../apps/desktop/shell/navigation";
import { promises as rawFs } from "original-fs";
import {
  announceDrainedQuit,
  createDesktopHelperLifetime,
} from "../../modules/release/infra/native/desktop-helper-lifetime";
import { publishManualInstallStartupProof } from "./manual-install-startup-proof";
import {
  createInstalledUpdateRuntime,
  waitForInstalledUpdateRelaunch,
} from "./installed-update-runtime";
import { InstalledUpdateCommandSchema } from "../../modules/release/contract/installed-update";
import { selectedConnectorApp } from "../../pkg/product-settings/connector-app-selection";
import { ReadCodexModelCatalogue } from "../../modules/chat/app/service/read-codex-model-catalogue";
import {
  app,
  BrowserWindow,
  dialog,
  ipcMain,
  Menu,
  nativeImage,
  powerMonitor,
  screen,
  session,
  shell,
  WebContentsView,
} from "electron";
import { chmod, lstat, mkdtemp, realpath, rm } from "node:fs/promises";
import { realpathSync } from "node:fs";
import type { LocalRuntimeLifetime } from "./local-runtime-lifetime";
import os from "node:os";
import { randomUUID } from "node:crypto";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { z } from "zod";
import { exactProject } from "../../modules/chat/app/service/persistent-codex-handoff";
import { PhysicalCodexHandoffAuthority } from "../../modules/chat/infra/native/physical-codex-handoff-authority";
import { SharedCodexProxyHost } from "../../modules/chat/infra/native/shared-codex-proxy-host";
import { PersistentChatGptHandoff } from "../../modules/chat/app/service/persistent-chatgpt-handoff";
import { PrivateSavedChatJournal } from "../../modules/chat/infra/repo/private-saved-chat-journal";
import { Sha256SavedChatDigester } from "../../modules/chat/infra/native/sha256-saved-chat-digester";
import { ClientEventSchema } from "../../modules/chat/contract/client-event";
import { buildHostCompactionHandoff } from "../../modules/chat/infra/client/host-compaction-codec";
import { journalUnderPromotionLease } from "./chatgpt-journal-lease";
import { workspaceDescriptor } from "./workspace-descriptor";
import { channels } from "../../pkg/ipc/channels";
import {
  defaultNavigationShortcuts,
  type NavigationShortcuts,
} from "../../pkg/ipc/navigation-shortcuts";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../pkg/product-settings/contract";
import {
  compactBrowserSelected,
  embeddedBrowserSelected,
} from "../../pkg/product-settings/browser-presentation";
import {
  type ShellOverlay,
  type SidebarMode,
  type SurfaceSection,
} from "../../pkg/ipc/shell-state";
import {
  containWindowOpenFailure,
  WindowOpenCoordinator,
  windowAllClosedAction,
} from "./lifecycle-policy";
import {
  foreignAcknowledgementCount,
  waitForInstanceAcknowledgement,
  writeInstanceAcknowledgement,
} from "./single-instance";
import { PrimaryStartup } from "./primary-startup";
import {
  currentConnectorAttachment,
  waitForConnectorAppReceipt,
} from "./connector-app-receipt-wait";
import {
  ProductConfigurationService,
  workspaceCheckEvidence,
} from "./product-configuration";
import { shellGeometry } from "./surface-layout";
import {
  NativeReadonlyWorkspace,
  SAFE_OPEN_HELPER,
} from "../../modules/computer/infra/native/native-readonly-workspace";
import { discoverWorkspaceGitMetadata } from "../../modules/computer/infra/native/native-verification-command";
import {
  CHATGPT_HOME,
  canonicalChatGptConversationUrl,
} from "./chatgpt-page-policy";
import { ChatGptRoute, ChatGptSignInBlockLedger } from "./chatgpt-route";
import { startSavedChatBridge } from "./saved-chat-bridge";
import { createVerificationWorkspaceAction } from "./verification";
import { startCodexCallerRelay } from "./codex-caller-relay";
import { configurationAdmission } from "./configuration-admission";
import { ownerComputerConsentDigest } from "../../modules/computer/infra/repo/owner-computer-consent";
import { clearAndConfirmOriginalConnectorVerificationReceipt } from "../../modules/computer/infra/mcp/connector-verification-receipt";
import { createConfigurationPipeline } from "../../../apps/desktop/configuration/pipeline";
import { createConfigurationObserved } from "../../../apps/desktop/configuration/observed";
import { createConfigurationDrain } from "../../../apps/desktop/configuration/drain";
import { createConfigurationConnector } from "../../../apps/desktop/configuration/connector";
import { createConfigurationHost } from "../../../apps/desktop/configuration/host";
import { createConfigurationComputer } from "../../../apps/desktop/configuration/computer";
import { createConfigurationModel } from "../../../apps/desktop/configuration/model";
import { createConfigurationSupport } from "../../../apps/desktop/configuration/support";
import { createConfigurationDeep } from "../../../apps/desktop/configuration/deep";
import { createConfigurationDispatch } from "../../../apps/desktop/configuration/dispatch";
import { createDevProof } from "../../../apps/desktop/dev/proof";
import {
  createConfigurationChatgpt,
  type DirectChatStart,
  type GoReadonlyConversation,
  type PendingChatGptReadonlyTask,
} from "../../../apps/desktop/configuration/chatgpt";
import type { PendingWorkspacePickValue } from "../../../apps/desktop/configuration/computer";
import { type WorkspaceConfigurationCommand } from "./workspace-configuration-drain";
import {
  confirmSeparateAppVerificationAttempt,
  connectorAppVerificationAttemptExists,
  prepareConnectorAppVerificationAttempt,
} from "./connector-app-verification-attempt";
import {
  WORKSPACE_EDIT_ACK_HOLD_ENV,
  WORKSPACE_EDIT_ACK_HOLD_INVALID,
  createConfigurationReplyFault,
  e2eBudget,
} from "./configuration-reply-fault";
import {
  createGracefulQuitSignals,
  type GracefulQuitSignals,
} from "./quit-signal";
import { createQuitTrace } from "../../../apps/desktop/quit/trace";
import { computerConnectorAdmission } from "./summary-fence-recovery";
import { runCodexChatGptHostRoute } from "./codex-chatgpt-host-route";
import { runRouteBHostCheck } from "./route-b-host-check";
import { ROUTE_B_MODEL } from "./route-b-runtime";
import { type PendingWorkspaceEdit } from "./workspace-edit";
import { writeSupportExport } from "./support-export";
import {
  cleanupChatGptAttachmentStaging,
  discardChatGptAttachments,
  stageChatGptAttachments,
  verifyStagedChatGptAttachments,
} from "./chatgpt-attachment-staging";
import {
  PrivateChatGptTaskJournal,
  type ChatGptTaskJournalRecord,
  type ChatGptTaskJournalResult,
} from "./chatgpt-task-journal";
import {
  PrivateChatGptConversationStore,
  type ChatGptConversationRecord,
} from "./chatgpt-conversation-store";
import { probeCodexHost } from "./codex-host-probe";
import { discoverExecutables } from "./executable-discovery";
import { launchCodexAppServer } from "./codex-app-server-process";
import { runCodexHostSmoke } from "./codex-host-smoke";
import { runCodexNativeAgentCheck } from "./codex-native-agent-check";
import { CodexAgentWorkspaceProbe } from "./codex-agent-workspace-probe";
import { CodexNativeAgentHost } from "../../modules/agent/infra/native/codex-native-agent-host";
import { PrivateAssignmentStore } from "../../modules/agent/infra/repo/private-assignment-store";
import { PrivateProductAgentStore } from "./product-agent-store";
import { PrivateConnectorKeyStore } from "./connector-key-store";
import { FarolModelLifecycle } from "./farol-model-lifecycle";
import {
  routeBModelCompactionHandler,
  routeBModelTurnHandler,
} from "./farol-model-endpoint";
import {
  applyFarolModelConfigBlock,
  applyFarolModelProviderSelection,
  previewFarolModelConfigBlock,
  previewFarolModelProviderSelection,
  rollbackFarolModelConfigBlock,
  rollbackFarolModelProviderSelection,
} from "./farol-model-config-block";
import { FAROL_MODEL_ENABLED } from "./foundation-feature-gates";
import {
  probeTunnelClient,
  verifySelectedTunnelClient,
} from "./tunnel-client-probe";
import { resumeComputerConnector } from "./connector-resume-policy";
import { AuthorityTransitionReservation } from "./authority-transition";
import { SecureMcpConnectorRuntime } from "./secure-mcp-connector-runtime";
import { clearConnectorVerificationReceipt } from "../../modules/computer/infra/mcp/connector-verification-receipt";
import { PrivateMcpLifecycle } from "../../modules/computer/infra/mcp/private-mcp-lifecycle";
import {
  DEV_MCP_PROOF_ALLOWED_PATH,
  DEV_MCP_PROOF_DENIED_PATH,
  claimDevMcpProofAttempt,
  createDevMcpProofFixture,
  readDevMcpProofPreparation,
  readDevMcpProofReceipt,
  writeDevMcpProofPreparation,
} from "../../modules/computer/infra/mcp/dev-mcp-proof";
import { isolatedDevMcpProofAllowed } from "./desktop-environment";
import { runDesktopStartupBoundary } from "./desktop-startup-failure";
import { observeRendererLifecycle } from "../../../apps/desktop/renderer-lifecycle-observation";

guardDiagnosticPipes([process.stdout, process.stderr]);
const directory = __dirname;
const { compiledGoCore, compiledGoResources, compiledGoShell } =
  readCompiledDeclarations();
let desktopGoCore: DesktopGoCore | null = null;
const {
  buildIdentity,
  buildEnvironment,
  runtimeEnvironment,
  isolatedE2EHome,
  activeDesktopIdentity,
  displayProductName,
  displayEdition,
  displayWindowTitle,
  statePaths,
  signInWindowTitle: SIGN_IN_WINDOW_TITLE,
  launchIdentity,
  instanceRequest,
  ownerBackgroundOnly,
  startupDelayMs,
  demoMode,
  legacySetupTestMode,
  devSecondaryDisplay,
  windowMode,
  allowPrimaryDisplay,
  builtInDisplayOnly,
  sidecarDisplayOnly,
  initialWindowSize,
  explicitPreviewWindowSize,
  expectedTasks,
} = readDesktopEnvironment({ directory, app, process });
const productName = buildIdentity.product;
const bundleId = buildIdentity.bundleId;
const nativeWorkspace = new NativeReadonlyWorkspace({
  get helperPath() {
    return path.join(
      installedUpdates.resources().directory,
      "computer-safe-open.py",
    );
  },
  helper: SAFE_OPEN_HELPER,
});
const verificationWorkspaceAction =
  createVerificationWorkspaceAction(nativeWorkspace);
const taskState = taskCells();
const agent = agentCells();
const chatTask = chatTaskCells();
const contextOwnerId = "owner-desktop";
const contextProviderProfileId = "profile-isolated-farol";
const contextModel = ROUTE_B_MODEL;
// The task state and its hosts; see apps/desktop/task/assembly.ts. Whatever
// main declares below is lent as a function, read when a host needs it.
const {
  liveTaskRegistry,
  liveTaskRoutes,
  managedChatGptRoutes,
  taskMutations,
  contextHost,
  contextBinding,
  pendingProductAgentTaskId,
  codexAgentOperationActive,
  productAgentCapabilityAvailable,
  recoverProductAgentExpiry,
  productTasksState,
  initializeLiveTaskState,
  createManagedChatGptRoute,
  taskFailure,
  openLiveTaskSurface,
  runProductTaskCommand,
} = assembleTasks({
  taskState,
  agent,
  userData: () => app.getPath("userData"),
  env: process.env,
  statePaths,
  demoMode,
  expectedTasks,
  runtimeTasks: () => runtime?.tasks,
  activeDesktopIdentity,
  displayProductName,
  runtimeEnvironment,
  buildIdentity,
  nativeWorkspace,
  contextOwnerId,
  contextProviderProfileId,
  contextModel,
  callerRelay: () => bridge.relay.get(),
  window: () => window,
  chatGptHomeUrl: () => chatGptHomeUrl,
  chatGptE2eOrigin: () => chatGptE2eOrigin,
  chatGptRoute: () => chatGptRoute,
  configuration: () => configuration,
  desktopAdmission: () => desktopAdmission,
  authorityTransitions: () => authorityTransitions,
  operationsStore: () => operationsStore(),
  selectedTaskId: () => selectedTaskId,
  setSelectedTaskId: (value) => {
    selectedTaskId = value;
  },
  setSection: (value) => {
    section = value;
  },
  setShellOverlay: (value) => {
    shellOverlay = value;
  },
  setSetupOpen: (value) => {
    setupOpen = value;
  },
  taskSurfaceFailures: () => taskSurfaceFailures,
  applyLayout: () => applyLayout(),
  publishLayout: () => publishLayout(),
  focusForLayoutAfterRendererCommit: () => focusForLayoutAfterRendererCommit(),
  publishTaskSurfaceStatus: (status) => publishTaskSurfaceStatus(status),
  chatGptWindowPresentationOption: () => chatGptWindowPresentationOption(),
  liveChatGptSurfaceFactory: (taskId) => liveChatGptSurfaceFactory(taskId),
  chatGptTaskAdmissionReady,
  tempPath: () => app.getPath("temp"),
  codexHostRuntimeRoot,
  codexHostProcessHomePath,
  codexHostHomeOption,
  CodexNativeAgentHost,
  PrivateAssignmentStore,
  CancelAgentAssignment,
  AcknowledgeAgentResult,
  createExecutionFence: (root) => new PrivateExecutionFence({ root }),
});
// The owner's workspace dialogs and commands and the operations log. Every
// port that names a later declaration is a getter, read on first use.
const {
  measuredRootIdentity,
  withdrawDriftedWorkspaceChecksAtLaunch,
  selectedWorkspace,
  reverifyDiscoveredCandidate,
  verifiedProductWorkspace,
  selectedWorkspaceFile,
  workspaceReadFailure,
  codexAgentCheckWorkspace,
  inspectOwnerWorkspace,
  listOwnerWorkspace,
  workspaceCommandFailure,
  workspaceMutationFailure,
  goWorkspaceEditResult,
  operationsStore,
  openedOperationsStore,
} = createShellWorkspace({
  configuration: () => configuration,
  configurationFailure,
  authorityTransitions: () => authorityTransitions,
  desktopAdmission: () => desktopAdmission,
  codexAgentOperationActive,
  secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
  workspaceCheckEvidence,
  desktopGoCore: () => desktopGoCore,
  compiledGoCore: () => compiledGoCore,
  nativeWorkspace,
  window: () => window,
  dialog,
  discoverExecutables,
  env: process.env,
  operationsDirectory: () => statePaths().operations,
});
// Read-only, and before the single-instance lock, the E2E stage marker and any
// other userData write. A profile written by a newer build (or a marker larger
// than the full check accepts) throws here: main.ts is imported behind a handled
// dynamic import, so desktop-entry reports it and exits, and nothing is written.
refuseProfileNewerThanBuild(statePaths().state);
const startupStage = createStartupStage({
  env: process.env,
  writeStderr: (line) => process.stderr.write(line),
  pid: process.pid,
  uid: () => process.getuid?.(),
  tmpdir: () => os.tmpdir(),
  hrtime: () => process.hrtime.bigint(),
  uuid: randomUUID,
});
const primaryStartup = new PrimaryStartup();

nameDesktopApplication({
  app,
  process,
  buildEnvironment,
  activeDesktopIdentity,
  displayProductName,
  displayEdition,
  version: buildIdentity.version,
});

let window: BrowserWindow | null = null;
// The window chrome: brand image, About and Updates panels, application menu,
// startup splash. It reads each later declaration when a call runs.
const {
  desktopBrandImage,
  updatesPanel,
  openedAboutPanel,
  requestUpdates,
  requestSettings,
  installApplicationMenu,
  showStartupSplash,
  closeStartupSplash,
  nativeMenuBarEnabled,
} = createShellChrome({
  app,
  menu: Menu,
  env: process.env,
  platform: process.platform,
  buildEnvironment,
  productName: displayProductName,
  windowTitle: displayWindowTitle,
  version: buildIdentity.version,
  builtAt: buildIdentity.builtAt,
  windowMode,
  ownerBackgroundOnly,
  initialWindowSize,
  brandImage: () => runtimeStatus().desktopBrandImage(),
  closed: () => desktopAdmission.closed(),
  updater: () => installedUpdates.updater,
  requestUpdateCheck: () => installedUpdates.requestCheck(),
  contain: (work) => containWindowOpenFailure(work, recoverWindowOpenFailure),
  ensureWindow: () => ensureWindow(),
  window: () => window,
  placement: (size) => selectedVisibleTestPlacement(size),
  openSplash: openStartupSplash,
  navigationShortcuts: () => navigationShortcuts,
  publisher: () => publishShellAction,
  requestSidebarToggle: () => requestSidebarToggle(),
  requestQuickSwitcher: () => requestQuickSwitcher(),
});
const ownedLocalRuntimes = new Map<LocalRuntimeLifetime, string>();
let runtime: RuntimeReady | null = null;
let runtimeState: "starting" | "ready" | "offline" | "failed" = "starting";
let runtimeError: string | null = null;
let runtimeStopping = false;
let section: SurfaceSection = "browser";
let selectedTaskId: string = expectedTasks[0]?.taskId ?? "";
let setupOpen = true;
let sidebarMode: SidebarMode = "full";
let sidebarWidth: number = shellGeometry.pageListDefault;
let shellOverlay: ShellOverlay = "none";
let navigationShortcuts: NavigationShortcuts = {
  ...defaultNavigationShortcuts,
};
let configuration: ProductConfigurationService | null = null;
let connectorCredentialStore: PrivateConnectorKeyStore | null = null;
let secureMcpConnectorRuntime: SecureMcpConnectorRuntime | null = null;
let modelLifecycle: FarolModelLifecycle | null = null;
// Pending owners are read lazily; construction does not observe later state.
const desktopAdmission = new DesktopAdmission({
  chatGptReadonlyTask: () => chatTask.readonlyTask.get() !== null,
  directChatStart: () => directChatStart !== null,
  chatGptAttachmentTask: () => chatTask.attachmentTask.get() !== null,
  workspaceEdit: () => pendingWorkspaceEdit !== null,
  computer: () => pendingComputer.size > 0,
  codexAgent: () => codexAgentOperationActive(),
  hostCheck: () => hostCheckClients.size > 0,
  connectorStart: () => connectorStartInFlight !== null,
});
// Presentation spans workspace admission, tunnel startup and the app check.
// It conveys no authority and is never restored from Activity or saved settings.
let startupConnectionChecking = true;
let connectorStartInFlight: Promise<void> | null = null;
let connectorStartCancellation: AbortController | null = null;
let startupConnectorResumeCancelled = false;
// Connector supervision reads each owner below when a predicate runs. It is
// built where its status tracker always was; see apps/desktop/connector.
const {
  connectorAttemptGeneration,
  captureConnectorStop,
  ownerStoppedCurrent,
  completedOwnerStop,
  connectionAdmissionInProgress,
  connectorConnection,
  captureConnectionStatus,
  connectionStatusCurrent,
  currentConnectionStatus,
  observedConnectorHealth,
  connectorTransportWatch,
  connectorTransportTimer,
  connectorStatusTimer,
  startConnectorTransportWatch,
} = connectorSupervisor({
  configuration: () => configuration,
  secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
  desktopGoCore: () => desktopGoCore,
  window: () => window,
  quitInProgress: () => desktopAdmission.quitInProgress,
  installedUpdateAdmission: () => desktopAdmission.installedUpdateAdmission,
  connectorTaskAdmission: () => desktopAdmission.occupied("connector-task"),
  reserveConnectorTask: () =>
    desktopAdmission.reserveAdmitted("connector-task"),
  connectorTaskAdmissionPurpose: () =>
    desktopAdmission.connectorTaskAdmissionPurpose,
  connectorStartInFlight: () => connectorStartInFlight,
  configurationRequests: () => desktopAdmission.configurationRequests,
  summaryFenceRecovery: () => contextHost.recovery.get(),
  workspaceMutationAdmission: () =>
    desktopAdmission.occupied("workspace-mutation"),
  codexAgentOperationActive,
  authorityTransitions: () => authorityTransitions,
  operationsStore,
  buildId: buildIdentity.buildId,
  isolatedE2EHome,
  powerMonitor: () => powerMonitor,
  computerMcpLifecycle,
  stopAndConfirmComputerMcp,
  observeConnectorStart: (work) => connectorStart().observeConnectorStart(work),
  startAdmittedSecureMcpConnector: (...args) =>
    connectorStart().startAdmittedSecureMcpConnector(...args),
  recordConnectorRuntime: (...args) =>
    connectorStart().recordConnectorRuntime(...args),
  reportConnectorTransport,
  transitionRefusal,
  configurationFailure,
});

// F3-1b: one authority transition at a time. A command that changes Computer
// authority holds it through its commit; a connector start and an Agent
// admission hold it from reading the settings until they run, so neither can
// start with authority that a concurrent change is about to replace.
const authorityTransitions = new AuthorityTransitionReservation();
const installedUpdates = createInstalledUpdateHost({
  buildEnvironment,
  sidecarOnly:
    windowMode === "secondary-visible" &&
    sidecarDisplayOnly &&
    !allowPrimaryDisplay,
  directory,
  build: buildIdentity,
  goCoreArtifact: compiledGoCore,
  physicalFiles: rawFs,
  createRuntime: createInstalledUpdateRuntime,
  idleCheckMs: UPDATE_IDLE_CHECK_MS,
  createHelperLifetime: createDesktopHelperLifetime,
  operations: operationsStore,
  userData: () => app.getPath("userData"),
  quit: () => app.quit(),
  publish: (view) => {
    window?.webContents.send(channels.installedUpdateState, view);
  },
  attention: createUpdateDockAttention({
    // Ordinary owner launch on macOS only; never hidden, secondary or E2E runs.
    enabled:
      process.platform === "darwin" &&
      windowMode === "default" &&
      process.env.FAROL_E2E !== "1",
    focused: () => BrowserWindow.getFocusedWindow() !== null,
    bounce: () => {
      app.dock?.bounce("informational");
    },
  }),
  configurationChanged: () => {
    if (window && !window.isDestroyed())
      window.webContents.send(channels.configurationChanged);
  },
  admission: desktopAdmission,
  configuration: () => configuration,
  authorityTransitions,
  taskMutations: () => taskMutations,
  connector: () => secureMcpConnectorRuntime,
  routes: () => [
    ...managedChatGptRoutes,
    ...(chatGptRoute ? [chatGptRoute] : []),
  ],
  persistence: () => taskState.persistence.get(),
  launchRoot: () => statePaths().secureMcpLaunch,
  stopConnector: stopAndConfirmComputerMcp,
  startConnector: (...args) =>
    connectorStart().startSecureMcpConnector(...args),
  stage: startupStage,
  applyLayout: () => applyLayout(),
});
let activeAuthorityChangeKind: ProductConfigurationCommand["kind"] | null =
  null;

// Whichever of an authority change, a connector start or an Agent admission
// holds the reservation, the loser is told that a transition is in progress
// and to retry: "stop the connector" or "stop the Agent task" would name an
// action the owner cannot take while that start is still underway.
function transitionRefusal(): ProductConfigurationResult {
  return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
}
let chatGptRoute: ChatGptRoute | null = null;
// The most recent content-free block the sign-in surface reported (host,
// permission name, or load-failure code only — see
// `ChatGptSignInBlockedDiagnostic`). The ledger starts every sign-in attempt
// clean, so a stale block from a previous attempt is never shown as current
// (UX34-07); the rule itself is unit-tested with the ledger.
const chatGptSignInBlocked = new ChatGptSignInBlockLedger();
const signIn = signInCells();
// The relay and the saved-chat bridge own their handles; main reads and clears
// them through the cells the owner exposes.
const bridge = createBridge({
  statePaths,
  isolatedE2EHome,
  runtimeEnvironment,
  activeDesktopIdentity,
  buildIdentity,
  env: process.env,
  configuration: () => configuration,
  summaryExecutionFence: () => contextHost.fence.get(),
  window: () => window,
  chatGptHomeUrl: () => chatGptHomeUrl,
  chatGptE2eOrigin: () => chatGptE2eOrigin,
  createManagedChatGptRoute,
  showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),
  startCodexCallerRelay,
  startSavedChatBridge,
  createSavedChatHandoff: (root, canonical, browser, approve) =>
    new PersistentChatGptHandoff(
      new PrivateSavedChatJournal(root, canonical),
      browser,
      new Sha256SavedChatDigester(),
      canonical,
      approve,
    ),
});
if (process.env.FAROL_E2E === "1") {
  // Main-process metadata readback only: no token, socket client or control API.
  Object.defineProperty(app, "__farolE2ERelayDirectory", {
    get: () => bridge.directoryWitness.get(),
  });
}
const SIGN_IN_SURFACE_ID = "farol-sign-in";
let browserHomeSurfaceOpen = false;
let checkFeedbackVisible = false;
// Surface navigation writes the layout state above and reads each owner when
// a function runs; see apps/desktop/shell/navigation.ts.
const {
  publishLayout,
  publishShellAction,
  focusForLayoutAfterRendererCommit,
  requestQuickSwitcher,
  requestSidebarToggle,
  handleShortcut,
  applyRendererLayout,
  currentSurfaceLayout,
  applyLayout,
} = surfaceNavigation({
  state: {
    get section() {
      return section;
    },
    set section(value) {
      section = value;
    },
    get selectedTaskId() {
      return selectedTaskId;
    },
    set selectedTaskId(value) {
      selectedTaskId = value;
    },
    get setupOpen() {
      return setupOpen;
    },
    set setupOpen(value) {
      setupOpen = value;
    },
    get checkFeedbackVisible() {
      return checkFeedbackVisible;
    },
    set checkFeedbackVisible(value) {
      checkFeedbackVisible = value;
    },
    get sidebarMode() {
      return sidebarMode;
    },
    set sidebarMode(value) {
      sidebarMode = value;
    },
    get sidebarWidth() {
      return sidebarWidth;
    },
    set sidebarWidth(value) {
      sidebarWidth = value;
    },
    get shellOverlay() {
      return shellOverlay;
    },
    set shellOverlay(value) {
      shellOverlay = value;
    },
    get browserHomeSurfaceOpen() {
      return browserHomeSurfaceOpen;
    },
    get navigationShortcuts() {
      return navigationShortcuts;
    },
  },
  window: () => window,
  quitInProgress: () => desktopAdmission.quitInProgress,
  installedUpdateAdmission: () => desktopAdmission.installedUpdateAdmission,
  runtimeState: () => runtimeState,
  taskViews: () => taskViews,
  taskViewKinds: () => taskViewKinds,
  nativeViewVisibility: () => nativeViewVisibility,
  liveTaskRoutes,
  signInSurfaceId: SIGN_IN_SURFACE_ID,
  compactBrowser: () =>
    compactBrowserSelected({
      environment: runtimeEnvironment,
      demoMode,
      legacySetupTestMode,
    }),
  productTasksState,
  attachTaskView: (taskId, view, bounds) =>
    attachTaskView(taskId, view, bounds),
  openLiveTaskSurface,
  requestSettings,
});
let chatGptHomeUrl = CHATGPT_HOME;
let chatGptE2eOrigin: string | null = null;
let goChatStartupProfile: ReturnType<typeof captureChatStartupProfile> = null;
let goReadonlyConversation: GoReadonlyConversation | null = null;
let directChatStart: DirectChatStart | null = null;
const readonlyAccountCommands = new ReadAccountCommands();
const readonlyAccountConfirmations = new WeakMap<
  PendingChatGptReadonlyTask,
  ReadAccountConfirmation
>();
const readonlyDiscardAttempts = new WeakMap<
  PendingChatGptReadonlyTask,
  Promise<boolean>
>();
const recovery = recoveryCells();
const deepTestRequests = new Map<
  string,
  {
    taskId: string;
    test: "connection" | "deep";
    promise: Promise<ProductConfigurationResult>;
  }
>();
const deepTestAcknowledgements = new Map<
  string,
  Promise<ProductConfigurationResult>
>();
// The retained conversation and pending read-only task hosts; see
// apps/desktop/chat/assembly.ts.
const {
  chatGptConversationState,
  chatGptConversationAdmissionFailure,
  chatGptConversationContinuity,
  chatGptAppPreSubmitObservation,
  retainChatGptConversation,
  chatGptJournalObservation,
  discardPreparedChatGptTask,
  withdrawGoReadonlyAdmission,
  discardPreparedReadonlyTask,
  chatGptReadonlyTaskPreview,
  chatGptAttachmentTaskPreview,
  selectedChatGptAttachmentPaths,
  attachmentStagingFailure,
} = assembleChatTasks({
  recovery,
  chatTask,
  chatGptRoute: () => chatGptRoute,
  goReadonlyConversation: () => goReadonlyConversation,
  directChatStart: () => directChatStart,
  goChatStartupProfile: () => goChatStartupProfile,
  desktopGoCore: () => desktopGoCore,
  readonlyAccountConfirmations,
  readonlyDiscardAttempts,
  window: () => window,
  activeDesktopIdentity,
  buildIdentity,
  configurationFailure,
  showOpenDialog: (owner, options) => dialog.showOpenDialog(owner, options),
  env: process.env,
});
let pendingWorkspaceEdit: PendingWorkspaceEdit | null = null;
let windowPresentationReady = false;
// App Servers a one-off host check started. The check keeps its client in a
// local variable, so quit can wait for it only through this set.
const hostCheckClients = new Set<
  Awaited<ReturnType<typeof launchCodexAppServer>>
>();
const readonlyAccountCurrent = readonlyAccountCurrentCheck({
  configuration: () => configuration,
  pendingTask: chatTask.readonlyTask.get,
  chatGptRoute: () => chatGptRoute,
  desktopGoCore: () => desktopGoCore,
  buildId: buildIdentity.buildId,
  now: () => Date.now(),
});

const windowOpenCoordinator = new WindowOpenCoordinator();
const taskViews = new Map<string, WebContentsView>();
const taskViewKinds = new Map<string, "runtime" | "chatgpt">();
const nativeViewVisibility = new NativeViewVisibility<WebContentsView>();
const streamControllers = new Map<string, AbortController>();
const taskSurfaceFailures = new Map<string, string>();
const pendingComputer = new Map<
  string,
  Extract<z.infer<typeof ClientEventSchema>, { kind: "computer.requested" }>
>();

// Window and task-surface adapters borrow their owners through live accessors.
const windowState = desktopWindowState({
  window: () => window,
  setWindow: (value) => {
    window = value;
  },
  windowPresentationReady: () => windowPresentationReady,
  setWindowPresentationReady: (value) => {
    windowPresentationReady = value;
  },
  runtime: () => runtime,
  runtimeState: () => runtimeState,
  quitInProgress: () => desktopAdmission.quitInProgress,
  installedUpdateAdmission: () => desktopAdmission.installedUpdateAdmission,
  selectedTaskId: () => selectedTaskId,
  browserHomeSurfaceOpen: () => browserHomeSurfaceOpen,
  setBrowserHomeSurfaceOpen: (value) => {
    browserHomeSurfaceOpen = value;
  },
});
const windowSurfaces = taskSurfaces({
  state: windowState,
  WebContentsView,
  taskViews,
  taskViewKinds,
  nativeViewVisibility,
  streamControllers,
  taskSurfaceFailures,
  pendingComputer,
  runtimePartition: activeDesktopIdentity.runtimePartition,
  signInSurfaceId: SIGN_IN_SURFACE_ID,
  session,
  runtimeBase,
  currentSurfaceLayout,
  applyLayout,
  handleShortcut,
  preventEmbeddedWindowDrag,
  operationsStore,
  fetch,
});
const {
  attachTaskView,
  liveChatGptSurfaceFactory,
  signInChatGptSurfaceFactory,
  disposeTaskViews,
  stopStreams,
  publishTaskSurfaceStatus,
} = windowSurfaces;
// The preview runtime child; see apps/desktop/runtime/assembly.ts.
const { startRuntime } = assemblePreviewRuntime({
  desktopAdmission,
  ownedLocalRuntimes,
  runtimeStopping: () => runtimeStopping,
  setRuntimeStopping: (value) => {
    runtimeStopping = value;
  },
  setRuntime: (value) => {
    runtime = value;
  },
  setRuntimeState: (value) => {
    runtimeState = value;
  },
  setRuntimeError: (value) => {
    runtimeError = value;
  },
  setTaskCountsBeforeRuntimeExit: taskState.countsBeforeRuntimeExit.set,
  installedUpdates,
  activeDesktopIdentity,
  demoMode,
  expectedTasks,
  streamControllers,
  pendingComputer,
  taskSurfaceFailures,
  stopStreams,
  disposeTaskViews,
  publishRuntimeStatus,
  env: process.env,
  argv: process.argv,
});
const {
  currentWindowState,
  selectedVisibleTestPlacement,
  chatGptWindowPresentationOption,
  reconcileVisibleTestDisplay,
  recoverWindowOpenFailure,
  ensureWindow,
  reopenWindow,
} = mainWindow({
  state: windowState,
  BrowserWindow,
  surfaces: windowSurfaces,
  pendingComputer,
  taskSurfaceFailures,
  coordinator: windowOpenCoordinator,
  nativeViewVisibility,
  buildEnvironment,
  buildIdentity,
  displayWindowTitle,
  initialWindowSize,
  windowMode,
  devSecondaryDisplay,
  allowPrimaryDisplay,
  builtInDisplayOnly,
  sidecarDisplayOnly,
  explicitPreviewWindowSize,
  screen,
  managedChatGptRoutes,
  aboutPanel: openedAboutPanel,
  updatesPanel: () => updatesPanel,
  liveTaskRoutes,
  demoMode,
  platform: process.platform,
  writeLog: (line) => process.stderr.write(line),
  desktopExecutionResources: installedUpdates.resources,
  observeRendererLifecycle,
  handleShortcut,
  applyLayout,
  focusForLayoutAfterRendererCommit,
  openLiveTaskSurface,
  closeStartupSplash,
});

// The bootstrap's credentialRecovery read never constructs the connector owner:
// nothing is retained before it exists.
function runtimeStatus() {
  return (runtimeStatusCache ??= createRuntimeStatus({
    runtime: () => runtime,
    runtimeState: () => runtimeState,
    runtimeError: () => runtimeError,
    window: () => window,
    desktopGoCore: () => desktopGoCore,
    configuration: () => configuration,
    selectedTaskId: () => selectedTaskId,
    chatGptRoute: () => chatGptRoute,
    liveTaskRoutes,
    recoverableChatGptTask: recovery.task.get,
    chatGptSignInOutcome: signIn.outcome.get,
    chatGptSignInBlocked,
    nativeImage,
    fetch: (input, init) => fetch(input, init),
    directory,
    env: process.env,
    versions: process.versions,
    productName,
    bundleId,
    activeDesktopIdentity,
    buildIdentity,
    demoMode,
    legacySetupTestMode,
    compiledGoCore,
    WORKSPACE_EDIT_ACK_HOLD_ENV,
    WORKSPACE_EDIT_ACK_HOLD_INVALID,
    e2eBudget,
    productTasksState,
    currentConnectionStatus,
    chatGptConversationState,
    productAgentCapabilityAvailable,
    currentWindowState,
    credentialRecovery: () =>
      configurationConnectorCache?.credentialRecovery() ?? null,
  }));
}
let runtimeStatusCache: ReturnType<typeof createRuntimeStatus> | null = null;

function runtimeBase(): string | null {
  return runtimeStatus().runtimeBase();
}

function bootstrap() {
  return runtimeStatus().bootstrap();
}

function chatGptTaskAdmissionReady(): boolean {
  return chatGptAdmissionReady(configuration);
}

// What happens when the sign-in surface reports its outcome lives in
// apps/desktop/chat/outcome.ts; the recorder reads each owner when it runs.
const recordChatGptSignInOutcome = signInOutcomeRecorder({
  configuration: () => configuration,
  chatGptPartition: activeDesktopIdentity.chatGptPartition,
  buildId: buildIdentity.buildId,
  runtimeEnvironment,
  setupOpen: () => setupOpen,
  section: () => section,
  publishShellAction,
});

const quit = quitCells();
function configurationFailure(
  error: Extract<ProductConfigurationResult, { ok: false }>["error"],
  connectorAttempt?: Extract<
    ProductConfigurationResult,
    { ok: false }
  >["connectorAttempt"],
): ProductConfigurationResult {
  return ProductConfigurationResultSchema.parse({
    ok: false,
    error,
    ...(connectorAttempt ? { connectorAttempt } : {}),
    snapshot: configuration?.snapshot() ?? {
      status: "error",
      error: "SETTINGS_READ_FAILED",
    },
  });
}

// The model route's readers and the Codex host path helpers are assembled in
// apps/desktop/model/assembly.ts. The three host paths also serve the connector
// and product-agent code, so main keeps their wrappers.
const modelHost = assembleModelHost({
  env: process.env,
  app,
  dialog,
  os,
  window: () => window,
  configuration: () => configuration,
  modelLifecycle: () => modelLifecycle,
  statePaths,
  buildIdentity,
  buildEnvironment,
  activeDesktopIdentity,
});
const {
  selectedSupportExportTarget,
  farolModelCodexConfigPath,
  syntheticModelTurnHandler,
  farolModelProviderSpec,
  farolModelCodexHostPresence,
} = modelHost;

function computerMcpLifecycle(): PrivateMcpLifecycle {
  return connectorStop().computerMcpLifecycle();
}

async function stopAndConfirmComputerMcp(
  ...args: Parameters<
    ReturnType<typeof connectorStop>["stopAndConfirmComputerMcp"]
  >
): Promise<void> {
  return connectorStop().stopAndConfirmComputerMcp(...args);
}

async function codexHostRuntimeRoot(): Promise<string> {
  return modelHost.codexHostRuntimeRoot();
}

async function codexHostHomeOption(): Promise<
  Readonly<{ codexHomePath?: string }>
> {
  return modelHost.codexHostHomeOption();
}

async function codexHostProcessHomePath(): Promise<string> {
  return modelHost.codexHostProcessHomePath();
}

// A native choice is held only in this process. The renderer receives an
// opaque short-lived reference, so cancellation never stops a live connector.
let pendingWorkspacePick: PendingWorkspacePickValue | null = null;

// The Codex and tunnel-client selection and verification live in
// apps/desktop/host/executable.ts; these wrappers keep the names every consumer
// already calls.
function e2eCodexExecutable(): string | "invalid" | undefined {
  return executableHost().e2eCodexExecutable();
}

function selectedCodexExecutable(): Promise<string | "cancelled" | "invalid"> {
  return executableHost().selectedCodexExecutable();
}

function verifyCodexExecutable(
  executablePath: string,
  expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>,
): Promise<ProductConfigurationResult> {
  return executableHost().verifyCodexExecutable(
    executablePath,
    expectedDiscovery,
  );
}

function e2eTunnelClientExecutable(): string | "invalid" | undefined {
  return executableHost().e2eTunnelClientExecutable();
}

function selectedTunnelClientExecutable(): Promise<
  string | "cancelled" | "invalid"
> {
  return executableHost().selectedTunnelClientExecutable();
}

function verifyTunnelClientExecutable(
  executablePath: string,
  expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>,
): Promise<ProductConfigurationResult> {
  return executableHost().verifyTunnelClientExecutable(
    executablePath,
    expectedDiscovery,
  );
}

// Built once, here, where the function declarations they replace stood. Every
// call site is inside main() or a later closure, and main() is first called
// near the end of this module, so each one reads the same built functions.
const { reportQualificationObservation, reportOwnedBackendLifecycle } =
  createCoreReporters({ runtimeEnvironment, buildIdentity, operationsStore });

function verifySecureMcpApp(
  separate?: SeparateAppVerificationScope,
): Promise<ProductConfigurationResult> {
  return connectorVerify().verifySecureMcpApp(separate);
}

function connectorStart() {
  return (connectorStartCache ??= createConnectorStart({
    configuration: () => configuration,
    connectorCredentialStore: () => connectorCredentialStore,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    desktopGoCore: () => desktopGoCore,
    summaryFenceRecovery: () => contextHost.recovery.get(),
    connectorStartCancellation: () => connectorStartCancellation,
    setConnectorStartCancellation: (value) => {
      connectorStartCancellation = value;
    },
    setConnectorStartInFlight: (value) => {
      connectorStartInFlight = value;
    },
    desktopAdmission,
    authorityTransitions,
    buildIdentity,
    randomUUID,
    directory,
    installedUpdates,
    operationsStore,
    statePaths,
    configurationFailure,
    transitionRefusal,
    stopAndConfirmComputerMcp,
    computerMcpLifecycle,
    e2eTunnelClientExecutable,
    verifyTunnelClientExecutable,
    verifySelectedTunnelClient,
    clearConnectorVerificationReceipt,
    connectorAttemptGeneration,
  }));
}
let connectorStartCache: ReturnType<typeof createConnectorStart> | null = null;

function connectorStop() {
  return (connectorStopCache ??= createConnectorStop({
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    desktopGoCore: () => desktopGoCore,
    saved: bridge.saved,
    operationsStore,
    statePaths,
    createLifecycle: (secureMcpLaunch) =>
      new PrivateMcpLifecycle(secureMcpLaunch),
  }));
}
let connectorStopCache: ReturnType<
  typeof createConnectorStop<PrivateMcpLifecycle>
> | null = null;

function executableHost() {
  return (executableHostCache ??= createExecutableHost({
    configuration: () => configuration,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    window: () => window,
    showOpenDialog: (owner, options) => dialog.showOpenDialog(owner, options),
    statePaths,
    buildIdentity,
    directory,
    configurationFailure,
    probeCodexHost,
    probeTunnelClient,
    env: process.env,
  }));
}
let executableHostCache: ReturnType<typeof createExecutableHost> | null = null;

function connectorCheck() {
  return (connectorCheckCache ??= createConnectorCheck({
    configuration: () => configuration,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    desktopGoCore: () => desktopGoCore,
    chatGptRoute: () => chatGptRoute,
    window: () => window,
    selectedTaskId: () => selectedTaskId,
    liveTaskRoutes,
    desktopAdmission,
    buildIdentity,
    randomUUID,
    connectorVerificationProof,
    statePaths,
    configurationFailure,
    embeddedBrowserEnabled,
    connectorAppVerificationAttemptExists,
    connectorConnection,
    currentConnectionStatus,
  }));
}
let connectorCheckCache: ReturnType<typeof createConnectorCheck> | null = null;

function connectorVerify() {
  return (connectorVerifyCache ??= createConnectorVerify({
    configuration: () => configuration,
    chatGptRoute: () => chatGptRoute,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    desktopGoCore: () => desktopGoCore,
    window: () => window,
    selectedTaskId: () => selectedTaskId,
    desktopAdmission,
    buildIdentity,
    runtimeEnvironment,
    randomUUID,
    statePaths,
    configurationFailure,
    embeddedBrowserEnabled,
    chatGptTaskAdmissionReady,
    showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),
    connectorCheck,
    connectorConnection,
    currentConnectionStatus,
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

function devProof() {
  return (devProofCache ??= createDevProof({
    buildEnvironment,
    runtimeEnvironment,
    isolatedDevMcpProofAllowed,
    configuration: () => configuration,
    chatGptRoute: () => chatGptRoute,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    runtime: () => runtime,
    desktopAdmission,
    buildIdentity,
    statePaths,
    configurationFailure,
    configurationAdmission,
    codexAgentOperationActive,
    chatGptTaskAdmissionReady,
    measuredRootIdentity,
    workspaceDescriptor,
    nativeWorkspace,
    DEV_MCP_PROOF_ALLOWED_PATH,
    DEV_MCP_PROOF_DENIED_PATH,
    readDevMcpProofPreparation,
    writeDevMcpProofPreparation,
    createDevMcpProofFixture,
    claimDevMcpProofAttempt,
    readDevMcpProofReceipt,
  }));
}
let devProofCache: ReturnType<typeof createDevProof> | null = null;

const connectorSetupReplies = new ConnectorSetupReplies();

let processAuditCollector: ProcessAuditCollector | undefined;
let processAuditObserver: ProcessAuditObserver | undefined;
function configureProduct(value: unknown): Promise<ProductConfigurationResult> {
  return configurationDispatch().configureProduct(value);
}

function configurationPipeline() {
  return (configurationPipelineCache ??= createConfigurationPipeline({
    configuration: () => configuration,
    desktopGoCore: () => desktopGoCore,
    connectorRunning: () => secureMcpConnectorRuntime?.isRunning() === true,
    connectorStartInFlight: () => connectorStartInFlight,
    desktopAdmission,
    authorityTransitions,
    activeAuthorityChangeKind: () => activeAuthorityChangeKind,
    setActiveAuthorityChangeKind: (value) => {
      activeAuthorityChangeKind = value;
    },
    codexAgentOperationActive,
    configurationFailure,
    computerMcpLifecycle,
    configureDrainedWorkspaceChange,
    deliverConfigurationReply,
    configureAdmittedProduct,
    transitionRefusal,
  }));
}
let configurationPipelineCache: ReturnType<
  typeof createConfigurationPipeline
> | null = null;

function configurationDrain() {
  return (configurationDrainCache ??= createConfigurationDrain({
    configuration: () => configuration,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    desktopGoCore: () => desktopGoCore,
    desktopAdmission,
    connectorStartInFlight: () => connectorStartInFlight,
    transitionRefusal,
    configurationFailure,
    authorityTransitions,
    activeAuthorityChangeKind: () => activeAuthorityChangeKind,
    setActiveAuthorityChangeKind: (value) => {
      activeAuthorityChangeKind = value;
    },
    codexAgentOperationActive,
    computerMcpLifecycle,
    stopAndConfirmComputerMcp,
    savedChatBridgeRuntime: () => bridge.saved.get(),
    statePaths,
    configureAdmittedProduct,
    ownerComputerConsentDigest,
    connectorRuntimeUncertain,
    clearAndConfirmOriginalConnectorVerificationReceipt,
  }));
}
let configurationDrainCache: ReturnType<
  typeof createConfigurationDrain
> | null = null;

function configurationComputer() {
  return (configurationComputerCache ??= createConfigurationComputer({
    configuration: () => configuration,
    codexAgentOperationActive,
    configurationFailure,
    getPendingWorkspacePick: () => pendingWorkspacePick,
    setPendingWorkspacePick: (value) => {
      pendingWorkspacePick = value;
    },
    selectedWorkspace,
    measuredRootIdentity,
    inspectOwnerWorkspace,
    buildIdentity: () => buildIdentity,
    workspaceReadFailure,
    desktopAdmission,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    runtime: () => runtime,
    verifiedProductWorkspace,
    listOwnerWorkspace,
    desktopGoCore: () => desktopGoCore,
    compiledGoCore: () => compiledGoCore,
    discoverWorkspaceGitMetadata,
    verificationWorkspaceAction,
    getPendingWorkspaceEdit: () => pendingWorkspaceEdit,
    setPendingWorkspaceEdit: (value) => {
      pendingWorkspaceEdit = value;
    },
    selectedWorkspaceFile,
    goWorkspaceEditResult,
    statePaths,
    workspaceMutationFailure,
    workspaceCommandFailure,
  }));
}
let configurationComputerCache: ReturnType<
  typeof createConfigurationComputer
> | null = null;

function configurationConnector() {
  return (configurationConnectorCache ??= createConfigurationConnector({
    authorityTransitions,
    setActiveAuthorityChangeKind: (value) => {
      activeAuthorityChangeKind = value;
    },
    observeConnectorStart: (work) =>
      connectorStart().observeConnectorStart(work),
    startAdmittedSecureMcpConnector: (...args) =>
      connectorStart().startAdmittedSecureMcpConnector(...args),
    configureAdmittedProduct,
    deliverConfigurationReply,
    configuration: () => configuration,
    connectorCredentialStore: () => connectorCredentialStore,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    desktopGoCore: () => desktopGoCore,
    buildIdentity: () => buildIdentity,
    desktopAdmission,
    configurationFailure,
    selectedTunnelClientExecutable,
    e2eTunnelClientExecutable,
    directory,
    verifyTunnelClientExecutable,
    startSecureMcpConnector: (...args) =>
      connectorStart().startSecureMcpConnector(...args),
    checkSecureMcpAttachment: (...args) =>
      connectorCheck().checkSecureMcpAttachment(...args),
    verifySecureMcpApp,
    recordConnectorRuntime: (...args) =>
      connectorStart().recordConnectorRuntime(...args),
    stopAndConfirmComputerMcp,
    statePaths,
    clearConnectorVerificationReceipt,
    captureConnectorStop,
    ownerStoppedCurrent,
    completedOwnerStop,
    observedConnectorHealth,
    connectorConnection,
    currentConnectionStatus,
    // The retained recovery changed or was dropped: the window re-reads it.
    credentialRecoveryChanged: () => {
      if (window && !window.isDestroyed())
        window.webContents.send(channels.configurationChanged);
    },
  }));
}
let configurationConnectorCache: ReturnType<
  typeof createConfigurationConnector
> | null = null;

function configurationHost() {
  return (configurationHostCache ??= createConfigurationHost({
    configuration: () => configuration,
    desktopGoCore: () => desktopGoCore,
    compiledGoCore: () => compiledGoCore,
    routeBRuntime: () => contextHost.routeB.get(),
    activeCodexAgentCheck: agent.check.get,
    setActiveCodexAgentCheck: agent.check.set,
    activeProductAgentSession: agent.session.get,
    pendingProductAgentTaskId,
    hostCheckClients,
    buildIdentity: () => buildIdentity,
    desktopAdmission,
    authorityTransitions,
    configurationFailure,
    transitionRefusal,
    codexAgentOperationActive,
    selectedCodexExecutable,
    e2eCodexExecutable,
    verifyCodexExecutable,
    reverifyDiscoveredCandidate,
    discoverExecutables,
    probeCodexHost,
    statePaths,
    chatGptTaskAdmissionReady,
    runRouteBHostCheck,
    runCodexChatGptHostRoute,
    runCodexHostSmoke,
    runCodexNativeAgentCheck,
    launchCodexAppServer,
    codexHostRuntimeRoot,
    codexHostProcessHomePath,
    codexHostHomeOption,
    codexAgentCheckWorkspace,
    tempPath: () => app.getPath("temp"),
    ROUTE_B_MODEL,
    SharedCodexProxyHost,
    ReadCodexModelCatalogue,
    PhysicalCodexHandoffAuthority,
    exactProject,
    CodexNativeAgentHost,
    CodexAgentWorkspaceProbe,
    PrivateAssignmentStore,
    fileSystem: { chmod, lstat, mkdtemp, realpath, rm },
    writeStderr: (text) => {
      process.stderr.write(text);
    },
  }));
}
let configurationHostCache: ReturnType<typeof createConfigurationHost> | null =
  null;

function configurationModel() {
  return (configurationModelCache ??= createConfigurationModel({
    configuration: () => configuration,
    modelLifecycle: () => modelLifecycle,
    configurationFailure,
    farolModelProviderSpec,
    farolModelCodexConfigPath,
    farolModelCodexHostPresence,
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
    configuration: () => configuration,
    configurationFailure,
    openExternal: (url) => shell.openExternal(url),
    selectedSupportExportTarget,
    productTasksState,
    operationsStore,
    writeSupportExport,
    buildIdentity,
    runtimeState: () => runtimeState,
    runtimeError: () => runtimeError,
    runtime: () => runtime,
    productAgentCapabilityAvailable,
    routeBRuntime: () => contextHost.routeB.get(),
    taskCountsBeforeRuntimeExit: taskState.countsBeforeRuntimeExit.get,
    streamControllers,
    pendingComputer,
    taskSurfaceFailures,
    chatGptRoute: () => chatGptRoute,
    setupSignInCheck: signIn.check.get,
    desktopAdmission,
    activeAuthorityChangeKind: () => activeAuthorityChangeKind,
  }));
}
let configurationSupportCache: ReturnType<
  typeof createConfigurationSupport
> | null = null;

function configurationDeep() {
  return (configurationDeepCache ??= createConfigurationDeep({
    configuration: () => configuration,
    desktopGoCore: () => desktopGoCore,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    chatGptRoute: () => chatGptRoute,
    liveTaskRoutes,
    selectedTaskId: () => selectedTaskId,
    section: () => section,
    shellOverlay: () => shellOverlay,
    browserHomeSurfaceOpen: () => browserHomeSurfaceOpen,
    setBrowserHomeSurfaceOpen: (value) => {
      browserHomeSurfaceOpen = value;
    },
    deepTestRecoveryReady: recovery.deepTestsReady.get,
    setDeepTestRecoveryReady: recovery.deepTestsReady.set,
    recoverableDeepTests: recovery.deepTests.get,
    setRecoverableDeepTests: recovery.deepTests.set,
    pendingChatGptReadonlyTask: chatTask.readonlyTask.get,
    pendingChatGptAttachmentTask: chatTask.attachmentTask.get,
    recoverableChatGptTask: recovery.task.get,
    connectorStartInFlight: () => connectorStartInFlight,
    summaryFenceRecovery: () => contextHost.recovery.get(),
    desktopAdmission,
    liveTaskRegistry,
    buildIdentity,
    statePaths,
    configurationFailure,
    chatGptConversationAdmissionFailure,
    currentSurfaceLayout,
    connectorRuntimeUncertain,
    computerConnectorAdmission,
    currentConnectorAttachment,
    selectedConnectorApp,
    connectorWorkspaceSelection,
    connectorAppBindingCurrent,
  }));
}
let configurationDeepCache: ReturnType<typeof createConfigurationDeep> | null =
  null;

function configurationChatgpt() {
  return (configurationChatgptCache ??= createConfigurationChatgpt({
    configuration: () => configuration,
    chatGptRoute: () => chatGptRoute,
    chatGptE2eOrigin: () => chatGptE2eOrigin,
    desktopGoCore: () => desktopGoCore,
    goChatStartupProfile: () => goChatStartupProfile,
    directChatStart: () => directChatStart,
    setDirectChatStart: (value) => {
      directChatStart = value;
    },
    goReadonlyConversation: () => goReadonlyConversation,
    setGoReadonlyConversation: (value) => {
      goReadonlyConversation = value;
    },
    pendingChatGptReadonlyTask: chatTask.readonlyTask.get,
    setPendingChatGptReadonlyTask: chatTask.readonlyTask.set,
    pendingChatGptAttachmentTask: chatTask.attachmentTask.get,
    setPendingChatGptAttachmentTask: chatTask.attachmentTask.set,
    recoverableChatGptTask: recovery.task.get,
    setRecoverableChatGptTask: recovery.task.set,
    recoverableChatGptObservationPersisted: recovery.observationPersisted.get,
    setRecoverableChatGptObservationPersisted:
      recovery.observationPersisted.set,
    chatGptConversationStore: recovery.conversationStore.get,
    setChatGptConversation: recovery.conversation.set,
    chatGptTaskJournal: chatTask.journal.get,
    chatGptSignInGeneration: signIn.generation.get,
    setChatGptSignInGeneration: signIn.generation.set,
    chatGptSignInOpenGeneration: signIn.openGeneration.get,
    setChatGptSignInOpenGeneration: signIn.openGeneration.set,
    setChatGptSignInOutcome: signIn.outcome.set,
    selectedTaskId: () => selectedTaskId,
    browserHomeSurfaceOpen: () => browserHomeSurfaceOpen,
    setBrowserHomeSurfaceOpen: (value) => {
      browserHomeSurfaceOpen = value;
    },
    setSetupSignInCheck: signIn.check.set,
    attachmentStagingReady: chatTask.stagingReady.get,
    setAttachmentStagingReady: chatTask.stagingReady.set,
    desktopAdmission,
    chatGptSignInBlocked,
    liveTaskRoutes,
    liveTaskRegistry,
    readonlyAccountConfirmations,
    buildIdentity,
    activeDesktopIdentity,
    runtimeEnvironment,
    compiledGoCore,
    nativeWorkspace: {
      execute: async (request) => {
        const result = await nativeWorkspace.execute(request);
        if (!result.ok)
          return { ok: false, error: { code: result.error.code } };
        return result.value.kind === "workspace.text"
          ? {
              ok: true,
              value: {
                kind: "workspace.text",
                text: result.value.text,
                bytes: result.value.bytes,
              },
            }
          : { ok: true, value: { kind: "workspace.other" } };
      },
    },
    SIGN_IN_WINDOW_TITLE,
    statePaths,
    configurationFailure,
    embeddedBrowserEnabled,
    applyLayout,
    chatGptConversationContinuity,
    chatGptConversationAdmissionFailure,
    retainChatGptConversation,
    chatGptJournalObservation,
    chatGptAppPreSubmitObservation,
    chatGptAttachmentTaskPreview,
    chatGptReadonlyTaskPreview,
    attachmentStagingFailure,
    discardPreparedChatGptTask,
    discardPreparedReadonlyTask,
    withdrawGoReadonlyAdmission,
    readonlyAccountCurrent,
    selectedChatGptAttachmentPaths,
    selectedWorkspaceFile,
    workspaceReadFailure,
    captureChatStartupProfile,
    stageChatGptAttachments,
    verifyStagedChatGptAttachments,
    discardChatGptAttachments,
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
    deepTestAcknowledgements,
    deepTestRequests,
    configureNewProductRequest,
    configurationFailure,
    cancelStartupConnectorResume: () => {
      startupConnectorResumeCancelled = true;
    },
    suppressConnectorTransportCurrent: () =>
      connectorTransportWatch.current?.suppressCurrent(),
    invalidateConnectorTransport: () =>
      connectorTransportWatch.current?.invalidate(),
    connectorSetupReplies,
    configureSaveAndConnect: (command) =>
      configurationConnector().configureSaveAndConnect(command),
    connectorSetupRefusal: (command, code) =>
      configurationConnector().connectorSetupRefusal(command, code),
    directChatStart: () => directChatStart,
    goReadonlyConversation: () => goReadonlyConversation,
    readonlyAccountCommands,
  }));
}
let configurationObservedCache: ReturnType<
  typeof createConfigurationObserved
> | null = null;

async function configureDrainedWorkspaceChange(
  command: WorkspaceConfigurationCommand,
): Promise<ProductConfigurationResult> {
  return configurationDrain().configureDrainedWorkspaceChange(command);
}

async function configureNewProductRequest(
  value: unknown,
): Promise<ProductConfigurationResult> {
  return configurationPipeline().configureNewProductRequest(value);
}

// The E2E reply fault: one process-wide budget of dropped replies, built once
// from the environment and lent to the dispatch by reference.
const configurationReplyFault = createConfigurationReplyFault(process.env);

function deliverConfigurationReply(
  commandKind: string,
  result: ProductConfigurationResult,
): ProductConfigurationResult | Promise<ProductConfigurationResult> {
  return configurationDispatch().deliverConfigurationReply(commandKind, result);
}

async function configureAdmittedProduct(
  command: ProductConfigurationCommand,
): Promise<ProductConfigurationResult> {
  return configurationDispatch().configureAdmittedProduct(command);
}

function configurationDispatch() {
  return (configurationDispatchCache ??= createConfigurationDispatch({
    configuration: () => configuration,
    configurationFailure,
    configureProductObserved: (value) =>
      configurationObserved().configureProductObserved(value),
    operationsStore,
    configurationReplyFault,
    connectorCheck: () => connectorCheck(),
    configurationDeep: () => configurationDeep(),
    configurationComputer: () => configurationComputer(),
    configurationChatgpt: () => configurationChatgpt(),
    configurationSupport: () => configurationSupport(),
    configurationConnector: () => configurationConnector(),
    devProof: () => devProof(),
    configurationHost: () => configurationHost(),
    configurationModel: () => configurationModel(),
  }));
}
let configurationDispatchCache: ReturnType<
  typeof createConfigurationDispatch
> | null = null;

function publishRuntimeStatus(): void {
  runtimeStatus().publishRuntimeStatus();
}

function embeddedBrowserEnabled(): boolean {
  return embeddedBrowserSelected({
    environment: runtimeEnvironment,
    demoMode,
    legacySetupTestMode,
  });
}

function runtimeJson(
  pathname: string,
  method = "GET",
  body?: unknown,
): Promise<unknown> {
  return runtimeStatus().runtimeJson(pathname, method, body);
}

function contextFixture() {
  return (contextFixtureCache ??= createContextFixture({
    env: process.env,
    demoMode,
    liveTaskRegistry,
    contextHost,
    contextBinding,
    contextModel,
    buildHostCompactionHandoff,
  }));
}
let contextFixtureCache: ReturnType<typeof createContextFixture> | null = null;

function runContextFixtureControl(
  taskId: string,
  action: "compact-context-fixture" | "confirm-context-fixture",
): Promise<unknown> {
  return contextFixture().runContextFixtureControl(taskId, action);
}

function installIpc(): void {
  createIpc({
    ipcMain,
    window: () => window,
    updatesPanel,
    installedUpdates,
    desktopAdmission,
    windowMode,
    UPDATES_PANEL_SIZE,
    selectedVisibleTestPlacement,
    configuration: () => configuration,
    operationsStore,
    startupConnectionChecking: () => startupConnectionChecking,
    connectionAdmissionInProgress,
    runSelfTestCommand,
    desktopGoCore: () => desktopGoCore,
    installedUpdateCommandSchema: InstalledUpdateCommandSchema,
    bootstrap,
    runtimeJson,
    configureProduct,
    configurationFailure,
    readChatHistoryView,
    readRetiredRepliesView,
    runProductTaskCommand,
    taskFailure,
    setNavigationShortcuts: (value) => {
      navigationShortcuts = value;
    },
    installApplicationMenu,
    controlSchema,
    runContextFixtureControl,
    expectedTasks,
    runtime: () => runtime,
    taskSurfaceFailures,
    pendingComputer,
    section: () => section,
    setupOpen: () => setupOpen,
    shellOverlay: () => shellOverlay,
    selectedTaskId: () => selectedTaskId,
    chatGptRoute: () => chatGptRoute,
    liveTaskRoutes,
    applyRendererLayout,
  }).install();
}

function instance() {
  return (instanceCache ??= createInstance({
    app,
    stderr: process.stderr,
    desktopAdmission,
    launchIdentity,
    instanceRequest,
    primaryStartup,
    runtimeStopping: () => runtimeStopping,
    runtimeState: () => runtimeState,
    window: () => window,
    taskViewKinds,
    expectedTasks,
    ensureWindow,
    recoverWindowOpenFailure,
    writeInstanceAcknowledgement,
    waitForInstanceAcknowledgement,
    foreignAcknowledgementCount,
  }));
}
let instanceCache: ReturnType<typeof createInstance> | null = null;

function stopRuntime(): void {
  runtimeStopping = true;
  stopStreams();
  pendingComputer.clear();
  taskSurfaceFailures.clear();
  for (const lifetime of ownedLocalRuntimes.keys()) lifetime.requestStop();
}

function disposeChatGptRoutes(): void {
  for (const route of [...managedChatGptRoutes]) route.dispose();
  managedChatGptRoutes.clear();
  liveTaskRoutes.clear();
}

async function main(quitSignals: GracefulQuitSignals): Promise<void> {
  // First listener of the process, so startup and recovery Quits are traced
  // too. Observational: it never prevents, delays or changes a Quit.
  try {
    quit.trace.set(
      createQuitTrace({
        directory: statePaths().state,
        pid: process.pid,
      }),
    );
    app.prependListener("before-quit", () =>
      quit.trace
        .get()
        ?.record({ stage: "before-quit", during: quit.tracePhase.get() }),
    );
  } catch {
    quit.trace.set(null);
  }
  instance().listenForSecondInstance();
  const observeUpdateRelaunch = createUpdateRelaunchObserver({
    wait: waitForInstalledUpdateRelaunch,
    args: process.argv,
    directory,
    userData: () => app.getPath("userData"),
    build: buildIdentity,
    files: rawFs,
  });
  const stateRoot = statePaths().state;
  const startup = createStartup({
    app,
    stateRoot,
    compiledGoCore,
    installedUpdates,
    desktopAdmission,
    primaryInstanceLock: () => primaryInstanceLock,
    runtimeStopping: () => runtimeStopping,
    startupStage,
  });

  const previousHostAdmissionReady = await withInstalledStartupFence(
    process.argv,
    app.getPath("userData"),
    buildIdentity.buildId,
    observeUpdateRelaunch,
    startup.admit,
  );
  const freshStartup = startup.freshStartup();
  if (process.platform === "darwin") {
    app.dock?.setIcon(desktopBrandImage());
  }
  // Ordinary owner launch only: show a window at once while Go core,
  // settings, journals and task state start. Tests and background
  // launches keep their existing window policy.
  showStartupSplash();
  // N03/D2: the run marker is this generation's first durable runtime obligation and the
  // last thing it removes — only after a quit whose drain was confirmed (see
  // the quit drain's `record` below and `run-marker.ts`). A promotion that
  // finds it decides between "still running" (a live pid on this boot) and
  // "stopped without confirming its drain" (a dead pid, or another boot)
  // instead of trusting the previous quit's clean receipt after a crash. A
  // marker that cannot be written fails startup like any other state-root
  // failure would: an unmarked generation is one whose crash would go
  // unnoticed.
  // The startup lease has been released before configuration and ordinary
  // admission take the same lease. No nested owner or second lock is used.
  if (
    !(await cleanupAttachmentStaging(() =>
      cleanupChatGptAttachmentStaging(statePaths().attachmentStaging),
    ))
  )
    chatTask.stagingReady.set(false);
  configuration = createConfigurationService({
    root: statePaths().state,
    desktopGoCore: () => desktopGoCore,
    promotionLease: admissionLease(
      () => app.getPath("userData"),
      buildIdentity.buildId,
    ),
  });
  await runDesktopStartupBoundary("configuration", () =>
    configuration!.initialize(),
  );
  const { url: chatGptUrl, e2eOrigin: e2eChatGptOrigin } = selectChatGptHome(
    process.env,
  );
  chatGptHomeUrl = chatGptUrl;
  chatGptE2eOrigin = e2eChatGptOrigin;
  goChatStartupProfile = chatStartupProfile({
    environment: runtimeEnvironment,
    e2e: process.env.FAROL_E2E === "1",
    origin: chatGptE2eOrigin,
    settings: () => {
      const snapshot = configuration!.snapshot();
      return snapshot.status === "ready" ? snapshot.settings : null;
    },
    capture: captureChatStartupProfile,
  });
  // Configuration faults remain observable in the recovery UI. Without the
  // configured Computer identity, do not provision or start a Go profile.
  // Selected Go operations still refuse when their host is unavailable.
  if (compiledGoCore !== null && configuration.snapshot().status === "ready") {
    const currentSettings = () => {
      const snapshot = configuration!.snapshot();
      if (snapshot.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
      return snapshot.settings;
    };
    desktopGoCore = await runDesktopStartupBoundary("go-core", () =>
      startGoCore({
        startDesktopGoCore,
        operationsStore,
        compiledArtifact: compiledGoCore,
        compiledResources: compiledGoResources,
        compiledShell: compiledGoShell,
        runtimeEnvironment,
        directory,
        executablePath: () => process.execPath,
        realpathSync,
        freshStartup: () => freshStartup,
        previousHostAdmissionReady,
        computerMcpLifecycle,
        buildIdentity,
        installedUpdates,
        stateRoot,
        home: () => app.getPath("home"),
        settings: currentSettings,
        reportOwnedBackendLifecycle,
        reportQualificationObservation,
        browser: createCoreBrowser({
          createBrowser: createDesktopChatBrowser,
          createDriver: (dependencies) => new GoChatBrowserDriver(dependencies),
          partition: activeDesktopIdentity.chatGptPartition,
          operationsStore,
          startupProfile: () => goChatStartupProfile,
          homeUrl: () => chatGptHomeUrl,
          e2eOrigin: () => chatGptE2eOrigin,
          createRoute: createManagedChatGptRoute,
          displayProductName,
        }),
      }),
    );
    await startProcessAudit({
      core: () => desktopGoCore,
      operationsStore,
      archivedShell: () => computerMcpLifecycle().hasInterruptedShellHistory,
      warn: (message) => console.warn(message),
      setCollector: (collector) => {
        processAuditCollector = collector;
      },
      setObserver: (observer) => {
        processAuditObserver = observer;
      },
    });
    if (runtimeEnvironment === "dev")
      console.info(
        "FAROL_DEV_SHELL:" +
          JSON.stringify({
            schema: 1,
            buildId: buildIdentity.buildId,
            available: desktopGoCore.shellAvailable,
          }),
      );
    await runDesktopStartupBoundary("go-settings", () =>
      connectGoSettings({
        configuration: () => configuration,
        core: () => desktopGoCore,
        window: () => window,
        admissionClosed: () => desktopAdmission.closed(),
        ownerId: "owner-desktop",
        configurationChanged: channels.configurationChanged,
      }),
    );
  }
  agent.store.set(
    new PrivateProductAgentStore({
      root: statePaths().productAgentInputs,
    }),
  );
  connectorCredentialStore = new PrivateConnectorKeyStore({
    root: statePaths().secureMcpCredential,
  });
  secureMcpConnectorRuntime = new SecureMcpConnectorRuntime(
    {
      root: statePaths().secureMcpConnector,
      homePath: await codexHostProcessHomePath(),
      tempPath: app.getPath("temp"),
      electronPath: installedUpdates.resources().executable,
      recheckExecution: installedUpdates.resources().recheck,
    },
    { onLifecycleObservation: reportOwnedBackendLifecycle },
  );
  // Starts with the app, on the persisted port, and never autospawns a
  // host: see Decisions.md N04, item 1. The real chat-turn route (packet
  // N04c) is the already-running Route B provider: `routeBModelTurnHandler`
  // reads `routeBRuntime` at call time (it starts after this endpoint does,
  // via `contextHost.initializeRouteBRuntime()` below, and can also close before it), so
  // a request before start or after close still answers
  // FAROL_MODEL_ROUTE_UNAVAILABLE, never silently dropped or fabricated.
  // The one exception is this exact E2E seam: with FAROL_E2E=1 *and*
  // FAROL_MODEL_E2E_SYNTHETIC_REPLY set, requests get a synthetic
  // completed reply instead — proof that the "connected" indicator only
  // lights up once a request is actually served, with no real Codex or
  // ChatGPT account involved. It never activates outside that double gate.
  const modelSyntheticReply =
    process.env.FAROL_E2E === "1"
      ? process.env.FAROL_MODEL_E2E_SYNTHETIC_REPLY
      : undefined;
  modelLifecycle = createModelEndpoint({
    enabled: FAROL_MODEL_ENABLED,
    syntheticReply: modelSyntheticReply,
    stateRoot: statePaths().modelEndpoint,
    model: ROUTE_B_MODEL,
    createLifecycle: (options) => new FarolModelLifecycle(options),
    recordTurn: (handler) => recordedModelTurn(operationsStore(), handler),
    recordCompaction: (handler) =>
      recordedCompaction(operationsStore(), handler),
    syntheticTurn: syntheticModelTurnHandler,
    routeBTurn: () =>
      routeBModelTurnHandler(() => contextHost.routeB.get()?.endpoint ?? null),
    routeBCompaction: () =>
      routeBModelCompactionHandler(
        () => contextHost.routeB.get()?.endpoint ?? null,
      ),
  });
  // Published to the owner above, before the start is awaited: a Quit during
  // the start still sees and closes it.
  if (modelLifecycle) await startModelEndpoint(modelLifecycle);
  try {
    const credential = await connectorCredentialStore.status();
    const snapshot = configuration.snapshot();
    if (
      snapshot.status === "ready" &&
      snapshot.settings.connectors.secureMcp.credential !== credential
    ) {
      await configuration.recordSecureMcpCredential(credential);
    }
  } catch {
    connectorCredentialStore = null;
  }
  // Assigned once at startup, so the narrowed value is safe to keep.
  const startupConfiguration = configuration;
  await recoverChatGptTaskJournal<
    PrivateChatGptTaskJournal,
    ChatGptTaskJournalRecord,
    ChatGptTaskJournalResult
  >({
    freshStartup,
    create: () =>
      new PrivateChatGptTaskJournal({
        root: statePaths().chatGptTaskJournal,
      }),
    recordObservation: (result) =>
      startupConfiguration.recordChatGptObservation(
        chatGptJournalObservation(result),
      ),
    setJournal: chatTask.journal.set,
    setRecoverableTask: recovery.task.set,
    setObservationPersisted: recovery.observationPersisted.set,
  });
  const deepTests = await recoverDeepTests(() =>
    recoverDeepTestAttempts(statePaths().state, (work) =>
      journalUnderPromotionLease(liveTaskRegistry, work),
    ),
  );
  if (deepTests.ready) recovery.deepTests.set(deepTests.tests);
  recovery.deepTestsReady.set(deepTests.ready);
  const retainedConversation = await recoverChatGptConversation<
    PrivateChatGptConversationStore,
    ChatGptConversationRecord
  >({
    create: () =>
      new PrivateChatGptConversationStore({
        root: statePaths().chatGptConversation,
      }),
    canonicalUrl: (url) =>
      canonicalChatGptConversationUrl(url, e2eChatGptOrigin),
    setStore: recovery.conversationStore.set,
    setConversation: recovery.conversation.set,
  });
  const chatGptInitialUrl = retainedConversation.retainedUrl ?? chatGptUrl;
  chatGptRoute = createManagedChatGptRoute({
    homeUrl: chatGptUrl,
    initialUrl: chatGptInitialUrl,
    onNavigationHistoryChanged: (state) =>
      window?.webContents.send(channels.browserHistoryState, {
        taskId: "",
        ...state,
      }),
    e2eOrigin: e2eChatGptOrigin,
    parent: () => window,
    ...chatGptWindowPresentationOption(),
    ...(embeddedBrowserEnabled()
      ? { surfaceFactory: signInChatGptSurfaceFactory() }
      : {}),
    ...(process.env.FAROL_E2E === "1" && chatGptE2eOrigin !== null
      ? { taskTimeoutMs: 5_000, taskPollMs: 50 }
      : {}),
    onSignInOutcome: (status, diagnostic) => {
      signIn.outcome.set(diagnostic);
      const closing = signIn.openGeneration.take();
      void recordChatGptSignInOutcome(closing, status);
    },
    onSignInBlocked: (diagnostic) => {
      chatGptSignInBlocked.record(diagnostic);
    },
    ...(runtimeEnvironment === "dev"
      ? {
          onSignInStatusDiagnostic: (
            value: Readonly<{
              reason: string;
              opening: boolean;
              taskInFlight: boolean;
              loading: boolean;
              pageState: string | null;
            }>,
          ) =>
            console.error("FAROL_SIGN_IN_OBSERVATION:" + JSON.stringify(value)),
        }
      : {}),
    onLoadStateChanged: (state) => {
      if (!embeddedBrowserEnabled()) return;
      // Retained document readiness survives concealment and sign-in. Current
      // layout alone decides whether its native surface is visible or focused.
      applyLayout();
      window?.webContents.send(channels.browserRouteState, { state });
    },
  });
  await runDesktopStartupBoundary("task-state", async () => {
    await initializeLiveTaskState();
    await recoverProductAgentExpiry();
  });
  await runDesktopStartupBoundary("context", async () => {
    await contextHost.initializeCodexContextController();
    await contextHost.reconcileContextAfterRestart();
    await bridge.initializeCallerRelay();
    await bridge.initializeSavedChatBridge();
    await contextHost.initializeRouteBRuntime();
  });
  const configured = configuration.snapshot();
  const initialSettings =
    configured.status === "ready" ? configured.settings : null;
  const entry = startupEntry({
    environment: activeDesktopIdentity.environment,
    demoMode,
    legacySetupTestMode,
    settings: initialSettings,
  });
  section = entry.section;
  setupOpen = entry.setupOpen;
  if (entry.sidebarMode !== null) sidebarMode = entry.sidebarMode;
  if (startupDelayMs > 0) {
    startupStage("before-delay");
    await delay(startupDelayMs);
    startupStage("delay-complete");
  }
  installIpc();
  installApplicationMenu();
  // Hidden tests own no visible status item. Ordinary owner launch gets one.
  let disposeMenuBarOnQuit: (() => void) | null = null;
  const disposeMenuBar = await startMenuBar({
    enabled: nativeMenuBarEnabled(),
    boundary: (create) => runDesktopStartupBoundary("native-menu", create),
    create: createMenuBar,
    reopen: () => {
      void reopenWindow();
    },
    runningTask: () =>
      productTasksState().tasks.find((item) => item.lifecycle === "running") ??
      null,
    showTask: (taskId) => {
      selectedTaskId = taskId;
      section = "browser";
      shellOverlay = "none";
      applyLayout();
      publishLayout();
    },
    requestUpdates: () => {
      requestUpdates();
    },
    quit: () => {
      app.quit();
    },
    connection: currentConnectionStatus,
    attached: menuBarAttached({
      captureConnectionStatus,
      connectionStatusCurrent,
      configuration: () => configuration,
      workspaceMutationOccupied: () =>
        desktopAdmission.occupied("workspace-mutation"),
      buildId: buildIdentity.buildId,
    }),
  });
  if (disposeMenuBar) {
    disposeMenuBarOnQuit = disposeMenuBar;
    app.once("will-quit", disposeMenuBar);
  }
  await runDesktopStartupBoundary("local-runtime", startRuntime);
  await runDesktopStartupBoundary("main-window", ensureWindow);
  // Warm the retained browser in its isolated profile while Setup is visible.
  // The existing layout owns visibility; this never signs in or submits a turn.
  if (embeddedBrowserEnabled()) void chatGptRoute?.preload().catch(() => {});
  screen.on("display-added", reconcileVisibleTestDisplay);
  screen.on("display-removed", reconcileVisibleTestDisplay);
  screen.on("display-metrics-changed", reconcileVisibleTestDisplay);
  app.on("activate", reopenWindow);
  assembleQuit({
    app,
    process,
    session,
    activeDesktopIdentity,
    statePaths,
    windowMode,
    selectedVisibleTestPlacement,
    trace: quit.trace.get,
    drained: quit.drained,
    announce: () => announceDrainedQuit(),
    drainedExit: () => e2eDrainedExitObservation()?.(),
    disposeMenuBar: () => disposeMenuBarOnQuit?.(),
    desktopAdmission,
    cancelConnectorResume: () => {
      startupConnectorResumeCancelled = true;
    },
    connectorStartCancellation: () => connectorStartCancellation,
    processAuditObserver: () => processAuditObserver,
    connectorTransportWatch,
    connectorTransportTimer,
    connectorConnection,
    isolatedE2EHome,
    connectorStatusTimer,
    installedUpdates,
    operationsLog: openedOperationsStore,
    processAuditCollector: () => processAuditCollector,
    takeAttachmentTask: chatTask.attachmentTask.take,
    takeAgentCheck: agent.check.take,
    takeProductAgent: agent.session.take,
    takePersistedProductAgentExpiry: agent.expiry.take,
    hostCheckClients,
    secureMcpConnectorRuntime: () => secureMcpConnectorRuntime,
    desktopGoCore: () => desktopGoCore,
    savedBridge: bridge.saved,
    connectorStartInFlight: () => connectorStartInFlight,
    startupConnectionChecking: () => startupConnectionChecking,
    stopAndConfirmComputerMcp,
    operationsStore,
    takeModelLifecycle: () => {
      const model = modelLifecycle;
      modelLifecycle = null;
      return model;
    },
    routeB: contextHost.routeB,
    relay: bridge.relay,
    disposeChatGptRoutes,
    disposeRuntimeTaskViews: () => disposeTaskViews("runtime"),
    ownedLocalRuntimes,
    stopRuntime,
  });
  quit.tracePhase.set("running");
  app.on("window-all-closed", () => {
    if (windowAllClosedAction(process.platform) === "quit") app.quit();
  });
  quitSignals.ready();
  void installedUpdates.initialize();
  // A reboot can renumber the startup volume; with path-bound approval that no
  // longer refuses calls, so the connector resumes normally. A folder that is
  // gone has its check withdrawn first; if that withdrawal fails, do not
  // resume at all.
  const driftSettled = await withdrawDriftedWorkspaceChecksAtLaunch();
  void startConnectorResume({
    resume: resumeComputerConnector,
    launch: {
      environment: runtimeEnvironment,
      buildEnvironment,
      buildId: buildIdentity.buildId,
      previousRunClean: previousHostAdmissionReady,
    },
    driftSettled,
    snapshot: () => configuration!.snapshot(),
    cancelled: () => startupConnectorResumeCancelled,
    desktopAdmission,
    verifyWorkspace: (workspaceId) =>
      configureProduct({ kind: "computer.verify-workspace", workspaceId }),
    start: () => connectorStart().startSecureMcpConnector(false, true),
    startupStage,
    window: () => window,
    startConnectorTransportWatch,
    finishConnectionCheck: () => {
      startupConnectionChecking = false;
    },
  });
}

const primaryInstanceLock = app.requestSingleInstanceLock(instanceRequest);
runPrimaryStartup({
  primaryInstanceLock,
  runtimeEnvironment,
  process,
  app,
  dialog,
  startupStage,
  instance,
  initialize: () =>
    main(
      createGracefulQuitSignals({
        signals: process,
        requestQuit: () => app.quit(),
        isQuitting: () => desktopAdmission.quitInProgress,
        observe: (signal, ignored) =>
          quit.trace.get()?.record({ stage: "signal", signal, ignored }),
      }),
    ),
  primaryStartup,
  publishInstallProof: () =>
    publishManualInstallStartupProof(process.argv, buildIdentity, process.pid),
  closeStartupSplash,
  desktopGoCore: () => desktopGoCore,
});
