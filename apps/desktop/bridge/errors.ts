export class BridgeError extends Error {
  constructor(
    readonly state: "unavailable" | "unknown" | "refused" | "unsupported",
    readonly code: string,
  ) {
    super(code);
  }
}
// The original pure observation settled after its host budget. Discarding that
// result does not claim it was never evaluated, renew authority or permit replay.
export class PollingObservationExpiredError extends BridgeError {
  constructor() {
    super("refused", "connector_polling_expired");
  }
}
export class HealthObservationExpiredError extends BridgeError {
  constructor() {
    super("refused", "connector_health_expired");
  }
}
// A read of the tunnel's queue that was not answered in time. Only the read
// ended: its answer, when it comes, is still delivered.
export class ReadExpiredError extends BridgeError {
  constructor() {
    super("refused", "tunnel_read_expired");
  }
}
// A local refusal before stdin.write, not a remote outcome or a pipe error.
// Keep this distinct from an identically named provider/protocol failure.
export class RequestNotSentError extends BridgeError {
  constructor(
    code: "backpressure" | "request_deadline_expired" = "backpressure",
  ) {
    super(code === "backpressure" ? "unavailable" : "refused", code);
  }
}
// A request to the connector that never left this process: refused before a
// byte was written, or nothing to write to. Reads no getter of the error.
export function neverWritten(error: unknown): boolean {
  try {
    if (error instanceof RequestNotSentError) return true;
    if (!(error instanceof BridgeError)) return false;
    const own = (name: string) =>
      Object.getOwnPropertyDescriptor(error, name)?.value as unknown;
    return (
      own("code") === "connector_unavailable" && own("state") === "unavailable"
    );
  } catch {
    return false;
  }
}
// Nothing ran for a request that was refused here, or that no core was there to
// take.
export const notSent = (error: unknown): boolean =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError &&
    (error.state === "refused" ||
      error.code === "handshake_required" ||
      (error.state === "unavailable" && error.code === "backend_unavailable")));
