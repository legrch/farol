import { bindingMatches } from "./capture";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../ipc/configuration/contract";
import {
  connectorSetupStepResult,
  type ConnectorSetupIdentity,
  type ConnectorSetupReceipt,
  type ConnectorSetupStage,
} from "../ipc/configuration/receipt";
import type { ConnectionBridge } from "../bridge/computer/connection";
import type {
  ComputerConnectorAttempt,
  ComputerConnectorEvidence,
  ComputerConnectorPollingState,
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
  connection: () => Pick<
    ConnectionBridge,
    "start" | "stop" | "connect" | "session" | "seen"
  > | null;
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

  function checked(
    link: NonNullable<ReturnType<ConnectorCommandPorts["connection"]>>,
    command: SaveAndConnectCommand,
    read: ComputerConnectorPollingState,
    runtimeGeneration: string,
    checkedComputer: string | undefined,
  ): ProductConfigurationResult {
    const current = ports.configurationFailure("SETTINGS_UNAVAILABLE").snapshot;
    const session = ports.connection() === link ? link.session : undefined;
    const settings = current.status === "ready" ? current.settings : null;
    const selected = settings?.connectors.secureMcp;
    const runtime = selected?.runtime;
    // The bridge only exposes a session of its verified profile and core.
    if (
      !session?.open ||
      !bindingMatches(session.binding, read.binding) ||
      link.seen?.unresolved ||
      link.seen?.runtimeGeneration !== runtimeGeneration ||
      !settings ||
      settings.computer.computerId !== command.computerId ||
      !checkedComputer ||
      !(settings.computer.generation > 0) ||
      checkedComputer !== String(settings.computer.generation) ||
      !selected ||
      selected.tunnelId !== command.tunnelId ||
      selected.credential !== "stored" ||
      String(selected.generation) !== read.binding.connectorGeneration ||
      runtime?.state !== "ready" ||
      runtime.runtimeGeneration !== runtimeGeneration ||
      runtime.computerGeneration !== settings.computer.generation ||
      runtime.connectorGeneration !== selected.generation ||
      runtime.buildId !== command.buildId ||
      read.binding.buildId !== command.buildId
    )
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: current,
      });
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: current,
      evidence: {
        kind: "connector.polling",
        state: read.state,
        observedAtMillis: read.observedAtMillis,
        runtimeGeneration,
        connectorGeneration: read.binding.connectorGeneration,
        computerGeneration: settings.computer.generation,
        buildId: read.binding.buildId,
      },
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

  // One start of this window at a time, and none during a Stop.
  async function admitted(
    work: (
      answered: (reply: {
        status: string;
        answer?: { stopSettles?: boolean };
      }) => void,
    ) => Promise<ProductConfigurationResult>,
  ): Promise<ProductConfigurationResult> {
    if (occupied())
      return ports.configurationFailure("CONNECTOR_ALREADY_RUNNING");
    const before = newest;
    const admission = ports.desktopAdmission.reserveAdmitted("connector-task");
    try {
      let settles = false;
      const result = await work((reply) => {
        settles =
          reply.status === "unknown" && reply.answer?.stopSettles === true;
      });
      // A Stop can arrive during readback, after Go released the start.
      if (newest !== before && newest && (await newest).ok) {
        if (result.ok) {
          const { evidence: _evidence, ...withoutEvidence } = result;
          return withoutEvidence;
        }
        if (settles) {
          const failed = ports.configurationFailure("CONNECTOR_START_FAILED");
          return result.connectorSetup
            ? receipted(
                result.connectorSetup,
                failed,
                result.connectorSetup.stoppedAt,
                false,
              )
            : failed;
        }
      }
      return result;
    } finally {
      admission.release();
      // The Stop looked while this still held the window and saw nothing.
      if (newest !== before) ports.observeStatus("stopped");
    }
  }

  // A start refused for the number made lately says when one is admitted again.
  const reopening = (
    result: ProductConfigurationResult,
    retryAtMillis: string | undefined,
  ): ProductConfigurationResult =>
    result.ok || retryAtMillis === undefined
      ? result
      : { ...result, retryAtMillis };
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
        admitted((answered) =>
          inFlight(async () => {
            const link = ports.connection();
            if (!link)
              return ports.configurationFailure("SETTINGS_UNAVAILABLE");
            const reply = await link.start(
              repair ? "repair" : resume ? "resume" : "start",
            );
            answered(reply);
            if (reply.status === "done")
              return succeeded(reply.answer?.evidence);
            return reopening(
              ports.configurationFailure(
                codeOf(
                  reply,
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

  // Project Go's terminal step into the window's credential and connection receipt.
  function receipted(
    identity: ConnectorSetupIdentity,
    result: ProductConfigurationResult,
    stoppedAt: ConnectorSetupStage,
    unknown: boolean,
    source?: "lost" | "stop-settles",
  ): ProductConfigurationResult {
    const attempt =
      !result.ok &&
      (stoppedAt === "connection" ||
        stoppedAt === "saved-connection" ||
        stoppedAt === "repair")
        ? result.connectorAttempt
        : undefined;
    const step = result.ok
      ? ({ state: "completed", code: null } as const)
      : connectorSetupStepResult({
          state: unknown ? "unknown" : "refused",
          code: result.error,
          ...(attempt ? { connectorAttempt: attempt } : {}),
        });
    const failure = step.state === "completed" ? undefined : step.state;
    const idle = {
      credentials: "not-started",
      connection: "not-started",
    } as const;
    const stages = {
      discovery: idle,
      stop: idle,
      repair: {
        credentials: "not-started",
        connection: failure ?? "connected",
      },
      "saved-connection": {
        credentials: "not-started",
        connection: failure ?? "connected",
      },
      "saved-health": { credentials: "not-started", connection: "connected" },
      health: { credentials: "saved", connection: "connected" },
      "saved-complete": { credentials: "not-started", connection: "connected" },
      "credential-admission": {
        credentials: "not-started",
        connection: "not-started",
      },
      credentials: {
        credentials: failure ?? "saved",
        connection: source === "lost" ? "unknown" : "not-started",
      },
      "connection-admission": {
        credentials: "saved",
        connection: "not-started",
      },
      connection: {
        credentials: "saved",
        connection: failure ?? "connected",
      },
      complete: { credentials: "saved", connection: "connected" },
    } as const;
    const { credentials, connection } = stages[stoppedAt];
    const receipt: ConnectorSetupReceipt = {
      kind: "connector.save-and-connect",
      operationId: identity.operationId,
      buildId: identity.buildId,
      state: step.state,
      stoppedAt,
      credentials,
      connection,
      code: step.code,
      ...(source === "stop-settles" &&
      stoppedAt === "stop" &&
      step.state === "unknown"
        ? { stopSettles: true }
        : {}),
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

  /** Saves what was entered and connects, as one command of Go. */
  function saveAndConnect(
    command: SaveAndConnectCommand,
    /** What Go says it can still settle of the key, where it changed one. */
    recovered: (recovery: ComputerCustodyRecovery | null) => void,
    fixture?: string,
  ): Promise<ProductConfigurationResult> {
    const identity = {
      operationId: command.operationId,
      buildId: command.buildId,
    };
    if (occupied())
      return Promise.resolve(
        setupRefusal(identity, "CONNECTOR_ALREADY_RUNNING"),
      );
    return admitted((answered) =>
      inFlight(async () => {
        const link = ports.connection();
        if (!link) return setupRefusal(identity, "SETTINGS_UNAVAILABLE");
        const named = command.recovery;
        const reply = await link.connect({
          tunnelId: command.tunnelId,
          ...(command.runtimeKey ? { key: command.runtimeKey } : {}),
          revision: String(command.revision),
          computerId: command.computerId,
          ...(fixture === undefined ? {} : { fixture }),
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
        answered(reply);
        const { answer } = reply;
        if (
          answer &&
          command.runtimeKey &&
          !["discovery", "stop", "credential-admission"].includes(answer.step)
        )
          recovered(answer.recovery ?? null);
        if (!answer)
          // A snapshot cannot identify the writer of a key.
          return reply.status === "refused"
            ? setupRefusal(identity, "SETTINGS_UNAVAILABLE")
            : receipted(
                identity,
                ports.configurationFailure("CONNECTOR_SETUP_STEP_UNCONFIRMED"),
                command.runtimeKey ? "credentials" : "saved-connection",
                true,
                "lost",
              );
        if (answer.status === "done") {
          if (!answer.polling || !answer.checkedRuntime)
            return receipted(
              identity,
              ports.configurationFailure("CONNECTOR_SETUP_STEP_UNCONFIRMED"),
              command.runtimeKey ? "credentials" : "saved-connection",
              true,
              "lost",
            );
          return receipted(
            identity,
            checked(
              link,
              command,
              answer.polling,
              answer.checkedRuntime,
              answer.checkedComputer,
            ),
            command.runtimeKey ? "complete" : "saved-complete",
            false,
          );
        }
        const failure = codeOf(
          reply,
          "CONNECTOR_START_FAILED",
          "CONNECTOR_SETUP_STEP_UNCONFIRMED",
        );
        return receipted(
          identity,
          reopening(
            ports.configurationFailure(failure, attemptOf(answer.attempt)),
            answer.retryAtMillis,
          ),
          answer.step,
          reply.status === "unknown",
          answer.stopSettles ? "stop-settles" : undefined,
        );
      }),
    );
  }

  return Object.freeze({ start, stop, saveAndConnect, setupRefusal });
}

export type ConnectorCommands = ReturnType<typeof createConnectorCommands>;
