import { z } from "zod";
import { IdentifierSchema } from "./scalar.ts";

export const ClaudeStateSchema = z.enum([
  "off",
  "starting",
  "ready",
  "stopping",
  "unavailable",
  "commands-unconfirmed",
]);

export type ClaudeState = z.infer<typeof ClaudeStateSchema>;

const ClaudeFolderSchema = z.strictObject({
  workspaceId: IdentifierSchema,
  access: z.enum(["read", "write"]),
});

export const ClaudeGrantSchema = z.strictObject({
  generation: z.number().int().positive(),
  enabled: z.boolean(),
  folders: z
    .array(ClaudeFolderSchema)
    .max(64)
    .refine(
      (folders) =>
        folders.every(
          (folder, index) =>
            index === 0 || folders[index - 1]!.workspaceId < folder.workspaceId,
        ),
      "Folders must be in strictly increasing workspace ID order.",
    ),
  commands: z.enum(["none", "workspace"]),
});
