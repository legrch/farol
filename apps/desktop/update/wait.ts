// The deadline discipline of one installed-update relaunch observation. Each
// observation gets a fresh budget; every read races that budget, and an
// exhausted budget is a timeout, never success. Waiting for a helper that is
// still running is bounded apart, so it takes nothing from the measurement.
// Nothing here retries or classifies what a read returned: the relaunch owner
// decides that, and an unconfirmed relaunch stays unconfirmed.

export type RelaunchWaitOptions = Readonly<{
  timeoutMs?: number;
  intervalMs?: number;
}>;

export type RelaunchWaitPorts = Readonly<{
  now(): number;
  pause(ms: number): Promise<void>;
}>;

export type RelaunchBudget = Readonly<{
  remaining(): number;
  bounded<T>(read: () => Promise<T>): Promise<T>;
  // One poll of a running helper. The measuring budget starts again after it.
  awaitHelper(): Promise<void>;
}>;

export type RelaunchWait = Readonly<{
  intervalMs: number;
  begin(): RelaunchBudget;
}>;

// The helper's own bound from its start (EntryBudget in
// apps/engine/modules/release/domain/updater/budget.go): none runs longer.
const HELPER_WAIT_MS = 600_000;

export function createRelaunchWait(
  options: RelaunchWaitOptions,
  ports: RelaunchWaitPorts,
): RelaunchWait {
  // A measurement reads and hashes the whole app: the default is that of the
  // trusted child that does the reading.
  const timeoutMs = options.timeoutMs ?? 180_000;
  const intervalMs = options.intervalMs ?? 50;
  if (
    !Number.isSafeInteger(timeoutMs) ||
    timeoutMs < 1 ||
    timeoutMs > HELPER_WAIT_MS ||
    !Number.isSafeInteger(intervalMs) ||
    intervalMs < 1 ||
    intervalMs > 1000
  )
    throw new Error("UPDATE_RELAUNCH_DEADLINE_INVALID");
  return {
    intervalMs,
    begin() {
      let measuring = ports.now() + timeoutMs;
      let helper: number | undefined;
      const left = (deadline: number) => {
        const ms = Math.ceil(deadline - ports.now());
        if (ms <= 0) throw new Error("UPDATE_RELAUNCH_TIMEOUT");
        return ms;
      };
      const within = async <T>(
        deadline: number,
        read: () => Promise<T>,
      ): Promise<T> => {
        let timer: ReturnType<typeof setTimeout> | undefined;
        try {
          const budget = left(deadline);
          const value = await Promise.race([
            read(),
            new Promise<never>((_resolve, reject) => {
              timer = setTimeout(
                () => reject(new Error("UPDATE_RELAUNCH_TIMEOUT")),
                budget,
              );
            }),
          ]);
          left(deadline);
          return value;
        } finally {
          if (timer !== undefined) clearTimeout(timer);
        }
      };
      return {
        remaining: () => left(measuring),
        bounded: <T>(read: () => Promise<T>) => within(measuring, read),
        async awaitHelper() {
          const deadline = (helper ??= ports.now() + HELPER_WAIT_MS);
          await within(deadline, () =>
            ports.pause(Math.min(intervalMs, left(deadline))),
          );
          measuring = ports.now() + timeoutMs;
        },
      };
    },
  };
}
