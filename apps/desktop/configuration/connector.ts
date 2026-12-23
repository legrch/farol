import type { AuthorityTransitionReservation } from "../host/transition";
import path from "node:path";
import type { ProductConfigurationService } from "./product";
import type { SecureMcpConnectorRuntime } from "../connector/remote";
import type { CredentialRecovery } from "../../../src/pkg/product-settings/uncertainty";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
  type SeparateAppVerificationScope,
} from "../../../src/pkg/product-settings/contract";
import type { DesktopAdmission } from "../host/admission";
import type { DesktopAuthority } from "../host/authority";
import { authorityFailure } from "./authority";
import type { DesktopGoCore } from "../core/host";
import { PollingObservationExpiredError } from "../bridge/client";
import { TUNNEL_CLIENT } from "../tunnel-client-contract";
import type { ConnectorHealth } from "../connector/supervisor";
import type { ConnectorCommands } from "../connector/command";

export type ConnectorSetupCommand = Extract<
  ProductConfigurationCommand,
  { kind: "connector.save-and-connect" }
>;

export type ConnectorConfigurationCommand = Exclude<
  Extract<ProductConfigurationCommand, { kind: `connector.${string}` }>,
  { kind: "connector.test-connection" }
>;

// These are the original identity-bearing owners. Reading them is lazy; the
// module constructs no owner.
export type ConfigurationConnectorPorts = Pick<
  ConnectorHealth,
  "observedConnectorHealth"
> &
  Readonly<{
    configuration: () => ProductConfigurationService | null;
    secureMcpConnectorRuntime: () => SecureMcpConnectorRuntime | null;
    desktopGoCore: () => DesktopGoCore | null;
    buildIdentity: () => Readonly<{ buildId: string }>;
    desktopAdmission: Pick<
      DesktopAdmission,
      "occupied" | "reserveAdmitted" | "closed" | "withConfigurationRequest"
    >;
    authorityTransitions: AuthorityTransitionReservation;
    authority: Pick<DesktopAuthority, "hold">;
    setActiveAuthorityChangeKind: (
      value: ProductConfigurationCommand["kind"] | null,
    ) => void;
    connectorCommands: () => ConnectorCommands;
    deliverConfigurationReply: (
      kind: string,
      result: ProductConfigurationResult,
    ) => ProductConfigurationResult | Promise<ProductConfigurationResult>;
    configurationFailure: (
      code: Extract<ProductConfigurationResult, { ok: false }>["error"],
    ) => ProductConfigurationResult;
    selectedTunnelClientExecutable: () => Promise<
      string | "cancelled" | "invalid"
    >;
    e2eTunnelClientExecutable: () => string | undefined;
    directory: string;
    verifyTunnelClientExecutable: (
      selected: string,
    ) => Promise<ProductConfigurationResult>;
    checkSecureMcpAttachment: () => Promise<ProductConfigurationResult>;
    verifySecureMcpApp: (
      expected?: SeparateAppVerificationScope,
    ) => Promise<ProductConfigurationResult>;
    /**
     * Asks main to republish its bootstrap to the window. Called after the
     * retained recovery changed or was dropped; its failure never changes a
     * credential outcome. Absent in fixtures that drive no window.
     */
    credentialRecoveryChanged?: () => void;
  }>;

export function createConfigurationConnector(
  ports: ConfigurationConnectorPorts,
) {
  const {
    authorityTransitions,
    authority,
    setActiveAuthorityChangeKind,
    connectorCommands,
    deliverConfigurationReply,
    configuration,
    secureMcpConnectorRuntime,
    desktopGoCore,
    buildIdentity,
    desktopAdmission,
    configurationFailure,
    selectedTunnelClientExecutable,
    e2eTunnelClientExecutable,
    directory,
    verifyTunnelClientExecutable,
    checkSecureMcpAttachment,
    verifySecureMcpApp,
    observedConnectorHealth,
    credentialRecoveryChanged,
  } = ports;

  // Go owns the key, the fence it sets around a change and what of a failed
  // settlement it can still finish. Its last answer's statement is kept here,
  // for the window to compare with its own document; nothing is decided by it.
  type Held = Readonly<{
    owner: ProductConfigurationService;
    recovery: CredentialRecovery;
  }>;
  let held: Held | null = null;
  // What the window was last told.
  let announced: CredentialRecovery | null = null;

  function retain(next: Held | null): void {
    held = next;
    const recovery = next?.recovery ?? null;
    if (
      recovery?.generation === announced?.generation &&
      recovery?.revision === announced?.revision &&
      recovery?.tunnelId === announced?.tunnelId
    )
      return;
    announced = recovery;
    try {
      credentialRecoveryChanged?.();
    } catch {
      // Renderer delivery must not replace the credential outcome.
    }
  }

  // The statement while the shown document still is the fenced one it names;
  // any other write drops it, as Go drops what it retains.
  function credentialRecovery(): CredentialRecovery | null {
    const owner = configuration();
    if (held === null) return null;
    const current = owner?.snapshot();
    const settings =
      owner === held.owner && current?.status === "ready"
        ? current.settings
        : null;
    const owned =
      settings !== null &&
      settings.setup.connect.outcomeUnknown &&
      settings.connectors.secureMcp.generation === held.recovery.generation &&
      settings.revision === held.recovery.revision &&
      (held.recovery.tunnelId === null ||
        settings.connectors.secureMcp.runtime?.state !== "outcome_unknown");
    if (!owned) retain(null);
    return held?.recovery ?? null;
  }

  // One key change, asked of Go once. The request says what Go cannot see: that
  // this process holds its authority reservation for the whole call, and what
  // it knows of the connector process, a lost answer included.
  async function changeConnectorKey(
    command: Readonly<{ tunnelId: string; runtimeKey: string | null }>,
  ): Promise<ProductConfigurationResult> {
    const owner = configuration()!;
    const runtime = secureMcpConnectorRuntime();
    const { result, answer } = await owner.custody("configure", {
      tunnelId: command.tunnelId,
      ...(command.runtimeKey === null ? {} : { key: command.runtimeKey }),
      reserved: authorityTransitions.current() === "authority-change",
      running: runtime?.isRunning() ?? false,
      unresolved: runtime?.hasUnresolvedEffect() ?? false,
    });
    // An answer that never came leaves the last statement in place.
    const recovery = answer.recovery;
    if (recovery !== undefined)
      retain(
        recovery && {
          owner,
          recovery: {
            generation: Number(recovery.generation),
            revision: Number(recovery.revision),
            tunnelId: recovery.tunnelId ?? null,
          },
        },
      );
    return ProductConfigurationResultSchema.parse(result);
  }

  // Credential replacement crosses the Settings and private-file writers.
  // Serialize it with connector start and authority changes from admission
  // through the terminal Settings result, without starting a second drain. It
  // never bypasses an unfinished original Stop.
  async function replaceConnectorKey(
    command: Extract<
      ConnectorConfigurationCommand,
      { kind: "connector.configure" }
    >,
  ): Promise<ProductConfigurationResult> {
    const reserved = await authorityTransitions.withReservation(
      "authority-change",
      async () => {
        if (desktopAdmission.occupied("connector-task"))
          return configurationFailure("CONNECTOR_ALREADY_RUNNING");
        const connectorAdmission =
          desktopAdmission.reserveAdmitted("connector-task");
        setActiveAuthorityChangeKind(command.kind);
        try {
          try {
            const custody = await desktopGoCore()?.observeOriginalStop();
            if (!custody || custody.restricted)
              return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
          } catch {
            return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
          }
          return await changeConnectorKey(command);
        } finally {
          connectorAdmission.release();
          setActiveAuthorityChangeKind(null);
        }
      },
    );
    return reserved.admitted
      ? reserved.value
      : configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
  }

  // Main retains parsed-command admission and its settings-availability guard.
  async function configureAdmittedConnector(
    command: ConnectorConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "connector.select-client": {
        const current = configuration()!.snapshot();
        if (
          current.status === "ready" &&
          (current.settings.connectors.secureMcp.runtime?.state ===
            "outcome_unknown" ||
            current.settings.setup.connect.outcomeUnknown)
        )
          return configurationFailure("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");
        const selected = await selectedTunnelClientExecutable();
        if (selected === "cancelled") {
          return configurationFailure("TUNNEL_CLIENT_PICKER_CANCELLED");
        }
        if (selected === "invalid") {
          return configurationFailure("TUNNEL_CLIENT_SELECTION_INVALID");
        }
        return verifyTunnelClientExecutable(selected);
      }
      case "connector.discover-client": {
        const current = configuration()!.snapshot();
        if (
          current.status === "ready" &&
          (current.settings.connectors.secureMcp.runtime?.state ===
            "outcome_unknown" ||
            current.settings.setup.connect.outcomeUnknown)
        )
          return configurationFailure("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");
        try {
          // The real UI still drives discovery. This exact E2E-only seam lets
          // that button verify the synthetic CLI fixture instead of
          // probing or starting any tunnel-client installed on the owner host.
          const testExecutable = e2eTunnelClientExecutable();
          if (testExecutable === "invalid") {
            return configurationFailure("TUNNEL_CLIENT_SELECTION_INVALID");
          }
          if (testExecutable !== undefined) {
            return verifyTunnelClientExecutable(testExecutable);
          }
          return verifyTunnelClientExecutable(
            path.join(directory, TUNNEL_CLIENT.entry),
          );
        } catch {
          return configurationFailure("TUNNEL_CLIENT_DISCOVERY_FAILED");
        }
      }
      case "connector.select-discovered-client": {
        // Retained requests cannot select an external executable in a bundled build.
        return configurationFailure("TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE");
      }
      case "connector.save-and-connect":
        // Combined requests enter only through the retained, reservation-owned route.
        return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
      case "connector.configure":
        return replaceConnectorKey(command);
      case "connector.select-chatgpt-app": {
        if (
          desktopAdmission.occupied("chatgpt-task") ||
          desktopAdmission.occupied("connector-task")
        )
          return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
        const connectorAdmission =
          desktopAdmission.reserveAdmitted("connector-task");
        const covered = await authority.hold("check");
        try {
          if (!covered.held)
            return configurationFailure(authorityFailure(covered));
          return ProductConfigurationResultSchema.parse(
            await configuration()!.selectSecureMcpChatGptApp({
              name: command.name,
              tunnelId: command.tunnelId,
              connectorGeneration: command.connectorGeneration,
            }),
          );
        } finally {
          if (covered.held) await covered.release();
          connectorAdmission.release();
        }
      }
      case "connector.start":
        return connectorCommands().start(false);
      case "connector.repair":
        return connectorCommands().start(true);
      case "connector.check-health": {
        if (!secureMcpConnectorRuntime()!)
          return configurationFailure("SETTINGS_UNAVAILABLE");
        if (desktopAdmission.occupied("connector-task"))
          return configurationFailure("CONNECTOR_ALREADY_RUNNING");
        const connectorAdmission =
          desktopAdmission.reserveAdmitted("connector-task");
        const originalConnector = secureMcpConnectorRuntime()!;
        const originalCore = desktopGoCore();
        const originalOwner = configuration()!;
        const covered = await authority.hold("check");
        try {
          if (!covered.held)
            return configurationFailure(authorityFailure(covered));
          const before = configuration()!.snapshot();
          if (before.status !== "ready")
            return configurationFailure("SETTINGS_UNAVAILABLE");
          const connector = before.settings.connectors.secureMcp;
          const current = connector.runtime;
          if (
            !current ||
            current.state !== "ready" ||
            current.buildId !== buildIdentity().buildId ||
            current.computerGeneration !==
              before.settings.computer.generation ||
            current.connectorGeneration !== connector.generation
          )
            return configurationFailure("CONNECTOR_APP_VERIFICATION_NOT_READY");
          const healthy = await observedConnectorHealth(originalConnector);
          const after = originalOwner.snapshot();
          if (
            configuration()! !== originalOwner ||
            secureMcpConnectorRuntime()! !== originalConnector ||
            desktopGoCore() !== originalCore ||
            !originalCore?.backendAvailable ||
            after.status !== "ready" ||
            after.settings.computer.generation !==
              before.settings.computer.generation ||
            after.settings.connectors.secureMcp.generation !==
              connector.generation ||
            after.settings.connectors.secureMcp.runtime?.runtimeGeneration !==
              current.runtimeGeneration
          )
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          const terminal = originalConnector.getTunnelObservation();
          if (
            terminal &&
            terminal.runtimeGeneration !== current.runtimeGeneration
          )
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          // What the runtime then is, Go finds and records itself.
          if (terminal || healthy === false)
            void originalCore?.connection.signal("sample");
          if (terminal?.state === "outcome_unknown")
            return configurationFailure("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");
          // A check that was never taken is no evidence: nothing is saved.
          if (healthy === null && terminal?.state !== "exited")
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          if (!healthy || terminal?.state === "exited") {
            return configurationFailure(
              terminal?.state === "exited"
                ? "CONNECTOR_TUNNEL_EXITED"
                : "CONNECTOR_DOCTOR_FAILED",
            );
          }
          const sameObservation = () => {
            const latest = configuration()!?.snapshot();
            return (
              configuration()! === originalOwner &&
              secureMcpConnectorRuntime()! === originalConnector &&
              desktopGoCore() === originalCore &&
              originalCore?.backendAvailable &&
              originalConnector.isRunning() &&
              originalConnector.getTunnelObservation() === null &&
              latest?.status === "ready" &&
              latest.settings.computer.generation ===
                current.computerGeneration &&
              latest.settings.connectors.secureMcp.generation ===
                current.connectorGeneration &&
              latest.settings.connectors.secureMcp.runtime?.state === "ready" &&
              latest.settings.connectors.secureMcp.runtime.runtimeGeneration ===
                current.runtimeGeneration
            );
          };
          // The samples are judged in the session Go opened for this runtime.
          if (!originalCore?.currentComputerConnectorBinding())
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          const metrics = await originalConnector.observePolling();
          if (
            !metrics ||
            metrics.runtimeGeneration !== current.runtimeGeneration ||
            !sameObservation()
          )
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          const polling = await originalCore
            .observeComputerConnectorPolling(metrics.samples)
            .catch((error: unknown) => {
              if (error instanceof PollingObservationExpiredError) return null;
              throw error;
            });
          if (!sameObservation())
            return configurationFailure(
              "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
            );
          if (polling === null)
            return configurationFailure("CONNECTOR_POLLING_EXPIRED");
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot: configuration()!.snapshot(),
            evidence: {
              kind: "connector.polling",
              state: polling.state,
              observedAtMillis: polling.observedAtMillis,
              runtimeGeneration: current.runtimeGeneration,
              connectorGeneration: polling.binding.connectorGeneration,
              computerGeneration: current.computerGeneration,
              buildId: current.buildId,
            },
          });
        } finally {
          if (covered.held) await covered.release();
          connectorAdmission.release();
        }
      }
      case "connector.check-attachment":
        return checkSecureMcpAttachment();
      case "connector.verify-app":
        return verifySecureMcpApp();
      case "connector.verify-separate-app":
        return verifySecureMcpApp(command.expected);
      case "connector.stop":
        return connectorCommands().stop();
    }
    return configurationFailure("SETTINGS_INPUT_INVALID");
  }
  function connectorSetupRefusal(
    command: ConnectorSetupCommand,
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ): Promise<ProductConfigurationResult> {
    return Promise.resolve(
      connectorCommands().setupRefusal(
        { operationId: command.operationId, buildId: command.buildId },
        code,
      ),
    );
  }

  async function configureSaveAndConnect(
    command: ConnectorSetupCommand,
  ): Promise<ProductConfigurationResult> {
    const { reply } = await desktopAdmission.withConfigurationRequest(
      async () => {
        const save = async (): Promise<ProductConfigurationResult> => {
          // Go cannot see which build the window entered this in.
          if (command.buildId !== buildIdentity().buildId)
            return connectorSetupRefusal(
              command,
              "CONNECTOR_SETUP_BINDING_CHANGED",
            );
          const owner = configuration();
          if (!owner)
            return connectorSetupRefusal(command, "SETTINGS_UNAVAILABLE");
          setActiveAuthorityChangeKind(command.kind);
          try {
            return await connectorCommands().saveAndConnect(
              command,
              (recovery) =>
                retain(
                  recovery && {
                    owner,
                    recovery: {
                      generation: Number(recovery.generation),
                      revision: Number(recovery.revision),
                      tunnelId: recovery.tunnelId ?? null,
                    },
                  },
                ),
            );
          } finally {
            setActiveAuthorityChangeKind(null);
          }
        };
        const saved = await save();
        // A deliberately dropped IPC reply must not retain configuration admission.
        // Return a value wrapper so the counter follows work, not reply delivery.
        return { reply: deliverConfigurationReply(command.kind, saved) };
      },
    );
    return reply;
  }

  return Object.freeze({
    configureAdmittedConnector,
    connectorSetupRefusal,
    configureSaveAndConnect,
    credentialRecovery,
  });
}
