import { randomUUID } from "node:crypto";
import { BridgeError, RequestNotSentError, type Client } from "./client.ts";
import {
  validate,
  type ComputerTunnelConfigure,
  type ComputerTunnelDoctor,
  type ComputerTunnelJob,
  type ComputerTunnelObservation,
  type ComputerTunnelObserve,
  type ComputerTunnelProbe,
  type ComputerTunnelStart,
  type Json,
  type Outcome,
} from "./wire.ts";

// The transport to Go's tunnel owner. It carries one call and says which of
// three things came of it. Go decides what each call does; nothing here reads a
// state, judges one or runs a call a second time once it may have run.

/**
 * `refused` says that the call never ran. `unknown` says that it may have: the
 * answer was lost, and the caller must not ask again.
 */
export type TunnelSubmission =
  | Readonly<{ status: "done"; job: string }>
  | Readonly<{ status: "refused" | "unknown"; code: string }>;

/** Whether the caller still admits the effect. Asked right before each try. */
export type Admission = () => boolean;

// Calls the client may make without an answer having taken them.
const neverSent: readonly string[] = [
  "reserved_request_id",
  "duplicate_request_id",
  "invalid_deadline",
  "invalid_request",
  "oversized_request",
];
// The transport's words for a call it had no room to run, and the pauses before
// that call is asked again: five tries in under two seconds.
const busy: readonly string[] = ["backpressure", "handler_backpressure"];
const pausesMillis = [100, 200, 400, 800];
// A timeout ends the whole client, so a call is given its time.
const timeoutMillis = 10_000;

export class TunnelBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
    private readonly pause = (millis: number) =>
      new Promise<void>((resolve) => setTimeout(resolve, millis)),
  ) {}

  configure(body: ComputerTunnelConfigure, admitted?: Admission) {
    return this.submit(
      "computer.tunnel.configure",
      "ComputerTunnelConfigure",
      body as unknown as Json,
      true,
      admitted,
    );
  }
  doctor(body: ComputerTunnelDoctor) {
    return this.submit(
      "computer.tunnel.doctor",
      "ComputerTunnelDoctor",
      body as unknown as Json,
      false,
    );
  }
  start(body: ComputerTunnelStart, admitted?: Admission) {
    return this.submit(
      "computer.tunnel.start",
      "ComputerTunnelStart",
      body as unknown as Json,
      true,
      admitted,
    );
  }
  /** The final yes for a job that Go has prepared and asked about. */
  admit(body: ComputerTunnelJob, admitted: Admission) {
    return this.submit(
      "computer.tunnel.admit",
      "ComputerTunnelJob",
      body as unknown as Json,
      true,
      admitted,
    );
  }
  stop() {
    return this.submit("computer.tunnel.stop", "Empty", {}, true);
  }
  /** Says that one job is no longer admitted. It stops nothing. */
  withdraw(body: ComputerTunnelJob) {
    return this.submit(
      "computer.tunnel.withdraw",
      "ComputerTunnelJob",
      body as unknown as Json,
      true,
    );
  }
  probe(body: ComputerTunnelProbe) {
    return this.submit(
      "computer.tunnel.probe",
      "ComputerTunnelProbe",
      body as unknown as Json,
      false,
    );
  }

  /**
   * One read. A failure throws and says nothing about the tunnel. A read that
   * expires throws alone, and its answer goes to `late` when it comes: it may
   * carry the end of a job.
   */
  async observe(
    body: ComputerTunnelObserve,
    late?: (observation: ComputerTunnelObservation) => void,
  ): Promise<ComputerTunnelObservation> {
    const id = randomUUID();
    const outcome = await this.client.request(
      "computer.tunnel.observe",
      body as unknown as Json,
      {
        id,
        timeoutMs: timeoutMillis,
        ...(late
          ? {
              late: (answer: Outcome) => {
                if (answer.requestId === id) late(this.observed(answer));
              },
            }
          : {}),
      },
    );
    if (!validate("Outcome", outcome) || outcome.requestId !== id)
      throw new BridgeError("unknown", "tunnel_response_invalid");
    return this.observed(outcome);
  }

  private observed(outcome: Outcome): ComputerTunnelObservation {
    if (outcome.status !== "ok")
      throw new BridgeError(
        outcome.status,
        outcome.code ?? "tunnel_unavailable",
      );
    if (!validate("ComputerTunnelObservation", outcome.data))
      throw new BridgeError("unknown", "tunnel_response_invalid");
    return outcome.data as unknown as ComputerTunnelObservation;
  }

  private async submit(
    method: string,
    shape: string,
    body: Json,
    effect: boolean,
    admitted?: Admission,
  ): Promise<TunnelSubmission> {
    if (!validate(shape, body))
      return { status: "refused", code: "invalid_request" };
    // Every try is the same operation: a refused one ran nothing.
    const operationId = effect ? randomUUID() : undefined;
    for (let attempt = 0; ; attempt++) {
      // Nothing is awaited between this question and the write.
      if (admitted && !admitted())
        return { status: "refused", code: "CONNECTOR_ADMISSION_WITHDRAWN" };
      const answer = await this.once(method, body, operationId);
      const wait = pausesMillis[attempt];
      if (
        answer.status !== "refused" ||
        wait === undefined ||
        !busy.includes(answer.code)
      )
        return answer;
      await this.pause(wait);
    }
  }

  private async once(
    method: string,
    body: Json,
    operationId: string | undefined,
  ): Promise<TunnelSubmission> {
    const id = randomUUID();
    let outcome;
    try {
      // A lost core refuses here, before anything is written.
      void this.client.verifiedContext;
    } catch (error) {
      return {
        status: "refused",
        code: error instanceof BridgeError ? error.code : "backend_unavailable",
      };
    }
    try {
      outcome = await this.client.request(method, body, {
        id,
        ...(operationId === undefined ? {} : { operationId }),
        timeoutMs: timeoutMillis,
      });
    } catch (error) {
      if (!(error instanceof BridgeError))
        return { status: "unknown", code: "tunnel_request_failed" };
      return error instanceof RequestNotSentError ||
        neverSent.includes(error.code) ||
        error.state !== "unknown"
        ? { status: "refused", code: error.code }
        : { status: "unknown", code: error.code };
    }
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== operationId
    )
      return { status: "unknown", code: "tunnel_response_invalid" };
    if (outcome.status === "refused" || outcome.status === "unavailable")
      return {
        status: "refused",
        code: outcome.code ?? "tunnel_unavailable",
      };
    if (outcome.status !== "ok" || !validate("ComputerTunnelJob", outcome.data))
      return {
        status: "unknown",
        code: outcome.code ?? "tunnel_response_invalid",
      };
    return {
      status: "done",
      job: (outcome.data as unknown as ComputerTunnelJob).job,
    };
  }
}
