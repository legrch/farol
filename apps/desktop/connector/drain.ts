import { withinQuitDeadline } from "../quit/drain";

export type ComputerConnectorDrainPorts = Readonly<{
  beginStop(): Promise<void>;
  startInFlight: Promise<void> | null;
  startDeadlineAt?: number | undefined;
  waitForMcpStop(): Promise<void>;
  stopConnector(): Promise<void>;
  withdrawOwner(): Promise<void>;
  confirmStop(): Promise<void>;
}>;

const stopFailureCodes = new Set([
  "COMPUTER_MCP_INSTANCE_CLEANUP_UNVERIFIED",
  "COMPUTER_MCP_SHELL_CLEANUP_UNVERIFIED",
  "COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED",
  "COMPUTER_MCP_LIFECYCLE_UNVERIFIED",
  "CONNECTOR_STOP_UNCONFIRMED",
]);

function classifiedStopFailure(error: unknown): unknown {
  try {
    if (!(error instanceof Error)) return error;
    // These local adapters historically throw a closed code as an Error message.
    // Read only an own data property; never call an exception getter or record
    // arbitrary exception text, stacks, paths or causes in Operations.
    const message = Object.getOwnPropertyDescriptor(error, "message");
    const code = message && "value" in message ? message.value : undefined;
    if (typeof code !== "string" || !stopFailureCodes.has(code)) return error;
    return Object.assign(new Error(code, { cause: error }), {
      state: "outcome_unknown" as const,
      code,
    });
  } catch {
    return error;
  }
}

export async function drainComputerConnector(
  ports: ComputerConnectorDrainPorts,
): Promise<void> {
  try {
    await drain(ports);
  } catch (error) {
    // Classification supplies diagnostics only, never a Stop acknowledgement.
    // Preserve unclassified exceptions and retain the original classified cause.
    throw classifiedStopFailure(error);
  }
}

const startSettled = (ports: ComputerConnectorDrainPorts) =>
  withinQuitDeadline(
    ports.startInFlight ?? Promise.resolve(),
    ports.startDeadlineAt,
    "CONNECTOR_STOP_UNCONFIRMED",
  );

// A Stop that could not be asked still ends what this desktop owns. Nothing
// here confirms it, and the failure that is told is the first one.
async function abandon(ports: ComputerConnectorDrainPorts): Promise<void> {
  await startSettled(ports).catch(() => undefined);
  await ports.stopConnector().catch(() => undefined);
  await ports.withdrawOwner().catch(() => undefined);
}

async function drain(ports: ComputerConnectorDrainPorts): Promise<void> {
  try {
    await ports.beginStop();
  } catch (error) {
    await abandon(ports);
    throw error;
  }
  try {
    await startSettled(ports);
    // A late admission/start reply cannot resume MCP cleanup after Quit has
    // handed its remaining budget to Go-core retirement.
    if (
      ports.startDeadlineAt !== undefined &&
      Date.now() >= ports.startDeadlineAt
    )
      throw new Error("CONNECTOR_STOP_UNCONFIRMED");
    try {
      await ports.waitForMcpStop();
    } finally {
      await ports.stopConnector();
    }
  } finally {
    // Withdraw the Go owner on every stop outcome. A failed MCP or connector
    // drain remains a failure.
    await ports.withdrawOwner();
  }
  await ports.confirmStop();
}
