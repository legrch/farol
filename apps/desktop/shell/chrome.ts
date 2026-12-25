import type {
  App,
  BrowserWindow,
  Menu,
  NativeImage,
  Rectangle,
} from "electron";
import type { WindowOpenOutcome } from "../window/policy";
import type { StartupSplash, StartupSplashOptions } from "../window/splash";
import type { NavigationShortcuts } from "../../../src/pkg/ipc/shortcuts";
import { ABOUT_PANEL_SIZE, DesktopAboutPanel } from "./about";
import { DesktopUpdatesPanel } from "../updates-panel";
import { aboutCommand, applicationMenu } from "./menu";
import { createShellRequests, type ShellRequestPorts } from "./request";
import { openOwnerStartupSplash, type SplashPorts } from "./splash";

// The chrome around the main window: the brand image, the About and Updates
// panels, the two shell requests, the application menu, the startup splash and
// the native menu bar gate. Main builds it before most of what it reads is
// declared, so every such port is a function read when the call runs. Building
// it constructs the Updates panel and nothing else.

type Size = Readonly<{ width: number; height: number }>;

export type ShellChromePorts = Readonly<{
  app: Pick<App, "once">;
  menu: Pick<typeof Menu, "buildFromTemplate" | "setApplicationMenu">;
  env: Readonly<Record<string, string | undefined>>;
  platform: NodeJS.Platform;
  buildEnvironment: string;
  productName: string;
  windowTitle: string;
  version: string;
  builtAt: string;
  windowMode: SplashPorts["windowMode"];
  ownerBackgroundOnly: boolean;
  initialWindowSize: Size;
  brandImage: () => NativeImage;
  /** True while Quit or an installed-update admission owns the shell. */
  closed: () => boolean;
  updater: () => Readonly<{ ownerHandoffSafe(): boolean }> | null;
  requestUpdateCheck: ShellRequestPorts["requestUpdateCheck"];
  /** Runs window-open work inside its failure containment. */
  contain: (work: () => Promise<void>) => Promise<WindowOpenOutcome>;
  ensureWindow: () => Promise<void>;
  /** True once the window has loaded and may be shown. */
  windowPresented: () => boolean;
  window: () => BrowserWindow | null;
  placement: (size: Size) => Readonly<{ bounds: Rectangle }>;
  openSplash: (options: StartupSplashOptions) => StartupSplash;
  navigationShortcuts: () => NavigationShortcuts;
  /** The navigation publisher, declared after the chrome. */
  publisher: () => ShellRequestPorts["publishShellAction"];
  requestSidebarToggle: (action: "toggle-sidebar" | "show-sidebar") => void;
  requestQuickSwitcher: () => void;
}>;

export function createShellChrome(ports: ShellChromePorts) {
  let aboutPanel: DesktopAboutPanel | null = null;
  const updatesPanel = new DesktopUpdatesPanel(
    () =>
      !ports.closed() &&
      (ports.buildEnvironment !== "preview" ||
        (ports.updater()?.ownerHandoffSafe() ?? false)),
  );

  function desktopBrandImage() {
    return ports.brandImage();
  }

  const requestAbout = aboutCommand({
    closed: ports.closed,
    openWindow: () => ports.contain(ports.ensureWindow),
    window: ports.window,
    panel: () => (aboutPanel ??= new DesktopAboutPanel()),
    name: ports.productName,
    version: ports.version,
    builtAt: ports.builtAt,
    mode: ports.windowMode,
    icon: () => desktopBrandImage().toDataURL(),
    place: () => ports.placement(ABOUT_PANEL_SIZE).bounds,
  });

  let shellRequestsCache: ReturnType<typeof createShellRequests> | null = null;
  function shellRequests() {
    return (shellRequestsCache ??= createShellRequests({
      closed: ports.closed,
      contain: ports.contain,
      ensureWindow: ports.ensureWindow,
      window: ports.window,
      publishShellAction: (action, source) => ports.publisher()(action, source),
      requestUpdateCheck: ports.requestUpdateCheck,
    }));
  }

  function requestUpdates(): void {
    shellRequests().requestUpdates();
  }

  function requestSettings(): void {
    shellRequests().requestSettings();
  }

  // With no window there is nothing to hide, and the one that opens shows the
  // sidebar.
  function requestSidebar(): void {
    // A window that is still loading shows no sidebar to toggle.
    const window = ports.window();
    const action =
      ports.windowPresented() && window !== null && !window.isDestroyed()
        ? "toggle-sidebar"
        : "show-sidebar";
    shellRequests().inWindow(() => ports.requestSidebarToggle(action));
  }

  function installApplicationMenu(): void {
    ports.menu.setApplicationMenu(
      ports.menu.buildFromTemplate(
        applicationMenu({
          platform: ports.platform,
          productName: ports.productName,
          sidebarShortcut: ports.navigationShortcuts().sidebar,
          actions: {
            about: requestAbout,
            updates: requestUpdates,
            settings: requestSettings,
            toggleSidebar: requestSidebar,
            quickSwitcher: () =>
              shellRequests().inWindow(ports.requestQuickSwitcher),
          },
        }),
      ),
    );
  }

  let startupSplash: StartupSplash | null = null;
  function closeStartupSplash(): void {
    const splash = startupSplash;
    startupSplash = null;
    splash?.close();
  }

  function startupReading(): void {
    startupSplash?.reading();
  }

  function showStartupSplash(): void {
    if (startupSplash) return;
    openOwnerStartupSplash({
      windowMode: ports.windowMode,
      ownerBackgroundOnly: ports.ownerBackgroundOnly,
      e2e: () => ports.env.FAROL_E2E === "1",
      title: ports.windowTitle,
      size: ports.initialWindowSize,
      iconDataUrl: () => desktopBrandImage().toDataURL(),
      placement: ports.placement,
      open: ports.openSplash,
      setSplash: (splash) => {
        startupSplash = splash;
      },
      closeOnBeforeQuit: () => {
        ports.app.once("before-quit", closeStartupSplash);
      },
    });
  }

  function nativeMenuBarEnabled(): boolean {
    return ports.env.FAROL_E2E !== "1" && ports.platform === "darwin";
  }

  return {
    desktopBrandImage,
    updatesPanel,
    /** The About panel if one was opened; never creates it. */
    openedAboutPanel: () => aboutPanel,
    requestUpdates,
    requestSettings,
    installApplicationMenu,
    showStartupSplash,
    startupReading,
    closeStartupSplash,
    nativeMenuBarEnabled,
  };
}
