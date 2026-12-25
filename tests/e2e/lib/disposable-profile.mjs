// The private home of one run. Whoever creates it removes it, also when the
// journey fails or a signal ends the runner, once the application on it has
// ended. What the application recorded goes into the evidence first.
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

const EXIT_MS = 5_000;

// Synchronous, because a signal's handler gets no further turn of the loop. An
// ended child that Node has not reaped yet is a zombie, and keeps its number.
function hasEnded(child) {
  if (child.exitCode !== null || child.signalCode !== null) return true;
  const listed = spawnSync(
    "/bin/ps",
    ["-o", "stat=", "-p", String(child.pid)],
    {
      encoding: "utf8",
    },
  );
  if (listed.error || listed.signal !== null) return false;
  const state = listed.stdout.trim();
  return listed.status === 0
    ? state.startsWith("Z")
    : state + listed.stderr === "";
}

function endSync(child) {
  if (hasEnded(child)) return true;
  child.kill("SIGKILL");
  const deadline = performance.now() + EXIT_MS;
  while (!hasEnded(child)) {
    if (performance.now() > deadline) return false;
    Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 50);
  }
  return true;
}

export function createDisposableProfile(temporary, evidence) {
  const home = fs.mkdtempSync(path.join(temporary, "farol-e2e-home-"));
  fs.chmodSync(home, 0o700);
  const created = fs.lstatSync(home);
  let records = [];
  // "none", "unknown" between a start and its answer, or the process.
  let application = "none";
  let removed = false;

  function keepRecords() {
    for (const record of records) {
      const parent = path.dirname(record);
      if (!fs.existsSync(parent)) continue;
      // A journey may have made it read-only, which also stops the removal.
      fs.chmodSync(parent, 0o700);
      if (fs.existsSync(record))
        fs.copyFileSync(
          record,
          path.join(evidence, path.basename(record)),
          fs.constants.COPYFILE_EXCL,
        );
    }
    records = [];
  }

  /** Whether the profile is gone. It stays while its application may run. */
  function removeSync() {
    if (removed) return true;
    try {
      if (application === "unknown")
        throw new Error("E2E_APPLICATION_START_UNKNOWN");
      if (application !== "none" && !endSync(application))
        throw new Error("E2E_APPLICATION_EXIT_UNKNOWN");
      const found = fs.lstatSync(home);
      if (found.dev !== created.dev || found.ino !== created.ino)
        throw new Error("E2E_PROFILE_REPLACED");
      keepRecords();
      fs.rmSync(home, { recursive: true, maxRetries: 10, retryDelay: 100 });
      removed = true;
    } catch (error) {
      process.stderr.write(`Profile kept: ${home}: ${error.message}\n`);
    }
    return removed;
  }

  return Object.freeze({
    home,
    removeSync,
    /** The files to copy into the evidence before the removal. */
    record(files) {
      records = files;
    },
    /** Starts the application; until it answers, whether it runs is unknown. */
    async start(launch) {
      application = "unknown";
      const started = await launch();
      application = started.process();
      return started;
    },
    /**
     * Removes the profile on the way out. Install it before the handlers that
     * seal the evidence and end the process: this one does neither.
     */
    installProcessHandlers() {
      for (const event of ["SIGTERM", "SIGINT", "exit"])
        process.on(event, removeSync);
    },
  });
}
