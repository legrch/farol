import { app } from "electron";
import { checkSavedSettings } from "../core/host";
import { verifyPackage } from "../core/qualify";
import { coreArtifactRoot } from "../core/start";
import { runDesktopStartupBoundary } from "../host/reason";
import type { GracefulQuitSignals } from "../quit/signal";
import { createConfigurationService } from "../configuration/settings/service";
import { createSequence } from "../host/startup/sequence";
import { createStartup } from "../host/startup/startup";
import { traceStartupQuit } from "../quit/listen";
import { admitBehindSplash, presentLaunch } from "../shell/present";
import { quitOnLastWindow } from "../window/listen";
import { withStartupPromotionLease } from "../host/startup/promotion";
import type { DesktopBase } from "./base";
import type { Admission, DesktopSteps } from "./steps";
import { startOwners } from "./owners";
import { presentDesktop, warmBrowser } from "./present";
import { recoverChat } from "./recover";
import { composeRestart } from "./restart";
import { armQuit, resumeConnector } from "./quit";

// The primary instance's startup, in order: admission behind the promotion
// lease, then Quit, settings and the owners over them, recovery and the window.

export async function admitStartup(
  base: DesktopBase,
  done: DesktopSteps,
  quitSignals: GracefulQuitSignals,
  primaryInstanceLock: () => boolean,
): Promise<Admission> {
  const { cells } = base;
  const { buildIdentity, runtimeEnvironment, statePaths } = base.environment;
  const stateRoot = statePaths().state;
  const startup = createStartup({
    app,
    stateRoot,
    compiledGoCore: base.declarations.compiledGoCore,
    checkSettings: () =>
      checkSavedSettings({
        compiledArtifact: base.declarations.compiledGoCore,
        build: buildIdentity,
        artifactRoot: coreArtifactRoot({
          directory: base.directory,
          runtimeEnvironment,
        }),
        stateRoot,
      }),
    desktopAdmission: done.desktopAdmission,
    primaryInstanceLock,
    runtimeStopping: cells.run.stopping.get,
    startupStage: done.startupStage,
  });

  // A damaged package must leave the profile as it found it, so this comes
  // before the lease, which writes its record there.
  await runDesktopStartupBoundary("go-core", () =>
    verifyPackage({
      compiledArtifact: base.declarations.compiledGoCore,
      compiledResources: base.declarations.compiledGoResources,
      compiledShell: base.declarations.compiledGoShell,
      build: buildIdentity,
      artifactRoot: () =>
        coreArtifactRoot({ directory: base.directory, runtimeEnvironment }),
    }),
  );
  const previousHostAdmissionReady = await withStartupPromotionLease(
    app.getPath("userData"),
    buildIdentity.buildId,
    async (verify) => {
      const clean = await startup.admit(verify);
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
  const configuration = await runDesktopStartupBoundary("configuration", () =>
    createConfigurationService({
      desktopGoCore: cells.desk.goCore.get,
      unanswered: done.desktopAuthority.unanswered,
    }),
  );
  cells.desk.configuration.set(configuration);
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
  // Show the splash before admission takes the lease.
  await app.whenReady();
  presentLaunch({
    platform: process.platform,
    setDockIcon: () => {
      app.dock?.setIcon(done.brandImage());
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
    // The local runtime is there now.
    await done.desktopFacts.changed();
    proceed();
    warmBrowser(base);
    cells.quit.tracePhase.set("running");
    // Go looks at the approved folders before it gives the connection back. A
    // reboot can renumber the startup volume, which refuses nothing.
    resumeConnector(base, done, admission);
  });
  engine.startupFinished();
}
