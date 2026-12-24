import { app, session } from "electron";
import type { GracefulQuitSignals } from "../quit/signal";
import { e2eDrainedExitObservation } from "../bridge/bootstrap";
import type { ComputerConnectorRestart } from "../bridge/wire";
import { startConnectorResume } from "../connector/launch";
import { assembleQuit } from "../host/quit";
import type { Sequence } from "../host/sequence";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// Quit is assembled right after admission, before any owner opens. Farol's own
// signal handling, the update check and the connector's launch resume keep their
// later moment, the window. Electron's default handler may ask to quit before
// that, on a signal, and that Quit already starts the drain.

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
    connectorTransportWatch: connectorHost.connectorTransportWatch,
    connectorTransportTimer: connectorHost.connectorTransportTimer,
    connectorConnection: connectorHost.connectorConnection,
    isolatedE2EHome,
    connectorStatusTimer: connectorHost.connectorStatusTimer,
    installedUpdates: done.installedUpdates,
    operationsLog: done.openedOperationsStore,
    takeAttachmentTask: cells.chatTask.attachmentTask.take,
    preparedTasks: done.preparedTasks,
    stagingCleanups: cells.chatTask.stagingCleanups,
    takeAgentCheck: cells.agent.check.take,
    takeProductAgent: cells.agent.session.take,
    takePersistedProductAgentExpiry: cells.agent.expiry.take,
    hostCheckClients: cells.work.hostCheckClients,
    desktopGoCore: cells.desk.goCore.get,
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
    settleConnectorStops: done.connectorStops.settle,
    connectorStopsEnded: done.connectorStops.ended,
    connectorStartInFlight: cells.connector.startInFlight.get,
    startupConnectionChecking: cells.connector.startupChecking.get,
    takeModelLifecycle: cells.desk.modelLifecycle.take,
    routeB: done.contextHost.routeB,
    relay: done.bridge.relay,
    disposeChatGptRoutes: done.disposeChatGptRoutes,
    disposeRuntimeTaskViews: () => done.disposeTaskViews("runtime"),
    stopRuntime: done.stopRuntime,
  });
}

/** The window exists: Farol's signal handling and the update check begin. */
export function armSignals(
  base: DesktopBase,
  done: DesktopSteps,
  quitSignals: GracefulQuitSignals,
): void {
  const { cells } = base;
  cells.quit.tracePhase.set("running");
  quitSignals.ready();
  void done.installedUpdates.initialize();
}

/**
 * Shows what Go shows of the connector and tells it the launch is done, or that
 * a lost engine was replaced. `replaced` says more of the second. A Stop of the
 * owner that has no answer is made first.
 */
export function resumeConnector(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  driftSettled: boolean,
  replaced?: Readonly<{
    ran: boolean;
    restarts: readonly ComputerConnectorRestart[];
    cancelled: () => boolean;
  }>,
): void {
  const { cells } = base;
  const { buildEnvironment, runtimeEnvironment } = base.environment;
  const { connectorHost, connectorStops } = done;
  connectorHost.followConnection(connectorStops.look);
  void startConnectorResume({
    connection: () => cells.desk.goCore.get()?.connection ?? null,
    launch: {
      environment: runtimeEnvironment,
      buildEnvironment,
      previousRunClean: admission.previousHostAdmissionReady,
      settled: driftSettled,
    },
    stops: connectorStops,
    replaced: replaced ?? null,
    restarts: replaced?.restarts ?? [],
    cancelled:
      replaced?.cancelled ?? cells.connector.startupResumeCancelled.get,
    desktopAdmission: done.desktopAdmission,
    startupStage: done.startupStage,
    window: cells.view.window.get,
    startConnectorTransportWatch: connectorHost.startConnectorTransportWatch,
    finishConnectionCheck: () => {
      cells.connector.startupChecking.set(false);
    },
  });
}
