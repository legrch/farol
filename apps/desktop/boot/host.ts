import { app, dialog } from "electron";
import { publishManualInstallStartupProof } from "../update/proof";
import { createGracefulQuitSignals } from "../quit/signal";
import { runPrimaryStartup } from "../host/primary";
import { createBase, type DesktopBase, type DesktopInputs } from "./base";
import { composeAuthority, type AuthorityStep } from "./authority";
import { composeChat, type ChatStep } from "./chat";
import { composeConfiguration } from "./configuration";
import type { DesktopSteps } from "./steps";
import { composeNavigation, type NavigationStep } from "./navigation";
import { composeServices, type ServiceStep } from "./services";
import { composeShell, type ShellStep } from "./shell";
import { startDesktop } from "./startup";
import { composeStatus, type StatusStep } from "./status";
import { composeTasks, type TaskStep } from "./tasks";
import { composeViews, type ViewStep } from "./views";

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
    codexAgentOperationActive: () => tasks.codexAgentOperationActive(),
    fenceRecovery: () => tasks.contextHost.recovery.get(),
    installedUpdates: () => services.installedUpdates,
    e2eTunnelClientExecutable: () => status.e2eTunnelClientExecutable(),
  });
  const tasks: TaskStep = composeTasks(base, authority, {
    resourceDirectory: () => services.installedUpdates.resources().directory,
    callerRelay: () => services.bridge.relay.get(),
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
    codexHostRuntimeRoot: () => status.codexHostRuntimeRoot(),
    codexHostProcessHomePath: () => status.codexHostProcessHomePath(),
    codexHostHomeOption: () => status.codexHostHomeOption(),
  });
  const shell: ShellStep = composeShell(base, {
    brandImage: () => status.brandImage(),
    closed: () => services.desktopAdmission.closed(),
    updater: () => services.installedUpdates.updater,
    requestUpdateCheck: () => services.installedUpdates.requestCheck(),
    recoverWindowOpenFailure: () => views.recoverWindowOpenFailure(),
    ensureWindow: () => views.ensureWindow(),
    placement: (size) => views.selectedVisibleTestPlacement(size),
    publisher: () => navigation.publishShellAction,
    requestSidebarToggle: () => navigation.requestSidebarToggle(),
    requestQuickSwitcher: () => navigation.requestQuickSwitcher(),
  });
  const services: ServiceStep = composeServices(
    base,
    { ...authority, ...tasks, ...shell },
    {
      e2eTunnelClientExecutable: () => status.e2eTunnelClientExecutable(),
      verifyTunnelClientExecutable: (...args) =>
        status.verifyTunnelClientExecutable(...args),
      applyLayout: () => navigation.applyLayout(),
    },
  );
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
    credentialRecovery: () => configuration.credentialRecovery(),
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
  const { buildIdentity, runtimeEnvironment } = base.environment;
  runPrimaryStartup({
    primaryInstanceLock,
    runtimeEnvironment,
    process,
    app,
    dialog,
    startupStage: done.startupStage,
    instance: done.instance,
    initialize: () =>
      startDesktop(
        base,
        done,
        createGracefulQuitSignals({
          signals: process,
          requestQuit: () => app.quit(),
          isQuitting: () => done.desktopAdmission.quitInProgress,
          observe: (signal, ignored) =>
            cells.quit.trace
              .get()
              ?.record({ stage: "signal", signal, ignored }),
        }),
        () => primaryInstanceLock,
      ),
    primaryStartup: done.primaryStartup,
    publishInstallProof: () =>
      publishManualInstallStartupProof(
        process.argv,
        buildIdentity,
        process.pid,
      ),
    closeStartupSplash: done.closeStartupSplash,
    quitting: () => done.desktopAdmission.quitInProgress,
    traceStartupFailure: (code) =>
      cells.quit.trace.get()?.record({ stage: "startup-failed", code }),
    desktopGoCore: cells.desk.goCore.get,
  });
}
