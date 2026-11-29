// Before Farol ends itself without Electron's graceful teardown (a drained
// Quit's hard exit, or Force Quit), ask Chromium to write the browser storage
// it keeps in memory, so a recent sign-in cookie or local storage change in
// the ChatGPT or runtime partition is not lost with the process. This is a
// request, not a guarantee, and it never delays the end: the caller bounds the
// wait, and every failure here is swallowed.

type FlushableSession = Readonly<{
  flushStorageData(): void;
  cookies: Readonly<{ flushStore(): Promise<void> }>;
}>;

export type StorageFlushPorts = Readonly<{
  partitions: () => readonly string[];
  sessionFor: (partition: string) => FlushableSession;
}>;

/** Resolves when every flush settled; never rejects, may never resolve. */
export function createStorageFlush(
  ports: StorageFlushPorts,
): () => Promise<void> {
  return async () => {
    const pending: Promise<unknown>[] = [];
    let partitions: readonly string[] = [];
    try {
      partitions = ports.partitions();
    } catch {
      return;
    }
    for (const partition of new Set(partitions)) {
      try {
        const target = ports.sessionFor(partition);
        target.flushStorageData();
        pending.push(
          Promise.resolve()
            .then(() => target.cookies.flushStore())
            .catch(() => undefined),
        );
      } catch {
        // One partition that cannot flush does not stop the others.
      }
    }
    await Promise.allSettled(pending);
  };
}
