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
          "Use for a general Farol test or connection check. No challenge is needed. Observes current Go authorization and its retained attachment proof, without another verification List, workspace file read, command or credential change. Registered tools are not proof that their operations were tested. A refusal must not be treated as a healthy connection.",
        inputSchema: z.strictObject({
          // UUID is minted by the protected Go attempt owner, not the model.
          // Cached clients with {} still get a passive, non-ACK observation.
          checkId: z.string().uuid().optional(),
        }),
        annotations,
      },
      async ({ checkId }, ctx) =>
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
            data: await observeConnectionStatus(observation, exposure, checkId),
          }),
          undefined,
          undefined,
          false,
          checkId !== undefined,
        ),
    );
  }
}
