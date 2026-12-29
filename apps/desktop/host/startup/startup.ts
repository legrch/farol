import { lstat } from "node:fs/promises";
import path from "node:path";
import type { PromotionLeaseHandle } from "../../update/lease";
import type { waitForInstalledUpdateRelaunch } from "../../update/runtime";
import { ProductSettingsStore } from "../../configuration/product";
import {
  currentBootTimeMs,
  readProcessStart,
  type RunWitness,
  writeOwnedRunMarker,
} from "../../recovery/marker";
import type { StartupStage } from "../instance/single";
import { preserveFreshStartHistory } from "../../recovery/admission";
import type { DesktopAdmission } from "../admission";

// Startup admission: what happens inside the installed-update startup fence,
// between Electron readiness and the run marker. With a compiled Go core every
// start is a fresh start: after an unclean predecessor it refuses an unsound
// Settings document and moves the old history aside before any new work. It
// writes the run marker last. Main keeps every owner; each of its `let`s is a
// late getter here, so a Quit, a second launch or an update that arrives while
// startup waits is seen at the next check. Nothing here retries: a lost lease
// or a refused history move ends this attempt.

type UpdateRelaunch = Awaited<
  ReturnType<typeof waitForInstalledUpdateRelaunch>
>;

export type StartupApp = Readonly<{
  whenReady: () => Promise<unknown>;
  hasSingleInstanceLock: () => boolean;
}>;

export type StartupPorts = Readonly<{
  app: StartupApp;
  stateRoot: string;
  /** Only its presence matters: a compiled core makes every start fresh. */
  compiledGoCore: unknown;
  installedUpdates: {
    resourcesOrigin: NonNullable<UpdateRelaunch>["resourcesOrigin"] | undefined;
  };
  desktopAdmission: Pick<DesktopAdmission, "quitInProgress">;
  primaryInstanceLock: () => boolean;
  runtimeStopping: () => boolean;
  startupStage: (stage: StartupStage) => void;
}>;

export function createStartup(ports: StartupPorts) {
  const {
    app,
    stateRoot,
    compiledGoCore,
    installedUpdates,
    desktopAdmission,
    primaryInstanceLock,
    runtimeStopping,
    startupStage,
  } = ports;
  let fresh = false;
  let original: RunWitness | undefined;

  /** Runs inside `withInstalledStartupFence`; resolves whether the previous host stopped cleanly. */
  async function admit(
    updateRelaunch: UpdateRelaunch,
    verify: () => Promise<boolean>,
    _lease: PromotionLeaseHandle,
    observedInLease = false,
  ): Promise<boolean> {
    installedUpdates.resourcesOrigin = updateRelaunch?.resourcesOrigin;
    // An observation made in this lease has just measured the package, and
    // nothing has happened since. Every effect below has its own recheck.
    if (!observedInLease) await updateRelaunch?.recheck();
    startupStage("before-ready");
    await app.whenReady();
    startupStage("ready");
    // Startup participates in the updater's existing exclusion until its
    // durable runtime obligation is published.
    // A busy promotion refuses this launch; it never waits to resurrect
    // potentially displaced code or modifies the predecessor's marker.
    // Presence is inspected without reading or repairing an old marker.
    // An access error is never treated as absence.
    const clean = await lstat(path.join(stateRoot, "running.json")).then(
      () => false,
      (error: unknown) => (error as NodeJS.ErrnoException).code === "ENOENT",
    );
    // Ordinary Go startup creates current work independently of old sessions.
    // Permanent lock files exclude owners; their presence selects no mode.
    fresh = compiledGoCore !== null;
    if (fresh && !clean) {
      // A saved document must be sound: there is no default or repair over one.
      // None at all is a first run that ended before Go wrote it.
      await new ProductSettingsStore({ root: stateRoot }).loadExisting();
      await preserveFreshStartHistory(stateRoot, async () => {
        await updateRelaunch?.recheck();
        if (
          !primaryInstanceLock() ||
          !app.hasSingleInstanceLock() ||
          desktopAdmission.quitInProgress ||
          runtimeStopping() ||
          !(await verify())
        )
          throw Error("FRESH_START_CURRENT_OWNER_UNCONFIRMED");
      });
    }
    await updateRelaunch?.recheck();
    if (!(await verify())) {
      throw new Error("STARTUP_PROMOTION_LEASE_LOST");
    }
    const { witness } = await writeOwnedRunMarker(stateRoot, {
      pid: process.pid,
      now: Date.now(),
      bootTime: currentBootTimeMs(),
      processStart: readProcessStart(process.pid),
    });
    original = witness;
    startupStage("run-marker");
    return clean;
  }

  return {
    admit,
    /** True once admission selected an ordinary fresh Go start. */
    freshStartup: () => fresh,
    runWitness: (): RunWitness => {
      if (!original) throw new Error("STARTUP_RUN_MARKER_UNCONFIRMED");
      return original;
    },
  };
}
