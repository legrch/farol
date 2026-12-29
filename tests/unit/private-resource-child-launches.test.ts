import { windowHost } from "../support/window-host";
import path from "node:path";
import { expect, it, vi } from "vitest";

function resources() {
  return {
    quitInProgress: false,
    directory: "/Applications/Farol.app/Contents/Resources/app",
    process: { execPath: "/Applications/replaced/Electron", argv: [], env: {} },
    path,
  };
}

it("selects the bundle renderer resource from the actual caller", async () => {
  const preload = vi.fn();
  const stop = new Error("controlled constructor boundary");
  const host = windowHost({
    ...resources(),
    windowMode: "hidden",
    initialWindowSize: { width: 800, height: 600 },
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
    path.join(resources().directory, "preload.cjs"),
  );
});
