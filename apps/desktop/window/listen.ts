import type { Screen } from "electron";
import { windowAllClosedAction } from "../../../src/apps/desktop/lifecycle-policy";

/**
 * After the main window exists: warm the retained browser and follow the
 * displays and the dock.
 */
export function followMainWindow(
  ports: Readonly<{
    embedded: () => boolean;
    route: () => Readonly<{ preload: () => Promise<unknown> }> | null;
    screen: Pick<Screen, "on">;
    reconcileDisplay: () => void;
    app: Readonly<{
      on: (event: "activate", listener: () => void) => unknown;
    }>;
    reopen: () => unknown;
  }>,
): void {
  // Warm the retained browser in its isolated profile while Setup is visible.
  // The existing layout owns visibility; this never signs in or submits a turn.
  if (ports.embedded())
    void ports
      .route()
      ?.preload()
      .catch(() => {});
  ports.screen.on("display-added", ports.reconcileDisplay);
  ports.screen.on("display-removed", ports.reconcileDisplay);
  ports.screen.on("display-metrics-changed", ports.reconcileDisplay);
  ports.app.on("activate", ports.reopen as () => void);
}

export function quitOnLastWindow(
  app: Readonly<{
    on: (event: "window-all-closed", listener: () => void) => unknown;
    quit: () => void;
  }>,
  platform: NodeJS.Platform,
): void {
  app.on("window-all-closed", () => {
    if (windowAllClosedAction(platform) === "quit") app.quit();
  });
}
