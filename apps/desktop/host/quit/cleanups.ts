// Cleanups of staged files that Quit must not confirm over. Each one is tracked
// from the moment it starts, and a failure stays latched for the rest of the
// process even when the caller handled it: the app carried on, but what the
// cleanup was to remove is not proven gone.

export type Cleanups = Readonly<{
  /** Starts the cleanup now; the caller gets its own outcome. */
  track: (cleanup: () => Promise<void>) => Promise<void>;
  /** Resolves once none is outstanding; rejects if any ever failed. */
  settled: () => Promise<void>;
}>;

export function createCleanups(): Cleanups {
  const outstanding = new Set<Promise<void>>();
  let failed = false;
  return {
    track: (cleanup) => {
      const task = (async () => cleanup())();
      outstanding.add(task);
      void task.then(
        () => outstanding.delete(task),
        () => {
          failed = true;
          outstanding.delete(task);
        },
      );
      return task;
    },
    settled: async () => {
      while (outstanding.size > 0) await Promise.allSettled([...outstanding]);
      if (failed) throw new Error("quit_attachment_cleanup_unconfirmed");
    },
  };
}
