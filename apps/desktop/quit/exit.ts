import type { QuitTerminal } from "./terminal";
import type { QuitTraceEvent } from "./trace";

// The last step of Quit. A fully recorded drained Quit has nothing left to
// lose: the receipt is written in time and the run marker is removed.
// Electron's graceful `app.exit` can still hang forever in its own teardown (a
// libuv thread join on the main thread, Electron 44), and a timer cannot fire
// on a blocked main thread. So only then, and only when the desktop launcher
// accepts the drained announcement, this hands the end to the single terminal
// owner instead of entering that teardown. Every other case keeps the graceful
// exit and announces nothing: an unconfirmed drain keeps its marker, a record
// that did not finish in time is not trusted, and a launch without the
// launcher (Dev, tests) keeps its clean exit status.

export type QuitExitPorts = Readonly<{
  trace: () => Readonly<{ record(event: QuitTraceEvent): void }> | null;
  /** True once the drain receipt said nothing is left. */
  drained: () => boolean;
  /**
   * True only when the whole record phase succeeded in time: the drain's
   * record-end result "recorded" (not timed-out) and the marker removed.
   */
  recorded: () => boolean;
  /**
   * Tells the launcher the Quit was drained. True only when the frame was
   * written, so a launcher that will treat the kill as a finished Quit exists.
   */
  announce: () => boolean;
  /** Electron's own exit. May never return. */
  gracefulExit: () => void;
  terminal: Pick<QuitTerminal, "run" | "started">;
}>;

export function createQuitExit(ports: QuitExitPorts): () => void {
  let started = false;
  const guarded = <T>(read: () => T, fallback: T): T => {
    try {
      return read();
    } catch {
      return fallback;
    }
  };
  return () => {
    if (started) return;
    started = true;
    // A terminal run already started (Force Quit): this only adds its reason to
    // the trace. The graceful exit and the announcement stand down.
    if (guarded(() => ports.terminal.started(), false)) {
      ports.terminal.run("exit-after-force");
      return;
    }
    const drained = guarded(() => ports.drained(), false);
    const recorded = drained && guarded(() => ports.recorded(), false);
    const graceful = (announced: boolean) => {
      try {
        ports.trace()?.record({
          stage: "exit-begin",
          drained,
          recorded,
          announced,
        });
      } catch {
        // A diagnostic can never change Quit.
      }
      if (!guarded(() => ports.terminal.started(), false)) ports.gracefulExit();
    };
    // Not fully recorded: announce nothing, so the launcher arms no drained
    // watchdog for a Quit whose record did not complete.
    if (!recorded) return graceful(false);
    const announced = guarded(() => ports.announce(), false);
    if (!announced) return graceful(false);
    try {
      ports.trace()?.record({
        stage: "exit-begin",
        drained,
        recorded,
        announced,
      });
    } catch {
      // A diagnostic can never change Quit.
    }
    ports.terminal.run("drained-exit");
  };
}
