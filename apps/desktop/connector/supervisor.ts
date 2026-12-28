import { channels } from "../../../src/pkg/ipc/channels";
import { ConnectionStatusTracker } from "./status";
import type { ConnectorHealthCheck, SecureMcpConnectorRuntime } from "./remote";
import { observeOperation } from "../operations/observe";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import {
  unavailableConnectionStatus,
  type ConnectionStatusView,
} from "../ipc/computer/status";
import {
  bindingMatches,
  type ConnectionStatusCapture,
  type ConnectorHealthCapture,
  type OwnerStoppedCapture,
} from "./capture";
import type { ConnectorSupervisorPorts } from "./ports";
import type { DesktopGoCore } from "../core/host";
import { statusBody } from "./projection";
import type { ComputerConnectorReport } from "../bridge/wire";

export type {
  ConnectionStatusCapture,
  ConnectorHealthCapture,
} from "./capture";
export type { ConnectorSupervisorPorts } from "./ports";

// What the window shows of the one Secure MCP connector: the health
// capture that correlates an observation with its original owner, the passive
// status projection and what drives both. Go supervises and recovers the
// transport; the main process keeps every owner and lends them through the
// ports below; nothing here holds authority of its own.

/** A value the supervisor keeps and the main process reads or replaces. */
export type Held<T> = { current: T };

/** The health capture with its currency predicate. */
export function connectorHealth(host: ConnectorSupervisorPorts) {
  // Passive diagnostics do not reserve the effect-admission lane or block UI.
  function captureConnectorHealth(): ConnectorHealthCapture | null {
    const owner = host.configuration(),
      connector = host.secureMcpConnectorRuntime(),
      core = host.desktopGoCore();
    const state = owner?.snapshot(),
      binding = core?.currentComputerConnectorBinding();
    if (
      !owner ||
      !connector ||
      !core?.backendAvailable ||
      !binding ||
      state?.status !== "ready" ||
      host.quitInProgress() ||
      host.installedUpdateAdmission()
    )
      return null;
    const selected = state.settings.connectors.secureMcp,
      runtime = selected.runtime;
    if (
      !runtime ||
      runtime.state === "outcome_unknown" ||
      !connector.isRunning() ||
      connector.getTunnelObservation() !== null ||
      connector.hasUnresolvedEffect() ||
      runtime.buildId !== host.buildId ||
      binding.buildId !== host.buildId ||
      runtime.computerGeneration !== state.settings.computer.generation ||
      runtime.connectorGeneration !== selected.generation ||
      binding.connectorGeneration !== String(selected.generation)
    )
      return null;
    return {
      owner,
      connector,
      core,
      binding,
      runtimeGeneration: runtime.runtimeGeneration,
      computerGeneration: runtime.computerGeneration,
      connectorGeneration: runtime.connectorGeneration,
    };
  }

  function connectorHealthCurrent(original: ConnectorHealthCapture): boolean {
    const current = captureConnectorHealth();
    return (
      current !== null &&
      current.owner === original.owner &&
      current.connector === original.connector &&
      current.core === original.core &&
      current.runtimeGeneration === original.runtimeGeneration &&
      current.computerGeneration === original.computerGeneration &&
      current.connectorGeneration === original.connectorGeneration &&
      bindingMatches(original.binding, current.binding)
    );
  }

  // Go's newest observation says the owner closed the last session. Its
  // presentation holds only while nothing else of this desktop is under way;
  // it cannot restore a binding, start anything or replay a close.
  function captureOwnerStopped(): OwnerStoppedCapture | null {
    const owner = host.configuration(),
      connector = host.secureMcpConnectorRuntime(),
      core = host.desktopGoCore();
    const state = owner?.snapshot(),
      binding = core?.computerConnectorOwnerStoppedBinding();
    if (
      !owner ||
      !connector ||
      !core ||
      !binding ||
      state?.status !== "ready" ||
      host.quitInProgress() ||
      host.installedUpdateAdmission() ||
      host.connectorTaskAdmission() ||
      host.workspaceMutationAdmission()
    )
      return null;
    const settings = state.settings,
      selected = settings.connectors.secureMcp;
    if (
      selected.runtime !== null ||
      connectorRuntimeUncertain(settings) ||
      settings.computer.pendingEdit !== null ||
      settings.setup.computer.outcomeUnknown ||
      connector.isRunning() ||
      connector.hasUnresolvedEffect() ||
      connector.getTunnelObservation() !== null ||
      binding.buildId !== host.buildId ||
      binding.connectorGeneration !== String(selected.generation)
    )
      return null;
    return {
      owner,
      connector,
      core,
      binding,
      computerGeneration: settings.computer.generation,
      connectorGeneration: selected.generation,
    };
  }

  function ownerStoppedCurrent(original: OwnerStoppedCapture): boolean {
    const current = captureOwnerStopped();
    return (
      current !== null &&
      current.owner === original.owner &&
      current.connector === original.connector &&
      current.core === original.core &&
      current.binding === original.binding &&
      current.computerGeneration === original.computerGeneration &&
      current.connectorGeneration === original.connectorGeneration
    );
  }

  // The operations log is told how the check ended, not what it read.
  async function observedConnectorHealth(
    connector: Pick<SecureMcpConnectorRuntime, "check">,
    runtimeGeneration: string,
  ): Promise<ConnectorHealthCheck> {
    let found: ConnectorHealthCheck = { healthy: null };
    await observeOperation(
      host.operationsStore(),
      { source: "Setup", kind: "connection.health", target: {} },
      async () => {
        found = await connector.check(runtimeGeneration);
        return found.healthy;
      },
    );
    return found;
  }

  return {
    captureConnectorHealth,
    connectorHealthCurrent,
    captureOwnerStopped,
    ownerStoppedCurrent,
    observedConnectorHealth,
  };
}
export type ConnectorHealth = ReturnType<typeof connectorHealth>;

/** The passive connection status: its capture, tracker and projection. */
export function connectorStatus(
  host: ConnectorSupervisorPorts,
  health: Pick<
    ConnectorHealth,
    | "captureConnectorHealth"
    | "connectorHealthCurrent"
    | "captureOwnerStopped"
    | "ownerStoppedCurrent"
  >,
) {
  const {
    captureConnectorHealth,
    connectorHealthCurrent,
    captureOwnerStopped,
    ownerStoppedCurrent,
  } = health;
  let connectionStatusRevision = 0;
  let connectionStatusBody = "";
  let retainedConnectionView: ConnectionStatusView =
    unavailableConnectionStatus;

  // A command of this window holds its admission; a start Go runs by itself
  // says so.
  function connectionAdmissionInProgress(): boolean {
    const core = host.desktopGoCore();
    return (
      (host.connectorTaskAdmission() &&
        host.connectorTaskAdmissionPurpose() !== "manual-diagnostic") ||
      (core?.backendAvailable === true &&
        core.connection.seen?.starting === true)
    );
  }

  const connectorConnection =
    new ConnectionStatusTracker<ConnectionStatusCapture>({
      capture: captureConnectionStatus,
      current: connectionStatusCurrent,
      observe: async (capture) => {
        if (capture.kind === "owner-stopped") {
          const { core, binding } = capture.original;
          const result =
            await core.observeComputerConnectorOwnerStoppedHealth(binding);
          return connectionStatusCurrent(capture) ? result : null;
        }
        const original = capture.original;
        const health = await original.connector.observeHealth();
        if (
          !health ||
          health.runtimeGeneration !== original.runtimeGeneration ||
          !connectorHealthCurrent(original)
        )
          return null;
        const result = await original.core.observeComputerConnectorHealth(
          health.expectedInstanceId,
          health.snapshot,
        );
        return connectorHealthCurrent(original) ? result : null;
      },
      now: Date.now,
      monotonic: () => performance.now(),
    });

  function captureConnectionStatus(): ConnectionStatusCapture | null {
    if (connectionAdmissionInProgress()) return null;
    const running = captureConnectorHealth();
    if (running) return { kind: "running", original: running };
    const stopped = captureOwnerStopped();
    return stopped ? { kind: "owner-stopped", original: stopped } : null;
  }

  function connectionStatusCurrent(capture: ConnectionStatusCapture): boolean {
    if (connectionAdmissionInProgress()) return false;
    return capture.kind === "running"
      ? connectorHealthCurrent(capture.original)
      : ownerStoppedCurrent(capture.original);
  }

  function currentConnectionStatus(): ConnectionStatusView {
    const value = connectorConnection.view();
    const body = statusBody(value);
    if (body !== connectionStatusBody) {
      connectionStatusBody = body;
      retainedConnectionView = Object.freeze({
        ...value,
        revision: ++connectionStatusRevision,
      });
      const window = host.window();
      if (window && !window.isDestroyed()) {
        try {
          window.webContents.send(
            channels.connectionStatus,
            retainedConnectionView,
          );
        } catch {
          /* A projection cannot change original lifecycle or admission. */
        }
      }
    }
    return retainedConnectionView;
  }

  return {
    connectionAdmissionInProgress,
    connectorConnection,
    captureConnectionStatus,
    connectionStatusCurrent,
    currentConnectionStatus,
  };
}
export type ConnectorStatus = ReturnType<typeof connectorStatus>;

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
  host: ConnectorSupervisorPorts,
  status: Pick<
    ConnectorStatus,
    | "connectorConnection"
    | "captureConnectionStatus"
    | "connectionStatusCurrent"
    | "currentConnectionStatus"
  >,
) {
  const {
    connectorConnection,
    captureConnectionStatus,
    connectionStatusCurrent,
    currentConnectionStatus,
  } = status;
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
    // The existing isolated-home proof is checked before this join starts.
    // This native-test seam invokes only the same passive observer as the timer;
    // it publishes no authority and is absent from ordinary owner launches.
    if (host.isolatedE2EHome !== undefined)
      process.addListener("farol-e2e-observe-connection", (reply: unknown) => {
        if (typeof reply !== "function") return;
        void (async () => {
          const original = captureConnectionStatus();
          if (!original) return { settled: false };
          let interrupted = false;
          const interrupt = () => {
            interrupted = true;
          };
          host.powerMonitor().on("suspend", interrupt);
          host.powerMonitor().on("resume", interrupt);
          try {
            // Settle any earlier read, then perform one after the test selected
            // its producer response. Coalescing cannot certify an older mode.
            await connectorConnection.sample();
            await connectorConnection.sample();
            return interrupted || !connectionStatusCurrent(original)
              ? { settled: false }
              : { settled: true, view: currentConnectionStatus() };
          } finally {
            host.powerMonitor().removeListener("suspend", interrupt);
            host.powerMonitor().removeListener("resume", interrupt);
          }
        })()
          .then(
            (value) => reply(value),
            () => reply({ settled: false }),
          )
          .catch(() => undefined);
      });
  }

  return {
    connectorTransportWatch,
    connectorTransportTimer,
    connectorStatusTimer,
    followConnection,
    startConnectorTransportWatch,
  };
}

/** The whole supervisor over one set of main-process ports. */
export function connectorSupervisor(host: ConnectorSupervisorPorts) {
  const health = connectorHealth(host);
  const status = connectorStatus(host, health);
  const watch = connectorWatch(host, status);
  return { ...health, ...status, ...watch };
}
