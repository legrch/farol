import type { QuitTerminal } from "./terminal";
import type { QuitTraceEvent } from "./trace";

// A recorded drain can skip Electron teardown once the launcher accepts the
// frame or the lifeline confirms its death. A desktop started directly still
// uses Electron's clean exit status.
const GRACEFUL_EXIT_LIMIT_MS = 20_000;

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
  /** Only a loss observed on the lifeline establishes this. */
  launcherGone: () => boolean;
  /** Electron's own exit. May never return. */
  gracefulExit: () => void;
  terminal: Pick<QuitTerminal, "run" | "started">;
}>;

export function createQuitExit(ports: QuitExitPorts): () => void {
  return () => {
    // The drain can finish after Force Quit or a launcher timeout.
    if (ports.terminal.started()) {
      ports.terminal.run("exit-after-force");
      return;
    }
    const drained = ports.drained();
    const recorded = drained && ports.recorded();
    const launcherGone = ports.launcherGone();
    let announced = false;
    if (recorded && !launcherGone) {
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
    if (recorded && (launcherGone || announced))
      return ports.terminal.run("drained-exit");
    if (launcherGone) {
      // Arm before app.exit. A blocked main loop cannot service this timer.
      setTimeout(() => {
        if (!ports.terminal.started()) ports.terminal.run("launcher-timeout");
      }, GRACEFUL_EXIT_LIMIT_MS).unref();
    } else if (!recorded) {
      try {
        ports.announce(false);
      } catch {
        // A failed launcher write changes nothing: the graceful exit follows.
      }
    }
    ports.gracefulExit();
  };
}
