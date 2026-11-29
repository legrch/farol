// The `before-quit` listener. The drain's own hook lets a quit through once it
// is done, which is right for the one real Quit but wrong while the process is
// already ending: a second ordinary Quit (menu, Cmd+Q, a signal) during the
// terminal flush, or while the final exit is in progress, would otherwise run
// Electron's graceful teardown beside the single terminal owner. Once the
// terminal started or the exit began, every further before-quit is prevented.

export type BeforeQuitPorts = Readonly<{
  drain: Readonly<{
    onBeforeQuit(event: Readonly<{ preventDefault(): void }>): void;
  }>;
  /** True once the single terminal owner started. */
  terminalStarted: () => boolean;
  /** True once the drain handed over to the final exit. */
  exiting: () => boolean;
}>;

export function createBeforeQuit(
  ports: BeforeQuitPorts,
): (event: Readonly<{ preventDefault(): void }>) => void {
  return (event) => {
    if (ports.terminalStarted() || ports.exiting()) {
      event.preventDefault();
      return;
    }
    ports.drain.onBeforeQuit(event);
  };
}
