import path from "node:path";
import {
  CODEX_TASK_LIFETIME_MS,
  issuedCodexTasks,
} from "../../../src/modules/chat/infra/repo/journal";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import { LifetimeFailure } from "../bridge/computer/lifetime";

export type ComputerUpdateDrainResult =
  Readonly<{ ok: true }> | Readonly<{ ok: false; code: string }>;

export type ComputerUpdateDrainPorts = Readonly<{
  /**
   * Holds the fence of the core around the work. The core refuses it with
   * UPDATE_WORK_PENDING over a mutation of an earlier release that is not settled.
   * It judges those old records before any desktop work is asked about: where
   * they cannot be read, the answer is UPDATE_WORK_DRAIN_UNCONFIRMED, also while
   * desktop work is pending.
   */
  exclusive<T>(work: () => Promise<T>): Promise<T>;
  desktopWorkSettled(): Promise<boolean>;
  /** The tasks of an earlier release that may still run. None is asked about. */
  taskKeys(): Promise<readonly string[]>;
  stillCurrent(): boolean;
  stopOwnedClients(): Promise<void>;
}>;

/** Called only after Desktop has reserved its configuration and task admission. */
export async function drainInstalledComputerWork(
  ports: ComputerUpdateDrainPorts,
): Promise<ComputerUpdateDrainResult> {
  try {
    return await ports.exclusive(async () => {
      if (!(await ports.desktopWorkSettled()))
        return { ok: false, code: "UPDATE_WORK_PENDING" };
      const keys = await ports.taskKeys();
      if (!ports.stillCurrent())
        return { ok: false, code: "UPDATE_STATE_UNREADABLE" };
      if (keys.length > 0)
        return { ok: false, code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN" };
      // Stop even when the tunnel looks idle: an owned MCP/proxy can outlive it.
      await ports.stopOwnedClients();
      return { ok: true };
    });
  } catch (error) {
    return {
      ok: false,
      code: refusedOverWork(error)
        ? "UPDATE_WORK_PENDING"
        : "UPDATE_WORK_DRAIN_UNCONFIRMED",
    };
  }
}

/** Only the core's own refusal says that work is pending; any other failure says nothing. */
function refusedOverWork(error: unknown): boolean {
  return (
    error instanceof LifetimeFailure &&
    error.answer === "refused" &&
    error.message === "UPDATE_WORK_PENDING"
  );
}

export async function drainInstalledComputer(
  input: Readonly<{
    root: string;
    settings: ProductSettings;
    desktopWorkSettled(): Promise<boolean>;
    stillCurrent(): boolean;
    stopOwnedClients(): Promise<void>;
    drained<T>(work: () => Promise<T>): Promise<T>;
  }>,
): Promise<ComputerUpdateDrainResult> {
  const route = input.settings.nativeHosts.taskRoute;
  // Farol cannot ask a task of an earlier release whether it is idle. Its hold on
  // one is a grant of twelve hours at most: while the saved route runs, any task
  // may be under it, and without one the age of the task's newest record bounds
  // the grant. Until then the update waits. Afterwards no client of Farol serves
  // the task and no window can give it one, so nothing is left to drain, whatever
  // the records look like. They stay, and nothing is sent.
  const taskKeys = async () => {
    const now = Date.now();
    if (route && now - route.expiresAt >= CODEX_TASK_LIFETIME_MS) return [];
    return issuedCodexTasks(
      path.join(input.root, "codex-task-journal"),
      route && route.expiresAt > now
        ? Number.POSITIVE_INFINITY
        : CODEX_TASK_LIFETIME_MS,
      now,
    );
  };
  return drainInstalledComputerWork({
    exclusive: (work) => input.drained(work),
    desktopWorkSettled: input.desktopWorkSettled,
    taskKeys,
    stillCurrent: input.stillCurrent,
    stopOwnedClients: input.stopOwnedClients,
  });
}
