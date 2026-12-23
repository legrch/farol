import { withinQuitDeadline, type OwnedCloser } from "./quit/drain";

// MCP/account work uses the Go endpoint while draining. Generic Quit runs
// closers concurrently, so encode this dependency in their original promises.
export function goCoreQuitClosers(
  dependent: OwnedCloser | null,
  closeCore: (() => Promise<void>) | null,
  canCloseCore: () => boolean = () => true,
  dependentDeadlineAt?: number,
  // The live tasks' saves. They wait for the dependent, whose drain may still
  // report a turn's end, and the core closes only after them.
  saves: OwnedCloser | null = null,
  // The installed updater's close, bounded by its caller. The core is killed a
  // second after its input closes, so Go has answered and the desktop has
  // written the choices Go asked for before that.
  updater: (() => Promise<void>) | null = null,
): readonly OwnedCloser[] {
  let dependentClose: Promise<void> | undefined;
  let savesClose: Promise<void> | undefined;
  let coreClose: Promise<void> | undefined;
  const closeDependent = () =>
    (dependentClose ??= withinQuitDeadline(
      Promise.resolve().then(() => dependent!.close()),
      dependentDeadlineAt,
      "CONNECTOR_STOP_UNCONFIRMED",
    ));
  const closeSaves = () =>
    (savesClose ??= (async () => {
      if (dependent) await closeDependent().catch(() => undefined);
      await saves!.close();
    })());
  const beforeCore = saves ? closeSaves : dependent ? closeDependent : null;
  return [
    ...(dependent ? [{ name: dependent.name, close: closeDependent }] : []),
    ...(saves ? [{ name: saves.name, close: closeSaves }] : []),
    ...(closeCore
      ? [
          {
            name: "go-core",
            close: () =>
              (coreClose ??= (async () => {
                // Failure still requires exact host cleanup, but never upgrades
                // a separately named outcome to confirmed drain.
                if (beforeCore || updater)
                  await Promise.allSettled([beforeCore?.(), updater?.()]);
                if (!canCloseCore())
                  throw new Error("GO_CORE_QUIT_DEADLINE_EXPIRED");
                await closeCore();
              })()),
          },
        ]
      : []),
  ];
}
