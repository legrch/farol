import { app, session } from "electron";
import { e2eDrainedExitObservation } from "../window/bootstrap";
import type { ComputerConnectorRestart } from "../engine/bridge/wire";
import { startConnectorResume } from "../computer/connector/launch";
import { assembleQuit } from "../host/quit/quit";
import type { Sequence } from "../host/startup/sequence";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// Quit is assembled right after admission, before any owner opens, and Farol's
// own signal handling with it. The connector resumes once the window opens.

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
  const endOverdue = assembleQuit({
    app,
    process,
    session,
    activeDesktopIdentity,
    statePaths,
    windowMode,
    selectedVisibleTestPlacement: done.selectedVisibleTestPlacement,
    trace: cells.quit.trace.get,
    drained: cells.quit.drained,
    launcherGone: cells.quit.launcherGone.get,
    launcherWatched: cells.quit.launcherWatched.get,
    announce: (drained) =>
      parts.announceQuit(drained, base.update.shouldRestart()),
    drainedExit: () => e2eDrainedExitObservation()?.(),
    disposeMenuBar: () => cells.quit.menuBar.get()?.(),
    startup,
    runWitness: admission.runWitness,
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
    operationsLog: done.openedOperationsStore,
    stagingCleanups: cells.chatTask.stagingCleanups,
    desktopGoCore: cells.desk.goCore.get,
    stopTaskAdmission: () => done.operationLedger.stop(),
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
    disposeChatGptRoutes: done.disposeChatGptRoutes,
    disposeRuntimeTaskViews: () => done.disposeTaskViews("runtime"),
    stopRuntime: done.stopRuntime,
  });
  cells.quit.armDeadline(endOverdue);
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
    },
    facts: done.desktopFacts,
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
