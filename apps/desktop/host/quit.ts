import type { Session } from "electron";
import { createQuitDrain } from "../quit/drain";
import { writeQuitReceipt } from "../quit/store";
import { removeRunMarker } from "../../../src/apps/desktop/run-marker";
import { createBeforeQuit } from "../quit/before";
import { createQuitExit, type QuitExitPorts } from "../quit/exit";
import { createStorageFlush } from "../quit/flush";
import { createForceQuit } from "../quit/force";
import { createRecordGate } from "../quit/gate";
import { QUIT_PANEL_SIZE, createQuitProgressWindow } from "../quit/panel";
import { createQuitTerminal } from "../quit/terminal";
import { prepareAfterStartup } from "../quit/startup";
import type { QuitTrace } from "../quit/trace";
import type { DesktopAdmission } from "./admission";
import type { Cell } from "./cell";
import { quitClaim, type ClaimPorts } from "./claim";
import { quitCollect, type CollectPorts } from "./collect";
import { recordQuit, type RecordPorts } from "./record";
import type { Sequence } from "./sequence";

// The graceful Quit: its terminal owners, the drain with its claim, collect and
// record steps, and the `before-quit` listener that starts it. Main keeps every
// owner; each of its `let`s arrives as a port read (or taken) when the step
// runs. Building it starts nothing: the listener is the only effect.

// Includes the bounded Go retirement/ACK, exact child exit and terminal recorder.
const QUIT_DRAIN_DEADLINE_MS = 60_000;
const QUIT_PREPARATION_MS = 10_000;
const QUIT_RECORD_RESERVE_MS = 2_000;
// Leave at least 40 seconds of the normal post-preparation drain for Go core
// and recording. This bounds the whole dependent close, not a renewed budget.
const CONNECTOR_START_QUIT_BUDGET_MS = 8_000;
// For the admitted task turns to end and their saves to be written; past this
// Quit goes on without them.
const TASK_SAVE_QUIT_BUDGET_MS = 8_000;

// For Go's answer that it admits nothing more; the stop does not depend on it.
const FACTS_QUIT_BUDGET_MS = 2_000;

type DrainOptions = Parameters<typeof createQuitDrain>[0];

/** A cell Quit only reads and empties. */
type Claimed<T> = Readonly<{ get: () => T; set: (value: null) => void }>;

export type QuitPorts = Readonly<
  Omit<
    ClaimPorts,
    | "connectorStartCancellation"
    | "desktopAdmission"
    | "installedUpdates"
    | "process"
  > &
    Omit<
      CollectPorts,
      | "connectorStartCancellation"
      | "connectorStartQuitBudgetMs"
      | "flushOperationsLog"
      | "installedUpdates"
      | "now"
      | "startupConfirmed"
      | "takeRelay"
      | "takeRouteB"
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
      /** Tells the launcher the Quit was drained; see createQuitExit. */
      announce: QuitExitPorts["announce"];
      /** The E2E window observer, when installed. */
      drainedExit: () => void;
      disposeMenuBar: () => void;
      /** The startup steps Quit may arrive in; see Sequence. */
      startup: Pick<Sequence, "running" | "settled" | "confirmed">;
      /** What admission found: the previous run ended with a confirmed Quit. */
      previousHostAdmissionReady: boolean;
      /** Null only in a build that carries no Go core. */
      compiledGoCore: unknown;
      connectorStartCancellation: () => { abort(): void } | null;
      installedUpdates: Readonly<{
        close: () => Promise<void>;
        stopTimer: () => void;
        quitPreparation: Readonly<{
          prepare: NonNullable<DrainOptions["prepare"]>;
        }>;
      }>;
      /** Claimed, not copied: Quit empties each cell as it takes its owner. */
      routeB: Claimed<ReturnType<CollectPorts["takeRouteB"]>>;
      relay: Claimed<ReturnType<CollectPorts["takeRelay"]>>;
    }
>;

export function assembleQuit(ports: QuitPorts): void {
  const { app, process, session, activeDesktopIdentity, statePaths } = ports;
  const { windowMode, trace, drained } = ports;
  const quitRecordGate = createRecordGate();

  // The outcome of the last quit's drain: F3-3's reader (the tooling-side
  // `promotion-obligations.mjs` and its `update/lease.ts` counterpart) both
  // insist on a private regular file with no symlink standing in for it.
  //
  // S35-TA-8: that discipline now lives in `quit/store.ts`, where it
  // can be tested. The version here claimed parity with the live-task writer
  // in a comment while skipping three of the things the store does — the
  // private-root check, the replaceable-target check and the directory sync
  // after the rename — and nothing could catch that, because `main.ts` exports
  // nothing and no test loads it. The bytes still come from the shared
  // `quit/receipt.ts` contract, so writer and reader cannot disagree about a
  // field the way they once did about `at`.
  const recordQuitReceipt: RecordPorts["recordQuitReceipt"] = async (
    receipt,
  ) => {
    await writeQuitReceipt(
      statePaths().state,
      receipt,
      new Date().toISOString(),
    );
  };

  // Ends this process now without any teardown. Force Quit uses it like a Force
  // Quit from the Dock (no receipt, the run marker stays, the next start checks
  // what was left); a fully recorded drained Quit uses it to skip Electron's
  // exit teardown.
  const terminateNow = () => {
    try {
      process.kill(process.pid, "SIGKILL");
    } catch {
      app.exit(1);
    }
  };
  // Browser storage held in memory is written first, within the same bound.
  const flushStorage = createStorageFlush({
    sessions: () => [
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
    terminate: terminateNow,
  });
  const forceQuit = createForceQuit({ terminal: quitTerminal });
  // Set when the drain hands over to the final exit; further quits are prevented.
  let quitExiting = false;
  // A fully recorded drained Quit ends at once when the launcher was told,
  // instead of entering Electron's exit teardown, which can hang.
  const quitExit = createQuitExit({
    trace,
    drained: drained.get,
    recorded: () => quitRecordGate.complete(),
    announce: () => ports.announce(),
    gracefulExit: () => app.exit(0),
    terminal: quitTerminal,
  });
  const quitProgress = createQuitProgressWindow({
    onForce: forceQuit,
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
      trace()?.record(stage);
      quitRecordGate.observe(stage);
      quitProgress.observe(stage);
    },
    // Latched once, after the attempt is claimed and before the first
    // synchronous preparation step: the updater's effect fence and every
    // closer then see Quit in progress. A throwing step is an unconfirmed
    // stop, never a skipped drain.
    onClaim: quitClaim({
      desktopAdmission: ports.desktopAdmission,
      stopTaskAdmission: ports.stopTaskAdmission,
      cancelConnectorResume: ports.cancelConnectorResume,
      connectorStartCancellation: ports.connectorStartCancellation,
      connectorTransportWatch: ports.connectorTransportWatch,
      connectorTransportTimer: ports.connectorTransportTimer,
      connectorConnection: ports.connectorConnection,
      isolatedE2EHome: ports.isolatedE2EHome,
      process,
      connectorStatusTimer: ports.connectorStatusTimer,
      installedUpdates: ports.installedUpdates,
    }),
    preparationMs: QUIT_PREPARATION_MS,
    recordReserveMs: QUIT_RECORD_RESERVE_MS,
    prepare: prepareAfterStartup(
      ports.startup,
      ports.installedUpdates.quitPreparation.prepare,
      () => quitProgress.observe({ stage: "update-preparation-begin" }),
    ),
    // The receipt first, then — only for a confirmed drain — the run marker
    // written at start (N03/D2); see apps/desktop/host/record.
    record: recordQuit({
      operationsLog: ports.operationsLog,
      recordReserveMs: QUIT_RECORD_RESERVE_MS,
      warn: (message) => console.warn(message),
      recordQuitReceipt,
      // Only Force Quit can have started the terminal before the record step.
      forced: () => quitTerminal.started(),
      setQuitDrained: drained.set,
      setQuitRecorded: (recorded) => quitRecordGate.markerRemoved(recorded),
      removeMarker: () => removeRunMarker(statePaths().state, process.pid),
      quitTrace: trace,
    }),
    // QuitDrain has already waited for owned children and recorded the result.
    // A second soft Quit can remain held by Electron windows/native handlers;
    // finish this exact attempt without reopening the drain or another update.
    quit: () => {
      try {
        // app.exit skips will-quit; release the owned tray explicitly. The
        // progress window is destroyed by the terminal exit itself.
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
      installedUpdates: ports.installedUpdates,
      preparedTasks: ports.preparedTasks,
      takeAttachmentTask: ports.takeAttachmentTask,
      stagingCleanups: ports.stagingCleanups,
      takeAgentCheck: ports.takeAgentCheck,
      takeProductAgent: ports.takeProductAgent,
      takePersistedProductAgentExpiry: ports.takePersistedProductAgentExpiry,
      hostCheckClients: ports.hostCheckClients,
      told: () => ports.desktopAdmission.told(),
      toldQuitBudgetMs: FACTS_QUIT_BUDGET_MS,
      secureMcpConnectorRuntime: ports.secureMcpConnectorRuntime,
      desktopGoCore: ports.desktopGoCore,
      closeTaskSaves: ports.closeTaskSaves,
      commandsEnded: ports.commandsEnded,
      taskSaveQuitBudgetMs: TASK_SAVE_QUIT_BUDGET_MS,
      connectorStartInFlight: ports.connectorStartInFlight,
      startupConnectionChecking: ports.startupConnectionChecking,
      connectorStartCancellation: ports.connectorStartCancellation,
      connectorStartQuitBudgetMs: CONNECTOR_START_QUIT_BUDGET_MS,
      stopAndConfirmComputerMcp: ports.stopAndConfirmComputerMcp,
      // The log's last flush needs the core, so it precedes its close. The
      // record step reports the same answer.
      flushOperationsLog: async () => {
        await ports.operationsLog()?.shutdown(QUIT_RECORD_RESERVE_MS / 2);
      },
      takeModelLifecycle: ports.takeModelLifecycle,
      takeRouteB: () => {
        const routeB = ports.routeB.get();
        ports.routeB.set(null);
        return routeB;
      },
      takeRelay: () => {
        const relay = ports.relay.get();
        ports.relay.set(null);
        return relay;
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
}
