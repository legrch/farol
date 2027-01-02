import type { QuitTraceEvent } from "./record/trace";

// The record gate chooses one terminal run. If the drain ends after Force
// Quit, it adds a trace event while the original flush continues.

/**
 * How long the trace write and the storage flush together may delay the end;
 * the end never waits longer.
 */
const QUIT_TERMINAL_LIMIT_MS = 500;
/**
 * `flushStorageData()` has no completion signal, so after calling it the end
 * waits at least this long (inside the overall limit) for localStorage to commit.
 */
const QUIT_TERMINAL_MIN_STORAGE_WAIT_MS = 200;

/**
 * What asked for the end. "exit-after-force" is the drained exit arriving after
 * Force Quit already started the terminal run.
 */
type QuitTerminalReason =
  | "drained-exit"
  | "unconfirmed-exit"
  | "force"
  | "exit-after-force"
  | "launcher-timeout";

type QuitTerminalPorts = Readonly<{
  trace: () => Readonly<{
    record(event: QuitTraceEvent): void;
    flushed(): Promise<void>;
  }> | null;
  /** True once the drain receipt said nothing is left. */
  drained: () => boolean;
  /** Asks Chromium to write its browser storage. May never settle. */
  flushStorage: () => Promise<void>;
  /**
   * Runs once, synchronously, right before `terminate`, with the reason of the
   * run that started the end. It lets an observer that would otherwise see
   * only Electron's graceful exit record the end this path skips. It must be
   * bounded and cheap; a throw is swallowed and never changes the end.
   */
  beforeTerminate: (reason: QuitTerminalReason) => void;
  /** Ends this process now. Must not wait for any teardown. */
  terminate: () => void;
}>;

export type QuitTerminal = Readonly<{
  run(reason: QuitTerminalReason): void;
  /** True once any run started; the graceful exit must then stand down. */
  started(): boolean;
}>;

export function createQuitTerminal(ports: QuitTerminalPorts): QuitTerminal {
  let started = false;
  return {
    started: () => started,
    run(reason) {
      let trace: ReturnType<QuitTerminalPorts["trace"]> = null;
      try {
        trace = ports.trace();
        trace?.record({
          stage: "terminal",
          reason,
          drained: ports.drained(),
        });
      } catch {
        // A diagnostic can never change the end; the flush below still runs.
      }
      if (reason === "exit-after-force") return;
      started = true;
      let finished = false;
      let minTimer: NodeJS.Timeout | undefined;
      const finish = () => {
        if (finished) return;
        finished = true;
        clearTimeout(limitTimer);
        clearTimeout(minTimer);
        try {
          ports.beforeTerminate(reason);
        } catch {
          // An observation can never hold or change the end.
        }
        ports.terminate();
      };
      const limitTimer = setTimeout(finish, QUIT_TERMINAL_LIMIT_MS);
      const waits: Promise<void>[] = [];
      if (trace) waits.push(trace.flushed());
      const minimum = new Promise<void>((resolve) => {
        minTimer = setTimeout(resolve, QUIT_TERMINAL_MIN_STORAGE_WAIT_MS);
      });
      waits.push(minimum, ports.flushStorage());
      void Promise.allSettled(waits).then(finish);
    },
  };
}
