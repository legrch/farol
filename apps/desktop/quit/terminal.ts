import type { QuitTraceEvent } from "./trace";

// The ONE terminal owner of a Quit that ends the process by itself: either the
// drained hard exit or the owner's Force Quit. Whichever runs first starts the
// bounded work (the trace record and flush, then the browser storage flush)
// exactly once and terminates exactly once. A second run, in either order, only
// adds its reason to the trace: it never arms a second timer, never terminates
// twice, and the graceful `app.exit(0)` stands down once a run has started.

/**
 * How long the trace write and the storage flush together may delay the end;
 * the end never waits longer.
 */
export const QUIT_TERMINAL_LIMIT_MS = 500;
/**
 * `flushStorageData()` has no completion signal, so after calling it the end
 * waits at least this long (inside the overall limit) for localStorage to commit.
 */
export const QUIT_TERMINAL_MIN_STORAGE_WAIT_MS = 200;

/**
 * What asked for the end. "exit-after-force" is the drained exit arriving after
 * Force Quit already started the terminal run.
 */
export type QuitTerminalReason = "drained-exit" | "force" | "exit-after-force";

export type QuitTerminalPorts = Readonly<{
  trace: () => Readonly<{
    record(event: QuitTraceEvent): void;
    flushed(): Promise<void>;
  }> | null;
  /** True once the drain receipt said nothing is left. */
  drained: () => boolean;
  /** Asks Chromium to write its browser storage. May never settle. */
  flushStorage?: () => Promise<unknown>;
  /**
   * Runs once, synchronously, right before `terminate`, with the reason of the
   * run that started the end. It lets an observer that would otherwise see
   * only Electron's graceful exit record the end this path skips. It must be
   * bounded and cheap; a throw is swallowed and never changes the end.
   */
  beforeTerminate?: (reason: QuitTerminalReason) => void;
  /** Ends this process now. Must not wait for any teardown. */
  terminate: () => void;
  limitMs?: number;
  minStorageWaitMs?: number;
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
      if (started) return;
      started = true;
      const startedBy = reason;
      const limit = ports.limitMs ?? QUIT_TERMINAL_LIMIT_MS;
      let finished = false;
      let waitsSettled = false;
      let minElapsed = true;
      const finish = () => {
        if (finished) return;
        finished = true;
        clearTimeout(limitTimer);
        clearTimeout(minTimer);
        try {
          ports.beforeTerminate?.(startedBy);
        } catch {
          // An observation can never hold or change the end.
        }
        ports.terminate();
      };
      const maybeFinish = () => {
        if (waitsSettled && minElapsed) finish();
      };
      let minTimer: NodeJS.Timeout | undefined;
      const limitTimer = setTimeout(finish, limit);
      const waits: Promise<unknown>[] = [];
      try {
        const wait = trace?.flushed();
        if (wait) waits.push(wait.catch(() => undefined));
      } catch {
        // A failed trace flush cannot hold the end.
      }
      if (ports.flushStorage) {
        minElapsed = false;
        minTimer = setTimeout(
          () => {
            minElapsed = true;
            maybeFinish();
          },
          Math.min(
            ports.minStorageWaitMs ?? QUIT_TERMINAL_MIN_STORAGE_WAIT_MS,
            limit,
          ),
        );
        try {
          waits.push(ports.flushStorage().catch(() => undefined));
        } catch {
          // A failed flush cannot hold the end.
        }
      }
      void Promise.all(waits).then(() => {
        waitsSettled = true;
        maybeFinish();
      });
    },
  };
}
