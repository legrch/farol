import type { OperationsStore } from "./store";

const code = "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN";

/** Presentation only: never settles, replays or changes the old process journal. */
export async function recordInterruptedCommand(
  core: { interruptedCommand(): Promise<boolean> },
  operations: Pick<OperationsStore, "snapshot" | "record">,
  archivedShell = false,
): Promise<void> {
  if (!archivedShell && !(await core.interruptedCommand())) return;
  // The first read of a run can take the log owner longer than a view waits,
  // and a late answer would repeat the notice.
  const retained = await operations.snapshot(2000);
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
    /** Read inside the try, as the lifecycle it reads can refuse. */
    archivedShell: () => boolean;
    warn: (message: string) => void;
  }>,
): Promise<void> {
  try {
    await recordInterruptedCommand(
      ports.core()!,
      ports.operationsStore(),
      ports.archivedShell(),
    );
  } catch {
    ports.warn("The interrupted command notice is unavailable.");
  }
}
