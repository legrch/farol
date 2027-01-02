// The primary startup steps that run once Quit is armed. A Quit can begin
// between any two of them, so each owner is opened only after `proceed`, and
// Quit's drain waits here for the step in flight before it collects owners.
// Nothing here retries or cancels a step, and Quit always waits for the one in
// flight to settle. A step may itself end early once Quit begins, as the start of
// the Go core does; see bridge/process/abandon.ts.

export type Sequence = Readonly<{
  /** Between steps: throws once Quit has begun, which ends startup there. */
  proceed: () => void;
  /**
   * Runs the steps. A stop by `proceed` ends them quietly, also when a startup
   * boundary wrapped what it threw; any other failure is rethrown.
   */
  run: (steps: () => Promise<void>) => Promise<void>;
  /** True while a step may still open an owner. */
  running: () => boolean;
  /** Resolves once no step is in flight; never rejects. */
  settled: () => Promise<void>;
  /**
   * False while a step is in flight, and for good after one failed: a failed
   * start does not prove that it left nothing behind.
   */
  confirmed: () => boolean;
}>;

export function createSequence(quitting: () => boolean): Sequence {
  let state: "idle" | "running" | "ended" | "failed" = "idle";
  let stopped = false;
  let settled = Promise.resolve();
  return {
    proceed: () => {
      if (!quitting()) return;
      stopped = true;
      throw new Error("startup_stopped_by_quit");
    },
    run: async (steps) => {
      let settle!: () => void;
      settled = new Promise<void>((resolve) => {
        settle = resolve;
      });
      state = "running";
      try {
        await steps();
        state = "ended";
      } catch (error) {
        state = stopped ? "ended" : "failed";
        if (!stopped) throw error;
      } finally {
        settle();
      }
    },
    running: () => state === "running",
    settled: () => settled,
    confirmed: () => state === "idle" || state === "ended",
  };
}
