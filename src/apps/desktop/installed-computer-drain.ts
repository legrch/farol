import type { HandoffStatusResult } from "../../modules/chat/app/service/codex";
import path from "node:path";
import { PersistentCodexHandoff } from "../../modules/chat/app/service/codex";
import { PrivateCodexHandoffJournal } from "../../modules/chat/infra/repo/journal";
import { PhysicalCodexHandoffAuthority } from "../../modules/chat/infra/native/authority";
import { SharedCodexProxyHost } from "../../modules/chat/infra/native/proxy";
import { Sha256HandoffRequestDigester } from "../../modules/chat/infra/native/sha256-handoff-request-digester";
import type { ProductSettings } from "../../pkg/product-settings/contract";
import { LifetimeFailure } from "../../../apps/desktop/bridge/lifetime";
import {
  AUTHORITY_LIFETIME_MS,
  selectedCodexTaskRouteLaunch,
} from "../../../apps/desktop/connector/contract";

export type ComputerUpdateDrainResult =
  Readonly<{ ok: true }> | Readonly<{ ok: false; code: string }>;

export type ComputerUpdateDrainPorts = Readonly<{
  routeConfigured: boolean;
  // Ordinary Quit cannot open a proxy whose asynchronous launch/connect path
  // does not consume the original effect fence. Explicit updates may observe.
  taskReaderAvailable?: boolean;
  /**
   * Holds the fence of the core around the work. The core refuses it with
   * UPDATE_WORK_PENDING over a mutation of an earlier release that is not settled.
   * It judges those old records before any desktop work is asked about: where
   * they cannot be read, the answer is UPDATE_WORK_DRAIN_UNCONFIRMED, also while
   * desktop work is pending.
   */
  exclusive<T>(work: () => Promise<T>): Promise<T>;
  desktopWorkSettled(): Promise<boolean>;
  taskKeys(): Promise<readonly string[]>;
  openTaskReader(): Promise<
    Readonly<{
      status(key: string): Promise<HandoffStatusResult>;
      close(): Promise<boolean>;
    }>
  >;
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
      if (keys.length > 0) {
        if (!ports.routeConfigured || ports.taskReaderAvailable === false)
          return { ok: false, code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN" };
        if (!ports.stillCurrent())
          return { ok: false, code: "UPDATE_STATE_UNREADABLE" };
        let idle = true;
        let readerClosed = false;
        const reader = await ports.openTaskReader();
        try {
          for (const key of keys) {
            if (!ports.stillCurrent()) {
              idle = false;
              break;
            }
            const result = await reader.status(key);
            if (
              result.status !== "known" ||
              !["completed", "failed", "interrupted"].includes(
                result.turnStatus,
              ) ||
              result.threadRuntime.state !== "idle"
            ) {
              idle = false;
              break;
            }
          }
        } finally {
          readerClosed = await reader.close();
        }
        // Failed shutdown is not a busy task. Keep the original proxy outcome
        // uncertain; a later admission must not create a replacement reader.
        if (!readerClosed)
          return { ok: false, code: "UPDATE_WORK_DRAIN_UNCONFIRMED" };
        if (!idle) return { ok: false, code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN" };
      }
      if (!ports.stillCurrent())
        return { ok: false, code: "UPDATE_STATE_UNREADABLE" };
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
    deadlineAt?: number;
    desktopWorkSettled(): Promise<boolean>;
    stillCurrent(): boolean;
    stopOwnedClients(): Promise<void>;
    drained<T>(work: () => Promise<T>): Promise<T>;
  }>,
): Promise<ComputerUpdateDrainResult> {
  const journal = new PrivateCodexHandoffJournal(
    path.join(input.root, "codex-task-journal"),
  );
  const hosts = input.settings.nativeHosts;
  // Farol's hold on a task it issued is the grant of the saved route. While it
  // runs, the task is proven idle or the update waits. A route can be dropped
  // before its grant is over: without one, the age of the task's newest record
  // bounds the grant, and a younger task makes the update wait. Once the grant
  // is over, no client of Farol serves the task and no window can give it one,
  // so nothing is left to drain. The journal stays and nothing is sent.
  const grantedTasks = async (): Promise<readonly string[]> => {
    const now = Date.now();
    if (!hosts.taskRoute)
      return journal.youngTaskKeys(AUTHORITY_LIFETIME_MS, now);
    return hosts.taskRoute.expiresAt > now ? journal.updateTaskKeys() : [];
  };
  return drainInstalledComputerWork({
    // No task is read back without a route, or with one that an earlier host
    // generation set aside.
    routeConfigured: hosts.taskRoute?.hostGeneration === hosts.generation,
    taskReaderAvailable: input.deadlineAt === undefined,
    exclusive: (work) => input.drained(work),
    desktopWorkSettled: input.desktopWorkSettled,
    taskKeys: grantedTasks,
    stillCurrent: input.stillCurrent,
    stopOwnedClients: input.stopOwnedClients,
    openTaskReader: async () => {
      if (!input.stillCurrent()) throw new Error("UPDATE_STATE_UNREADABLE");
      const route = selectedCodexTaskRouteLaunch(input.settings, Date.now());
      if (!route) throw new Error("UPDATE_TASK_ROUTE_NEEDS_DRAIN");
      const authority = new PhysicalCodexHandoffAuthority(route.grant);
      const host = await SharedCodexProxyHost.attach({
        ...route.host,
        cwd: input.root,
      });
      const deadlineAt = Math.min(
        Date.now() + 20_000,
        route.grant.expiresAt,
        input.deadlineAt ?? Number.MAX_SAFE_INTEGER,
      );
      const handoff = new PersistentCodexHandoff(
        authority,
        host,
        journal,
        new Sha256HandoffRequestDigester(),
        route.grant.expiresAt,
        {
          run: async () => {
            throw new Error("UPDATE_TASK_MUTATION_FORBIDDEN");
          },
        },
        Date.now,
        route.grant.observeThreadId,
      );
      return {
        status: (key) => handoff.status(key, { deadlineAt }),
        close: () => host.closeAndWait(),
      };
    },
  });
}
