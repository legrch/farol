import { createHash, randomUUID } from "node:crypto";
import { behindSaveMillis } from "../call.ts";
import type { Client } from "../client.ts";
import { BridgeError } from "../errors.ts";
import {
  validate,
  type Json,
  type ComputerCheckClaimRequest,
  type ComputerCheckClaimResponse,
  type ComputerCheckPrepareRequest,
  type ComputerCheckPrepareResponse,
  type ComputerCheckAdvanceRequest,
  type ComputerCheckAdvanceResponse,
  type ComputerCheckObserveResponse,
} from "../wire.ts";

// A trusted Desktop-to-Go pipe, never a renderer-selected authority. The
// original UUID survives all short RPCs; each phase RPC has a separate effect
// ID. Unknown replies are observation-only and never trigger a new Send.
export class ConnectionCheckBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  private async call<T>(
    method:
      | "computer.check.claim"
      | "computer.check.prepare"
      | "computer.check.advance"
      | "computer.check.observe",
    body: Json,
    responseName: string,
    operationId?: string,
    timeoutMs = 8_000,
  ): Promise<T> {
    const requestId = randomUUID();
    const context = this.client.verifiedContext;
    const outcome = await this.client.request(method, body, {
      id: requestId,
      ...(operationId === undefined ? {} : { operationId }),
      timeoutMs,
    });
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== requestId ||
      outcome.operationId !== operationId ||
      outcome.context.profileId !== context.profileId ||
      outcome.context.backendGeneration !== context.backendGeneration
    )
      throw new BridgeError("unknown", "connection_check_crossed_reply");
    if (outcome.status !== "ok")
      throw new BridgeError(
        outcome.status,
        outcome.code ?? "connection_check_unavailable",
      );
    if (outcome.code !== undefined || !validate(responseName, outcome.data))
      throw new BridgeError("unknown", "connection_check_invalid_reply");
    return outcome.data as T;
  }

  async claim(
    input: ComputerCheckClaimRequest,
  ): Promise<ComputerCheckClaimResponse> {
    if (!validate("ComputerCheckClaimRequest", input))
      throw new BridgeError("refused", "connection_check_invalid_claim");
    const value = await this.call<ComputerCheckClaimResponse>(
      "computer.check.claim",
      input as unknown as Json,
      "ComputerCheckClaimResponse",
      input.operationId,
    );
    if (
      value.operationId !== input.operationId ||
      (value.first && value.phase !== "claimed")
    )
      throw new BridgeError("unknown", "connection_check_claim_crossed");
    return Object.freeze({ ...value });
  }

  async prepare(
    input: ComputerCheckPrepareRequest,
  ): Promise<ComputerCheckPrepareResponse> {
    if (!validate("ComputerCheckPrepareRequest", input))
      throw new BridgeError("refused", "connection_check_invalid_scope");
    const value = await this.call<ComputerCheckPrepareResponse>(
      "computer.check.prepare",
      input as unknown as Json,
      "ComputerCheckPrepareResponse",
      randomUUID(),
    );
    if (
      value.operationId !== input.operationId ||
      value.phase !== "prepared" ||
      value.mode !== input.mode ||
      value.documentDigest !== input.documentDigest ||
      (value.mode === "status") !== (value.checkId !== undefined) ||
      createHash("sha256").update(value.prompt).digest("hex") !==
        value.promptDigest
    )
      throw new BridgeError("unknown", "connection_check_prepared_crossed");
    return Object.freeze({ ...value });
  }

  async advance(
    input: ComputerCheckAdvanceRequest,
  ): Promise<ComputerCheckAdvanceResponse> {
    if (!validate("ComputerCheckAdvanceRequest", input))
      throw new BridgeError("refused", "connection_check_invalid_phase");
    const value = await this.call<ComputerCheckAdvanceResponse>(
      "computer.check.advance",
      input as unknown as Json,
      "ComputerCheckAdvanceResponse",
      randomUUID(),
    );
    if (
      value.operationId !== input.operationId ||
      (input.stage === "report") !== !!input.page ||
      (input.stage === "report") !== !!value.outcome ||
      (value.outcome === "refused" &&
        (value.phase !== "refused_before_send" ||
          !value.code ||
          value.code === "CONNECTION_CHECK_OUTCOME_UNKNOWN")) ||
      (value.outcome === "unknown" &&
        value.code !== "CONNECTION_CHECK_OUTCOME_UNKNOWN") ||
      (value.outcome !== "unknown" &&
        value.outcome !== "refused" &&
        value.code !== undefined) ||
      (input.stage === "dispatch" &&
        (value.phase !== "dispatch_intent" || value.sendAuthorized !== true)) ||
      (input.stage !== "dispatch" && value.sendAuthorized !== false) ||
      (input.stage === "refuse" && value.phase !== "refused_before_send") ||
      // A receipt can verify the check while its Send is being recorded.
      (input.stage === "sent" &&
        value.phase !== "send_acknowledged" &&
        value.phase !== "verified")
    )
      throw new BridgeError("unknown", "connection_check_phase_crossed");
    return Object.freeze({ ...value });
  }

  async observe(
    operationId: string,
    replay = false,
  ): Promise<ComputerCheckObserveResponse> {
    const input = { operationId, ...(replay ? { replay } : {}) };
    if (!validate("ComputerCheckObserveRequest", input))
      throw new BridgeError("refused", "connection_check_invalid_observation");
    const value = await this.call<ComputerCheckObserveResponse>(
      "computer.check.observe",
      input,
      "ComputerCheckObserveResponse",
      undefined,
      behindSaveMillis,
    );
    if (
      (value.outcome === "verified" &&
        (value.phase !== "verified" ||
          value.settling ||
          (!replay &&
            value.attachment !== "recorded" &&
            value.attachment !== "unverified"))) ||
      (value.outcome === "refused" &&
        (!replay ||
          value.phase !== "refused_before_send" ||
          value.code !== "CONNECTION_CHECK_BLOCKED")) ||
      (value.outcome === "observe" && (replay || !value.settling)) ||
      (value.outcome === "unknown" &&
        (value.code !==
          (value.attachment === "unsaved"
            ? "SETTINGS_WRITE_FAILED"
            : "CONNECTION_CHECK_OUTCOME_UNKNOWN") ||
          (value.attachment !== undefined &&
            (replay ||
              (value.attachment !== "unsaved" &&
                value.attachment !== "changed"))))) ||
      (value.outcome !== "refused" &&
        value.outcome !== "unknown" &&
        value.code !== undefined) ||
      value.operationId !== operationId ||
      value.delivery !== "not_recorded" ||
      (value.phase === "verified") !== (value.receiptDigest !== undefined) ||
      (value.phase === "claimed" && value.mode !== undefined) ||
      (value.phase !== "claimed" &&
        value.phase !== "refused_before_send" &&
        value.mode === undefined) ||
      (value.attachment !== undefined &&
        (value.phase !== "verified" || value.settling)) ||
      (value.settling &&
        (value.phase === "claimed" ||
          value.phase === "prepared" ||
          value.phase === "refused_before_send"))
    )
      throw new BridgeError("unknown", "connection_check_observation_crossed");
    return Object.freeze({ ...value });
  }
}
