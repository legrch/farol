// The connection status tool.
import { z } from "zod";
import { annotations } from "../answer/inputs.ts";
import { observeConnectionStatus } from "../answer/status.ts";
import { operationTarget } from "../answer/target.ts";
import type { ToolContext } from "./context.ts";

export function registerStatusTool({
  server,
  run,
  options,
}: ToolContext): void {
  if (options.connectionStatus) {
    const observation = Object.freeze({
      observe: options.connectionStatus.observe.bind(options.connectionStatus),
    });
    const exposure = Object.freeze({
      workspaceMutations: Boolean(options.mutations),
      processes: Boolean(options.processes),
    });
    server.registerTool(
      "computer_connection_status",
      {
        title: "Check the current Farol connection",
        description:
          "Use for a general Farol test or connection check. Observes current Go authorization, without a workspace file read, command or credential change. Registered tools are not proof that their operations were tested. A refusal must not be treated as a healthy connection.",
        inputSchema: z.strictObject({}),
        annotations,
      },
      async (_input, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "computer_connection_status",
            target: operationTarget({}), // Connection-wide status has no workspace, path or command.
          },
          ctx.mcpReq.signal,
          async (call) => ({
            status: "ok",
            requestId: call.requestId,
            context: call.context,
            data: await observeConnectionStatus(observation, exposure),
          }),
        ),
    );
  }
}
