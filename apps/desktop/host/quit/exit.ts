import type { QuitTerminal } from "./terminal";
import type { QuitTraceEvent } from "./record/trace";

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
  /** The desktop attached to the launcher lifeline. */
  launcherWatched: () => boolean;
  launcherGone: () => boolean;
  /** Electron's own exit. May never return. */
  gracefulExit: () => void;
  terminal: Pick<QuitTerminal, "run" | "started">;
}>;

export function createQuitExit(ports: QuitExitPorts): () => void {
  function announce(recorded: boolean): boolean {
    try {
      return ports.announce(recorded);
    } catch {
      return false;
    }
  }

  return () => {
    // The drain can finish after Force Quit or a launcher timeout.
    if (ports.terminal.started()) {
      ports.terminal.run("exit-after-force");
      return;
    }
    const drained = ports.drained();
    const recorded = drained && ports.recorded();
    const launcherGone = ports.launcherGone();
    const announced = recorded && !launcherGone && announce(true);
    try {
      ports
        .trace()
        ?.record({ stage: "exit-begin", drained, recorded, announced });
    } catch {
      // A diagnostic can never change Quit.
    }
    // A broken pipe can reach the writer before the lifeline reports EOF.
    const written = recorded ? announced : !launcherGone && announce(false);
    if (launcherGone || (!written && ports.launcherWatched()))
      return ports.terminal.run(recorded ? "drained-exit" : "unconfirmed-exit");
    if (announced) return ports.terminal.run("drained-exit");
    // A launcher that dies inside Electron's blocking exit cannot guard it.
    ports.gracefulExit();
  };
}
