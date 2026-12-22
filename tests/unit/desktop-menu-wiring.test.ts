import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The menu template lives in apps/desktop/shell/menu.ts and is installed by
// apps/desktop/shell/chrome.ts; both are tested there. Nothing else checks
// which main-process state and function each chrome port reads, so a swapped
// getter or callback would pass every other test. This asserts the wiring as
// text; it executes nothing from main.ts.

const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const chromeSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/shell/chrome.ts",
);

describe("application menu wiring", () => {
  it("hands each menu action its own request function", async () => {
    const source = await readFile(chromeSource, "utf8");
    const begin = source.indexOf("function installApplicationMenu(");
    expect(begin).toBeGreaterThanOrEqual(0);
    const body = source.slice(begin, source.indexOf("\n  }\n", begin));
    const actions = /actions:\s*\{([^}]*)\}/.exec(body)?.[1] ?? "";
    const wiring = Object.fromEntries(
      [...actions.matchAll(/(\w+):\s*([\w.]+)/g)].map((match) => [
        match[1],
        match[2],
      ]),
    );
    expect(wiring).toEqual({
      about: "requestAbout",
      updates: "requestUpdates",
      settings: "requestSettings",
      toggleSidebar: "ports.requestSidebarToggle",
      quickSwitcher: "ports.requestQuickSwitcher",
    });
    expect(body).toContain("ports.menu.setApplicationMenu(");
    expect(source).toMatch(/const requestAbout = aboutCommand\(/);
  });

  it("lends the chrome each main owner when the call runs", async () => {
    const source = await readFile(mainSource, "utf8");
    const begin = source.indexOf("} = createShellChrome({");
    expect(begin).toBeGreaterThanOrEqual(0);
    const flat = source
      .slice(begin, source.indexOf("\n});\n", begin))
      .replace(/\s+/g, " ");
    for (const port of [
      "app,",
      "menu: Menu,",
      "env: process.env,",
      "platform: process.platform,",
      "buildEnvironment,",
      "productName: displayProductName,",
      "windowTitle: displayWindowTitle,",
      "version: buildIdentity.version,",
      "builtAt: buildIdentity.builtAt,",
      "windowMode,",
      "ownerBackgroundOnly,",
      "initialWindowSize,",
      "brandImage: () => runtimeStatus().desktopBrandImage(),",
      "closed: () => desktopAdmission.closed(),",
      "updater: () => installedUpdates.updater,",
      "requestUpdateCheck: () => installedUpdates.requestCheck(),",
      "containWindowOpenFailure(work, recoverWindowOpenFailure),",
      "ensureWindow: () => ensureWindow(),",
      "window: () => window,",
      "placement: (size) => selectedVisibleTestPlacement(size),",
      "openSplash: openStartupSplash,",
      "navigationShortcuts: () => navigationShortcuts,",
      "publisher: () => publishShellAction,",
      "requestSidebarToggle: () => requestSidebarToggle(),",
      "requestQuickSwitcher: () => requestQuickSwitcher(),",
    ])
      expect(flat).toContain(` ${port}`);
    expect(source.match(/createShellChrome\(/g)).toHaveLength(1);
  });

  it("installs the menu after IPC and shows the splash before the configuration", async () => {
    const source = await readFile(mainSource, "utf8");
    const at = (text: string) => {
      const index = source.indexOf(text);
      expect(index, text).toBeGreaterThanOrEqual(0);
      return index;
    };
    expect(at("\n  installApplicationMenu();")).toBeGreaterThan(
      at("\n  installIpc();"),
    );
    expect(at("\n  showStartupSplash();")).toBeLessThan(
      at("\n  configuration = createConfigurationService({"),
    );
  });
});
