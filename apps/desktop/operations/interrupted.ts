import type { OperationsStore } from "./store";

const code = "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN";
// Past the time in which the log owner answers a read at all.
const readMs = 15000;

/** Presentation only: never settles, replays or changes the old process journal. */
export async function recordInterruptedCommand(
  core: { interruptedCommand(): Promise<boolean> },
  operations: Pick<OperationsStore, "snapshot" | "record">,
  archivedShell = false,
): Promise<void> {
  if (!archivedShell && !(await core.interruptedCommand())) return;
  // The first read of a run can take the log owner longer than a view waits,
  // and a late answer would repeat the notice.
  let retained = await operations.snapshot(2000);
  if (retained.readPending) retained = await operations.snapshot(readMs);
  // Only a complete read can tell that the notice is not there yet.
  if (retained.readPending || retained.readIncomplete) return;
  if (retained.entries.some((entry) => entry.code === code)) return;
  operations.record(
    { source: "Setup", kind: "computer_shell_start", target: {} },
    "unknown",
    code,
    0,
  );
}

/** The notice at startup. Observation failure cannot turn old uncertainty into
 * a startup fence. */
export async function noticeInterruptedCommand(
  ports: Readonly<{
    core: () => { interruptedCommand(): Promise<boolean> } | null;
    operationsStore: () => Pick<OperationsStore, "snapshot" | "record">;
    /** Read inside the try, as the core it asks can refuse. */
    archivedShell: () => Promise<boolean>;
    warn: (message: string) => void;
  }>,
): Promise<void> {
  try {
    await recordInterruptedCommand(
      ports.core()!,
      ports.operationsStore(),
      await ports.archivedShell(),
    );
  } catch {
    ports.warn("The interrupted command notice is unavailable.");
  }
}
