import type { QuitTraceEvent } from "./trace";

// The last step of Quit. A drained Quit has nothing left to lose: the receipt
// and `last-quit.json` are written and the run marker is removed. Electron's
// graceful `app.exit` can still hang forever in its own teardown (a libuv
// thread join on the main thread, Electron 44), and a timer cannot fire on a
// blocked main thread. So when the desktop launcher has been told the Quit was
// drained, this ends the process at once instead of entering that teardown.
// Every other case keeps the graceful exit unchanged: an unconfirmed drain
// keeps its marker and its normal exit, and a launch without the launcher
// (Dev, tests) keeps its clean exit status, which nothing would otherwise reap.

/**
 * How long the trace write and the storage flush together may delay the hard
 * exit; the exit never waits longer.
 */
export const QUIT_EXIT_FLUSH_LIMIT_MS = 500;

export type QuitExitPorts = Readonly<{
  trace: () => Readonly<{
    record(event: QuitTraceEvent): void;
    flushed(): Promise<void>;
  }> | null;
  /** True once the drain receipt said nothing is left. */
  drained: () => boolean;
  /**
   * True once the WHOLE record phase succeeded: the receipt is written and the
   * run marker is removed. A drained receipt alone is not enough for a hard exit.
   */
  recorded: () => boolean;
  /** True once the owner pressed Force Quit; it alone then ends the process. */
  forceAccepted?: () => boolean;
  /**
   * Tells the launcher the Quit was drained. True only when the frame was
   * written, so a launcher that will treat the kill as a finished Quit exists.
   */
  announce: () => boolean;
  /** Electron's own exit. May never return. */
  gracefulExit: () => void;
  /** Asks Chromium to write its browser storage. May never settle. */
  flushStorage?: () => Promise<unknown>;
  /** Ends this process now. Must not wait for any teardown. */
  terminate: () => void;
  flushLimitMs?: number;
}>;

export function createQuitExit(ports: QuitExitPorts): () => void {
  let started = false;
  return () => {
    if (started) return;
    started = true;
    // Single terminal latch: an accepted Force Quit proceeds to terminate on
    // its own, and the graceful teardown must not run beside it.
    const forced = () => {
      try {
        return ports.forceAccepted?.() === true;
      } catch {
        return false;
      }
    };
    if (forced()) return;
    const drained = ports.drained();
    let announced = false;
    const trace = (() => {
      try {
        return ports.trace();
      } catch {
        return null;
      }
    })();
    // The stage is recorded before any exit, since after a hard exit nothing
    // else runs; an unconfirmed drain is never announced to the launcher.
    if (!drained) {
      try {
        trace?.record({
          stage: "exit-begin",
          drained,
          recorded: false,
          announced,
        });
      } catch {
        // A diagnostic can never change Quit.
      }
      if (!forced()) ports.gracefulExit();
      return;
    }
    let recorded = false;
    try {
      recorded = ports.recorded();
    } catch {
      recorded = false;
    }
    try {
      announced = ports.announce();
    } catch {
      announced = false;
    }
    try {
      trace?.record({ stage: "exit-begin", drained, recorded, announced });
    } catch {
      // A diagnostic can never change Quit.
    }
    // Hard exit only after the whole record phase succeeded and the launcher
    // was told; otherwise the graceful exit is unchanged.
    if (!announced || !recorded) {
      if (!forced()) ports.gracefulExit();
      return;
    }
    let finished = false;
    const finish = () => {
      if (finished) return;
      finished = true;
      clearTimeout(timer);
      ports.terminate();
    };
    const timer = setTimeout(
      finish,
      ports.flushLimitMs ?? QUIT_EXIT_FLUSH_LIMIT_MS,
    );
    const waits: Promise<unknown>[] = [];
    for (const start of [() => trace?.flushed(), ports.flushStorage]) {
      try {
        const wait = start?.();
        if (wait) waits.push(wait.catch(() => undefined));
      } catch {
        // A failed flush cannot hold the exit.
      }
    }
    void Promise.all(waits).then(finish, finish);
  };
}
