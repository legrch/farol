/** Content-free terminal progress for the existing connector setup owners. */
export const connectorSetupCodes = [
  "TUNNEL_CLIENT_DISCOVERY_FAILED",
  "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
  "CONNECTOR_APP_VERIFICATION_NOT_READY",
  "CONNECTOR_TUNNEL_EXITED",
  "CONNECTOR_POLLING_EXPIRED",
  "SETTINGS_UNAVAILABLE",
  "SETTINGS_INPUT_INVALID",
  "SETTINGS_WRITE_FAILED",
  "SETTINGS_READ_FAILED",
  "SETTINGS_NOT_SAVED",
  "SETTINGS_CHANGE_NOT_SAVED",
  "SETTINGS_NOT_SAVED_KEY_SAVED",
  "SETTINGS_SAVED_ACCESS_UNPROVEN",
  "AUTHORITY_CHANGE_IN_PROGRESS",
  "AUTHORITY_STOP_UNFINISHED",
  "CONNECTOR_ALREADY_RUNNING",
  "CONNECTOR_STOP_REQUIRED",
  "CONNECTOR_STOP_UNCONFIRMED",
  "CONNECTOR_STOPPED_BY_OWNER",
  "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  "CONNECTOR_EARLIER_CLIENT_ENDING",
  "CONNECTOR_CONFIGURE_FAILED",
  "CONNECTOR_CREDENTIAL_REQUIRED",
  "CONNECTOR_CREDENTIAL_STORE_FAILED",
  "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
  "CONNECTOR_WORKSPACE_REQUIRED",
  "CONNECTOR_WORKSPACE_LIMIT",
  "CONNECTOR_DOCTOR_FAILED",
  "CONNECTOR_START_FAILED",
  "CONNECTOR_START_LIMIT",
  "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED",
  "CONNECTOR_RUNTIME_UNREACHABLE",
  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
  "COMPUTER_FENCE_UNHELD",
  "WORKSPACE_VERIFICATION_REQUIRED",
  "WORKSPACE_ROOT_CHANGED",
  "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
  "TUNNEL_CLIENT_INCOMPATIBLE",
  "TUNNEL_CLIENT_PROBE_FAILED",
  "TUNNEL_CLIENT_SELECTION_INVALID",
  "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
  "CONNECTOR_SETUP_BINDING_CHANGED",
  "CONNECTOR_RECOVERY_STALE",
  "CONNECTOR_SETUP_STEP_UNCONFIRMED",
] as const;
export type ConnectorSetupCode = (typeof connectorSetupCodes)[number];
export type ConnectorSetupStage =
  | "discovery"
  | "stop"
  | "saved-connection"
  | "repair"
  | "saved-health"
  | "health"
  | "saved-complete"
  | "credential-admission"
  | "credentials"
  | "connection-admission"
  | "connection"
  | "complete";
export type ConnectorSetupAttempt = Readonly<{
  method: "computer.connector.open";
  requestId: string;
  operationId: string;
  outcome: "known" | "unknown";
}>;
export type ConnectorSetupStepResult =
  | Readonly<{ state: "completed"; code: null }>
  | Readonly<{
      state: "refused" | "unknown";
      code: ConnectorSetupCode;
      connectorAttempt?: ConnectorSetupAttempt;
    }>;
export type ConnectorSetupIdentity = Readonly<{
  operationId: string;
  buildId: string;
}>;
export type ConnectorSetupReceipt = Readonly<{
  kind: "connector.save-and-connect";
  operationId: string;
  buildId: string;
  state: "completed" | "refused" | "unknown";
  stoppedAt: ConnectorSetupStage;
  stopSettles?: true;
  credentials: "not-started" | "saved" | "refused" | "unknown";
  connection: "not-started" | "connected" | "refused" | "unknown";
  code: ConnectorSetupCode | null;
  // Local tunnel readiness is not a receipt from external ChatGPT.
  externalVerification: "not-proven";
  connectorAttempt?: ConnectorSetupAttempt;
}>;

const codes = new Set<string>(connectorSetupCodes);
export const uncertainCodes = new Set<ConnectorSetupCode>([
  "SETTINGS_WRITE_FAILED",
  "CONNECTOR_STOP_UNCONFIRMED",
  "CONNECTOR_EARLIER_CLIENT_ENDING",
  "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
  "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  "CONNECTOR_SETUP_STEP_UNCONFIRMED",
]);
const uuid =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u;
const sha256 = /^[0-9a-f]{64}$/u;
const identifier = /^[!-~]{1,160}$/u;
const unconfirmed = (): ConnectorSetupStepResult => ({
  state: "unknown",
  code: "CONNECTOR_SETUP_STEP_UNCONFIRMED",
});

// Reject additional data instead of copying it into evidence. Do not read
// accessor properties; even a getter could expose a secret or mutate a value.
function record(value: unknown): Record<string, unknown> | null {
  if (value === null || typeof value !== "object" || Array.isArray(value))
    return null;
  const prototype = Object.getPrototypeOf(value);
  if (prototype !== Object.prototype && prototype !== null) return null;
  const output: Record<string, unknown> = Object.create(null);
  for (const key of Reflect.ownKeys(value)) {
    if (typeof key !== "string") return null;
    const property = Object.getOwnPropertyDescriptor(value, key);
    if (!property || !property.enumerable || !("value" in property))
      return null;
    output[key] = property.value;
  }
  return output;
}
function exactKeys(value: Record<string, unknown>, allowed: readonly string[]) {
  return Object.keys(value).every((key) => allowed.includes(key));
}
function attempt(value: unknown): ConnectorSetupAttempt | null {
  const item = record(value);
  if (
    !item ||
    Object.keys(item).length !== 4 ||
    !exactKeys(item, ["method", "requestId", "operationId", "outcome"]) ||
    item.method !== "computer.connector.open" ||
    typeof item.requestId !== "string" ||
    !identifier.test(item.requestId) ||
    typeof item.operationId !== "string" ||
    !identifier.test(item.operationId) ||
    (item.outcome !== "known" && item.outcome !== "unknown")
  )
    return null;
  return Object.freeze({
    method: item.method,
    requestId: item.requestId,
    operationId: item.operationId,
    outcome: item.outcome,
  });
}

/** Normalize only validated host step classifications, never raw thrown errors. */
function parseStepResult(value: unknown): ConnectorSetupStepResult | null {
  try {
    const item = record(value);
    if (!item || !exactKeys(item, ["state", "code", "connectorAttempt"]))
      return null;
    if (item.state === "completed") {
      return item.code === null && Object.keys(item).length === 2
        ? Object.freeze({ state: "completed", code: null })
        : null;
    }
    if (
      (item.state !== "refused" && item.state !== "unknown") ||
      typeof item.code !== "string" ||
      !codes.has(item.code)
    )
      return null;
    const original = Object.hasOwn(item, "connectorAttempt")
      ? attempt(item.connectorAttempt)
      : undefined;
    if (original === null) return null;
    const code = item.code as ConnectorSetupCode;
    return Object.freeze({
      state:
        item.state === "unknown" ||
        uncertainCodes.has(code) ||
        original?.outcome === "unknown"
          ? "unknown"
          : "refused",
      code,
      ...(original ? { connectorAttempt: original } : {}),
    });
  } catch {
    return null;
  }
}

/** Normalize unknown/malformed replies conservatively without exposing them. */
export function connectorSetupStepResult(
  value: unknown,
): ConnectorSetupStepResult {
  return parseStepResult(value) ?? unconfirmed();
}

// Validate the reported effects independently. The boundary cannot supply a
// missing effect or turn a local health check into proof of external access.
export function validSetupEffects(
  stage: string,
  state: ConnectorSetupReceipt["state"],
  credentials: string,
  connection: string,
): boolean {
  const complete = stage === "complete" || stage === "saved-complete";
  if (complete !== (state === "completed")) return false;
  const wrote = credentials === "saved";
  const running = connection === "connected";
  const starting =
    stage === "connection" ||
    stage === "saved-connection" ||
    stage === "repair";
  if (running !== (complete || stage === "health" || stage === "saved-health"))
    return false;
  if (
    starting ? connection !== state : !running && connection !== "not-started"
  )
    return false;
  if (stage === "credentials") return credentials === state;
  if (!wrote && credentials !== "not-started") return false;
  if (running || starting)
    return (
      wrote ===
      (stage === "connection" || stage === "health" || stage === "complete")
    );
  return wrote
    ? stage === "connection-admission"
    : ["credential-admission", "discovery", "stop"].includes(stage);
}

/** Strict readback of THIS protocol; additional receipt fields are refused. */
export function readConnectorSetupReceipt(
  value: unknown,
): ConnectorSetupReceipt | null {
  try {
    const item = record(value);
    if (
      !item ||
      !exactKeys(item, [
        "kind",
        "operationId",
        "buildId",
        "state",
        "stoppedAt",
        "stopSettles",
        "credentials",
        "connection",
        "code",
        "externalVerification",
        "connectorAttempt",
      ]) ||
      Object.keys(item).length < 9 ||
      item.kind !== "connector.save-and-connect" ||
      typeof item.operationId !== "string" ||
      !uuid.test(item.operationId) ||
      typeof item.buildId !== "string" ||
      !sha256.test(item.buildId) ||
      item.externalVerification !== "not-proven" ||
      typeof item.credentials !== "string" ||
      typeof item.connection !== "string" ||
      typeof item.stoppedAt !== "string"
    )
      return null;
    const normalized = parseStepResult({
      state: item.state,
      code: item.code,
      ...(Object.hasOwn(item, "connectorAttempt")
        ? { connectorAttempt: item.connectorAttempt }
        : {}),
    });
    // Readback validates a receipt; it must not silently repair a false state.
    if (
      !normalized ||
      normalized.state !== item.state ||
      normalized.code !== item.code
    )
      return null;
    const { stoppedAt, credentials, connection } = item;
    // A missing answer can hide both writes. It cannot name a start attempt.
    const lost =
      stoppedAt === "credentials" &&
      normalized.state === "unknown" &&
      normalized.code === "CONNECTOR_SETUP_STEP_UNCONFIRMED" &&
      credentials === "unknown" &&
      connection === "unknown";
    if (
      !lost &&
      !validSetupEffects(stoppedAt, normalized.state, credentials, connection)
    )
      return null;
    if (
      Object.hasOwn(item, "stopSettles") &&
      (item.stopSettles !== true ||
        item.stoppedAt !== "stop" ||
        normalized.state !== "unknown")
    )
      return null;
    if (
      "connectorAttempt" in normalized &&
      item.stoppedAt !== "connection" &&
      item.stoppedAt !== "saved-connection" &&
      item.stoppedAt !== "repair"
    )
      return null;
    return Object.freeze({
      kind: item.kind,
      operationId: item.operationId,
      buildId: item.buildId,
      state: normalized.state,
      stoppedAt: item.stoppedAt as ConnectorSetupStage,
      ...(item.stopSettles === true ? { stopSettles: true as const } : {}),
      credentials: item.credentials as ConnectorSetupReceipt["credentials"],
      connection: item.connection as ConnectorSetupReceipt["connection"],
      code: normalized.code,
      externalVerification: "not-proven",
      ...("connectorAttempt" in normalized && normalized.connectorAttempt
        ? { connectorAttempt: normalized.connectorAttempt }
        : {}),
    });
  } catch {
    return null;
  }
}
