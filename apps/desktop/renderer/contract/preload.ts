// What the preload script gives the window.
import type { UpdateAction } from "../../ipc/shell/state";
import type { AskAgents } from "../../ipc/task/agents";
import type { AskCommands } from "../../ipc/computer/commands";
import type { EngineAction, PageNoticeRequest } from "../../ipc/shell/runtime";
import type { ProductConfigurationCommand } from "../../ipc/configuration/contract";
import type { ProductTaskCommand } from "../../ipc/task/task";

/** F0 is a window-local presentation facade, not the Desktop/Core wire API. */
export type PreloadApi = Readonly<{
  /** With the revision held, the reply carries no log while that stands. */
  operations?(known?: string): Promise<unknown>;
  /** With settle, read behind every change of the settings under way. */
  bootstrap(settle?: true): Promise<unknown>;
  update?(action: UpdateAction): Promise<unknown>;
  engine?(action: EngineAction): Promise<unknown>;
  configure(command: ProductConfigurationCommand): Promise<unknown>;
  chatHistory?(request: unknown): Promise<unknown>;
  retiredReplies?(request: unknown): Promise<unknown>;
  readonly agents?: AskAgents;
  readonly copyClaudeSetup?: () => Promise<unknown>;
  readonly commands?: AskCommands;
  task(command: ProductTaskCommand): Promise<unknown>;
  setNavigationShortcuts(shortcuts: unknown): Promise<unknown>;
  layout(
    section: string,
    taskId: string,
    setupOpen: boolean,
    feedback: boolean,
    sidebar: string,
    overlay: string,
    sidebarWidth?: number,
  ): void;
  onConfigurationChanged(listener: () => void): () => void;
  onTasksState(listener: (value: unknown) => void): () => void;
  onRuntimeEvent(listener: (value: unknown) => void): () => void;
  onClaudeState?(listener: (value: unknown) => void): () => void;
  onConnectionStatus?(listener: (value: unknown) => void): () => void;
  onBrowserRouteState(listener: (value: unknown) => void): () => void;
  browserHistory?(request: {
    taskId: string;
    direction: -1 | 1;
  }): Promise<unknown>;
  onBrowserHistoryState?(listener: (value: unknown) => void): () => void;
  onTaskSurfaceState(listener: (value: unknown) => void): () => void;
  pageNotice?(request: PageNoticeRequest): Promise<unknown>;
  onPageNotice?(listener: (value: unknown) => void): () => void;
  onLayout(listener: (value: unknown) => void): () => void;
  onShellAction(listener: (value: unknown) => void): () => void;
  onUpdateState?(listener: (value: unknown) => void): () => void;
  onWindowState(listener: (value: unknown) => void): () => void;
}>;
