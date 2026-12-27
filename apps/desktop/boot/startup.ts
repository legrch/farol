import { app } from "electron";
import { promises as rawFs } from "original-fs";
import { runDesktopStartupBoundary } from "../host/reason";
import { waitForInstalledUpdateRelaunch } from "../update/runtime";
import type { GracefulQuitSignals } from "../quit/signal";
import { createConfigurationService } from "../configuration/service";
import { createSequence } from "../host/sequence";
import { createStartup } from "../host/startup";
import { traceStartupQuit } from "../quit/listen";
import { admitBehindSplash, presentLaunch } from "../shell/present";
import { quitOnLastWindow } from "../window/listen";
import { withInstalledStartupFence } from "../update/host";
import { createUpdateRelaunchObserver } from "../update/relaunch";
import type { DesktopBase } from "./base";
import type { Admission, DesktopSteps } from "./steps";
import { startOwners } from "./owners";
import { presentDesktop, warmBrowser } from "./present";
import { recheckCodex, recoverChat } from "./recover";
import { composeRestart } from "./restart";
import { armQuit, armUpdates, resumeConnector } from "./quit";

// The primary instance's startup, in order: admission behind the promotion
// lease, then Quit, settings and the owners over them, recovery and the window.

async function admitStartup(
  base: DesktopBase,
  done: DesktopSteps,
  quitSignals: GracefulQuitSignals,
  primaryInstanceLock: () => boolean,
): Promise<Admission> {
  const { cells } = base;
  const { buildIdentity, statePaths } = base.environment;
  const observeUpdateRelaunch = createUpdateRelaunchObserver({
    wait: waitForInstalledUpdateRelaunch,
    args: process.argv,
    directory: base.directory,
    userData: () => app.getPath("userData"),
    build: buildIdentity,
    files: rawFs,
  });
  const stateRoot = statePaths().state;
  const startup = createStartup({
    app,
    stateRoot,
    compiledGoCore: base.declarations.compiledGoCore,
    installedUpdates: done.installedUpdates,
    desktopAdmission: done.desktopAdmission,
    primaryInstanceLock,
    runtimeStopping: cells.run.stopping.get,
    startupStage: done.startupStage,
  });

  const previousHostAdmissionReady = await withInstalledStartupFence(
    process.argv,
    app.getPath("userData"),
    buildIdentity.buildId,
    observeUpdateRelaunch,
    async (...lent: Parameters<typeof startup.admit>) => {
      const clean = await startup.admit(...lent);
      // Whoever takes the lease next may ask the marked process to quit, so no
      // signal may end it without a receipt once the lease is released.
      quitSignals.hold();
      return clean;
    },
  );
  return {
    stateRoot,
    runWitness: startup.runWitness(),
    freshStartup: startup.freshStartup(),
    previousHostAdmissionReady,
  };
}

async function openConfiguration(base: DesktopBase, done: DesktopSteps) {
  const { cells } = base;
  const { statePaths } = base.environment;
  const configuration = createConfigurationService({
    root: statePaths().state,
    desktopGoCore: cells.desk.goCore.get,
    unanswered: done.desktopAuthority.unanswered,
  });
  cells.desk.configuration.set(configuration);
  await runDesktopStartupBoundary("configuration", () =>
    configuration.initialize(),
  );
  return configuration;
}

export async function startDesktop(
  base: DesktopBase,
  done: DesktopSteps,
  quitSignals: GracefulQuitSignals,
  primaryInstanceLock: () => boolean,
): Promise<void> {
  const { cells } = base;
  const { statePaths } = base.environment;
  // First listener of the process, so startup and recovery Quits are traced
  // too. Observational: it never prevents, delays or changes a Quit.
  traceStartupQuit({
    stateDirectory: () => statePaths().state,
    pid: process.pid,
    app,
    trace: cells.quit.trace,
    phase: cells.quit.tracePhase.get,
  });
  done.instance().listenForSecondInstance();
  // Stands before anything is shown: until someone listens, Electron quits when
  // the last window closes.
  quitOnLastWindow(app, process.platform);
  // The splash comes first. It is presentation alone and needs neither the lease
  // nor admission, which measures the whole installed package and can take
  // minutes after an update.
  await app.whenReady();
  presentLaunch({
    platform: process.platform,
    setDockIcon: () => {
      app.dock?.setIcon(done.desktopBrandImage());
    },
    showStartupSplash: done.showStartupSplash,
  });
  const admission = await admitBehindSplash({
    platform: process.platform,
    admit: () => admitStartup(base, done, quitSignals, primaryInstanceLock),
    closeStartupSplash: done.closeStartupSplash,
  }).catch((error: unknown) => {
    quitSignals.ready();
    throw error;
  });
  done.connectorStops.previousRun(admission.previousHostAdmissionReady);
  // Armed before the first owner opens: from here a Quit drains them instead of
  // exiting under them, and `proceed` ends startup at its next step.
  const startup = createSequence(() => done.desktopAdmission.quitInProgress);
  const { proceed } = startup;
  armQuit(base, done, startup, admission);
  quitSignals.ready();
  // A restart of a lost engine runs in the same sequence, once startup ended.
  const engine = composeRestart(base, done, admission, startup);
  await startup.run(async () => {
    // A signal during admission has begun the Quit already.
    proceed();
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
    const configuration = await openConfiguration(base, done);
    proceed();
    await startOwners(
      base,
      done,
      admission,
      configuration,
      engine.follow,
      proceed,
    );
    proceed();
    await recoverChat(base, done, admission, configuration, proceed);
    proceed();
    await presentDesktop(base, done, configuration, proceed);
    proceed();
    // The recovery of the execution fence and the local runtime are there now.
    await done.desktopFacts.changed();
    proceed();
    warmBrowser(base);
    armUpdates(base, done);
    // A reboot can renumber the startup volume; with path-bound approval that
    // no longer refuses calls, so the connector resumes normally. A folder that
    // is gone has its check withdrawn first; if that withdrawal fails, do not
    // resume at all.
    const driftSettled = await done.withdrawDriftedWorkspaceChecksAtLaunch();
    proceed();
    resumeConnector(base, done, admission, driftSettled);
    // Beside the start: only Quit waits for it.
    recheckCodex(base, done);
  });
  engine.startupFinished();
}
