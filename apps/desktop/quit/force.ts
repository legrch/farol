import type { QuitTraceEvent } from "./trace";

// Force Quit: the owner's way to end Farol now when a drain is taking too
// long. It is the same outcome as a Force Quit from the Dock: no receipt is
// written and the run marker stays, so the next start treats the stop as
// unconfirmed and checks anything still running. It never claims a drain. The
// only thing it adds is one trace record saying the owner forced the end, so
// a hung Quit and a forced Quit read differently in `quit-trace.jsonl`.

/**
 * How long the trace write and the storage flush together may delay the end;
 * the end never waits longer.
 */
export const QUIT_FORCE_FLUSH_LIMIT_MS = 500;

export type ForceQuitPorts = Readonly<{
  trace: () => Readonly<{
    record(event: QuitTraceEvent): void;
    flushed(): Promise<void>;
  }> | null;
  /** True once the drain receipt said nothing is left. */
  drained: () => boolean;
  /** Latches that Force Quit was accepted, so the graceful exit stands down. */
  accept?: () => void;
  /** Asks Chromium to write its browser storage. May never settle. */
  flushStorage?: () => Promise<unknown>;
  /** Ends this process now. Must not wait for any teardown. */
  terminate: () => void;
  flushLimitMs?: number;
}>;

/** One idempotent action: later presses change nothing. */
export function createForceQuit(ports: ForceQuitPorts): () => void {
  let pressed = false;
  return () => {
    if (pressed) return;
    pressed = true;
    try {
      ports.accept?.();
    } catch {
      // The latch is best effort; Force Quit still proceeds.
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
      ports.flushLimitMs ?? QUIT_FORCE_FLUSH_LIMIT_MS,
    );
    // A trace failure never skips the storage flush: each step is independent.
    let trace: ReturnType<ForceQuitPorts["trace"]> = null;
    try {
      trace = ports.trace();
      trace?.record({ stage: "force-quit", drained: ports.drained() });
    } catch {
      // A diagnostic can never change Force Quit.
    }
    const waits: Promise<unknown>[] = [];
    for (const start of [() => trace?.flushed(), ports.flushStorage]) {
      try {
        const wait = start?.();
        if (wait) waits.push(wait.catch(() => undefined));
      } catch {
        // A failed flush cannot hold the end.
      }
    }
    void Promise.all(waits).then(finish, finish);
  };
}
