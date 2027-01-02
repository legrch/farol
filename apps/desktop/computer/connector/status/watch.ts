import { channels } from "../../../ipc/channels";
import type { ConnectorSupervisorPorts } from "../host";
import type { DesktopGoCore } from "../../../engine/host";
import type { ComputerConnectorReport } from "../../../engine/bridge/wire";
import { connectorProbe } from "./probe";
import type { ConnectorStatus } from "./view";

/** A value the supervisor keeps and the main process reads or replaces. */
export type Held<T> = { current: T };

// Caller supplies only a fixed classification; no endpoint, key, request body
// or exception text enters this content-free lifecycle diagnostic.
function reportConnectorTransport(report: ComputerConnectorReport): void {
  console.warn(
    "FAROL_CONNECTOR_TRANSPORT:" +
      JSON.stringify({
        at: new Date().toISOString(),
        code: report.code,
        profileId: report.binding.profileId,
        backendGeneration: report.binding.backendGeneration,
        runtimeId: report.binding.runtimeId,
        recoveryDisposition: report.disposition,
        computerGeneration: Number(report.computerGeneration),
        connectorGeneration: Number(report.connectorGeneration),
        buildId: report.binding.buildId,
      }),
  );
}

/** What Go shows, the status timers and the power events told to Go. */
export function connectorWatch(
  host: Pick<
    ConnectorSupervisorPorts,
    | "quitInProgress"
    | "window"
    | "powerMonitor"
    | "desktopGoCore"
    | "isolatedE2EHome"
  >,
  status: Pick<
    ConnectorStatus,
    | "connectorConnection"
    | "captureConnectionStatus"
    | "connectionStatusCurrent"
    | "currentConnectionStatus"
  >,
) {
  const { connectorConnection, currentConnectionStatus } = status;
  // Closing tells Go that the desktop stops: nothing it does by itself goes on.
  const connectorTransportWatch: Held<Readonly<{
    link: DesktopGoCore["connection"];
    close(): void;
  }> | null> = { current: null };
  const connectorTransportTimer: Held<NodeJS.Timeout | null> = {
    current: null,
  };
  const connectorStatusTimer: Held<NodeJS.Timeout | null> = { current: null };

  function changed(): void {
    if (host.quitInProgress()) return;
    const window = host.window();
    if (window && !window.isDestroyed()) {
      try {
        window.webContents.send(channels.configurationChanged);
      } catch {
        /* A window that cannot be told does not end the following. */
      }
    }
    currentConnectionStatus();
  }

  const observeStatus = () => {
    void connectorConnection
      .sample()
      .then(currentConnectionStatus)
      .catch(() => undefined);
  };

  function tellPower(): void {
    host.powerMonitor().on("suspend", () => {
      connectorConnection.suspend();
      currentConnectionStatus();
      void host.desktopGoCore()?.connection.signal("sleep");
    });
    host.powerMonitor().on("resume", () => {
      connectorConnection.resume();
      void host.desktopGoCore()?.connection.signal("wake");
      observeStatus();
    });
  }

  // From here the window hears of every change Go shows, the launch's own
  // resume among them, and Go hears of sleep and wake. `shown` is told of each
  // too, also during Quit. A core started in place
  // of a lost one is followed in its stead.
  let unwatch = (): void => {};
  function followConnection(shown: () => void = () => {}): void {
    const core = host.desktopGoCore();
    const link = core?.connection;
    const followed = connectorTransportWatch.current;
    if (!core || !link || followed?.link === link || host.quitInProgress())
      return;
    unwatch();
    // No watch of Go tells that its core ended, and it runs nothing any more.
    unwatch = core.onEnded(() => changed());
    if (followed) void followed.link.unfollow();
    else tellPower();
    link.follow(() => {
      shown();
      changed();
    }, reportConnectorTransport);
    connectorTransportWatch.current = {
      link,
      close: () => void link.resume({ kind: "close" }),
    };
  }

  function startConnectorTransportWatch(): void {
    if (connectorTransportTimer.current || host.quitInProgress()) return;
    connectorTransportTimer.current = setInterval(observeStatus, 30_000);
    connectorTransportTimer.current.unref();
    connectorStatusTimer.current = setInterval(currentConnectionStatus, 1000);
    connectorStatusTimer.current.unref();
    observeStatus();
    if (host.isolatedE2EHome !== undefined) connectorProbe(host, status);
  }

  return {
    connectorTransportWatch,
    connectorTransportTimer,
    connectorStatusTimer,
    followConnection,
    startConnectorTransportWatch,
  };
}
