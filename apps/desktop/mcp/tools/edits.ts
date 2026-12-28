// The tools that change a workspace file and read what became of a change.
import { z } from "zod";
import {
  annotations,
  EditInputSchema,
  effectAnnotations,
  MutationTargetSchema,
  RemoveInputSchema,
  WriteInputSchema,
} from "../answer/inputs.ts";
import { operationTarget } from "../answer/target.ts";
import type { ToolContext } from "./context.ts";

export function registerEditTools({ server, run, options }: ToolContext): void {
  if (options.mutations) {
    const mutations = options.mutations;
    server.registerTool(
      "computer_workspace_write",
      {
        title: "Write an approved workspace file",
        description:
          "Write through the selected Go owner. Supply a new operationId; never retry an effect. expectedSha256=null is create-only; replacement requires the exact preimage hash. Content is bounded to 256 KiB of UTF-8. Missing parent folders are made. A file it replaces may hold at most 8 MiB. The workspace must be Read & write. UNKNOWN returns operationId for computer_mutation_read. memory_only is not durable publication.",
        inputSchema: WriteInputSchema,
        annotations: effectAnnotations,
      },
      async ({ operationId, expectedSha256, ...input }, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "computer_workspace_write",
            target: operationTarget(input),
          },
          ctx.mcpReq.signal,
          async (call) =>
            await mutations.write(
              {
                ...input,
                ...(expectedSha256 === null
                  ? {}
                  : { expectedSHA256: expectedSha256 }),
              },
              operationId,
              call,
            ),
          operationId,
          undefined,
          true,
        ),
    );
    server.registerTool(
      "computer_workspace_edit",
      {
        title: "Edit an approved workspace file",
        description:
          "Apply 1 to 256 exact unique text replacements through the selected Go owner with the exact expectedSha256, which a read gives, as do the receipt (afterSHA256) of your own write or edit and sha256sum in a command. All are matched against the file as it was, not one after another, and must not overlap. The file may hold at most 8 MiB. The workspace must be Read & write. Supply a new operationId; never retry an effect. Total edit text is bounded to 256 KiB of UTF-8. UNKNOWN returns operationId for computer_mutation_read. memory_only is not durable publication.",
        inputSchema: EditInputSchema,
        annotations: effectAnnotations,
      },
      async ({ operationId, expectedSha256, ...input }, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "computer_workspace_edit",
            target: operationTarget(input),
          },
          ctx.mcpReq.signal,
          async (call) =>
            await mutations.edit(
              { ...input, expectedSHA256: expectedSha256 },
              operationId,
              call,
            ),
          operationId,
          undefined,
          true,
        ),
    );
    server.registerTool(
      "computer_mutation_read",
      {
        title: "Read a retained workspace mutation",
        description:
          "Read one existing operationId and exact workspace/path through the selected Go owner without executing or retrying the mutation. Its publication is as it was recorded, also after a reconnect. memory_only is not durable publication.",
        inputSchema: z.strictObject(MutationTargetSchema),
        annotations,
      },
      async (input, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "computer_mutation_read",
            target: operationTarget(input),
          },
          ctx.mcpReq.signal,
          (call) => mutations.read(input, call),
          input.operationId,
        ),
    );
    registerRemovalTool({ server, run, options });
  }
}

// Removal is offered only beside the other edits.
function registerRemovalTool({
  server,
  run,
  options,
}: Pick<ToolContext, "server" | "run" | "options">): void {
  if (options.removal) {
    const removal = options.removal;
    server.registerTool(
      "computer_workspace_remove",
      {
        title: "Remove one approved workspace file",
        description:
          "Remove one ordinary file through the selected Go owner using its exact current SHA-256, which a read, the receipt (afterSHA256) of your own write or edit or sha256sum in a command gives. The file may hold at most 8 MiB. The workspace must be Read & write. No directories, recursion or globs. The preimage check is not an atomic compare-and-delete against external writers. An uncertain operation can retain an internally staged entry. Supply a new operationId; never retry a refused or uncertain effect. Observe the original operation with computer_mutation_read. memory_only is not durable publication.",
        inputSchema: RemoveInputSchema,
        annotations: effectAnnotations,
      },
      async ({ operationId, expectedSha256, ...input }, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "computer_workspace_remove",
            target: operationTarget(input),
          },
          ctx.mcpReq.signal,
          async (call) =>
            await removal.remove(
              { ...input, expectedSHA256: expectedSha256 },
              operationId,
              call,
            ),
          operationId,
          undefined,
          true,
        ),
    );
  }
}
