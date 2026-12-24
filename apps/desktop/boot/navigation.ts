import { compactBrowserSelected } from "../../../src/pkg/product-settings/browser";
import {
  surfaceNavigation,
  type SurfaceNavigationPorts,
} from "../shell/navigation";
import { navigationState } from "../shell/state";
import type { DesktopBase } from "./base";
import type { ServiceStep } from "./services";
import type { TaskStep } from "./tasks";

// Surface navigation over the shell's cells; see apps/desktop/shell/navigation.

export type NavigationStepPorts = Pick<
  SurfaceNavigationPorts,
  "attachTaskView" | "requestSettings"
>;

export function composeNavigation(
  base: DesktopBase,
  done: TaskStep & ServiceStep,
  later: NavigationStepPorts,
) {
  const { cells } = base;
  const { runtimeEnvironment, demoMode, legacySetupTestMode } =
    base.environment;
  return surfaceNavigation({
    state: navigationState(cells.surface),
    window: cells.view.window.get,
    quitInProgress: () => done.desktopAdmission.quitInProgress,
    installedUpdateAdmission: () =>
      done.desktopAdmission.installedUpdateAdmission,
    runtimeState: cells.run.state.get,
    taskViews: () => cells.views.taskViews,
    taskViewKinds: () => cells.views.taskViewKinds,
    nativeViewVisibility: () => cells.views.nativeViewVisibility,
    liveTaskRoutes: done.liveTaskRoutes,
    signInSurfaceId: base.signInSurfaceId,
    browserPageLost: () => cells.chat.route.get()?.pageLost() ?? false,
    browserNotice: () => base.pageNotice.current() !== null,
    compactBrowser: () =>
      compactBrowserSelected({
        environment: runtimeEnvironment,
        demoMode,
        legacySetupTestMode,
      }),
    productTasksState: done.productTasksState,
    attachTaskView: (taskId, view, bounds) =>
      later.attachTaskView(taskId, view, bounds),
    openLiveTaskSurface: done.openLiveTaskSurface,
    requestSettings: later.requestSettings,
  });
}

export type NavigationStep = ReturnType<typeof composeNavigation>;
