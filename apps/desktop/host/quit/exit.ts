import type { QuitTerminal } from "./terminal";
import type { QuitTraceEvent } from "./trace";

// The last step of Quit. A fully recorded drained Quit has nothing left to
// lose: the receipt is written in time and the run marker is removed.
// Electron's graceful `app.exit` can still hang forever in its own teardown (a
// libuv thread join on the main thread, Electron 44), and a timer cannot fire
// on a blocked main thread. So only then, and only when the desktop launcher
// accepts the drained announcement, this hands the end to the single terminal
// owner instead of entering that teardown. Every other case keeps the graceful
// exit. A Quit that was not both drained and recorded tells the launcher that
// the exit starts and that what was left is not confirmed, so the launcher can
// end a teardown that hangs; a launch without the launcher (Dev, tests) has
// nobody to tell and keeps its clean exit status.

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
   * Tells the launcher how this Quit ends: drained, or not confirmed. True only
   * when the frame was written, so a launcher that will end a hung process
   * exists.
   */
  announce: (drained: boolean) => boolean;
  /** Electron's own exit. May never return. */
  gracefulExit: () => void;
  terminal: Pick<QuitTerminal, "run" | "started">;
}>;

export function createQuitExit(ports: QuitExitPorts): () => void {
  return () => {
    // A terminal run already started (Force Quit): this only adds its reason to
    // the trace. The graceful exit and both announcements stand down.
    if (ports.terminal.started()) {
      ports.terminal.run("exit-after-force");
      return;
    }
    const drained = ports.drained();
    const recorded = drained && ports.recorded();
    let announced = false;
    if (recorded) {
      try {
        announced = ports.announce(true);
      } catch {
        // A failed launcher write keeps the graceful exit.
      }
    }
    try {
      ports
        .trace()
        ?.record({ stage: "exit-begin", drained, recorded, announced });
    } catch {
      // A diagnostic can never change Quit.
    }
    if (announced) return ports.terminal.run("drained-exit");
    if (!recorded) {
      try {
        ports.announce(false);
      } catch {
        // A failed launcher write changes nothing: the graceful exit follows.
      }
    }
    ports.gracefulExit();
  };
}
