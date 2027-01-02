import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { mismatchOf } from "../channel/correlation.ts";
import { validate, type ComputerClaudeState } from "../wire.ts";

export class ClaudeBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  async observe(after: string): Promise<ComputerClaudeState | null> {
    const body = { after, deadlineMillis: String(Date.now() + 14000) };
    if (!validate("ComputerClaudeObserveRequest", body)) return null;
    const id = randomUUID();
    try {
      const context = this.client.verifiedContext;
      const answer = await this.client.request(
        "computer.claude.observe",
        body,
        { id, timeoutMs: 15000 },
      );
      if (
        !validate("Outcome", answer) ||
        mismatchOf(answer, id, context) ||
        mismatchOf(answer, id, this.client.verifiedContext) ||
        answer.status !== "ok" ||
        !validate("ComputerClaudeState", answer.data)
      )
        return null;
      return answer.data as unknown as ComputerClaudeState;
    } catch {
      return null;
    }
  }
}
