import {
  createInstalledUpdateHost,
  type InstalledUpdateHostPorts,
} from "../../apps/desktop/update/host";
import { windowHost } from "../support/window-host";
import path from "node:path";
import { expect, it, vi } from "vitest";

// Controlled IPC/process producers, not a native host.
const privateDirectory = "/private/accepted/Farol.app/Contents/Resources/app";
const privateExecutable = "/private/accepted/Electron";
function resources(
  recheck: () => Promise<void> = vi.fn(async () => undefined),
) {
  const installedUpdates = createInstalledUpdateHost({
    directory: "/Applications/Farol.app/Contents/Resources/app",
  } as InstalledUpdateHostPorts);
  installedUpdates.resourcesOrigin = {
    execution: { directory: privateDirectory, executable: privateExecutable },
    recheck,
  } as NonNullable<typeof installedUpdates.resourcesOrigin>;
  return {
    installedUpdates,
    desktopExecutionResources: installedUpdates.resources,
    quitInProgress: false,
    installedUpdateAdmission: false,
    directory: "/Applications/Farol.app/Contents/Resources/app",
    process: { execPath: "/Applications/replaced/Electron", argv: [], env: {} },
    path,
  };
}

it("selects the private renderer resource from the actual caller", async () => {
  const context = resources();
  const preload = vi.fn();
  const stop = new Error("controlled constructor boundary");
  const host = windowHost({
    ...context,
    windowMode: "hidden",
    initialWindowSize: { width: 800, height: 600 },
    desktopExecutionResources: context.installedUpdates.resources,
    BrowserWindow: class {
      constructor(options: { webPreferences: { preload: string } }) {
        preload(options.webPreferences.preload);
        // Inspect the real factory's constructor input without a native window.
        throw stop;
      }
    },
  });
  await expect(host.createWindow()).rejects.toBe(stop);
  expect(preload).toHaveBeenCalledExactlyOnceWith(
    path.join(privateDirectory, "preload.cjs"),
  );
});
