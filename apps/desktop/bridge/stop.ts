import { randomUUID } from "node:crypto";
import { BridgeError, type Client } from "./client.ts";
import { validate, type ComputerStopStatusResponse } from "./wire.ts";

// Trusted inherited Desktop-Go pipe only. Go owns the original stop and every
// phase of it; the desktop reads whether one is still pending after a restart.
export class OriginalStopBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  async status(): Promise<ComputerStopStatusResponse> {
    const id = randomUUID();
    const context = this.client.verifiedContext;
    const out = await this.client.request(
      "computer.stop.status",
      {},
      { id, timeoutMs: 5_000 },
    );
    if (
      !validate("Outcome", out) ||
      out.requestId !== id ||
      out.operationId !== undefined ||
      out.context.profileId !== context.profileId ||
      out.context.backendGeneration !== context.backendGeneration
    )
      throw new BridgeError("unknown", "computer_original_stop_crossed");
    if (out.status !== "ok")
      throw new BridgeError(
        out.status,
        out.code ?? "computer_original_stop_unavailable",
      );
    if (
      out.code !== undefined ||
      !validate("ComputerStopStatusResponse", out.data)
    )
      throw new BridgeError("unknown", "computer_original_stop_invalid");
    const value = out.data as unknown as ComputerStopStatusResponse;
    if (
      (value.pendingOperationId === undefined) !==
        (value.pendingPhase === undefined) ||
      (value.pendingOperationId !== undefined && !value.restricted) ||
      (value.restricted && value.pendingOperationId === undefined) ||
      (value.present === false && (value.restricted || value.entryCount !== 0))
    )
      throw new BridgeError("unknown", "computer_original_stop_status_crossed");
    return Object.freeze({ ...value });
  }
}
