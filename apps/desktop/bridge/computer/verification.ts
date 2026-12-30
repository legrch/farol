import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { BridgeError } from "../errors.ts";
import {
  validate,
  type ComputerConnectorBinding,
  type ComputerConnectorVerificationState,
  type Json,
} from "../wire.ts";

// Wire codec only, of the one status observation of a connector session. Go
// decides what such a call records; nothing here grants or proves access.
export class ConnectorVerificationBridge {
  private readonly binding;
  constructor(
    private readonly client: Pick<Client, "request">,
    binding: Readonly<ComputerConnectorBinding>,
  ) {
    if (!validate("ComputerConnectorBinding", binding))
      throw new BridgeError("refused", "invalid_connector_verification");
    this.binding = Object.freeze({ ...binding });
  }
  async observe(): Promise<ComputerConnectorVerificationState> {
    const id = randomUUID();
    // No deadline of its own: the connector's stream knows how long Go may take.
    const out = await this.client.request(
      "computer.connector.verification",
      { binding: this.binding } as unknown as Json,
      { id },
    );
    if (
      !validate("Outcome", out) ||
      out.requestId !== id ||
      out.operationId !== undefined ||
      out.context.profileId !== this.binding.profileId ||
      out.context.backendGeneration !== this.binding.backendGeneration
    )
      throw new BridgeError("unknown", "crossed_connector_verification");
    if (out.status !== "ok")
      throw new BridgeError(
        out.status,
        out.code ?? "connector_verification_unavailable",
      );
    if (
      out.code !== undefined ||
      !validate("ComputerConnectorVerificationState", out.data)
    )
      throw new BridgeError("unknown", "invalid_connector_verification");
    const state = out.data as unknown as ComputerConnectorVerificationState;
    if (
      Object.entries(this.binding).some(
        ([key, value]) =>
          state.binding[key as keyof typeof state.binding] !== value,
      )
    )
      throw new BridgeError("unknown", "crossed_connector_verification");
    return Object.freeze({
      ...state,
      binding: Object.freeze({ ...state.binding }),
    });
  }
}
