import { app, dialog } from "electron";
import { watchLauncher as watchLifetime } from "../host/quit/lifetime";
import { terminateNow } from "../host/quit/quit";
import { createGracefulQuitSignals } from "../host/quit/signal";
import { runPrimaryStartup } from "../host/startup/primary";
import { createBase, type DesktopBase, type DesktopInputs } from "./base";
import { composeAuthority, type AuthorityStep } from "./authority";
import { composeChat, type ChatStep } from "./chat";
import { composeConfiguration } from "./configuration";
import type { DesktopSteps } from "./steps";
import { composeNavigation, type NavigationStep } from "./window/navigation";
import { composeServices, type ServiceStep } from "./services";
import { composeShell, type ShellStep } from "./shell";
import { startDesktop } from "./startup";
import { composeStatus, type StatusStep } from "./window/status";
import { composeTasks, type TaskStep } from "./tasks";
import { composeViews, type ViewStep } from "./window/views";

// The host composition: each step builds its owners in the order below and
// borrows any later one through a function read when a call runs.

export function composeDesktopHost(inputs: DesktopInputs) {
  const base = createBase(inputs);
  const done = composeDesktop(base);
  return {
    /** Records the lock answer and runs the startup of the primary instance. */
    run(primaryInstanceLock: boolean): void {
      runDesktop(base, done, primaryInstanceLock);
    },
  };
}

function composeDesktop(base: DesktopBase): DesktopSteps {
  const authority: AuthorityStep = composeAuthority(base, {
    desktopAdmission: () => services.desktopAdmission,
    e2eTunnelClientExecutable: () => status.e2eTunnelClientExecutable(),
  });
  const tasks: TaskStep = composeTasks(base, {
    desktopAdmission: () => services.desktopAdmission,
    applyLayout: () => navigation.applyLayout(),
    publishLayout: () => navigation.publishLayout(),
    focusForLayoutAfterRendererCommit: () =>
      navigation.focusForLayoutAfterRendererCommit(),
    publishTaskSurfaceStatus: (status) =>
      views.publishTaskSurfaceStatus(status),
    chatGptWindowPresentationOption: () =>
      views.chatGptWindowPresentationOption(),
    liveChatGptSurfaceFactory: (taskId) =>
      views.liveChatGptSurfaceFactory(taskId),
  });
  const shell: ShellStep = composeShell(base, {
    brandImage: () => status.brandImage(),
    closed: () => services.desktopAdmission.closed(),
    recoverWindowOpenFailure: (error) => views.recoverWindowOpenFailure(error),
    ensureWindow: () => views.ensureWindow(),
    placement: (size) => views.selectedVisibleTestPlacement(size),
    publisher: () => navigation.publishShellAction,
    requestSidebarToggle: (action) => navigation.requestSidebarToggle(action),
    requestQuickSwitcher: () => navigation.requestQuickSwitcher(),
  });
  const services: ServiceStep = composeServices(base, {
    ...authority,
    ...tasks,
    ...shell,
  });
  const navigation: NavigationStep = composeNavigation(
    base,
    { ...tasks, ...services },
    {
      attachTaskView: (taskId, view, bounds) =>
        views.attachTaskView(taskId, view, bounds),
      requestSettings: shell.requestSettings,
    },
  );
  const chat: ChatStep = composeChat(base, services);
  const views: ViewStep = composeViews(base, {
    ...tasks,
    ...shell,
    ...services,
    ...navigation,
  });
  const earlier = {
    ...authority,
    ...tasks,
    ...shell,
    ...services,
    ...navigation,
    ...chat,
    ...views,
  };
  const status: StatusStep = composeStatus(base, earlier, {
    configureProduct: (value) => configuration.configureProduct(value),
  });
  const configuration = composeConfiguration(base, {
    ...earlier,
    ...status,
  });

  return { ...earlier, ...status, ...configuration };
}

function runDesktop(
  base: DesktopBase,
  done: DesktopSteps,
  primaryInstanceLock: boolean,
): void {
  const { cells } = base;
  const watchLauncher = (gone: () => void) =>
    watchLifetime(gone, base.update.receive);
  const { runtimeEnvironment } = base.environment;
  runPrimaryStartup({
    primaryInstanceLock,
    runtimeEnvironment,
    process,
    app,
    dialog,
    startupStage: done.startupStage,
    instance: done.instance,
    initialize: () => {
      const quitSignals = createGracefulQuitSignals({
        signals: process,
        watchLauncher,
        launcherGone: cells.quit.launcherGone,
        launcherWatched: cells.quit.launcherWatched,
        launcherTimeout: () =>
          cells.quit.launcherTimeout(() => terminateNow(process, app)),
        requestQuit: () => app.quit(),
        isQuitting: () => done.desktopAdmission.quitInProgress,
        observe: (signal, ignored) =>
          cells.quit.trace.get()?.record({ stage: "signal", signal, ignored }),
      });
      process.once("exit", quitSignals.dispose);
      return startDesktop(base, done, quitSignals, () => primaryInstanceLock);
    },
    primaryStartup: done.primaryStartup,
    closeStartupSplash: done.closeStartupSplash,
    quitting: () => done.desktopAdmission.quitInProgress,
    traceStartupFailure: (code) =>
      cells.quit.trace.get()?.record({ stage: "startup-failed", code }),
    desktopGoCore: cells.desk.goCore.get,
  });
}
