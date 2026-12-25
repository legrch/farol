import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep } from "../support/composition";

// The menu template lives in apps/desktop/shell/menu.ts and is installed by
// apps/desktop/shell/chrome.ts; both are tested there. Nothing else checks
// which main-process state and function each chrome port reads, so a swapped
// getter or callback would pass every other test. This asserts the wiring as
// text; it executes nothing from the composition.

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
      toggleSidebar: "requestSidebar",
    });
    // The two commands on the window open it first.
    expect(actions.replace(/\s+/g, " ")).toContain(
      "quickSwitcher: () => shellRequests().inWindow(ports.requestQuickSwitcher),",
    );
    expect(source.replace(/\s+/g, " ")).toContain(
      "shellRequests().inWindow(() => ports.requestSidebarToggle(action));",
    );
    expect(body).toContain("ports.menu.setApplicationMenu(");
    expect(source).toMatch(/const requestAbout = aboutCommand\(/);
  });

  it("lends the chrome each owner when the call runs", async () => {
    const source = composition("shell");
    const begin = source.indexOf("const chrome = createShellChrome({");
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
      "brandImage: later.brandImage,",
      "closed: later.closed,",
      "updater: later.updater,",
      "requestUpdateCheck: later.requestUpdateCheck,",
      "containWindowOpenFailure(work, later.recoverWindowOpenFailure),",
      "ensureWindow: later.ensureWindow,",
      "window: base.cells.view.window.get,",
      "placement: later.placement,",
      "openSplash: openStartupSplash,",
      "navigationShortcuts: base.cells.surface.navigationShortcuts.get,",
      "publisher: later.publisher,",
      "requestSidebarToggle: later.requestSidebarToggle,",
      "requestQuickSwitcher: later.requestQuickSwitcher,",
    ])
      expect(flat).toContain(` ${port}`);
    // The host answers each late port from the owner, at the moment of the call.
    const host = composition("host").replace(/\s+/g, " ");
    for (const lent of [
      "brandImage: () => status.brandImage(),",
      "closed: () => services.desktopAdmission.closed(),",
      "updater: () => services.installedUpdates.updater,",
      "requestUpdateCheck: () => services.installedUpdates.requestCheck(),",
      "recoverWindowOpenFailure: (error) => views.recoverWindowOpenFailure(error),",
      "ensureWindow: () => views.ensureWindow(),",
      "placement: (size) => views.selectedVisibleTestPlacement(size),",
      "publisher: () => navigation.publishShellAction,",
      "requestSidebarToggle: (action) => navigation.requestSidebarToggle(action),",
      "requestQuickSwitcher: () => navigation.requestQuickSwitcher(),",
    ])
      expect(host).toContain(` ${lent}`);
    expect(composition("status")).toContain(
      "return runtimeStatus().desktopBrandImage();",
    );
    expect(everyStep().match(/createShellChrome\(/g)).toHaveLength(1);
  });

  it("installs the menu after IPC and shows the splash before the configuration", () => {
    const at = (step: string, text: string) => {
      const index = composition(step).indexOf(text);
      expect(index, text).toBeGreaterThanOrEqual(0);
      return index;
    };
    expect(at("present", "done.installApplicationMenu();")).toBeGreaterThan(
      at("present", "done.installIpc();"),
    );
    expect(at("startup", "presentLaunch({")).toBeLessThan(
      at("startup", "await openConfiguration(base, done);"),
    );
    expect(
      at("startup", "showStartupSplash: done.showStartupSplash,"),
    ).toBeLessThan(at("startup", "await openConfiguration(base, done);"));
  });
});
