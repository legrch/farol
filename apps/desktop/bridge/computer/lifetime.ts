import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { BridgeError, RequestNotSentError } from "../errors.ts";
import { validate, type ComputerLaunchState } from "../wire.ts";

// The transport to Go's owner of the Computer launch root. Go decides what each
// call does; here a call was done, or it fails with how it was answered.

/**
 * A call that was not done, by its code: refused, unavailable or unknown as the
 * core answered it, or unsent when the core provably never took it.
 */
export class LifetimeFailure extends Error {
  constructor(
    readonly answer: "refused" | "unavailable" | "unknown" | "unsent",
    code: string,
  ) {
    super(code);
  }
}

/** The core did not answer: what it did with the call is unknown. */
export class LifetimeUnanswered extends LifetimeFailure {
  constructor(code: string) {
    super("unknown", code);
  }
}

// Losing an effect ends the client (client.ts), so a call is given its time.
const timeoutMillis = 15_000;
// Calls the client may make without an answer having taken them.
const neverSent: readonly string[] = [
  "reserved_request_id",
  "duplicate_request_id",
  "invalid_deadline",
  "invalid_request",
  "oversized_request",
  "backpressure",
];

export class LifetimeBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  async observe(): Promise<ComputerLaunchState> {
    const state = await this.call("computer.launch.observe");
    if (!validate("ComputerLaunchState", state))
      throw new LifetimeUnanswered("COMPUTER_MCP_LIFECYCLE_UNCONFIRMED");
    return state as ComputerLaunchState;
  }
  /** Takes the execution fence alone, until released or this desktop is gone. */
  async drain(): Promise<void> {
    await this.effect("computer.launch.drain");
  }
  async release(): Promise<void> {
    await this.effect("computer.launch.release");
  }

  private async effect(method: string): Promise<void> {
    await this.call(method, randomUUID());
  }

  private async call(method: string, operationId?: string): Promise<unknown> {
    const id = randomUUID();
    try {
      // A lost core refuses here, before anything is written.
      void this.client.verifiedContext;
    } catch {
      throw new LifetimeUnanswered("COMPUTER_MCP_LIFECYCLE_UNAVAILABLE");
    }
    let outcome;
    try {
      outcome = await this.client.request(
        method,
        {},
        {
          id,
          ...(operationId === undefined ? {} : { operationId }),
          timeoutMs: timeoutMillis,
        },
      );
    } catch (error) {
      if (
        error instanceof RequestNotSentError ||
        (error instanceof BridgeError && neverSent.includes(error.code))
      )
        throw new LifetimeFailure("unsent", error.code);
      throw new LifetimeUnanswered("COMPUTER_MCP_LIFECYCLE_UNCONFIRMED");
    }
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== operationId
    )
      throw new LifetimeUnanswered("COMPUTER_MCP_LIFECYCLE_UNCONFIRMED");
    if (outcome.status !== "ok")
      throw new LifetimeFailure(
        outcome.code === "handler_backpressure"
          ? "unsent"
          : outcome.status === "unsupported"
            ? "refused"
            : outcome.status,
        outcome.code ?? "COMPUTER_MCP_LIFECYCLE_UNCONFIRMED",
      );
    return outcome.data;
  }
}
