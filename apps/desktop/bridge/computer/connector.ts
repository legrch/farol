import type {
  ComputerConnectorBinding,
  ComputerConnectorHealthRequest,
  ComputerConnectorHealthSnapshot,
  ComputerConnectorHealthState,
  ComputerConnectorSession,
} from "../wire.ts";
import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { BridgeError } from "../errors.ts";
import { ConnectorVerificationBridge } from "./verification.ts";
import {
  validate,
  type Context,
  type Json,
  type ComputerConnectorPollingSamples,
  type ComputerConnectorPollingState,
} from "../wire.ts";

// Inherited host pipe only. The connector's owner in Go opens and closes the
// session; this adapter reads the one that owner shows and answers nothing of
// a session that moved on while it was read. No recovery and no replay.
export class ConnectorHostBridge {
  constructor(
    private readonly client: Pick<Client, "request">,
    private readonly context: Context,
    private readonly buildId: string,
    // The session as Go's newest observation shows it.
    private readonly session: () =>
      Readonly<ComputerConnectorSession> | undefined,
  ) {
    if (!validate("Context", context) || !validate("text", buildId))
      throw new BridgeError("refused", "invalid_connector_host");
    this.context = Object.freeze({ ...context });
  }
  async observeHealth(
    expectedInstanceId: string,
    snapshot?: ComputerConnectorHealthSnapshot,
  ): Promise<ComputerConnectorHealthState> {
    const original = this.currentBinding;
    if (!original)
      throw new BridgeError("unavailable", "connector_health_unavailable");
    // A detached validated copy prevents caller mutation during the request.
    const body: unknown = JSON.parse(
      JSON.stringify({
        binding: original,
        expectedInstanceId,
        ...(snapshot === undefined ? {} : { snapshot }),
      }),
    );
    if (!validate("ComputerConnectorHealthRequest", body))
      throw new BridgeError("refused", "invalid_connector_health");
    const query = body as ComputerConnectorHealthRequest;
    const id = randomUUID();
    const outcome = await this.client.request(
      "computer.connector.health",
      body as Json,
      { id, timeoutMs: 5000 },
    );
    if (this.currentBinding !== original)
      throw new BridgeError("unavailable", "connector_health_unavailable");
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== undefined ||
      outcome.context.profileId !== this.context.profileId ||
      outcome.context.backendGeneration !== this.context.backendGeneration
    )
      throw new BridgeError("unknown", "crossed_connector_health");
    if (outcome.status !== "ok")
      throw new BridgeError(outcome.status, "connector_health_unavailable");
    if (
      outcome.code !== undefined ||
      !validate("ComputerConnectorHealthState", outcome.data)
    )
      throw new BridgeError("unknown", "invalid_connector_health");
    const value = outcome.data as unknown as ComputerConnectorHealthState;
    if (
      Object.entries(original).some(
        ([key, field]) =>
          value.binding[key as keyof typeof value.binding] !== field,
      ) ||
      value.expectedInstanceId !== query.expectedInstanceId ||
      value.sampleAtMillis !== query.snapshot?.snapshotAtMillis
    )
      throw new BridgeError("unknown", "crossed_connector_health");
    return Object.freeze({
      ...value,
      binding: Object.freeze({ ...value.binding }),
    });
  }

  async observePolling(
    samples: ComputerConnectorPollingSamples,
  ): Promise<ComputerConnectorPollingState> {
    const original = this.currentBinding;
    if (!original || !validate("ComputerConnectorPollingSamples", samples))
      throw new BridgeError("unavailable", "connector_polling_unavailable");
    const id = randomUUID();
    const body = {
      binding: original,
      samples: { ...samples },
    };
    const outcome = await this.client.request(
      "computer.connector.polling",
      body as unknown as Json,
      { id, timeoutMs: 5000 },
    );
    if (this.currentBinding !== original)
      throw new BridgeError("unavailable", "connector_polling_unavailable");
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== undefined ||
      outcome.context.profileId !== this.context.profileId ||
      outcome.context.backendGeneration !== this.context.backendGeneration
    )
      throw new BridgeError("unknown", "crossed_connector_polling");
    if (outcome.status !== "ok")
      throw new BridgeError(outcome.status, "connector_polling_unavailable");
    if (
      outcome.code !== undefined ||
      !validate("ComputerConnectorPollingState", outcome.data)
    )
      throw new BridgeError("unknown", "invalid_connector_polling");
    const value = outcome.data as unknown as ComputerConnectorPollingState;
    if (
      Object.entries(original).some(
        ([key, field]) =>
          value.binding[key as keyof typeof value.binding] !== field,
      )
    )
      throw new BridgeError("unknown", "crossed_connector_polling");
    if (
      value.cycles !== body.samples.cycles ||
      value.errors !== body.samples.errors ||
      (value.ageSeconds !== undefined) !==
        (value.state === "recent" || value.state === "stale")
    )
      throw new BridgeError("unknown", "invalid_connector_polling");
    return Object.freeze({
      ...value,
      binding: Object.freeze({ ...value.binding }),
    });
  }

  async verification() {
    return this.verified((proof) => proof.observe());
  }
  async expectStatusCheck(checkId: string) {
    return this.verified((proof) => proof.expectStatusCheck(checkId));
  }
  private async verified<T>(
    read: (proof: ConnectorVerificationBridge) => Promise<T>,
  ): Promise<T> {
    const binding = this.currentBinding;
    if (!binding)
      throw new BridgeError(
        "unavailable",
        "connector_verification_unavailable",
      );
    // The host pipe's client waits 2 s of itself.
    const result = await read(
      new ConnectorVerificationBridge(
        {
          request: (method, body, options) =>
            this.client.request(method, body, {
              ...options,
              timeoutMs: 10_000,
            }),
        },
        { binding },
      ),
    );
    if (this.currentBinding !== binding)
      throw new BridgeError(
        "unavailable",
        "connector_verification_unavailable",
      );
    return result;
  }
  private observed(open: boolean) {
    const session = this.session();
    return session &&
      session.open === open &&
      session.binding.buildId === this.buildId
      ? session
      : undefined;
  }
  get currentBinding() {
    return this.observed(true)?.binding;
  }
  /** The session the owner's Stop closed, for its negative observation only. */
  get ownerStoppedBinding() {
    const closed = this.observed(false);
    return closed?.ended === "owner" ? closed.binding : undefined;
  }

  async observeOwnerStoppedHealth(
    binding: Readonly<ComputerConnectorBinding>,
  ): Promise<ComputerConnectorHealthState> {
    if (this.ownerStoppedBinding !== binding)
      throw new BridgeError("unavailable", "connector_health_unavailable");
    const query: ComputerConnectorHealthRequest = {
      binding,
      expectedInstanceId: binding.runtimeId,
    };
    const id = randomUUID();
    const outcome = await this.client.request(
      "computer.connector.health",
      query as unknown as Json,
      { id, timeoutMs: 5000 },
    );
    if (this.ownerStoppedBinding !== binding)
      throw new BridgeError("unavailable", "connector_health_unavailable");
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== undefined ||
      outcome.context.profileId !== this.context.profileId ||
      outcome.context.backendGeneration !== this.context.backendGeneration
    )
      throw new BridgeError("unknown", "crossed_connector_health");
    if (outcome.status !== "ok")
      throw new BridgeError(outcome.status, "connector_health_unavailable");
    if (
      outcome.code !== undefined ||
      !validate("ComputerConnectorHealthState", outcome.data)
    )
      throw new BridgeError("unknown", "invalid_connector_health");
    const value = outcome.data as unknown as ComputerConnectorHealthState;
    if (
      Object.entries(binding).some(
        ([key, field]) =>
          value.binding[key as keyof typeof value.binding] !== field,
      ) ||
      value.expectedInstanceId !== binding.runtimeId ||
      value.sampleAtMillis !== undefined
    )
      throw new BridgeError("unknown", "crossed_connector_health");
    // This retired route can disclose only the original negative observation.
    // It cannot restore currentBinding, readiness or a positive transport fact.
    if (
      value.state !== "stopped" ||
      value.reason !== "owner_stopped" ||
      value.localReady ||
      value.observedAtMillis === undefined ||
      value.validUntilMillis === undefined ||
      value.lastPollSuccessMillis !== undefined ||
      value.lastResponseAcceptedMillis !== undefined ||
      value.nextRetryMillis !== undefined
    )
      throw new BridgeError("unknown", "invalid_connector_health");
    return Object.freeze({
      ...value,
      binding: Object.freeze({ ...value.binding }),
    });
  }
}
