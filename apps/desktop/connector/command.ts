import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import {
  connectorSetupStepResult,
  type ConnectorSetupIdentity,
  type ConnectorSetupReceipt,
  type ConnectorSetupStage,
} from "../../../src/pkg/product-settings/connector-setup-receipt";
import type { ConnectionBridge } from "../bridge/connection";
import type {
  ComputerConnectorAttempt,
  ComputerConnectorEvidence,
  ComputerCustodyRecovery,
} from "../bridge/wire";
import type { DesktopAdmission } from "../host/admission";
import { observeOperation } from "../operations/observe";
import type { OperationsStore } from "../operations/store";
import { unrecordedEffect } from "./unrecorded";

// The owner's commands over the one Secure MCP connector. Go starts, stops,
// repairs and saves; this asks once and tells the window what Go answered. A
// lost answer is unknown and nothing is asked again.

type Failure = Extract<ProductConfigurationResult, { ok: false }>["error"];
type Attempt = NonNullable<
  Extract<ProductConfigurationResult, { ok: false }>["connectorAttempt"]
>;
export type SaveAndConnectCommand = Extract<
  ProductConfigurationCommand,
  { kind: "connector.save-and-connect" }
>;

export type ConnectorCommandPorts = Readonly<{
  connection: () => Pick<ConnectionBridge, "start" | "stop" | "connect"> | null;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "reserveAdmitted">;
  setStartInFlight: (value: Promise<void> | null) => void;
  operationsStore: () => OperationsStore;
  configurationFailure: (
    code: Failure,
    connectorAttempt?: Attempt,
  ) => ProductConfigurationResult;
  /** The passive status is looked at as soon as a Stop is answered. */
  observeStatus: (moment: "stopping" | "stopped") => void;
}>;

const codes = ProductConfigurationResultSchema.options[1].shape.error;

// The code of an answer that is not done, as the window knows it. An unknown
// one never reads as a refusal.
function codeOf(
  reply: Readonly<{ status: string; code?: string | undefined }>,
  refused: Failure,
  unknown: Failure,
): Failure {
  const known = codes.safeParse(reply.code).data;
  if (reply.status === "refused") return known ?? refused;
  return unrecordedEffect(known ?? unknown, unknown);
}

const attemptOf = (held?: ComputerConnectorAttempt): Attempt | undefined =>
  held && {
    method: "computer.connector.open",
    requestId: held.requestId,
    operationId: held.operationId,
    outcome: held.unknown ? "unknown" : "known",
  };

const evidenceOf = (held: ComputerConnectorEvidence) => ({
  kind: "connector.runtime" as const,
  state: "ready" as const,
  runtimeGeneration: held.runtimeGeneration,
  computerGeneration: Number(held.computerGeneration),
  buildId: held.buildId,
});

export function createConnectorCommands(ports: ConnectorCommandPorts) {
  function succeeded(
    evidence?: ComputerConnectorEvidence,
  ): ProductConfigurationResult {
    const current = ports.configurationFailure("SETTINGS_UNAVAILABLE");
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: current.snapshot,
      ...(evidence ? { evidence: evidenceOf(evidence) } : {}),
    });
  }

  // Quit and the window see a start under way for as long as it is asked.
  async function inFlight<T>(work: () => Promise<T>): Promise<T> {
    let finish!: () => void;
    ports.setStartInFlight(
      new Promise<void>((resolve) => {
        finish = resolve;
      }),
    );
    try {
      return await work();
    } finally {
      finish();
      ports.setStartInFlight(null);
    }
  }

  // One connector command at a time of this window.
  async function admitted(
    work: () => Promise<ProductConfigurationResult>,
  ): Promise<ProductConfigurationResult> {
    if (ports.desktopAdmission.occupied("connector-task"))
      return ports.configurationFailure("CONNECTOR_ALREADY_RUNNING");
    const admission = ports.desktopAdmission.reserveAdmitted("connector-task");
    try {
      return await work();
    } finally {
      admission.release();
    }
  }

  function start(
    repair: boolean,
    resumeAfterQuit = false,
  ): Promise<ProductConfigurationResult> {
    return observeOperation(
      ports.operationsStore(),
      {
        source: resumeAfterQuit ? "Setup" : "You",
        kind: repair ? "connection.repair" : "connection.start",
        target: {},
      },
      () =>
        admitted(() =>
          inFlight(async () => {
            const link = ports.connection();
            if (!link)
              return ports.configurationFailure("SETTINGS_UNAVAILABLE");
            const reply = await link.start(repair ? "repair" : "start");
            if (reply.status === "done")
              return succeeded(reply.answer?.evidence);
            return ports.configurationFailure(
              codeOf(
                reply,
                "CONNECTOR_START_FAILED",
                "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
              ),
              attemptOf(reply.answer?.attempt),
            );
          }),
        ),
    );
  }

  /** The owner's Stop. Go stops, records and clears its receipt. */
  async function stop(): Promise<ProductConfigurationResult> {
    let asked = false;
    try {
      return await admitted(async () => {
        asked = true;
        ports.observeStatus("stopping");
        return observeOperation(
          ports.operationsStore(),
          { source: "You", kind: "connection.stop", target: {} },
          async () => {
            const link = ports.connection();
            if (!link)
              return ports.configurationFailure("SETTINGS_UNAVAILABLE");
            const reply = await link.stop("owner");
            if (reply.status === "done") return succeeded();
            return ports.configurationFailure(
              codeOf(
                reply,
                "CONNECTOR_STOP_UNCONFIRMED",
                "CONNECTOR_STOP_UNCONFIRMED",
              ),
            );
          },
        );
      });
    } finally {
      // Looked at once the lane is free: the passive status reads nothing
      // while a command of this window holds it.
      if (asked) ports.observeStatus("stopped");
    }
  }

  // The receipt of the two steps, from the one step Go's answer names.
  function receipted(
    identity: ConnectorSetupIdentity,
    result: ProductConfigurationResult,
    stoppedAt: ConnectorSetupStage,
    unknown: boolean,
  ): ProductConfigurationResult {
    const attempt =
      !result.ok && stoppedAt === "connection"
        ? result.connectorAttempt
        : undefined;
    const step = result.ok
      ? ({ state: "completed", code: null } as const)
      : connectorSetupStepResult({
          state: unknown ? "unknown" : "refused",
          code: result.error,
          ...(attempt ? { connectorAttempt: attempt } : {}),
        });
    const credentials: ConnectorSetupReceipt["credentials"] =
      step.state === "completed"
        ? "saved"
        : stoppedAt === "credential-admission"
          ? "not-started"
          : stoppedAt === "credentials"
            ? step.state
            : "saved";
    const connection: ConnectorSetupReceipt["connection"] =
      step.state === "completed"
        ? "connected"
        : stoppedAt === "connection"
          ? step.state
          : "not-started";
    const receipt: ConnectorSetupReceipt = {
      kind: "connector.save-and-connect",
      operationId: identity.operationId,
      buildId: identity.buildId,
      state: step.state,
      stoppedAt,
      credentials,
      connection,
      code: step.code,
      externalVerification: "not-proven",
      ...("connectorAttempt" in step && step.connectorAttempt
        ? { connectorAttempt: step.connectorAttempt }
        : {}),
    };
    return ProductConfigurationResultSchema.parse({
      ...(result.ok
        ? result
        : {
            ok: false,
            error: receipt.code,
            snapshot: result.snapshot,
            ...(receipt.connectorAttempt
              ? { connectorAttempt: receipt.connectorAttempt }
              : {}),
          }),
      connectorSetup: receipt,
    });
  }

  /** A save and connect that was not asked of Go. */
  function setupRefusal(
    identity: ConnectorSetupIdentity,
    code: Failure,
  ): ProductConfigurationResult {
    return receipted(
      identity,
      ports.configurationFailure(code),
      "credential-admission",
      false,
    );
  }

  // The shown document holds a key and names this tunnel.
  function keyHeld(tunnelId?: string): boolean {
    const shown = ports.configurationFailure("SETTINGS_UNAVAILABLE").snapshot;
    if (shown.status !== "ready") return false;
    const held = shown.settings.connectors.secureMcp;
    return (
      held.credential === "stored" &&
      (tunnelId === undefined || held.tunnelId === tunnelId)
    );
  }

  /** Saves what was entered and connects, as one command of Go. */
  function saveAndConnect(
    command: SaveAndConnectCommand,
    /** What Go says it can still settle of the key, where it changed one. */
    recovered: (recovery: ComputerCustodyRecovery | null) => void,
  ): Promise<ProductConfigurationResult> {
    const identity = {
      operationId: command.operationId,
      buildId: command.buildId,
    };
    if (ports.desktopAdmission.occupied("connector-task"))
      return Promise.resolve(
        setupRefusal(identity, "CONNECTOR_ALREADY_RUNNING"),
      );
    return admitted(() =>
      inFlight(async () => {
        const link = ports.connection();
        if (!link) return setupRefusal(identity, "SETTINGS_UNAVAILABLE");
        const named = command.recovery;
        const keptBefore = keyHeld();
        const reply = await link.connect({
          tunnelId: command.tunnelId,
          key: command.runtimeKey,
          ...(named === undefined
            ? {}
            : {
                recovery: {
                  generation: String(named.generation),
                  revision: String(named.revision),
                  ...(named.tunnelId === null
                    ? {}
                    : { tunnelId: named.tunnelId }),
                },
              }),
        });
        const { answer } = reply;
        if (answer && answer.step !== "credential-admission")
          recovered(answer.recovery ?? null);
        if (!answer)
          // A command that never left ended before its first step. Of one
          // whose answer was lost, only a key that was not there before and is
          // shown for this tunnel now says the save is done. A replaced key
          // looks the same either way, and a missing one may still be written.
          return reply.status === "refused"
            ? setupRefusal(identity, "SETTINGS_UNAVAILABLE")
            : receipted(
                identity,
                ports.configurationFailure("CONNECTOR_SETUP_STEP_UNCONFIRMED"),
                !keptBefore && keyHeld(command.tunnelId)
                  ? "connection"
                  : "credentials",
                true,
              );
        if (answer.status === "done" && answer.step === "complete")
          return receipted(
            identity,
            succeeded(answer.evidence),
            "complete",
            false,
          );
        // Done short of its last step is no answer Go gives.
        if (answer.status === "done" || answer.step === "complete")
          return receipted(
            identity,
            ports.configurationFailure("CONNECTOR_SETUP_STEP_UNCONFIRMED"),
            "connection",
            true,
          );
        return receipted(
          identity,
          ports.configurationFailure(
            codeOf(
              reply,
              "CONNECTOR_START_FAILED",
              "CONNECTOR_SETUP_STEP_UNCONFIRMED",
            ),
            attemptOf(answer.attempt),
          ),
          answer.step,
          reply.status === "unknown",
        );
      }),
    );
  }

  return Object.freeze({ start, stop, saveAndConnect, setupRefusal });
}

export type ConnectorCommands = ReturnType<typeof createConnectorCommands>;
