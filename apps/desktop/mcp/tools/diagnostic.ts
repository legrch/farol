// The read of a retained diagnostic of an earlier read.
import { annotations, ReadDiagnosticInputSchema } from "../answer/inputs.ts";
import { operationTarget } from "../answer/target.ts";
import type { ToolContext } from "./context.ts";

export function registerDiagnosticTool({
  server,
  run,
  options,
}: ToolContext): void {
  if (options.diagnosticLookup) {
    const lookup = options.diagnosticLookup;
    server.registerTool(
      "computer_workspace_diagnostic_read",
      {
        title: "Read a workspace diagnostic receipt",
        description:
          "Look up one retained read diagnostic by its original request ID and exact workspace path. Current read authority is checked before and after lookup. No file is opened; unavailable, incomplete or not_retained never proves the old operation was absent or safe to retry.",
        inputSchema: ReadDiagnosticInputSchema,
        annotations,
      },
      async ({ requestId, workspaceId, relativePath }, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "computer_workspace_diagnostic_read",
            target: operationTarget({ workspaceId, relativePath }),
          },
          ctx.mcpReq.signal,
          async (call) => {
            const result = await lookup(requestId, workspaceId, relativePath);
            return {
              ...call,
              status: "ok",
              data:
                result.status === "found"
                  ? {
                      lookup: "found",
                      subjectRequestId: result.requestId,
                      diagnostic: result.diagnostic,
                    }
                  : { lookup: result.status },
            };
          },
        ),
    );
  }
}
