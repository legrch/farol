import type { BrowserWindow, IpcMainEvent, IpcMainInvokeEvent } from "electron";
import { z } from "zod";
import { isTrustedIpcSender } from "../window/sender";
import type { ChatGptRoute } from "../chatgpt/route";
import type { ProductConfigurationService } from "../configuration/product";
import { channels } from "../ipc/channels";
import { connectionChecking } from "../connector/projection";
import {
  parseNavigationShortcuts,
  type NavigationShortcuts,
} from "../ipc/shell/shortcuts";
import {
  ShellLayoutSchema,
  type ShellOverlay,
  type SurfaceSection,
} from "../ipc/shell/state";
import type { DesktopAdmission } from "../host/admission";
import type { readChatHistoryView } from "../chat/history/history";
import type { DesktopGoCore } from "../core/host";
import type { EnginePort } from "../runtime/status";
import type { OperationsStore } from "../operations/store";
import type { readRetiredRepliesView } from "../chat/history/retired";
import type { runSelfTestCommand } from "../window/diagnostic";

// The renderer-to-main IPC table: every channel the one trusted main window may
// speak on, in the order main registered them, each with the sender check it
// always had. Main keeps every owner and variable; each `let` there is a late
// getter or a setter here, so a value changed while a handler waits is seen at
// the next read. The sender-trust predicate and the channel names are imported,
// not lent, so no caller can swap the check a handler makes. Nothing here
// retries: a refused or failed command answers once with its classified error.

export type IpcPorts = Readonly<{
  ipcMain: Readonly<{
    on: (
      channel: string,
      listener: (event: IpcMainEvent, ...args: unknown[]) => void,
    ) => unknown;
    handle: (
      channel: string,
      listener: (event: IpcMainInvokeEvent, ...args: unknown[]) => unknown,
    ) => unknown;
  }>;
  window: () => BrowserWindow | null;
  desktopAdmission: Pick<DesktopAdmission, "closed">;
  configuration: () => Pick<
    ProductConfigurationService,
    "snapshot" | "settled"
  > | null;
  operationsStore: () => Pick<
    OperationsStore,
    "setWorkspaceLabels" | "snapshot" | "view"
  >;
  startupConnectionChecking: () => boolean;
  connectionAdmissionInProgress: () => boolean;
  runSelfTestCommand: typeof runSelfTestCommand;
  desktopGoCore: () => DesktopGoCore | null;
  bootstrap: () => unknown;
  engine: EnginePort;
  /** The ordinary Quit, as the menu asks it. */
  quit: () => void;
  configureProduct: (value: unknown) => unknown;
  configurationFailure: (error: "SETTINGS_UNAVAILABLE") => unknown;
  readChatHistoryView: typeof readChatHistoryView;
  readRetiredRepliesView: typeof readRetiredRepliesView;
  runProductTaskCommand: (value: unknown) => unknown;
  taskFailure: (error: "TASKS_UNAVAILABLE") => unknown;
  setNavigationShortcuts: (value: NavigationShortcuts) => void;
  installApplicationMenu: () => void;
  section: () => SurfaceSection;
  setupOpen: () => boolean;
  shellOverlay: () => ShellOverlay;
  selectedTaskId: () => string;
  chatGptRoute: () => Pick<
    ChatGptRoute,
    "travelHistory" | "navigationHistory"
  > | null;
  liveTaskRoutes: Pick<
    Map<string, Pick<ChatGptRoute, "travelHistory" | "navigationHistory">>,
    "get"
  >;
  applyRendererLayout: (value: unknown) => void;
  pageNotice: (request: unknown) => unknown;
}>;

export function createIpc(ports: IpcPorts) {
  const {
    ipcMain,
    window,
    desktopAdmission,
    configuration,
    operationsStore,
    startupConnectionChecking,
    connectionAdmissionInProgress,
    runSelfTestCommand,
    desktopGoCore,
    bootstrap,
    engine,
    quit,
    configureProduct,
    configurationFailure,
    readChatHistoryView,
    readRetiredRepliesView,
    runProductTaskCommand,
    taskFailure,
    setNavigationShortcuts,
    installApplicationMenu,
    section,
    setupOpen,
    shellOverlay,
    selectedTaskId,
    chatGptRoute,
    liveTaskRoutes,
    applyRendererLayout,
    pageNotice,
  } = ports;

  function install(): void {
    const settings = configuration()?.snapshot();
    if (settings?.status === "ready")
      operationsStore().setWorkspaceLabels(
        settings.settings.computer.workspaces,
      );
    ipcMain.handle(channels.operations, async (event, known: unknown) => {
      if (!isTrustedIpcSender(event, window()))
        return { entries: [], corruptLines: 0, writeFailures: 1 };
      // The window names the revision it holds. A reader that names none, as
      // the first-launch witness, is told the snapshot itself.
      const told =
        typeof known === "string"
          ? await operationsStore().view(known)
          : await operationsStore().snapshot();
      return {
        ...told,
        connectionChecking: connectionChecking(
          startupConnectionChecking,
          connectionAdmissionInProgress,
        ),
      };
    });
    ipcMain.handle(channels.selfTest, (event, value: unknown) =>
      isTrustedIpcSender(event, window()) &&
      event.senderFrame === event.sender.mainFrame
        ? runSelfTestCommand(
            () => desktopGoCore(),
            () => !desktopAdmission.closed(),
            value,
          )
        : { ok: false, code: "SELF_TEST_UNAVAILABLE" },
    );
    ipcMain.handle(channels.bootstrap, (event, settle: unknown) => {
      if (!isTrustedIpcSender(event, window()))
        return { error: "IPC_SENDER_DENIED" };
      if (settle !== true) return bootstrap();
      // Read behind every change under way, so that what it shows answers a
      // write nobody confirmed.
      return (configuration()?.settled() ?? Promise.resolve(false)).then(
        (settled) => ({ ...(bootstrap() as object), settled }),
      );
    });
    ipcMain.handle(channels.engine, (event, action: unknown) => {
      if (!isTrustedIpcSender(event, window())) return { ok: false };
      if (action === "quit") quit();
      // Only an engine that was given up on is asked for again.
      else if (action === "retry" && engine.state() === "stopped")
        engine.retry();
      else return { ok: false };
      return { ok: true };
    });
    ipcMain.handle(channels.configuration, (event, value: unknown) =>
      isTrustedIpcSender(event, window())
        ? configureProduct(value)
        : configurationFailure("SETTINGS_UNAVAILABLE"),
    );
    ipcMain.handle(channels.chatHistory, (event, value: unknown) =>
      isTrustedIpcSender(event, window())
        ? readChatHistoryView(() => desktopGoCore(), value)
        : { error: "IPC_SENDER_DENIED" },
    );
    ipcMain.handle(channels.retiredReplies, (event, value: unknown) =>
      isTrustedIpcSender(event, window())
        ? readRetiredRepliesView(() => desktopGoCore(), value)
        : { error: "IPC_SENDER_DENIED" },
    );
    ipcMain.handle(channels.task, (event, value: unknown) =>
      isTrustedIpcSender(event, window())
        ? runProductTaskCommand(value)
        : taskFailure("TASKS_UNAVAILABLE"),
    );
    ipcMain.handle(channels.navigationShortcuts, (event, value: unknown) => {
      if (!isTrustedIpcSender(event, window())) return { ok: false };
      if (desktopAdmission.closed()) return { ok: false };
      const parsed = parseNavigationShortcuts(value);
      if (!parsed) return { ok: false };
      setNavigationShortcuts(parsed);
      installApplicationMenu();
      return { ok: true };
    });
    ipcMain.handle(channels.browserHistory, (event, value: unknown) => {
      const request = z
        .object({
          taskId: z.string().max(200),
          direction: z.union([z.literal(-1), z.literal(1)]),
        })
        .strict()
        .safeParse(value);
      if (
        !request.success ||
        desktopAdmission.closed() ||
        !isTrustedIpcSender(event, window()) ||
        section() !== "browser" ||
        setupOpen() ||
        shellOverlay() !== "none" ||
        request.data.taskId !== selectedTaskId()
      )
        return { handled: false, taskId: "", back: false, forward: false };
      const route =
        selectedTaskId() === ""
          ? chatGptRoute()
          : liveTaskRoutes.get(selectedTaskId());
      const handled = route?.travelHistory(request.data.direction) ?? false;
      return {
        handled,
        taskId: selectedTaskId(),
        back: false,
        forward: false,
        ...route?.navigationHistory(),
      };
    });
    ipcMain.handle(channels.pageNotice, (event, value: unknown) =>
      desktopAdmission.closed() || !isTrustedIpcSender(event, window())
        ? null
        : pageNotice(value),
    );
    ipcMain.on(channels.layout, (event, value: unknown) => {
      if (!isTrustedIpcSender(event, window())) return;
      // Once admission is closed the window moves nothing, except that the
      // page leaves the message of an engine that keeps stopping.
      if (
        desktopAdmission.closed() &&
        !(
          engine.state() === "stopped" &&
          ShellLayoutSchema.safeParse(value).data?.setupOpen
        )
      )
        return;
      applyRendererLayout(value);
    });
  }

  return { install };
}
