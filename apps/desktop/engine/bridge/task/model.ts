import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { validate, type TaskModelRolledBack } from "../wire.ts";

export class ModelBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  async rollback(): Promise<TaskModelRolledBack> {
    const id = randomUUID();
    const operationId = randomUUID();
    const context = { ...this.client.verifiedContext };
    const out = await this.client.request(
      "task.model.rollback",
      {},
      { id, operationId, timeoutMs: 30000 },
    );
    const current = this.client.verifiedContext;
    if (
      !validate("Outcome", out) ||
      out.requestId !== id ||
      out.operationId !== operationId ||
      out.context.profileId !== context.profileId ||
      out.context.backendGeneration !== context.backendGeneration ||
      current.profileId !== context.profileId ||
      current.backendGeneration !== context.backendGeneration ||
      out.status !== "ok" ||
      out.code !== undefined ||
      !validate("TaskModelRolledBack", out.data)
    )
      throw new Error("MODEL_CONFIG_ROLLBACK_UNKNOWN");
    const receipt = out.data as unknown as TaskModelRolledBack;
    if (
      receipt.status === "done" &&
      receipt.code === undefined &&
      typeof receipt.providerBlockRestored === "boolean" &&
      typeof receipt.providerSelectionRestored === "boolean"
    )
      return receipt;
    if (
      receipt.status === "refused" &&
      receipt.code !== undefined &&
      receipt.code !== "MODEL_CONFIG_ROLLBACK_UNKNOWN" &&
      receipt.providerBlockRestored === undefined &&
      receipt.providerSelectionRestored === undefined
    )
      return receipt;
    throw new Error("MODEL_CONFIG_ROLLBACK_UNKNOWN");
  }
}
