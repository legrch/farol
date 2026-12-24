// The two owner requests the application menu and the menu bar raise: open the
// updates view, and open settings. Each one reads its owners when it runs, not
// when it is built, and each is a no-op once admission has closed. Each opens
// the window first, contained so a failed open is recovered and never becomes
// an unhandled rejection.

export type ShellRequestPorts = Readonly<{
  closed: () => boolean;
  /** Runs the work inside the window-open failure containment. */
  contain: (work: () => Promise<void>) => Promise<unknown>;
  ensureWindow: () => Promise<void>;
  window: () => Readonly<{
    isDestroyed(): boolean;
    webContents: { focus(): void };
  }> | null;
  publishShellAction: (
    action: "open-updates" | "open-settings",
    source: "update-command" | "settings-command",
  ) => void;
  requestUpdateCheck: () => unknown;
}>;

export function createShellRequests(ports: ShellRequestPorts) {
  // The menus outlive the window, so a request opens it first.
  function inWindow(
    action: "open-updates" | "open-settings",
    source: "update-command" | "settings-command",
    then?: () => unknown,
  ): void {
    if (ports.closed()) return;
    void ports.contain(async () => {
      await ports.ensureWindow();
      const window = ports.window();
      if (ports.closed() || !window || window.isDestroyed()) return;
      ports.publishShellAction(action, source);
      window.webContents.focus();
      void then?.();
    });
  }

  function requestUpdates(): void {
    inWindow("open-updates", "update-command", ports.requestUpdateCheck);
  }

  function requestSettings(): void {
    inWindow("open-settings", "settings-command");
  }

  return { requestUpdates, requestSettings };
}
