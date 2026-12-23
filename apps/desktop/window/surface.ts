import type {
  BrowserWindow,
  Input,
  Rectangle,
  WebContentsView,
  WebContentsViewConstructorOptions,
} from "electron";
import { channels } from "../../../src/pkg/ipc/channels";
import type { TaskSurfaceStatus } from "../../../src/pkg/ipc/surface";
import type {
  ChatGptRouteSurface,
  ChatGptRouteSurfaceFactory,
} from "../../../src/apps/desktop/chatgpt/route";
import type { NativeViewVisibility } from "../bridge/visibility";
import { demoPage } from "./demo";
export type TaskSurfaceState = {
  readonly window: BrowserWindow | null;
  readonly runtimeState: "starting" | "ready" | "offline" | "failed";
  readonly quitInProgress: boolean;
  readonly installedUpdateAdmission: boolean;
  browserHomeSurfaceOpen: boolean;
};
export type TaskSurfacePorts = Readonly<{
  state: TaskSurfaceState;
  WebContentsView: new (
    options: WebContentsViewConstructorOptions,
  ) => WebContentsView;
  taskViews: Map<string, WebContentsView>;
  taskViewKinds: Map<string, "runtime" | "chatgpt">;
  nativeViewVisibility: Pick<
    NativeViewVisibility<WebContentsView>,
    "show" | "hide" | "focus" | "detachHost"
  >;
  taskSurfaceFailures: Map<string, string>;
  /** The `--demo` tasks; empty in an ordinary launch. */
  expectedTasks: readonly Readonly<{ taskId: string; label: string }>[];
  runtimePartition: string;
  signInSurfaceId: string;
  session: Pick<typeof import("electron").session, "fromPartition">;
  currentSurfaceLayout(): Readonly<{ pageBounds: Rectangle }> | null;
  applyLayout(): void;
  handleShortcut(input: Input): boolean;
  preventEmbeddedWindowDrag(contents: WebContentsView["webContents"]): void;
}>;

// Main owns the mutable host and runtime state. Each callback reads that state
// when it runs, including after an awaited load settles.
export function taskSurfaces(host: TaskSurfacePorts) {
  function attachTaskView(
    taskId: string,
    view: WebContentsView,
    bounds: Electron.Rectangle,
  ): void {
    if (
      !host.state.window ||
      host.state.window.isDestroyed() ||
      view.webContents?.isDestroyed() !== false ||
      host.taskViews.get(taskId) !== view
    ) {
      return;
    }
    host.nativeViewVisibility.show(host.state.window, view, bounds);
  }

  function attachTaskViews(): void {
    host.applyLayout();
  }

  function detachTaskViews(): void {
    if (host.state.window)
      host.nativeViewVisibility.detachHost(host.state.window);
  }

  function liveChatGptSurfaceFactory(
    taskId: string,
  ): ChatGptRouteSurfaceFactory {
    return ({ webPreferences }): ChatGptRouteSurface => {
      const existing = host.taskViews.get(taskId);
      if (existing && !existing.webContents.isDestroyed()) {
        throw new Error("CHATGPT_TASK_SURFACE_ALREADY_EXISTS");
      }
      const view = new host.WebContentsView({
        webPreferences: {
          ...webPreferences,
          backgroundThrottling: false,
        },
      });
      const contents = view.webContents;
      host.preventEmbeddedWindowDrag(contents);
      const closingListeners = new Set<() => void>();
      const closedListeners = new Set<() => void>();
      let closingNotified = false;
      let closedNotified = false;
      const notifyClosing = () => {
        if (closingNotified) return;
        closingNotified = true;
        for (const listener of closingListeners) listener();
      };
      const notifyClosed = () => {
        if (closedNotified) return;
        closedNotified = true;
        for (const listener of closedListeners) listener();
      };
      view.setVisible(false);
      // A background document needs a real viewport before its first load. This
      // does not attach, reveal or focus the retained browser surface.
      const layout = host.currentSurfaceLayout();
      if (layout) view.setBounds(layout.pageBounds);
      host.taskViews.set(taskId, view);
      host.taskViewKinds.set(taskId, "chatgpt");
      contents.on("before-input-event", (event, input) => {
        if (host.handleShortcut(input)) event.preventDefault();
      });
      contents.once("destroyed", () => {
        disposeTaskView(taskId, view);
        notifyClosed();
      });
      return {
        kind: "embedded",
        webContents: contents,
        isDestroyed: () => contents.isDestroyed(),
        loadURL: (url) => contents.loadURL(url),
        hide: () => host.nativeViewVisibility.hide(view),
        reveal: () => {
          if (host.taskViews.get(taskId) !== view || contents.isDestroyed()) {
            return;
          }
          host.applyLayout();
        },
        focus: () => {
          if (host.state.window && host.taskViews.get(taskId) === view) {
            host.nativeViewVisibility.focus(host.state.window, view);
          }
        },
        setTitle: () => undefined,
        destroy: () => {
          if (!contents.isDestroyed()) notifyClosing();
          disposeTaskView(taskId, view);
          notifyClosed();
        },
        onPageTitleUpdated: (listener) => {
          contents.on("page-title-updated", (event) => listener(event));
        },
        onClosing: (listener) => closingListeners.add(listener),
        onClosed: (listener) => closedListeners.add(listener),
      };
    };
  }

  function signInChatGptSurfaceFactory(): ChatGptRouteSurfaceFactory {
    const create = liveChatGptSurfaceFactory(host.signInSurfaceId);
    return (options) => {
      const surface = create(options);
      host.state.browserHomeSurfaceOpen = true;
      return {
        ...surface,
        focus: () => {
          if (host.state.window?.isFocused()) surface.focus();
        },
        close: () => surface.destroy(),
      };
    };
  }

  function disposeTaskView(taskId: string, view: WebContentsView): void {
    if (host.taskViews.get(taskId) === view) {
      host.taskViews.delete(taskId);
      host.taskViewKinds.delete(taskId);
    }
    host.nativeViewVisibility.hide(view);
    const contents = view.webContents;
    if (contents && !contents.isDestroyed()) {
      contents.close({ waitForBeforeUnload: false });
    }
  }

  function disposeTaskViews(kind?: "runtime" | "chatgpt"): void {
    for (const [taskId, view] of [...host.taskViews]) {
      if (kind && host.taskViewKinds.get(taskId) !== kind) continue;
      disposeTaskView(taskId, view);
    }
  }

  function publishTaskSurfaceStatus(status: TaskSurfaceStatus): void {
    host.state.window?.webContents.send(channels.taskSurfaceState, status);
  }

  function partitionName(): string {
    return host.runtimePartition;
  }

  function installNetworkFence(): Electron.Session {
    const isolated = host.session.fromPartition(partitionName(), {
      cache: false,
    });
    isolated.setPermissionRequestHandler((_contents, _permission, callback) =>
      callback(false),
    );
    isolated.setPermissionCheckHandler(() => false);
    isolated.webRequest.onBeforeRequest((details, callback) => {
      callback({ cancel: !details.url.startsWith("data:") });
    });
    return isolated;
  }

  async function createTaskViews(): Promise<void> {
    if (!host.state.window) return;
    const taskViewHost = host.state.window;
    const startupIsCurrent = () =>
      host.state.window === taskViewHost &&
      !taskViewHost.isDestroyed() &&
      !host.state.quitInProgress &&
      !host.state.installedUpdateAdmission &&
      host.state.runtimeState === "ready";
    if (!startupIsCurrent()) return;
    installNetworkFence();
    for (const task of host.expectedTasks) {
      if (!startupIsCurrent()) return;
      const retained = host.taskViews.get(task.taskId);
      if (retained && retained.webContents?.isDestroyed() === false) {
        continue;
      }
      const view = new host.WebContentsView({
        webPreferences: {
          partition: partitionName(),
          sandbox: true,
          contextIsolation: true,
          nodeIntegration: false,
          backgroundThrottling: false,
        },
      });
      view.setVisible(false);
      host.taskViews.set(task.taskId, view);
      host.taskViewKinds.set(task.taskId, "runtime");
      view.webContents.once("destroyed", () => {
        disposeTaskView(task.taskId, view);
      });
      view.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
      view.webContents.on("will-navigate", (event) => event.preventDefault());
      view.webContents.on("before-input-event", (event, input) => {
        if (host.handleShortcut(input)) event.preventDefault();
      });
      try {
        await view.webContents.loadURL(demoPage(task.label));
        if (
          !startupIsCurrent() ||
          host.taskViews.get(task.taskId) !== view ||
          view.webContents?.isDestroyed() !== false
        )
          return;
        host.taskSurfaceFailures.delete(task.taskId);
        publishTaskSurfaceStatus({
          taskId: task.taskId,
          state: "ready",
          error: null,
        });
      } catch (error) {
        if (host.taskViews.get(task.taskId) === view) {
          disposeTaskView(task.taskId, view);
        }
        if (host.state.runtimeState !== "ready") return;
        throw error;
      }
    }
    if (startupIsCurrent()) host.applyLayout();
  }

  return {
    attachTaskView,
    attachTaskViews,
    detachTaskViews,
    liveChatGptSurfaceFactory,
    signInChatGptSurfaceFactory,
    disposeTaskView,
    disposeTaskViews,
    publishTaskSurfaceStatus,
    partitionName,
    installNetworkFence,
    createTaskViews,
  };
}
export type TaskSurfaceActions = ReturnType<typeof taskSurfaces>;
