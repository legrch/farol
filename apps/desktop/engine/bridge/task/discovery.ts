import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { BridgeError } from "../errors.ts";
import { validate, type TaskCodexDiscoverResponse } from "../wire.ts";
import type { DiscoveryResult } from "../../../host/computer/discovery";

// Go bounds its own search below this; the wire allows no longer call.
const DISCOVERY_TIMEOUT_MS = 30_000;

const failed = (status: BridgeError["state"]) =>
  new BridgeError(status, "CODEX_HOST_DISCOVERY_FAILED");

// Transport only: Task's Go owner searches, identifies and judges. An answer
// names candidates for the owner and grants no permission to run one.
export class CodexDiscoveryBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  async discover(): Promise<DiscoveryResult> {
    const context = { ...this.client.verifiedContext };
    const id = randomUUID();
    const outcome = await this.client.request(
      "task.codex.discover",
      {},
      // A search that outlives its caller ends this call, not the connection.
      { id, timeoutMs: DISCOVERY_TIMEOUT_MS, late: () => undefined },
    );
    const current = this.client.verifiedContext;
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== undefined ||
      outcome.context.profileId !== context.profileId ||
      outcome.context.backendGeneration !== context.backendGeneration ||
      current.profileId !== context.profileId ||
      current.backendGeneration !== context.backendGeneration
    )
      throw failed("unknown");
    if (outcome.status !== "ok") throw failed(outcome.status);
    if (!validate("TaskCodexDiscoverResponse", outcome.data))
      throw failed("unknown");
    const answer = outcome.data as unknown as TaskCodexDiscoverResponse;
    return {
      candidates: answer.candidates.map(({ bytes, ...candidate }) => {
        if (bytes === undefined) return candidate;
        const size = Number(bytes);
        if (!Number.isSafeInteger(size)) throw failed("unknown");
        return { ...candidate, bytes: size };
      }),
      searched: [...answer.searched],
      ...(answer.incomplete ? { incomplete: true as const } : {}),
    };
  }
}
