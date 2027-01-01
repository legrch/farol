// Once terminal flushing or final exit starts, prevent Electron from
// entering its own teardown beside the terminal owner.

type BeforeQuitPorts = Readonly<{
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
