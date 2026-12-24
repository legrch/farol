import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import type { TaskSurfaceStatus } from "../../../src/pkg/ipc/surface";
import { taskOf, tasksOf, type TaskOwner } from "./owner";

// The live-task surface: publishing the task list to the window, the command
// results every task command returns and the load of a task's surface. Main
// keeps every owner, the layout and the window; the window is a late getter
// here, so a change made while a surface loads is seen at the next publish. The
// task owner and the route and failure maps are the owners' own objects, shared
// by reference. The result is parsed by the caller's schema and its type is the
// caller's: nothing here knows that contract. Nothing here retries, and a
// surface that cannot be loaded is classified once.

export type TaskSurfacePorts<Result> = Readonly<{
  currentWindow: () => Readonly<{
    webContents: Readonly<{
      send: (channel: string, state: unknown) => void;
    }>;
  }> | null;
  demoMode: boolean;
  channels: Readonly<{ tasksState: string }>;
  desktopAdmission: Readonly<{
    closed: () => boolean;
    quitInProgress: boolean;
  }>;
  owner: Pick<TaskOwner, "state" | "ref" | "observe">;
  liveTaskRoutes: Map<string, Pick<ChatGptRoute, "open">>;
  taskSurfaceFailures: Map<string, string>;
  parseResult: (candidate: unknown) => Result;
  publishTaskSurfaceStatus: (status: TaskSurfaceStatus) => void;
  applyLayout: () => void;
  focusForLayoutAfterRendererCommit: () => void;
}>;

export function createTaskSurface<Result>(ports: TaskSurfacePorts<Result>) {
  const {
    currentWindow,
    demoMode,
    channels,
    desktopAdmission,
    owner,
    liveTaskRoutes,
    taskSurfaceFailures,
    parseResult,
    publishTaskSurfaceStatus,
    applyLayout,
    focusForLayoutAfterRendererCommit,
  } = ports;

  function publishTasksState(): void {
    if (demoMode) return;
    currentWindow()?.webContents.send(channels.tasksState, tasksOf(owner));
  }

  function taskFailure(error: string): Result {
    return parseResult({ ok: false, error, state: tasksOf(owner) });
  }

  function taskSuccess(taskId: string | null): Result {
    return parseResult({
      ok: true,
      state: tasksOf(owner),
      selectedTaskId: taskId,
    });
  }

  async function openLiveTaskSurface(taskId: string): Promise<boolean> {
    if (desktopAdmission.closed()) return false;
    const route = liveTaskRoutes.get(taskId);
    const task = taskOf(owner, taskId);
    const ref = owner.ref(taskId);
    if (!route || !task || !ref) return false;
    const currentTask = () => {
      const current = taskOf(owner, taskId);
      return liveTaskRoutes.get(taskId) === route &&
        current?.sessionId === task.sessionId &&
        current.turnId === task.turnId
        ? current
        : null;
    };
    const recordSurfaceFailure = () => {
      // A page that Quit cut off has not failed. An update's admission may be
      // called off, so a load that fails under it is recorded.
      if (desktopAdmission.quitInProgress || !currentTask()) return;
      const error = "TASK_SURFACE_UNREACHABLE";
      taskSurfaceFailures.set(taskId, error);
      try {
        publishTaskSurfaceStatus({ taskId, state: "failed", error });
      } catch {
        // An unavailable observer cannot replace the classified load failure.
      }
      if (!currentTask()) return;
      try {
        // The owner keeps a running, unknown or completed task as it is, and
        // surfaces its own failed save.
        void owner.observe(ref, { window: "failed" });
      } catch {
        // Keep the original route outcome and recorded surface failure when
        // the owner's synchronous publication cannot finish.
      }
    };
    try {
      const opened = await route.open();
      if (!currentTask()) return false;
      if (opened.status !== "opened") {
        recordSurfaceFailure();
        return false;
      }
      // Live ChatGPT surfaces also publish their observed load result. Without
      // this, renderer controls requiring a ready selected page never appear.
      taskSurfaceFailures.delete(taskId);
      publishTaskSurfaceStatus({ taskId, state: "ready", error: null });
      if (!currentTask()) return false;
      // A task shown as failed is shown as idle again. The owner surfaces its
      // own failed save.
      void owner.observe(ref, { window: "opened" });
      if (!currentTask()) return false;
      applyLayout();
      if (!currentTask()) return false;
      focusForLayoutAfterRendererCommit();
      return currentTask() !== null;
    } catch {
      recordSurfaceFailure();
      return false;
    }
  }

  return {
    publishTasksState,
    taskFailure,
    taskSuccess,
    openLiveTaskSurface,
  };
}
