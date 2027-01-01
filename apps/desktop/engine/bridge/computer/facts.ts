import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { BridgeError, RequestNotSentError } from "../errors.ts";
import {
  validate,
  type ComputerDesktopEnterRequest,
  type ComputerDesktopEnterResponse,
  type ComputerDesktopFactsRequest,
  type ComputerDesktopFactsResponse,
  type Json,
} from "../wire.ts";

// The transport of the facts that only the desktop knows. Go decides what they
// close; here a call was answered, or it says how it was not. Nothing is sent
// again: only a call that provably never left may be, by its caller.

export type FactsLoss =
  /** It never reached the core, which still runs: it may be asked again. */
  | "unsent"
  /** The core refused the request itself: nothing was done. */
  | "refused"
  /** What the core did with it is not known, or the core is gone. */
  | "unknown";

export type EntryKind = ComputerDesktopEnterRequest["kind"];

// The core serves the three in the order they were sent, behind other short
// calls. A timeout ends the whole client.
const timeoutMillis = 15_000;

export class DesktopFactsBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  /** Pushes the whole of what the desktop knows. `older` changed nothing. */
  async push(
    facts: ComputerDesktopFactsRequest,
  ): Promise<"applied" | "older" | FactsLoss> {
    const reply = await this.call<ComputerDesktopFactsResponse>(
      "computer.desktop.facts",
      facts as unknown as Json,
      "ComputerDesktopFactsRequest",
      "ComputerDesktopFactsResponse",
    );
    if (typeof reply === "string") return reply;
    return reply.applied ? "applied" : "older";
  }

  /** Begins one task or edit under the desktop's own operation. */
  async enter(
    kind: EntryKind,
    operationId: string,
  ): Promise<ComputerDesktopEnterResponse["admission"] | FactsLoss> {
    const reply = await this.call<ComputerDesktopEnterResponse>(
      "computer.desktop.enter",
      { kind, operationId },
      "ComputerDesktopEnterRequest",
      "ComputerDesktopEnterResponse",
    );
    return typeof reply === "string" ? reply : reply.admission;
  }

  /** Ends it. One that is not entered is no error. */
  async leave(operationId: string): Promise<"left" | FactsLoss> {
    const reply = await this.call(
      "computer.desktop.leave",
      { operationId },
      "ComputerDesktopLeaveRequest",
      "Empty",
    );
    return typeof reply === "string" ? reply : "left";
  }

  private async call<T extends object>(
    method: string,
    body: Json,
    shape: string,
    answer: string,
  ): Promise<T | FactsLoss> {
    if (!validate(shape, body)) return "refused";
    const id = randomUUID();
    const operationId = randomUUID();
    try {
      const context = this.client.verifiedContext;
      const outcome = await this.client.request(method, body, {
        id,
        operationId,
        timeoutMs: timeoutMillis,
      });
      if (
        !validate("Outcome", outcome) ||
        outcome.requestId !== id ||
        outcome.operationId !== operationId ||
        outcome.context.profileId !== context.profileId ||
        outcome.context.backendGeneration !== context.backendGeneration
      )
        return "unknown";
      if (outcome.status === "refused") return "refused";
      if (outcome.code === "handler_backpressure") return "unsent";
      if (outcome.status !== "ok" || !validate(answer, outcome.data))
        return "unknown";
      return outcome.data as unknown as T;
    } catch (error) {
      if (error instanceof RequestNotSentError) return "unsent";
      return error instanceof BridgeError && error.state === "refused"
        ? "refused"
        : "unknown";
    }
  }
}
