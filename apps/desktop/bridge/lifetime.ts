import { randomUUID } from "node:crypto";
import { BridgeError, RequestNotSentError, type Client } from "./client.ts";
import {
  validate,
  type ComputerLaunchState,
  type ComputerReceiptProof,
  type Json,
} from "./wire.ts";

// The transport to Go's owner of the Computer launch root. Go decides what each
// call does; here a call was done, or it fails with how it was answered.

/**
 * Which Stop of which owner: a preparation and a confirmation carry the one
 * the desktop saw last, and the core refuses any but its current one.
 */
export type LaunchRevision = Readonly<{
  lifecycleId: string;
  stopRevision: string;
}>;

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

// A timeout ends the whole client, and Go holds a wait or a confirmation for
// five seconds, so a call is given its time.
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

// Only the two fields: what carries a revision may hold more.
const carried = ({ lifecycleId, stopRevision }: LaunchRevision) => ({
  lifecycleId,
  stopRevision,
});

export class LifetimeBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  /** Admits the members of one new launch contract and revokes every other. */
  async prepare(digest: string, seen: LaunchRevision): Promise<void> {
    await this.effect("computer.launch.prepare", { digest, ...carried(seen) });
  }
  /** Closes admission: a Stop is asked, not yet proven. */
  async stop(): Promise<LaunchRevision> {
    return this.shaped<LaunchRevision>(
      "ComputerLaunchRevision",
      await this.effect("computer.launch.stop"),
    );
  }
  /** Holds until no member lives. */
  async wait(): Promise<void> {
    await this.read("computer.launch.wait");
  }
  /** The final proof of a Stop. */
  async confirm(seen: LaunchRevision): Promise<void> {
    await this.effect("computer.launch.confirm", carried(seen));
  }
  async observe(): Promise<ComputerLaunchState> {
    return this.shaped<ComputerLaunchState>(
      "ComputerLaunchState",
      await this.read("computer.launch.observe"),
    );
  }
  /** Takes the execution fence alone, until released or this desktop is gone. */
  async drain(): Promise<void> {
    await this.effect("computer.launch.drain");
  }
  async release(): Promise<void> {
    await this.effect("computer.launch.release");
  }
  async clearReceipt(): Promise<void> {
    await this.effect("computer.receipt.clear");
  }
  async confirmReceipt(
    parentOperationId: string,
    effectId: string,
  ): Promise<ComputerReceiptProof> {
    return this.shaped<ComputerReceiptProof>(
      "ComputerReceiptProof",
      await this.effect("computer.receipt.confirm", {
        parentOperationId,
        effectId,
      }),
    );
  }

  private effect(method: string, body: Json = {}) {
    return this.call(method, body, randomUUID());
  }
  private read(method: string) {
    return this.call(method, {});
  }
  private shaped<T>(shape: string, data: unknown): T {
    if (!validate(shape, data))
      throw new LifetimeUnanswered("COMPUTER_MCP_LIFECYCLE_UNCONFIRMED");
    return data as T;
  }

  private async call(
    method: string,
    body: Json,
    operationId?: string,
  ): Promise<unknown> {
    const id = randomUUID();
    try {
      // A lost core refuses here, before anything is written.
      void this.client.verifiedContext;
    } catch {
      throw new LifetimeUnanswered("COMPUTER_MCP_LIFECYCLE_UNAVAILABLE");
    }
    let outcome;
    try {
      outcome = await this.client.request(method, body, {
        id,
        ...(operationId === undefined ? {} : { operationId }),
        timeoutMs: timeoutMillis,
      });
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
