import type { Session } from "electron";
import { createQuitDrain } from "./drain";
import { writeQuitReceipt } from "./record/store";
import { removeRunMarker, type RunWitness } from "../recovery/marker";
import { createBeforeQuit } from "./before";
import { createQuitExit, type QuitExitPorts } from "./exit";
import { createStorageFlush } from "./flush";
import { createForceQuit } from "./force";
import { createRecordGate } from "./gate";
import { QUIT_PANEL_SIZE, createQuitProgressWindow } from "./notice/panel";
import { createQuitTerminal } from "./terminal";
import { prepareAfterStartup } from "./startup";
import type { QuitTrace } from "./record/trace";
import type { DesktopAdmission } from "../admission";
import type { Cell } from "../cell";
import { quitClaim, type ClaimPorts } from "./claim";
import { quitCollect, type CollectPorts } from "./collect";

import { recordQuit, type RecordPorts } from "./record/record";
import type { Sequence } from "../startup/sequence";

// The graceful Quit: its terminal owners, the drain with its claim, collect and
// record steps, and the `before-quit` listener that starts it. Main keeps every
// owner; each of its `let`s arrives as a port read (or taken) when the step
// runs. Building it starts nothing: the listener is the only effect.

// Includes the bounded Go retirement/ACK, exact child exit and terminal recorder.
const QUIT_DRAIN_DEADLINE_MS = 60_000;
const QUIT_PREPARATION_MS = 10_000;
// Leave room for 10 seconds of preparation and 60 seconds of draining.
export const LAUNCHER_TIMEOUT_MS = 90_000;
const QUIT_RECORD_RESERVE_MS = 2_000;
// The longest the operations log's last flush may hold the core's close back.
const QUIT_LOG_FLUSH_MS = QUIT_RECORD_RESERVE_MS / 2;
// Leave at least 40 seconds of the normal post-preparation drain for Go core
// and recording. This bounds the whole dependent close, not a renewed budget.
const CONNECTOR_START_QUIT_BUDGET_MS = 8_000;
// For the admitted task turns to end and their saves to be written; past this
// Quit goes on without them.
const TASK_SAVE_QUIT_BUDGET_MS = 8_000;

// For Go's answer that it admits nothing more; the stop does not depend on it.
const FACTS_QUIT_BUDGET_MS = 2_000;

export type QuitPorts = Readonly<
  Omit<ClaimPorts, "desktopAdmission" | "process"> &
    Omit<
      CollectPorts,
      | "connectorStartQuitBudgetMs"
      | "flushOperationsLog"
      | "now"
      | "startupConfirmed"
      | "told"
      | "toldQuitBudgetMs"
      | "taskSaveQuitBudgetMs"
    > &
    Pick<RecordPorts, "operationsLog"> & {
      app: Readonly<{
        on: (
          event: "before-quit",
          listener: (event: Readonly<{ preventDefault(): void }>) => void,
        ) => unknown;
        exit: (code: number) => void;
      }>;
      process: ClaimPorts["process"] & Pick<NodeJS.Process, "kill" | "pid">;
      session: Readonly<{
        defaultSession: Session;
        fromPartition: (partition: string) => Session;
      }>;
      activeDesktopIdentity: Readonly<{
        chatGptPartition: string;
        runtimePartition: string;
      }>;
      statePaths: () => Readonly<{ state: string }>;
      windowMode: string;
      selectedVisibleTestPlacement: (
        size: typeof QUIT_PANEL_SIZE,
      ) => Readonly<{ bounds: Electron.Rectangle }>;
      desktopAdmission: Pick<DesktopAdmission, "beginQuit" | "told">;
      /** Quit's diagnostic trace; absent when it could not be opened. */
      trace: () => QuitTrace | null;
      /** Written by the record step, read by the terminal and the exit. */
      drained: Cell<boolean>;
      /** Tells the launcher how the Quit ends; see createQuitExit. */
      announce: QuitExitPorts["announce"];
      launcherGone: QuitExitPorts["launcherGone"];
      launcherWatched: QuitExitPorts["launcherWatched"];
      /** The E2E window observer, when installed. */
      drainedExit: () => void;
      disposeMenuBar: () => void;
      /** The startup steps Quit may arrive in; see Sequence. */
      startup: Pick<Sequence, "running" | "settled" | "confirmed">;
      runWitness: RunWitness;
      /** What admission found: the previous run ended with a confirmed Quit. */
      previousHostAdmissionReady: boolean;
      /** Null only in a build that carries no Go core. */
      compiledGoCore: unknown;
    }
>;

/** End immediately, including while admission still holds the promotion lease. */
export function terminateNow(
  process: Pick<NodeJS.Process, "kill" | "pid">,
  app: Pick<QuitPorts["app"], "exit">,
): void {
  try {
    process.kill(process.pid, "SIGKILL");
  } catch {
    app.exit(1);
  }
}

export function assembleQuit(ports: QuitPorts): () => void {
  const { app, process, session, activeDesktopIdentity, statePaths } = ports;
  const { windowMode, trace, drained } = ports;
  const quitRecordGate = createRecordGate();

  const recordQuitReceipt: RecordPorts["recordQuitReceipt"] = async (
    receipt,
  ) => {
    await writeQuitReceipt(
      statePaths().state,
      receipt,
      new Date().toISOString(),
      ports.runWitness,
    );
  };

  // Browser storage held in memory is written first, within the same bound.
  const flushStorage = createStorageFlush({
    sessions: [
      // The main window's default session holds renderer preferences.
      () => session.defaultSession,
      () => session.fromPartition(activeDesktopIdentity.chatGptPartition),
      () => session.fromPartition(activeDesktopIdentity.runtimePartition),
    ],
  });
  // The one terminal owner: the drained hard exit and Force Quit both end the
  // process through it, once; the graceful exit stands down after it starts.
  const quitTerminal = createQuitTerminal({
    trace,
    drained: drained.get,
    flushStorage,
    // The drained hard exit skips Electron's quit and Node's exit events, so
    // the E2E window observer (when installed) is told here; Force Quit is not
    // a clean end and publishes nothing.
    beforeTerminate: (reason) => {
      if (reason === "drained-exit") ports.drainedExit();
    },
    terminate: () => terminateNow(process, app),
  });
  const forceQuit = createForceQuit({ terminal: quitTerminal });
  // Electron starts exiting only after the record verdict is final.
  let quitExiting = false;
  // A submitted unlink owns the marker until record-end, even on timeout.
  let overdue = false;
  const endOverdue = () => {
    if (quitTerminal.started()) return;
    if (
      quitRecordGate.claimForce() ||
      quitRecordGate.complete() ||
      quitExiting
    ) {
      quitTerminal.run("launcher-timeout");
    } else {
      overdue = true;
    }
  };
  const quitExit = createQuitExit({
    trace,
    drained: drained.get,
    recorded: quitRecordGate.complete,
    launcherGone: ports.launcherGone,
    launcherWatched: ports.launcherWatched,
    announce: ports.announce,
    gracefulExit: () => app.exit(0),
    terminal: quitTerminal,
  });
  const quitProgress = createQuitProgressWindow({
    onForce: () => {
      if (!quitTerminal.started() && quitRecordGate.claimForce()) forceQuit();
    },
    visible: () => windowMode !== "hidden",
    ...(windowMode === "secondary-visible"
      ? {
          placement: () =>
            ports.selectedVisibleTestPlacement({ ...QUIT_PANEL_SIZE }).bounds,
        }
      : {}),
  });
  // Quit waits, up to one deadline, for every owned child to confirm it
  // stopped, then quits for real; what did not confirm is recorded instead
  // of being reported as drained.
  const quitDrain = createQuitDrain({
    deadlineMs: QUIT_DRAIN_DEADLINE_MS,
    observe: (stage) => {
      quitRecordGate.observe(stage);
      trace()?.record(stage);
      if (stage.stage === "record-end" && overdue && !quitTerminal.started())
        quitTerminal.run("launcher-timeout");
      quitProgress.observe(stage);
    },
    // Latched once, after the attempt is claimed and before the first
    // synchronous preparation step: every
    // closer then see Quit in progress. A throwing step is an unconfirmed
    // stop, never a skipped drain.
    onClaim: quitClaim({
      desktopAdmission: ports.desktopAdmission,
      stopTaskAdmission: ports.stopTaskAdmission,
      cancelConnectorResume: ports.cancelConnectorResume,
      connectorTransportWatch: ports.connectorTransportWatch,
      connectorTransportTimer: ports.connectorTransportTimer,
      connectorConnection: ports.connectorConnection,
      isolatedE2EHome: ports.isolatedE2EHome,
      process,
      connectorStatusTimer: ports.connectorStatusTimer,
    }),
    preparationMs: QUIT_PREPARATION_MS,
    recordReserveMs: QUIT_RECORD_RESERVE_MS,
    prepare: prepareAfterStartup(ports.startup),
    // The receipt first, then — only for a confirmed drain — the run marker
    // written at start (N03/D2); see apps/desktop/host/quit/record/record.
    record: recordQuit({
      operationsLog: ports.operationsLog,
      recordReserveMs: QUIT_RECORD_RESERVE_MS,
      warn: (message) => console.warn(message),
      recordQuitReceipt,
      // Force Quit and the launcher deadline both preempt recording.
      forced: () => quitTerminal.started(),
      setQuitDrained: drained.set,
      setQuitRecorded: (recorded) => quitRecordGate.markerRemoved(recorded),
      removeMarker: () =>
        removeRunMarker(
          statePaths().state,
          process.pid,
          ports.runWitness,
          () => {
            // No asynchronous gap between this claim and submitting unlink.
            if (!quitRecordGate.claimRemoval()) return false;
            quitProgress.dispose();
            return true;
          },
        ),
      quitTrace: trace,
    }),
    // QuitDrain has already waited for owned children and recorded the result.
    // A second soft Quit can remain held by Electron windows/native handlers;
    // finish this exact attempt without reopening the drain.
    quit: () => {
      try {
        // app.exit skips will-quit; release the owned tray explicitly. The
        // terminal exit also destroys any remaining progress window.
        ports.disposeMenuBar();
      } finally {
        quitExiting = true;
        quitExit();
      }
    },
    collect: quitCollect({
      // Only a started core proves that an unclean previous run's owners are
      // excluded. A clean previous run left none, and a build without a core
      // has nothing to exclude them with. Read at collection.
      startupConfirmed: () =>
        ports.startup.confirmed() &&
        (ports.previousHostAdmissionReady ||
          ports.desktopGoCore() !== null ||
          ports.compiledGoCore === null),

      stagingCleanups: ports.stagingCleanups,
      told: () => ports.desktopAdmission.told(),
      toldQuitBudgetMs: FACTS_QUIT_BUDGET_MS,
      desktopGoCore: ports.desktopGoCore,
      closeTaskSaves: ports.closeTaskSaves,
      commandsEnded: ports.commandsEnded,
      taskSaveQuitBudgetMs: TASK_SAVE_QUIT_BUDGET_MS,
      connectorStartInFlight: ports.connectorStartInFlight,
      startupConnectionChecking: ports.startupConnectionChecking,
      connectorStartQuitBudgetMs: CONNECTOR_START_QUIT_BUDGET_MS,
      settleConnectorStops: ports.settleConnectorStops,
      connectorStopsEnded: ports.connectorStopsEnded,
      // The log's last flush needs the core, so it precedes its close. The
      // record step reports the same answer.
      flushOperationsLog: async () => {
        await ports.operationsLog()?.shutdown(QUIT_LOG_FLUSH_MS);
      },
      disposeChatGptRoutes: ports.disposeChatGptRoutes,
      disposeRuntimeTaskViews: ports.disposeRuntimeTaskViews,
      stopRuntime: ports.stopRuntime,
      now: () => Date.now(),
    }),
  });
  // The pre-drain steps run once as the drain's claim steps, before
  // preparation can wait (see onClaim above). Abort is idempotent;
  // re-entrant Quit cannot create a new start, Stop, drain or cancellation.
  app.on(
    "before-quit",
    createBeforeQuit({
      drain: quitDrain,
      terminalStarted: () => quitTerminal.started(),
      exiting: () => quitExiting,
    }),
  );
  return endOverdue;
}
