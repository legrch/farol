import { windowFailureReporter } from "../host/reason";
import {
  BrowserWindow,
  screen,
  session,
  WebContentsView,
  dialog,
} from "electron";
import { preventEmbeddedWindowDrag } from "../window/drag";
import { WindowOpenCoordinator } from "../window/policy";
import { observeRendererLifecycle } from "../window/lifecycle";
import { createRuntimeStart } from "../runtime/start";
import { desktopWindowState } from "../shell/state";
import { mainWindow } from "../window/main";
import { taskSurfaces } from "../window/surface";
import type { DesktopBase } from "./base";
import type { NavigationStep } from "./navigation";
import type { ServiceStep } from "./services";
import type { ShellStep } from "./shell";
import type { TaskStep } from "./tasks";

// The main window, its task page views and the local runtime step.

export function composeViews(
  base: DesktopBase,
  done: TaskStep & ShellStep & ServiceStep & NavigationStep,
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
    taskSurfaceFailures,
  } = cells.views;

  // Window and task-surface adapters borrow their owners through live accessors.
  const windowState = desktopWindowState({
    window: cells.view.window.get,
    setWindow: cells.view.window.set,
    windowPresentationReady: cells.view.presentationReady.get,
    setWindowPresentationReady: cells.view.presentationReady.set,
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
    taskSurfaceFailures,
    expectedTasks,
    runtimePartition: activeDesktopIdentity.runtimePartition,
    signInSurfaceId: base.signInSurfaceId,
    session,
    currentSurfaceLayout: done.currentSurfaceLayout,
    applyLayout: done.applyLayout,
    handleShortcut: done.handleShortcut,
    preventEmbeddedWindowDrag,
  });
  // The local runtime step; see apps/desktop/runtime/start.ts.
  const startRuntime = createRuntimeStart({
    desktopAdmission: done.desktopAdmission,
    runtimeStopping: cells.run.stopping.get,
    setRuntime: cells.run.ready.set,
    setRuntimeState: cells.run.state.set,
    activeDesktopIdentity,
    installedUpdates: done.installedUpdates,
  });
  const mainWindows = mainWindow({
    state: windowState,
    BrowserWindow,
    surfaces: windowSurfaces,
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
    reportWindowFailure: windowFailureReporter({
      env: process.env,
      argv: process.argv,
      stderr: process.stderr,
      dialog,
      startup: done.primaryStartup,
      admission: done.desktopAdmission,
    }),
  });

  return { ...windowSurfaces, startRuntime, ...mainWindows };
}

export type ViewStep = ReturnType<typeof composeViews>;
