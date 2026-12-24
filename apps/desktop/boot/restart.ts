import { app } from "electron";
import { performance } from "node:perf_hooks";
import { reopenedLedger } from "../chat/recover";
import type { DesktopGoCore } from "../core/host";
import { launchSettings } from "../core/launch";
import { createReplacement, type Replacement } from "../core/replace";
import { reconnectGoSettings } from "../core/settings";
import type { Sequence } from "../host/sequence";
import { withinQuitDeadline } from "../quit/drain";
import { isPromotionLeaseHeldSync } from "../update/lease";
import { configurationNotice } from "../window/notify";
import type { DesktopBase } from "./base";
import { noticeInterrupted, settingsPorts, startEngine } from "./owners";
import { resumeConnector } from "./quit";
import { recoverEngineRecords } from "./recover";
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
  // The connector ran under an engine of this run, which is what makes the next
  // one its successor: a connection an unclean earlier run left is not resumed.
  let connected = false;

  const recoverRecords = () =>
    recoverEngineRecords(
      base,
      done,
      {
        ledger: reopenedLedger(done.operationLedger),
        conversation: {
          recover: async (origin) => {
            await done.retainedConversation.reopen(origin);
            // The page stays where it is.
            return null;
          },
        },
      },
      admission,
      configuration(),
      proceed,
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
        connected ||= cells.connector.runtime.get()?.isRunning() === true;
        old.withdrawBrowser();
      },
      pending: () =>
        desktopAdmission.working() || done.taskMutations.inFlight(),
      forget: (old) => {
        // The previews of the old engine. The next one removes their copies.
        cells.chatTask.readonlyTask.set(null);
        cells.chatTask.attachmentTask.set(null);
        cells.chat.readonlyConversation.set(null);
        cells.work.edit.set(null);
        contextHost.forgetController();
        cells.connector.runtime.get()?.reset(old);
      },
      start: (spawning, exited) =>
        startEngine(base, done, admission, launchSettings(configuration()), {
          spawning,
          exited,
        }),
      put: (next) => {
        cells.desk.goCore.set(next);
        return noticeInterrupted(base, done);
      },
      settings: () => reconnectGoSettings(settingsPorts(base, done)),
      facts: () => done.desktopFacts.changed(),
      records: () =>
        withinQuitDeadline(
          recoverRecords(),
          Date.now() + RECORDS_MS,
          "restart_records_pending",
        ),
      tasks: () => done.initializeLiveTaskState(),
      context: async () => {
        await contextHost.initializeCodexContextController();
        proceed();
        contextHost.replaceRouteTurns();
        await contextHost.reconcileContextAfterRestart();
        // Go holds what the reconciliation found before it admits a start.
        await done.desktopFacts.changed();
      },
      folders: () => done.withdrawDriftedWorkspaceChecksAtLaunch(),
      resume: (settled) => {
        const { answered, launch } = done.connectorStops;
        resumeConnector(base, done, admission, settled, {
          launch: launch(connected),
          cancelled: () => desktopAdmission.quitInProgress || !answered(),
        });
      },
    },
  });
  cells.run.retryEngine.set(() => replacement.retry());
  return replacement;
}
