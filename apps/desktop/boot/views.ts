import { BrowserWindow, screen, session, WebContentsView } from "electron";
import { preventEmbeddedWindowDrag } from "../../../src/apps/desktop/embedded-web-drag";
import { WindowOpenCoordinator } from "../../../src/apps/desktop/lifecycle-policy";
import { observeRendererLifecycle } from "../renderer-lifecycle-observation";
import { assemblePreviewRuntime } from "../runtime/assembly";
import { desktopWindowState } from "../shell/state";
import { mainWindow } from "../window/main";
import { taskSurfaces } from "../window/surface";
import type { DesktopBase } from "./base";
import type { NavigationStep } from "./navigation";
import type { ServiceStep } from "./services";
import type { ShellStep } from "./shell";
import type { TaskStep } from "./tasks";

// The main window, its task page views and the preview runtime child that
// feeds them.

type SurfacePorts = Parameters<typeof taskSurfaces>[0];

export type ViewStepPorts = Readonly<{
  runtimeBase: SurfacePorts["runtimeBase"];
  publishRuntimeStatus: () => void;
}>;

export function composeViews(
  base: DesktopBase,
  done: TaskStep & ShellStep & ServiceStep & NavigationStep,
  later: ViewStepPorts,
) {
  const { cells } = base;
  const {
    buildIdentity,
    buildEnvironment,
    activeDesktopIdentity,
    displayWindowTitle,
    demoMode,
    expectedTasks,
    windowMode,
    devSecondaryDisplay,
    allowPrimaryDisplay,
    builtInDisplayOnly,
    sidecarDisplayOnly,
    initialWindowSize,
    explicitPreviewWindowSize,
  } = base.environment;
  const windowOpenCoordinator = new WindowOpenCoordinator();
  const {
    taskViews,
    taskViewKinds,
    nativeViewVisibility,
    streamControllers,
    taskSurfaceFailures,
    pendingComputer,
  } = cells.views;

  // Window and task-surface adapters borrow their owners through live accessors.
  const windowState = desktopWindowState({
    window: cells.view.window.get,
    setWindow: cells.view.window.set,
    windowPresentationReady: cells.view.presentationReady.get,
    setWindowPresentationReady: cells.view.presentationReady.set,
    runtime: cells.run.ready.get,
    runtimeState: cells.run.state.get,
    quitInProgress: () => done.desktopAdmission.quitInProgress,
    installedUpdateAdmission: () =>
      done.desktopAdmission.installedUpdateAdmission,
    selectedTaskId: cells.surface.selectedTaskId.get,
    browserHomeSurfaceOpen: cells.surface.browserHomeOpen.get,
    setBrowserHomeSurfaceOpen: cells.surface.browserHomeOpen.set,
  });
  const windowSurfaces = taskSurfaces({
    state: windowState,
    WebContentsView,
    taskViews,
    taskViewKinds,
    nativeViewVisibility,
    streamControllers,
    taskSurfaceFailures,
    pendingComputer,
    runtimePartition: activeDesktopIdentity.runtimePartition,
    signInSurfaceId: base.signInSurfaceId,
    session,
    runtimeBase: later.runtimeBase,
    currentSurfaceLayout: done.currentSurfaceLayout,
    applyLayout: done.applyLayout,
    handleShortcut: done.handleShortcut,
    preventEmbeddedWindowDrag,
    operationsStore: done.operationsStore,
    fetch,
  });
  // The preview runtime child; see apps/desktop/runtime/assembly.ts.
  const { startRuntime } = assemblePreviewRuntime({
    desktopAdmission: done.desktopAdmission,
    ownedLocalRuntimes: cells.run.owned,
    runtimeStopping: cells.run.stopping.get,
    setRuntimeStopping: cells.run.stopping.set,
    setRuntime: cells.run.ready.set,
    setRuntimeState: cells.run.state.set,
    setRuntimeError: cells.run.error.set,
    setTaskCountsBeforeRuntimeExit: cells.taskState.countsBeforeRuntimeExit.set,
    installedUpdates: done.installedUpdates,
    activeDesktopIdentity,
    demoMode,
    expectedTasks,
    streamControllers,
    pendingComputer,
    taskSurfaceFailures,
    stopStreams: windowSurfaces.stopStreams,
    disposeTaskViews: windowSurfaces.disposeTaskViews,
    publishRuntimeStatus: later.publishRuntimeStatus,
    env: process.env,
    argv: process.argv,
  });
  const mainWindows = mainWindow({
    state: windowState,
    BrowserWindow,
    surfaces: windowSurfaces,
    pendingComputer,
    taskSurfaceFailures,
    coordinator: windowOpenCoordinator,
    nativeViewVisibility,
    buildEnvironment,
    buildIdentity,
    displayWindowTitle,
    initialWindowSize,
    windowMode,
    devSecondaryDisplay,
    allowPrimaryDisplay,
    builtInDisplayOnly,
    sidecarDisplayOnly,
    explicitPreviewWindowSize,
    screen,
    managedChatGptRoutes: done.managedChatGptRoutes,
    aboutPanel: done.openedAboutPanel,
    updatesPanel: () => done.updatesPanel,
    liveTaskRoutes: done.liveTaskRoutes,
    demoMode,
    platform: process.platform,
    writeLog: (line) => process.stderr.write(line),
    desktopExecutionResources: done.installedUpdates.resources,
    observeRendererLifecycle,
    handleShortcut: done.handleShortcut,
    applyLayout: done.applyLayout,
    focusForLayoutAfterRendererCommit: done.focusForLayoutAfterRendererCommit,
    openLiveTaskSurface: done.openLiveTaskSurface,
    closeStartupSplash: done.closeStartupSplash,
  });

  return { ...windowSurfaces, startRuntime, ...mainWindows };
}

export type ViewStep = ReturnType<typeof composeViews>;
