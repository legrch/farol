import type { OperationsStore } from "./store";

/** The notice at startup of a command an earlier run left under way. The log
 * owner writes it, once. Observation failure cannot turn old uncertainty into
 * a startup fence. */
export async function noticeInterruptedCommand(
  ports: Readonly<{
    core: () => { interruptedCommand(): Promise<boolean> } | null;
    operationsStore: () => Pick<OperationsStore, "noticeInterrupted">;
    /** Read inside the try, as the core it asks can refuse. */
    archivedShell: () => Promise<boolean>;
    warn: (message: string) => void;
  }>,
): Promise<void> {
  try {
    const core = ports.core()!;
    if ((await ports.archivedShell()) || (await core.interruptedCommand()))
      await ports.operationsStore().noticeInterrupted();
  } catch {
    ports.warn("The interrupted command notice is unavailable.");
  }
}
