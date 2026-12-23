import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import type { ProductConfigurationService } from "../configuration/product";
import type { DesktopAdmission, DesktopReservation } from "../host/admission";
import type { AuthorityTransitionReservation } from "../host/transition";
import type { SecureMcpConnectorRuntime } from "./runtime";

// When Farol may stop the connector for work of its own, and that stop: nothing
// of the profile running, the confirmed drain under both reservations, and the
// drained runtime saved as owed back.

export type QuietConnectorPorts = Readonly<{
  configuration: () => Pick<
    ProductConfigurationService,
    "snapshot" | "recordSecureMcpDrained"
  > | null;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "acquire">;
  authorityTransitions: Pick<
    AuthorityTransitionReservation,
    "current" | "tryReserve"
  >;
  codexAgentOperationActive: () => boolean;
  connectorStartInFlight: () => Promise<void> | null;
  connector: () => Pick<
    SecureMcpConnectorRuntime,
    "isRunning" | "hasUnresolvedEffect"
  > | null;
  /** The Go core is mandatory: without it nothing is checked or written. */
  coreAvailable: () => boolean;
  /** The confirmed drain of the running connector; throws when unconfirmed. */
  stopConnector: () => Promise<void>;
}>;

export function createQuietConnector(ports: QuietConnectorPorts) {
  // Nothing is running or pending. A running connector is only stopped when no
  // task is using it either.
  function busy(settings: ProductSettings): boolean {
    return (
      !ports.coreAvailable() ||
      settings.computer.pendingEdit !== null ||
      ports.desktopAdmission.occupied("connector-task") ||
      ports.desktopAdmission.occupied("workspace-mutation") ||
      ports.connectorStartInFlight() !== null ||
      ports.authorityTransitions.current() !== null ||
      ports.codexAgentOperationActive() ||
      (ports.connector()?.isRunning() === true &&
        (ports.desktopAdmission.occupied("chatgpt-task") ||
          ports.desktopAdmission.occupied("codex-host-task")))
    );
  }

  /**
   * Stops a running connector and saves that it is owed back; so is a saved
   * ready one that is not running. `held` runs the stop where an owner's Stop
   * waits for it, and `stopped` notes a confirmed stop.
   */
  async function drain(
    held: <T>(work: () => Promise<T>) => Promise<T>,
    stopped: () => void,
  ): Promise<"done" | "busy" | "unconfirmed" | "unsaved"> {
    const running = ports.connector()?.isRunning() === true;
    const snapshot = ports.configuration()?.snapshot();
    const ready =
      snapshot?.status === "ready" &&
      snapshot.settings.connectors.secureMcp.runtime?.state === "ready";
    if (!running && !ready) return "done";
    const transition = ports.authorityTransitions.tryReserve("connector-start");
    if (!transition) return "busy";
    let admission: DesktopReservation | null = null;
    try {
      admission = ports.desktopAdmission.acquire("connector-task");
      if (!admission) return "busy";
      return await held(async () => {
        if (running) {
          try {
            await ports.stopConnector();
          } catch {
            return "unconfirmed";
          }
          stopped();
        }
        const saved = await ports.configuration()!.recordSecureMcpDrained();
        return saved.ok ? "done" : "unsaved";
      });
    } finally {
      admission?.release();
      transition.release();
    }
  }

  return Object.freeze({ busy, drain });
}
