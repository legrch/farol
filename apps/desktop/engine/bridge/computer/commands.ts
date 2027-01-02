import { randomUUID } from "node:crypto";
import {
  CommandRequestSchema,
  CommandListSchema,
} from "../../../ipc/computer/commands.ts";
import type { Client } from "../client.ts";
import { mismatchOf } from "../channel/correlation.ts";
import { validate, type ComputerOwnedCommandStopped } from "../wire.ts";

export class CommandBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  async ask(value: unknown) {
    const parsed = CommandRequestSchema.safeParse(value);
    if (!parsed.success) return null;
    const request = parsed.data;
    const id = randomUUID();
    const operationId = request.kind === "stop" ? randomUUID() : undefined;
    const body =
      request.kind === "stop"
        ? {
            commandId: request.commandId,
            ...(request.client ? { client: request.client } : {}),
          }
        : {};
    const shapes = {
      list: ["Empty", "ComputerOwnedCommands"],
      stop: ["ComputerOwnedCommandStop", "ComputerOwnedCommandStopped"],
    } as const;
    const [input, output] = shapes[request.kind];
    if (!validate(input, body)) return null;
    try {
      const context = this.client.verifiedContext;
      const answer = await this.client.request(
        `computer.owner.${request.kind}`,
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
      if (request.kind === "list") {
        const list = CommandListSchema.safeParse(answer.data);
        return list.success ? list.data : null;
      }
      const stop = answer.data as unknown as ComputerOwnedCommandStopped;
      return stop.commandId === request.commandId &&
        stop.client === request.client
        ? { ended: stop.ended, ...(stop.client ? { client: stop.client } : {}) }
        : null;
    } catch {
      // The pipe or its verified context may have gone away during the call.
      return null;
    }
  }
}
