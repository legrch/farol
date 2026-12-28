// What the preload script gives the window.
import type { UpdatesProjection } from "../../ipc/release/updates";
import type {
  EngineAction,
  PageNoticeRequest,
} from "../../../../src/pkg/ipc/runtime";
import type { ProductConfigurationCommand } from "../../../../src/pkg/product-settings/contract";
import type { ProductTaskCommand } from "../../../../src/modules/chat/contract/product-task";
import type { InstalledUpdateCommand } from "../../../../src/modules/release/contract/installed";

/** F0 is a window-local presentation facade, not the Desktop/Core wire API. */
export type PreloadApi = Readonly<{
  openUpdates(): void;
  publishUpdates?(value: UpdatesProjection): void;
  onUpdatesCommand?(listener: (value: unknown) => void): () => void;
  settleUpdates?(value: { sequence: number }): void;
  /** With the revision held, the reply carries no log while that stands. */
  operations?(known?: string): Promise<unknown>;
  selfTest?(command: unknown): Promise<unknown>;
  /** With settle, read behind every change of the settings under way. */
  bootstrap(settle?: true): Promise<unknown>;
  engine?(action: EngineAction): Promise<unknown>;
  configure(command: ProductConfigurationCommand): Promise<unknown>;
  chatHistory?(request: unknown): Promise<unknown>;
  retiredReplies?(request: unknown): Promise<unknown>;
  task(command: ProductTaskCommand): Promise<unknown>;
  installedUpdate(
    command: InstalledUpdateCommand,
    operationId?: string,
  ): Promise<unknown>;
  settleUpdateDirect?(settlement: {
    operationId: string;
    outcome: "applied" | "refused" | "unknown";
  }): void;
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
  onConnectionStatus?(listener: (value: unknown) => void): () => void;
  onInstalledUpdateState(listener: (value: unknown) => void): () => void;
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
  onWindowState(listener: (value: unknown) => void): () => void;
}>;
