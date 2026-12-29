import type { DesktopAdmission } from "../admission";

// Latch admission first. A failed step must not skip the remaining stops.
type Held<T> = { current: T };

export type ClaimPorts = Readonly<{
  desktopAdmission: Pick<DesktopAdmission, "beginQuit">;
  /** No operation of the ledger begins from this call on. */
  stopTaskAdmission: () => void;
  /** The owner write: a launch-time connector resume must not start after Quit. */
  cancelConnectorResume: () => void;
  connectorTransportWatch: Held<{ close(): void } | null>;
  connectorTransportTimer: Held<NodeJS.Timeout | null>;
  connectorConnection: { close(): unknown };
  isolatedE2EHome: string | undefined;
  process: Pick<NodeJS.Process, "removeAllListeners">;
  connectorStatusTimer: Held<NodeJS.Timeout | null>;
}>;

type ClaimStep = Readonly<{ name: string; run(): void }>;

export function quitClaim(ports: ClaimPorts): readonly ClaimStep[] {
  return [
    { name: "admission", run: () => ports.desktopAdmission.beginQuit() },
    // Here and not at collection: preparation waits in between.
    { name: "task-admission", run: () => ports.stopTaskAdmission() },
    {
      name: "connector-resume",
      run: () => {
        ports.cancelConnectorResume();
      },
    },
    {
      name: "transport-watch",
      run: () => ports.connectorTransportWatch.current?.close(),
    },
    {
      name: "transport-timer",
      run: () => {
        if (ports.connectorTransportTimer.current)
          clearInterval(ports.connectorTransportTimer.current);
      },
    },
    { name: "connection", run: () => ports.connectorConnection.close() },
    {
      name: "e2e-observer",
      run: () => {
        if (ports.isolatedE2EHome !== undefined)
          ports.process.removeAllListeners("farol-e2e-observe-connection");
      },
    },
    {
      name: "status-timer",
      run: () => {
        if (ports.connectorStatusTimer.current)
          clearInterval(ports.connectorStatusTimer.current);
      },
    },
  ];
}
