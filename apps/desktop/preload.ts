import { contextBridge, ipcRenderer } from "electron";
import { channels } from "./ipc/channels";
contextBridge.exposeInMainWorld("farol", {
  operations: (known?: string) =>
    ipcRenderer.invoke(channels.operations, known) as Promise<unknown>,
  onConfigurationChanged: (listener: () => void) => {
    // A notification only: the renderer reads the existing validated bootstrap
    // instead of accepting settings or mutation authority in this event.
    const wrapped = () => listener();
    ipcRenderer.on(channels.configurationChanged, wrapped);
    return () =>
      ipcRenderer.removeListener(channels.configurationChanged, wrapped);
  },
  bootstrap: (settle?: true) =>
    ipcRenderer.invoke(
      channels.bootstrap,
      ...(settle ? [settle] : []),
    ) as Promise<unknown>,
  update: (action: unknown) =>
    ipcRenderer.invoke(channels.update, action) as Promise<unknown>,
  onUpdateState: (listener: (value: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.updateState, wrapped);
    return () => ipcRenderer.removeListener(channels.updateState, wrapped);
  },
  engine: (action: unknown) =>
    ipcRenderer.invoke(channels.engine, action) as Promise<unknown>,
  configure: (command: unknown) =>
    ipcRenderer.invoke(channels.configuration, command) as Promise<unknown>,
  chatHistory: (request: unknown) =>
    ipcRenderer.invoke(channels.chatHistory, request) as Promise<unknown>,
  retiredReplies: (request: unknown) =>
    ipcRenderer.invoke(channels.retiredReplies, request) as Promise<unknown>,
  agents: (request: unknown) =>
    ipcRenderer.invoke(channels.agents, request) as Promise<unknown>,
  copyClaudeSetup: () =>
    ipcRenderer.invoke(channels.copyClaudeSetup) as Promise<unknown>,
  onClaudeState: (listener: (value: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.claudeState, wrapped);
    return () => ipcRenderer.removeListener(channels.claudeState, wrapped);
  },
  commands: (request: unknown) =>
    ipcRenderer.invoke(channels.commands, request) as Promise<unknown>,
  task: (command: unknown) =>
    ipcRenderer.invoke(channels.task, command) as Promise<unknown>,
  setNavigationShortcuts: (shortcuts: unknown) =>
    ipcRenderer.invoke(
      channels.navigationShortcuts,
      shortcuts,
    ) as Promise<unknown>,
  layout: (
    section: string,
    taskId: string,
    setupOpen: boolean,
    checkFeedbackVisible: boolean,
    sidebar: string,
    overlay: string,
    sidebarWidth?: number,
  ) => {
    ipcRenderer.send(channels.layout, {
      section,
      taskId,
      setupOpen,
      checkFeedbackVisible,
      sidebar,
      overlay,
      sidebarWidth,
    });
  },
  onRuntimeEvent: (listener: (event: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.runtimeEvent, wrapped);
    return () => ipcRenderer.removeListener(channels.runtimeEvent, wrapped);
  },
  onConnectionStatus: (listener: (status: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.connectionStatus, wrapped);
    return () => ipcRenderer.removeListener(channels.connectionStatus, wrapped);
  },
  onBrowserRouteState: (listener: (status: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.browserRouteState, wrapped);
    return () =>
      ipcRenderer.removeListener(channels.browserRouteState, wrapped);
  },
  browserHistory: (request: unknown) =>
    ipcRenderer.invoke(channels.browserHistory, request) as Promise<unknown>,
  onBrowserHistoryState: (listener: (value: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.browserHistoryState, wrapped);
    return () =>
      ipcRenderer.removeListener(channels.browserHistoryState, wrapped);
  },
  pageNotice: (request: unknown) =>
    ipcRenderer.invoke(channels.pageNotice, request) as Promise<unknown>,
  onPageNotice: (listener: (value: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.pageNoticeState, wrapped);
    return () => ipcRenderer.removeListener(channels.pageNoticeState, wrapped);
  },
  onTaskSurfaceState: (listener: (status: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.taskSurfaceState, wrapped);
    return () => ipcRenderer.removeListener(channels.taskSurfaceState, wrapped);
  },
  onTasksState: (listener: (state: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.tasksState, wrapped);
    return () => ipcRenderer.removeListener(channels.tasksState, wrapped);
  },
  onLayout: (listener: (layout: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.layout, wrapped);
    return () => ipcRenderer.removeListener(channels.layout, wrapped);
  },
  onShellAction: (listener: (action: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.shellAction, wrapped);
    return () => ipcRenderer.removeListener(channels.shellAction, wrapped);
  },
  onWindowState: (listener: (state: unknown) => void) => {
    const wrapped = (_event: Electron.IpcRendererEvent, value: unknown) =>
      listener(value);
    ipcRenderer.on(channels.windowState, wrapped);
    return () => ipcRenderer.removeListener(channels.windowState, wrapped);
  },
});
