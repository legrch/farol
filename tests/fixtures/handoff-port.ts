import { vi } from "vitest";
import type { HandoffPort } from "../../apps/desktop/window/handoff";
import type {
  HandoffRefusal,
  HandoffTask,
  HandoffView,
} from "../../src/pkg/ipc/handoff";

export function handoffTask(
  number: number,
  over: Partial<HandoffTask> = {},
): HandoffTask {
  return {
    taskId: `t-${String(number).padStart(24, "0")}`,
    dispatchId: `dispatch-${number}`,
    lifecycle: "running",
    cancelRequested: false,
    canStop: true,
    folder: "Project",
    startedAt: "2026-10-02T20:00:00.000Z",
    seenAt: "2026-10-02T20:05:00.000Z",
    ...over,
  };
}

/** The port as the engine and the settings would answer it, in memory. */
export function fakeHandoff(initial: Partial<HandoffView> = {}) {
  const state: HandoffView = { allowed: null, tasks: [], ...initial };
  const port = {
    view: vi.fn(async (): Promise<HandoffView> => structuredClone(state)),
    allow: vi.fn(async (workspaceId: string) => {
      state.allowed = {
        workspaceId,
        until: new Date(Date.now() + 12 * 3_600_000).toISOString(),
      };
      return null as HandoffRefusal | null;
    }),
    revoke: vi.fn(async () => {
      state.allowed = null;
      return null as HandoffRefusal | null;
    }),
    stop: vi.fn(async (taskId: string, _dispatchId: string) => {
      const task = state.tasks.find((item) => item.taskId === taskId);
      if (task) task.pending = "cancel";
      return null as HandoffRefusal | null;
    }),
  } satisfies HandoffPort;
  return { state, port };
}
