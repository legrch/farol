import { randomUUID } from "node:crypto";
import { AgentRequestSchema } from "../../../ipc/task/agents.ts";
import type { Client } from "../client.ts";
import { mismatchOf } from "../channel/correlation.ts";
import { validate, type TaskHandoffStopped } from "../wire.ts";

// Only the trusted window can reach this bridge. No caller supplies a method,
// stop operation ID or deadline. Lost answers never cause another send.
export class AgentBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}
  async ask(value: unknown) {
    const parsed = AgentRequestSchema.safeParse(value);
    if (!parsed.success) return null;
    const request = parsed.data;
    const id = randomUUID();
    const context = this.client.verifiedContext;
    const operationId =
      request.kind === "stop"
        ? randomUUID()
        : request.kind === "release"
          ? request.target.operationId
          : undefined;
    const body =
      request.kind === "stop"
        ? {
            taskId: request.taskId,
            dispatchId: request.dispatchId,
            deadlineMillis: String(Date.now() + 15000),
          }
        : request.kind === "release"
          ? request.target
          : {};
    const shapes = {
      list: ["Empty", "TaskHandoffOwnedList"],
      release: ["TaskHandoffRelease", "TaskHandoffReleased"],
      stop: ["TaskHandoffStop", "TaskHandoffStopped"],
    } as const;
    const [input, output] = shapes[request.kind];
    if (!validate(input, body)) return null;
    const answer = await this.client.request(
      `task.owner.${request.kind}`,
      body,
      { id, ...(operationId ? { operationId } : {}), timeoutMs: 20000 },
    );
    if (
      !validate("Outcome", answer) ||
      mismatchOf(answer, id, context, operationId) ||
      mismatchOf(answer, id, this.client.verifiedContext, operationId) ||
      answer.status !== "ok" ||
      !validate(output, answer.data)
    )
      return null;
    if (request.kind !== "stop") return answer.data;
    const stop = answer.data as unknown as TaskHandoffStopped;
    if (
      stop.taskId !== request.taskId ||
      stop.receipt.state !== "known" ||
      !stop.requested
    )
      return null;
    return { requested: true, ended: stop.ended };
  }
}
