import { lstat } from "node:fs/promises";
import path from "node:path";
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

// Preserve history before publishing the new run marker.
type StartupApp = Readonly<{
  whenReady: () => Promise<unknown>;
  hasSingleInstanceLock: () => boolean;
}>;

export type StartupPorts = Readonly<{
  app: StartupApp;
  stateRoot: string;
  /** Only its presence matters: a compiled core makes every start fresh. */
  compiledGoCore: unknown;
  desktopAdmission: Pick<DesktopAdmission, "quitInProgress">;
  primaryInstanceLock: () => boolean;
  runtimeStopping: () => boolean;
  startupStage: (stage: StartupStage) => void;
  /** Rejects when the packaged files are not this build's. */
  verifyPackage: () => Promise<void>;
}>;

export function createStartup(ports: StartupPorts) {
  const {
    app,
    stateRoot,
    compiledGoCore,
    desktopAdmission,
    primaryInstanceLock,
    runtimeStopping,
    startupStage,
    verifyPackage,
  } = ports;
  let fresh = false;
  let original: RunWitness | undefined;

  async function admit(verify: () => Promise<boolean>): Promise<boolean> {
    startupStage("before-ready");
    await app.whenReady();
    startupStage("ready");
    // A damaged package must leave the profile as it found it. The start of the
    // engine checks again, right before it runs.
    await verifyPackage();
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
