import { app, session } from "electron";
import { resumeComputerConnector } from "../connector/resumption";
import type { ProductConfigurationService } from "../configuration/product";
import type { GracefulQuitSignals } from "../quit/signal";
import { e2eDrainedExitObservation } from "../bridge/bootstrap";
import { startConnectorResume } from "../connector/resume";
import { assembleQuit } from "../host/quit";
import type { Sequence } from "../host/sequence";
import { quitOnLastWindow } from "../window/listen";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// Quit is assembled right after admission, before any owner opens. Farol's own
// signal handling, its last-window Quit, the update check and the connector's
// launch resume keep their later moment, the window. Electron's default
// handlers may ask to quit before that, on a signal or when the last window
// closes, and that Quit already starts the drain.

export function armQuit(
  base: DesktopBase,
  done: DesktopSteps,
  startup: Sequence,
  admission: Admission,
): void {
  const { cells, parts } = base;
  const { isolatedE2EHome, activeDesktopIdentity, statePaths, windowMode } =
    base.environment;
  const { connectorHost } = done;
  assembleQuit({
    app,
    process,
    session,
    activeDesktopIdentity,
    statePaths,
    windowMode,
    selectedVisibleTestPlacement: done.selectedVisibleTestPlacement,
    trace: cells.quit.trace.get,
    drained: cells.quit.drained,
    announce: () => parts.announceDrainedQuit(),
    drainedExit: () => e2eDrainedExitObservation()?.(),
    disposeMenuBar: () => cells.quit.menuBar.get()?.(),
    startup,
    previousHostAdmissionReady: admission.previousHostAdmissionReady,
    compiledGoCore: base.declarations.compiledGoCore,
    desktopAdmission: done.desktopAdmission,
    cancelConnectorResume: () => {
      cells.connector.startupResumeCancelled.set(true);
    },
    connectorStartCancellation: cells.connector.startCancellation.get,
    processAuditObserver: cells.desk.processAuditObserver.get,
    connectorTransportWatch: connectorHost.connectorTransportWatch,
    connectorTransportTimer: connectorHost.connectorTransportTimer,
    connectorConnection: connectorHost.connectorConnection,
    isolatedE2EHome,
    connectorStatusTimer: connectorHost.connectorStatusTimer,
    installedUpdates: done.installedUpdates,
    operationsLog: done.openedOperationsStore,
    processAuditCollector: cells.desk.processAuditCollector.get,
    takeAttachmentTask: cells.chatTask.attachmentTask.take,
    preparedTasks: done.preparedTasks,
    stagingCleanups: cells.chatTask.stagingCleanups,
    takeAgentCheck: cells.agent.check.take,
    takeProductAgent: cells.agent.session.take,
    takePersistedProductAgentExpiry: cells.agent.expiry.take,
    hostCheckClients: cells.work.hostCheckClients,
    secureMcpConnectorRuntime: cells.connector.runtime.get,
    desktopGoCore: cells.desk.goCore.get,
    savedBridge: done.bridge.saved,
    stopTaskAdmission: () => {
      done.operationLedger.stop();
      done.stopTaskAdmission();
    },
    // One order inside one deadline, ahead of the core's close: the admitted
    // commands and the task saves, then the conversation their tasks are kept
    // in, then the ledger.
    closeTaskSaves: (deadlineAt) =>
      done.operationLedger.seal(
        deadlineAt,
        done.retainedConversation.seal(
          deadlineAt,
          done.operationLedger.ended(
            deadlineAt,
            done.closeLiveTaskSaves(deadlineAt),
          ),
        ),
      ),
    commandsEnded: (deadlineAt) =>
      done.operationLedger.ended(deadlineAt, Promise.resolve()),
    connectorStartInFlight: cells.connector.startInFlight.get,
    startupConnectionChecking: cells.connector.startupChecking.get,
    stopAndConfirmComputerMcp: connectorHost.stopAndConfirmComputerMcp,
    operationsStore: done.operationsStore,
    takeModelLifecycle: cells.desk.modelLifecycle.take,
    routeB: done.contextHost.routeB,
    relay: done.bridge.relay,
    disposeChatGptRoutes: done.disposeChatGptRoutes,
    disposeRuntimeTaskViews: () => done.disposeTaskViews("runtime"),
    ownedLocalRuntimes: cells.run.owned,
    stopRuntime: done.stopRuntime,
  });
}

/**
 * The window exists: Farol's signal handling, its last-window Quit and the
 * update check begin.
 */
export function armSignals(
  base: DesktopBase,
  done: DesktopSteps,
  quitSignals: GracefulQuitSignals,
): void {
  const { cells } = base;
  cells.quit.tracePhase.set("running");
  quitOnLastWindow(app, process.platform);
  quitSignals.ready();
  void done.installedUpdates.initialize();
}

/** Begins the connector's launch resume; see apps/desktop/connector/resume. */
export function resumeConnector(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  configuration: ProductConfigurationService,
  driftSettled: boolean,
): void {
  const { cells } = base;
  const { buildIdentity, buildEnvironment, runtimeEnvironment } =
    base.environment;
  const { connectorHost } = done;
  void startConnectorResume({
    resume: resumeComputerConnector,
    launch: {
      environment: runtimeEnvironment,
      buildEnvironment,
      buildId: buildIdentity.buildId,
      previousRunClean: admission.previousHostAdmissionReady,
    },
    driftSettled,
    snapshot: () => configuration.snapshot(),
    cancelled: cells.connector.startupResumeCancelled.get,
    desktopAdmission: done.desktopAdmission,
    verifyWorkspace: (workspaceId) =>
      done.configureProduct({ kind: "computer.verify-workspace", workspaceId }),
    start: () => connectorHost.start().startSecureMcpConnector(false, true),
    startupStage: done.startupStage,
    window: cells.view.window.get,
    startConnectorTransportWatch: connectorHost.startConnectorTransportWatch,
    finishConnectionCheck: () => {
      cells.connector.startupChecking.set(false);
    },
  });
}
