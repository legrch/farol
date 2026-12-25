import { app } from "electron";
import { performance } from "node:perf_hooks";
import type { ComputerConnectorRestart } from "../bridge/wire";
import { recoverWithin, reopenedLedger } from "../chat/recover";
import { countedRestarts } from "../connector/launch";
import type { DesktopGoCore } from "../core/host";
import { launchSettings } from "../core/launch";
import { createReplacement, type Replacement } from "../core/replace";
import { reconnectGoSettings } from "../core/settings";
import { endCodexRecheck } from "../host/recheck";
import type { Sequence } from "../host/sequence";
import { startRouteRuntime } from "../task/launch";
import { isPromotionLeaseHeldSync } from "../update/lease";
import { configurationNotice } from "../window/notify";
import type { DesktopBase } from "./base";
import { noticeInterrupted, settingsPorts, startEngine } from "./owners";
import { resumeConnector } from "./quit";
import {
  recheckCodex,
  recoverEngineContext,
  recoverEngineRecords,
} from "./recover";
import type { Admission, DesktopSteps } from "./steps";

// What each step of a restart is over the owners of this run; their order and
// what ends them is core/replace.ts.

// The ledger waits for the commands admitted before the loss.
const RECORDS_MS = 60_000;

export function composeRestart(
  base: DesktopBase,
  done: DesktopSteps,
  first: Admission,
  sequence: Sequence,
): Replacement<DesktopGoCore> {
  const { cells } = base;
  const { desktopAdmission, contextHost } = done;
  const { proceed } = sequence;
  // Whatever the first start was, the engine before this one drained nothing.
  const admission = { ...first, freshStartup: true };
  const configuration = () => cells.desk.configuration.get()!;
  // The connector ran under an engine of this run and was not stopped since,
  // which is what makes the next one its successor: a connection an unclean
  // earlier run left is not resumed.
  let ran = false;
  // What the engines of this run started of a lost connector counts on, so that
  // a new engine gives it no more starts.
  let restarts: readonly ComputerConnectorRestart[] = [];

  const recoverRecords = (current: () => void) =>
    recoverEngineRecords(
      base,
      done,
      {
        ledger: reopenedLedger(done.operationLedger, current),
        conversation: {
          recover: async (origin) => {
            await done.retainedConversation.reopen(origin, current);
            // The page stays where it is.
            return null;
          },
        },
      },
      admission,
      configuration(),
      proceed,
      current,
    );

  const replacement = createReplacement<DesktopGoCore>({
    conditions: {
      now: () => performance.now(),
      quitting: () => desktopAdmission.quitInProgress,
      updating: () => desktopAdmission.installedUpdateAdmission,
      leaseHeld: () => isPromotionLeaseHeldSync(app.getPath("userData")),
    },
    sequence,
    state: cells.run.engine,
    restarts: cells.run.engineRestarts,
    changed: configurationNotice(cells.view.window.get),
    after: (ms, run) => void setTimeout(run, ms),
    steps: {
      withdraw: (old) => {
        ran = old.connection.ran ?? ran;
        restarts = countedRestarts(old.connection.seen, restarts);
        old.withdrawBrowser();
        // Its result was for the lost engine, and the restart waits for it.
        endCodexRecheck(cells.work.hostCheckClients);
      },
      pending: () =>
        desktopAdmission.working() || done.taskMutations.inFlight(),
      forget: (old) => {
        done.lostChat.engineReplaced();
        done.connectorHost.lifetime.engineReplaced();
        cells.work.edit.set(null);
        contextHost.forgetController();
        cells.connector.runtime.get()?.reset(old);
      },
      start: (spawning, exited) =>
        startEngine(base, done, admission, launchSettings(configuration()), {
          spawning,
          // Every command the lost engine had was answered by now.
          unanswered: done.desktopAuthority.unanswered(),
          exited,
        }),
      put: (next) => {
        cells.desk.goCore.set(next);
        return noticeInterrupted(base, done);
      },
      settings: () => reconnectGoSettings(settingsPorts(base, done)),
      facts: () => done.desktopFacts.changed(),
      records: () =>
        recoverWithin(RECORDS_MS, "restart_records_pending", recoverRecords),
      tasks: () => done.initializeLiveTaskState(),
      context: async () => {
        await recoverEngineContext(done, proceed, () =>
          contextHost.replaceRouteTurns(),
        );
        // Startup could not open it over an engine that was already lost.
        await startRouteRuntime(done);
        // Go holds what the reconciliation found before it admits a start.
        return done.desktopFacts.changed();
      },
      folders: () => done.withdrawDriftedWorkspaceChecksAtLaunch(),
      resume: (settled) => {
        resumeConnector(base, done, admission, settled, {
          ran,
          restarts,
          cancelled: () => desktopAdmission.quitInProgress,
        });
        recheckCodex(base, done);
        void done.installedUpdates.engineReplaced();
      },
    },
  });
  cells.run.retryEngine.set(() => replacement.retry());
  return replacement;
}
