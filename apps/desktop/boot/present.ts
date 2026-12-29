import { app, screen } from "electron";
import { setTimeout as delay } from "node:timers/promises";
import { runDesktopStartupBoundary } from "../host/reason";
import { createMenuBar } from "../shell/tray";
import type { ProductConfigurationService } from "../configuration/product";
import { readySettings } from "../chat/startup/profile";
import { holdStartup } from "../runtime/stage";
import { menuBarAttached } from "../shell/attached";
import { applyStartupEntry, startupEntry } from "../shell/entry";
import { attachMenuBar, menuBarReading } from "../shell/menubar";
import { followMainWindow, warmRetainedBrowser } from "../window/listen";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";

// The shell takes its entry state, the renderer gets its IPC table and menus,
// and the local runtime and main window open.

export async function presentDesktop(
  base: DesktopBase,
  done: DesktopSteps,
  configuration: ProductConfigurationService,
  proceed: () => void,
): Promise<void> {
  const { cells } = base;
  const {
    buildIdentity,
    activeDesktopIdentity,
    demoMode,
    legacySetupTestMode,
    startupDelayMs,
  } = base.environment;
  const initialSettings = readySettings(configuration);
  const entry = startupEntry({
    environment: activeDesktopIdentity.environment,
    demoMode,
    legacySetupTestMode,
    settings: initialSettings,
  });
  applyStartupEntry(cells.surface, entry);
  await holdStartup(startupDelayMs, done.startupStage, delay);
  proceed();
  done.installIpc();
  done.installApplicationMenu();
  // Hidden tests own no visible status item. Ordinary owner launch gets one.
  const disposeMenuBar = await attachMenuBar(
    {
      enabled: done.nativeMenuBarEnabled(),
      boundary: (create) => runDesktopStartupBoundary("native-menu", create),
      create: createMenuBar,
      reopen: () => {
        void done.reopenWindow();
      },
      runningTask: () =>
        done
          .productTasksState()
          .tasks.find((item) => item.lifecycle === "running") ?? null,
      showTask: (taskId) => {
        cells.surface.selectedTaskId.set(taskId);
        cells.surface.section.set("browser");
        cells.surface.overlay.set("none");
        done.applyLayout();
        done.publishLayout();
      },
      requestUpdates: () => {
        done.requestUpdates();
      },
      quit: () => {
        app.quit();
      },
      connection: menuBarReading({
        status: () => done.connectorHost.currentConnectionStatus(),
        core: cells.desk.goCore.get,
        startupChecking: cells.connector.startupChecking.get,
        admission: () => done.connectorHost.connectionAdmissionInProgress(),
        settings: () => readySettings(configuration),
        buildId: buildIdentity.buildId,
      }),
      attached: menuBarAttached({
        captureConnectionStatus: done.connectorHost.captureConnectionStatus,
        connectionStatusCurrent: done.connectorHost.connectionStatusCurrent,
        configuration: cells.desk.configuration.get,
        workspaceMutationOccupied: () =>
          done.desktopAdmission.occupied("workspace-mutation"),
        buildId: buildIdentity.buildId,
      }),
    },
    app,
  );
  cells.quit.menuBar.set(disposeMenuBar);
  proceed();
  await runDesktopStartupBoundary("local-runtime", done.startRuntime);
  proceed();
  followMainWindow({
    screen,
    reconcileDisplay: done.reconcileVisibleTestDisplay,
    app,
    reopen: done.reopenWindow,
  });
  await runDesktopStartupBoundary("main-window", done.ensureWindow);
  // The owner may close it while startup goes on: it was opened all the same.
  cells.view.openedAtStartup.set(cells.view.window.get() !== null);
}

/**
 * Runs after Quit is armed: the browser warm-up it starts must not get ahead of
 * the listeners that close it.
 */
export function warmBrowser(base: DesktopBase): void {
  warmRetainedBrowser({
    embedded: base.embeddedBrowserEnabled,
    route: base.cells.chat.route.get,
  });
}
