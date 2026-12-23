import { app, BrowserWindow, dialog, powerMonitor } from "electron";
import { promises as rawFs } from "original-fs";
import { startCodexCallerRelay } from "../../../src/apps/desktop/codex-caller-relay";
import { createInstalledUpdateRuntime } from "../update/runtime";
import { startSavedChatBridge } from "../../../src/apps/desktop/saved-chat-bridge";
import { ChatGptSignInBlockLedger } from "../../../src/apps/desktop/chatgpt/route";
import { channels } from "../../../src/pkg/ipc/channels";
import { createOperationLedger } from "../chat/ledger";
import { createPreparedTasks } from "../chat/prepared";
import { createRetainedConversation } from "../chat/retained";
import { assembleConnector } from "../connector/assembly";
import { DesktopAdmission } from "../host/admission";
import { retainedRoutes } from "../host/stop";
import { exposeRelayDirectory } from "../host/witness";
import { createBridge } from "../runtime/bridge";
import { createUpdateDockAttention } from "../update/attention";
import { createInstalledUpdateHost } from "../update/host";
import { configurationNotice } from "../window/notify";
import type { DesktopBase } from "./base";
import type { ShellStep } from "./shell";
import type { TaskStep } from "./tasks";

// Admission, the connector, the installed update host and the two local
// bridges. Nothing here starts; each reads later owners when it runs.

type ConnectorPorts = Parameters<typeof assembleConnector>[0];

export type ServiceStepPorts = Pick<
  ConnectorPorts,
  "e2eTunnelClientExecutable" | "verifyTunnelClientExecutable"
> &
  Readonly<{ applyLayout: () => void }>;

export function composeServices(
  base: DesktopBase,
  done: TaskStep & ShellStep,
  later: ServiceStepPorts,
) {
  const { cells, parts } = base;
  const {
    buildIdentity,
    buildEnvironment,
    runtimeEnvironment,
    isolatedE2EHome,
    activeDesktopIdentity,
    statePaths,
    windowMode,
    allowPrimaryDisplay,
    sidecarDisplayOnly,
  } = base.environment;
  // Go's ledger of ChatGPT operations, over whichever core is there.
  const operationLedger = createOperationLedger(
    () => cells.desk.goCore.get()?.operations ?? null,
  );
  // Go's prepared ChatGPT task; its removals of copies are what Quit waits for.
  const preparedTasks = createPreparedTasks(
    () => cells.desk.goCore.get()?.preparedTasks ?? null,
    operationLedger,
    cells.chatTask.stagingCleanups,
    () =>
      (
        cells.chatTask.readonlyTask.get() ??
        cells.chatTask.attachmentTask.get()
      )?.operationId,
  );
  // Go's saved conversation, as it last answered it.
  const retainedConversation = createRetainedConversation(
    () => cells.desk.goCore.get()?.retainedConversation ?? null,
  );
  // Pending owners are read lazily; construction does not observe later state.
  const desktopAdmission = new DesktopAdmission({
    chatGptReadonlyTask: () => cells.chatTask.readonlyTask.get() !== null,
    directChatStart: () => cells.chat.directStart.get() !== null,
    chatGptAttachmentTask: () => cells.chatTask.attachmentTask.get() !== null,
    workspaceEdit: () => cells.work.edit.get() !== null,
    computer: () => cells.views.pendingComputer.size > 0,
    codexAgent: () => done.codexAgentOperationActive(),
    hostCheck: () => cells.work.hostCheckClients.size > 0,
    connectorStart: () => cells.connector.startInFlight.get() !== null,
  });
  // The connector host; see apps/desktop/connector/assembly. Supervision is
  // built here, where its status tracker always was, and reads each owner below
  // when a predicate runs.
  const connectorHost = assembleConnector({
    state: cells.connector,
    configuration: cells.desk.configuration.get,
    desktopGoCore: cells.desk.goCore.get,
    window: cells.view.window.get,
    selectedTaskId: cells.surface.selectedTaskId.get,
    chatGptRoute: cells.chat.route.get,
    liveTaskRoutes: () => done.liveTaskRoutes,
    summaryFenceRecovery: () => done.contextHost.recovery.get(),
    installedUpdates: () => installedUpdates,
    savedChatBridge: () => bridge.saved,
    powerMonitor: () => powerMonitor,
    desktopAdmission,
    authorityTransitions: cells.authority.transitions,
    buildIdentity,
    directory: base.directory,
    runtimeEnvironment,
    isolatedE2EHome,
    statePaths,
    operationsStore: done.operationsStore,
    codexAgentOperationActive: done.codexAgentOperationActive,
    configurationFailure: base.configurationFailure,
    transitionRefusal: base.transitionRefusal,
    e2eTunnelClientExecutable: later.e2eTunnelClientExecutable,
    verifyTunnelClientExecutable: later.verifyTunnelClientExecutable,
    embeddedBrowserEnabled: base.embeddedBrowserEnabled,
    chatGptTaskAdmissionReady: base.chatGptTaskAdmissionReady,
    showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),
    createLifecycle: parts.createComputerLifecycle,
    clearConnectorVerificationReceipt: parts.clearConnectorVerificationReceipt,
  });

  const installedUpdates = createInstalledUpdateHost({
    buildEnvironment,
    sidecarOnly:
      windowMode === "secondary-visible" &&
      sidecarDisplayOnly &&
      !allowPrimaryDisplay,
    directory: base.directory,
    build: buildIdentity,
    goCoreArtifact: base.declarations.compiledGoCore,
    physicalFiles: rawFs,
    createRuntime: createInstalledUpdateRuntime,
    idleCheckMs: parts.updateIdleCheckMs,
    createHelperLifetime: parts.createDesktopHelperLifetime,
    operations: done.operationsStore,
    userData: () => app.getPath("userData"),
    quit: () => app.quit(),
    publish: (view) => {
      cells.view.window
        .get()
        ?.webContents.send(channels.installedUpdateState, view);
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
    configurationChanged: configurationNotice(cells.view.window.get),
    admission: desktopAdmission,
    configuration: cells.desk.configuration.get,
    authorityTransitions: cells.authority.transitions,
    taskMutations: () => done.taskMutations,
    connector: cells.connector.runtime.get,
    routes: () => [
      ...done.managedChatGptRoutes,
      ...retainedRoutes(cells.chat.route.get()),
    ],
    saved: async () =>
      (await done.taskOwner.saved()) &&
      (await retainedConversation.saved()) &&
      (await operationLedger.saved()),
    launchRoot: () => statePaths().secureMcpLaunch,
    stopConnector: connectorHost.stopAndConfirmComputerMcp,
    startConnector: (...args) =>
      connectorHost.start().startSecureMcpConnector(...args),
    stage: done.startupStage,
    applyLayout: later.applyLayout,
  });

  // The most recent content-free block the sign-in surface reported (host,
  // permission name, or load-failure code only — see
  // `ChatGptSignInBlockedDiagnostic`). The ledger starts every sign-in attempt
  // clean, so a stale block from a previous attempt is never shown as current
  // (UX34-07); the rule itself is unit-tested with the ledger.
  const chatGptSignInBlocked = new ChatGptSignInBlockLedger();
  // The relay and the saved-chat bridge own their handles; the composition
  // reads and clears them through the cells the owner exposes.
  const bridge = createBridge({
    statePaths,
    isolatedE2EHome,
    runtimeEnvironment,
    activeDesktopIdentity,
    buildIdentity,
    env: process.env,
    configuration: cells.desk.configuration.get,
    summaryExecutionFence: () => done.contextHost.fence.get(),
    window: cells.view.window.get,
    chatGptHomeUrl: cells.chat.homeUrl.get,
    chatGptE2eOrigin: cells.chat.e2eOrigin.get,
    createManagedChatGptRoute: done.createManagedChatGptRoute,
    showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),
    startCodexCallerRelay,
    startSavedChatBridge,
    createSavedChatHandoff: parts.createSavedChatHandoff,
  });
  exposeRelayDirectory(app, process.env, () => bridge.directoryWitness.get());

  return {
    desktopAdmission,
    connectorHost,
    installedUpdates,
    chatGptSignInBlocked,
    bridge,
    operationLedger,
    preparedTasks,
    retainedConversation,
  };
}

export type ServiceStep = ReturnType<typeof composeServices>;
