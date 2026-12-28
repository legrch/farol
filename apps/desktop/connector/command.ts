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
import type { ConnectionBridge } from "../bridge/computer/connection";
import type {
  ComputerConnectorAttempt,
  ComputerConnectorEvidence,
  ComputerCustodyRecovery,
} from "../bridge/wire";
import type { DesktopAdmission } from "../host/admission";
import { observeOperation } from "../operations/observe";
import type { OperationsStore } from "../operations/store";
import { notSaved, unrecordedEffect } from "./unrecorded";

// The owner's commands over the one Secure MCP connector. Go starts, stops,
// repairs and saves; this asks once and tells the window what Go answered. A
// lost answer is unknown and nothing is asked again. The owner's Stop is asked
// at once, whatever else this window runs: Go ends that work itself.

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
  desktopAdmission: Pick<
    DesktopAdmission,
    "occupied" | "reserveAdmitted" | "hurry"
  >;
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
  if (reply.status === "refused") return notSaved(known ?? refused);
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

  // The newest Stop of this window, how many are under way, and whether the
  // owner asked for the newest.
  let newest: Promise<ProductConfigurationResult> | null = null;
  let stopping = 0;
  let owners = false;

  const occupied = () =>
    stopping > 0 || ports.desktopAdmission.occupied("connector-task");

  /** What became of the runtime of a start by a Stop asked during it. */
  type Overtaken = "no" | "stopped" | "unconfirmed";

  // One start of this window at a time, and none during a Stop.
  async function admitted(
    work: (
      overtaken: () => Promise<Overtaken>,
    ) => Promise<ProductConfigurationResult>,
  ): Promise<ProductConfigurationResult> {
    if (occupied())
      return ports.configurationFailure("CONNECTOR_ALREADY_RUNNING");
    const before = newest;
    const admission = ports.desktopAdmission.reserveAdmitted("connector-task");
    try {
      return await work(async () => {
        if (newest === before || newest === null) return "no";
        return (await newest).ok ? "stopped" : "unconfirmed";
      });
    } finally {
      admission.release();
      // The Stop looked while this still held the window and saw nothing.
      if (newest !== before) ports.observeStatus("stopped");
    }
  }

  // Go answers a withdrawn start as unknown: a runtime of unknown outcome where
  // the client was sent, a failed start where only records or the session were
  // written, or a wait for an earlier client. A confirmed Stop settled any of
  // them: nothing runs, so the start did not succeed. Every other stays unknown.
  const withdrawn = [
    "CONNECTOR_EARLIER_CLIENT_ENDING",
    "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    "CONNECTOR_START_FAILED",
  ];
  const settledBy = (
    overtaken: Overtaken,
    reply: Readonly<{ status: string; code?: string | undefined }>,
  ): boolean =>
    overtaken === "stopped" &&
    reply.status === "unknown" &&
    withdrawn.includes(reply.code ?? "");

  // A start refused for the number made lately says when one is admitted again.
  const reopening = (
    result: ProductConfigurationResult,
    retryAtMillis: string | undefined,
  ): ProductConfigurationResult =>
    result.ok || retryAtMillis === undefined
      ? result
      : { ...result, retryAtMillis };
  // Go says of a start it does not call refused that its client is gone and
  // that is saved: nothing of it is open, so it reads as refused.
  const ended = <
    Reply extends Readonly<{
      status: string;
      answer?: Readonly<{ clientGone?: boolean | undefined }> | undefined;
    }>,
  >(
    reply: Reply,
  ) => (reply.answer?.clientGone ? { ...reply, status: "refused" } : reply);

  function start(
    repair: boolean,
    /** The folder flow asks, which no owner pressed. */
    resume = false,
  ): Promise<ProductConfigurationResult> {
    return observeOperation(
      ports.operationsStore(),
      {
        source: resume ? "Setup" : "You",
        kind: repair ? "connection.repair" : "connection.start",
        target: {},
      },
      () =>
        admitted((overtaken) =>
          inFlight(async () => {
            const link = ports.connection();
            if (!link)
              return ports.configurationFailure("SETTINGS_UNAVAILABLE");
            const reply = await link.start(
              repair ? "repair" : resume ? "resume" : "start",
            );
            const by = await overtaken();
            if (reply.status === "done")
              return succeeded(
                by === "no" ? reply.answer?.evidence : undefined,
              );
            if (settledBy(by, reply))
              return ports.configurationFailure("CONNECTOR_START_FAILED");
            return reopening(
              ports.configurationFailure(
                codeOf(
                  ended(reply),
                  "CONNECTOR_START_FAILED",
                  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
                ),
                attemptOf(reply.answer?.attempt),
              ),
              reply.answer?.retryAtMillis,
            );
          }),
        ),
    );
  }

  /**
   * The owner's Stop, or the folder flow's. Go stops, records and clears its
   * receipt. One that is asked during another joins it, but Go hears of every
   * Disconnect: the owner's never joins the flow's.
   */
  function stop(resume = false): Promise<ProductConfigurationResult> {
    if (stopping > 0 && newest && (resume || owners)) return newest;
    stopping += 1;
    owners = !resume;
    return (newest = stopNow(resume));
  }

  async function stopNow(resume: boolean): Promise<ProductConfigurationResult> {
    // Where nothing holds the window it does: the passive status reads nothing
    // of a connector that is being stopped.
    const admission = ports.desktopAdmission.occupied("connector-task")
      ? null
      : ports.desktopAdmission.reserveAdmitted("connector-task");
    const unhurried = ports.desktopAdmission.hurry();
    try {
      ports.observeStatus("stopping");
      return await observeOperation(
        ports.operationsStore(),
        {
          source: resume ? "Setup" : "You",
          kind: "connection.stop",
          target: {},
        },
        async () => {
          const link = ports.connection();
          if (!link) return ports.configurationFailure("SETTINGS_UNAVAILABLE");
          const reply = await link.stop(resume ? "change" : "owner");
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
    } finally {
      stopping -= 1;
      unhurried();
      admission?.release();
      ports.observeStatus("stopped");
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
            ...(result.retryAtMillis
              ? { retryAtMillis: result.retryAtMillis }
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
    if (occupied())
      return Promise.resolve(
        setupRefusal(identity, "CONNECTOR_ALREADY_RUNNING"),
      );
    return admitted((overtaken) =>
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
        const by = await overtaken();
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
            succeeded(by === "no" ? answer.evidence : undefined),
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
        if (answer.step === "connection" && settledBy(by, reply))
          return receipted(
            identity,
            ports.configurationFailure("CONNECTOR_START_FAILED"),
            "connection",
            false,
          );
        const failure = codeOf(
          ended(reply),
          "CONNECTOR_START_FAILED",
          "CONNECTOR_SETUP_STEP_UNCONFIRMED",
        );
        return receipted(
          identity,
          reopening(
            ports.configurationFailure(
              // The first step is done: what was typed is saved.
              failure === "SETTINGS_NOT_SAVED" && answer.step === "connection"
                ? "SETTINGS_NOT_SAVED_KEY_SAVED"
                : failure,
              attemptOf(answer.attempt),
            ),
            answer.retryAtMillis,
          ),
          answer.step,
          ended(reply).status === "unknown",
        );
      }),
    );
  }

  return Object.freeze({ start, stop, saveAndConnect, setupRefusal });
}

export type ConnectorCommands = ReturnType<typeof createConnectorCommands>;
