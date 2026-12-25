import type { MenuItemConstructorOptions } from "electron";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createShellChrome, type ShellChromePorts } from "./chrome";

// The window chrome over recording ports: what it builds and when, the Updates
// panel's admission, the one About panel, the menu callbacks, the splash owner
// and the menu bar gate. The two native panels are replaced; no window opens.

const panels = vi.hoisted(() => ({
  about: [] as { open: ReturnType<typeof vi.fn> }[],
  updates: [] as { admitted: () => boolean }[],
}));
vi.mock("./about", () => ({
  ABOUT_PANEL_SIZE: { width: 340, height: 330 },
  DesktopAboutPanel: class {
    open = vi.fn(async () => undefined);
    constructor() {
      panels.about.push(this);
    }
  },
}));
vi.mock("../updates-panel", () => ({
  DesktopUpdatesPanel: class {
    constructor(readonly admitted: () => boolean) {
      panels.updates.push(this);
    }
  },
}));
beforeEach(() => {
  panels.about.length = 0;
  panels.updates.length = 0;
});

const bounds = { x: 1, y: 2, width: 3, height: 4 };

function fixture(overrides: Partial<ShellChromePorts> = {}) {
  const log: string[] = [];
  const state = {
    closed: false,
    handoff: null as boolean | null,
    sidebar: "b",
    menu: [] as MenuItemConstructorOptions[],
    hooks: [] as [string, () => void][],
    env: {} as Record<string, string | undefined>,
  };
  const window = {
    isDestroyed: () => false,
    webContents: { focus: () => void log.push("focus") },
  };
  const ports: ShellChromePorts = {
    app: {
      once: ((event: string, listener: () => void) => {
        state.hooks.push([event, listener]);
      }) as never,
    },
    menu: {
      buildFromTemplate: (template: MenuItemConstructorOptions[]) => {
        state.menu = template;
        return "built" as never;
      },
      setApplicationMenu: (menu) => void log.push(`menu:${String(menu)}`),
    },
    env: state.env,
    platform: "darwin",
    buildEnvironment: "preview",
    productName: "Farol",
    windowTitle: "Farol title",
    version: "1.2.3",
    builtAt: "2026-01-01T00:00:00.000Z",
    windowMode: "default",
    ownerBackgroundOnly: false,
    initialWindowSize: { width: 1180, height: 760 },
    brandImage: () =>
      ({ toDataURL: () => "data:image/png;base64,AA" }) as never,
    closed: () => state.closed,
    updater: () =>
      state.handoff === null
        ? null
        : { ownerHandoffSafe: () => state.handoff === true },
    requestUpdateCheck: () => log.push("check"),
    contain: async (work) => {
      log.push("contain");
      await work();
      return "opened";
    },
    ensureWindow: async () => void log.push("ensure"),
    window: () => window as never,
    windowPresented: () => true,
    placement: () => ({ bounds }),
    openSplash: (options) => {
      log.push(`splash:${options.title}`);
      return {
        reading: () => void log.push("splash:reading"),
        close: () => void log.push("splash:close"),
      };
    },
    navigationShortcuts: () => ({ sidebar: state.sidebar }) as never,
    publisher: () => (action, source) =>
      void log.push(`publish:${action}:${source}`),
    requestSidebarToggle: (action) => void log.push(`sidebar:${action}`),
    requestQuickSwitcher: () => void log.push("switcher"),
    ...overrides,
  };
  const chrome = createShellChrome(ports);
  const click = (id: string) => {
    const item = state.menu
      .flatMap((menu) => menu.submenu as MenuItemConstructorOptions[])
      .find((entry) => entry.id === id);
    (item!.click as () => void)();
  };
  return { chrome, log, state, click };
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

describe("shell chrome", () => {
  it("builds only the Updates panel, reading no owner", () => {
    const read = vi.fn(() => {
      throw new Error("EARLY_READ");
    });
    fixture({
      brandImage: read,
      closed: read,
      updater: read,
      window: read,
      navigationShortcuts: read,
      publisher: read,
    });
    expect(panels.updates).toHaveLength(1);
    expect(panels.about).toHaveLength(0);
    expect(read).not.toHaveBeenCalled();
  });

  it("admits an Updates transfer only when open and the preview updater is safe", () => {
    const { state } = fixture();
    const admitted = () => panels.updates[0]!.admitted();
    expect(admitted()).toBe(false);
    state.handoff = false;
    expect(admitted()).toBe(false);
    state.handoff = true;
    expect(admitted()).toBe(true);
    state.closed = true;
    expect(admitted()).toBe(false);
  });

  it("admits a transfer outside preview without an updater, until closed", () => {
    const { state } = fixture({ buildEnvironment: "dev" });
    expect(panels.updates[0]!.admitted()).toBe(true);
    state.closed = true;
    expect(panels.updates[0]!.admitted()).toBe(false);
  });

  it("installs a menu whose items reach their own command", async () => {
    const { chrome, log, state, click } = fixture();
    chrome.installApplicationMenu();
    expect(log).toEqual(["menu:built"]);
    click("view.toggle-sidebar");
    await settle();
    click("view.quick-switcher");
    await settle();
    click("app.settings");
    await settle();
    click("app.updates");
    await settle();
    // The menu outlives the window: every command for it opens it first.
    expect(log.slice(1)).toEqual([
      "contain",
      "ensure",
      "sidebar:toggle-sidebar",
      "contain",
      "ensure",
      "switcher",
      "contain",
      "ensure",
      "publish:open-settings:settings-command",
      "focus",
      "contain",
      "ensure",
      "publish:open-updates:update-command",
      "focus",
      "check",
    ]);
    const accelerator = () =>
      JSON.stringify(state.menu).includes("Control+Command+J");
    expect(accelerator()).toBe(false);
    state.sidebar = "j";
    chrome.installApplicationMenu();
    expect(accelerator()).toBe(true);
  });

  it("shows the sidebar in a window it had to open instead of toggling it", async () => {
    let open = false;
    let presented = false;
    const { chrome, log, click } = fixture({
      window: () =>
        open ? ({ isDestroyed: () => false, webContents: {} } as never) : null,
      windowPresented: () => presented,
      ensureWindow: async () => {
        open = true;
        presented = true;
      },
    });
    chrome.installApplicationMenu();
    click("view.toggle-sidebar");
    await settle();
    expect(log.at(-1)).toBe("sidebar:show-sidebar");
    click("view.toggle-sidebar");
    await settle();
    expect(log.at(-1)).toBe("sidebar:toggle-sidebar");
    // The window exists before it has loaded: nothing there to toggle yet.
    presented = false;
    click("view.toggle-sidebar");
    await settle();
    expect(log.at(-1)).toBe("sidebar:show-sidebar");
  });

  it("opens one lazily built About panel from the menu", async () => {
    const { chrome, click } = fixture();
    chrome.installApplicationMenu();
    expect(chrome.openedAboutPanel()).toBeNull();
    click("app.about");
    await settle();
    click("app.about");
    await settle();
    expect(panels.about).toHaveLength(1);
    expect(chrome.openedAboutPanel()).toBe(panels.about[0]);
    expect(panels.about[0]!.open).toHaveBeenCalledTimes(2);
    const options = panels.about[0]!.open.mock.calls[0]![0];
    expect(options).toMatchObject({
      name: "Farol",
      version: "1.2.3",
      builtAt: "2026-01-01T00:00:00.000Z",
      icon: "data:image/png;base64,AA",
      mode: "default",
    });
    expect(options.place()).toBe(bounds);
  });

  it("owns the splash it showed and closes it once, on demand or on Quit", () => {
    const { chrome, log, state } = fixture();
    chrome.showStartupSplash();
    expect(log).toEqual(["splash:Farol title"]);
    expect(state.hooks.map(([event]) => event)).toEqual(["before-quit"]);
    state.hooks[0]![1]();
    chrome.closeStartupSplash();
    expect(log).toEqual(["splash:Farol title", "splash:close"]);
  });

  it("keeps one splash when asked again, and shows a new one once closed", () => {
    const { chrome, log } = fixture();
    chrome.showStartupSplash();
    chrome.showStartupSplash();
    expect(log).toEqual(["splash:Farol title"]);
    chrome.closeStartupSplash();
    chrome.showStartupSplash();
    expect(log).toEqual([
      "splash:Farol title",
      "splash:close",
      "splash:Farol title",
    ]);
  });

  it("tells the splash it owns that the start still reads", () => {
    const { chrome, log } = fixture();
    chrome.startupReading();
    chrome.showStartupSplash();
    chrome.startupReading();
    chrome.closeStartupSplash();
    chrome.startupReading();
    expect(log).toEqual([
      "splash:Farol title",
      "splash:reading",
      "splash:close",
    ]);
  });

  it("shows no splash in the E2E lane, read when asked", () => {
    const { chrome, log, state } = fixture();
    state.env.FAROL_E2E = "1";
    chrome.showStartupSplash();
    expect(log).toEqual([]);
  });

  it("enables the native menu bar on an ordinary macOS launch only", () => {
    const { chrome, state } = fixture();
    expect(chrome.nativeMenuBarEnabled()).toBe(true);
    state.env.FAROL_E2E = "1";
    expect(chrome.nativeMenuBarEnabled()).toBe(false);
    expect(fixture({ platform: "linux" }).chrome.nativeMenuBarEnabled()).toBe(
      false,
    );
  });
});
