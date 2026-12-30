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

type StorageFlushPorts = Readonly<{
  /**
   * One resolver per session whose storage should be written. Each resolver is
   * called in its own try, so a lookup failure skips only that session.
   */
  sessions: readonly (() => FlushableSession)[];
}>;

/** Resolves when every flush settled; never rejects, may never resolve. */
export function createStorageFlush(
  ports: StorageFlushPorts,
): () => Promise<void> {
  return async () => {
    const pending: Promise<void>[] = [];
    const seen = new Set<FlushableSession>();
    for (const resolve of ports.sessions) {
      try {
        const target = resolve();
        if (seen.has(target)) continue;
        seen.add(target);
        try {
          target.flushStorageData();
        } catch {
          // The cookie store below is still flushed.
        }
        pending.push(Promise.resolve().then(() => target.cookies.flushStore()));
      } catch {
        // One session that cannot be resolved does not stop the others.
      }
    }
    await Promise.allSettled(pending);
  };
}
