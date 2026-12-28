// The read of the Codex turn the owner selected.
import { z } from "zod";
import { annotations } from "../answer/inputs.ts";
import { operationTarget } from "../answer/target.ts";
import type { ToolContext } from "./context.ts";

export function registerCodexTool({ server, run, options }: ToolContext): void {
  if (options.codexRead) {
    const reader = options.codexRead;
    server.registerTool(
      "codex_selected_thread_read",
      {
        title: "Read the selected Codex turn",
        description:
          "Read stored provider history for the exact owner-selected Codex thread and turn. No target IDs are accepted. Result text is opt-in and bounded to 64 KiB; provider history is non-atomic and is not a retained Farol Task result. This read grants no create, continue, adoption or active control.",
        inputSchema: z.strictObject({ includeResult: z.boolean().optional() }),
        annotations,
      },
      async (input, ctx) =>
        run(
          {
            source: "Codex",
            kind: "codex_selected_thread_read",
            target: operationTarget({}), // Selected provider history exposes no workspace, path or command target.
          },
          ctx.mcpReq.signal,
          async () => ({
            status: "ok",
            data: await reader.read(
              input.includeResult === undefined
                ? {}
                : { includeResult: input.includeResult },
            ),
          }),
        ),
    );
  }
}
