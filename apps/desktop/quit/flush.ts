// Before Farol ends itself without Electron's graceful teardown (a drained
// Quit's hard exit, or Force Quit), ask Chromium to write the browser storage
// it keeps in memory, so a recent sign-in cookie or local storage change in
// the ChatGPT or runtime partition, or a renderer preference kept in the main
// window's default session (appearance, shortcuts, sidebar), is not lost with
// the process. This is a
// request, not a guarantee, and it never delays the end: the caller bounds the
// wait, and every failure here is swallowed.

type FlushableSession = Readonly<{
  flushStorageData(): void;
  cookies: Readonly<{ flushStore(): Promise<void> }>;
}>;

export type StorageFlushPorts = Readonly<{
  /** Every session whose storage should be written; duplicates are flushed once. */
  sessions: () => readonly FlushableSession[];
}>;

/** Resolves when every flush settled; never rejects, may never resolve. */
export function createStorageFlush(
  ports: StorageFlushPorts,
): () => Promise<void> {
  return async () => {
    const pending: Promise<unknown>[] = [];
    let sessions: readonly FlushableSession[] = [];
    try {
      sessions = ports.sessions();
    } catch {
      return;
    }
    for (const target of new Set(sessions)) {
      try {
        target.flushStorageData();
        pending.push(
          Promise.resolve()
            .then(() => target.cookies.flushStore())
            .catch(() => undefined),
        );
      } catch {
        // One session that cannot flush does not stop the others.
      }
    }
    await Promise.allSettled(pending);
  };
}
