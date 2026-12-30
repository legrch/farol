import { withinQuitDeadline, type OwnedCloser } from "./drain";

// MCP/account work uses the Go endpoint while draining. Generic Quit runs
// closers concurrently, so encode this dependency in their original promises.
export function goCoreQuitClosers(
  dependent: OwnedCloser | null,
  closeCore: (() => Promise<void>) | null,
  // The live tasks' saves. They wait for the dependent, whose drain may still
  // report a turn's end, and the core closes only after them.
  saves: OwnedCloser,
  canCloseCore: () => boolean,
  dependentDeadlineAt?: number,
): readonly OwnedCloser[] {
  let dependentClose: Promise<void> | undefined;
  let savesClose: Promise<void> | undefined;
  const closeDependent = () =>
    (dependentClose ??= withinQuitDeadline(
      Promise.resolve().then(() => dependent!.close()),
      dependentDeadlineAt,
      "CONNECTOR_STOP_UNCONFIRMED",
    ));
  const closeSaves = () =>
    (savesClose ??= (async () => {
      if (dependent) await closeDependent().catch(() => undefined);
      await saves.close();
    })());
  const closers: OwnedCloser[] = [];
  if (dependent) closers.push({ name: dependent.name, close: closeDependent });
  closers.push({ name: saves.name, close: closeSaves });
  if (closeCore) {
    closers.push({
      name: "go-core",
      close: async () => {
        // Cleanup still runs after a failed save. Its failure stays in the receipt.
        await closeSaves().catch(() => undefined);
        if (!canCloseCore()) throw new Error("GO_CORE_QUIT_DEADLINE_EXPIRED");
        await closeCore();
      },
    });
  }
  return closers;
}
