import type { CallToolResult } from "@modelcontextprotocol/server";
import { before } from "./answers.ts";

// One answer, sent twice, which about doubles its bytes. Both copies stay: a
// client that takes no structuredContent reads the text, which MCP asks a tool
// with structured content to send, and which copy ChatGPT reads is not known
// here. No tool declares an output schema, so nothing but clients holds the
// second copy.
export function encode(value: object, isError = false): CallToolResult {
  return {
    content: [{ type: "text", text: JSON.stringify(value) }],
    structuredContent: { ...value },
    ...(isError ? { isError: true } : {}),
  };
}

// What the bridge matched an answer to its own call by. No tool takes any of
// it, and it is most of a small answer.
const echoed = new Set([
  "ownerId",
  "sessionId",
  "taskId",
  "taskEpoch",
  "participantId",
  "turnId",
  "generation",
  "callId",
  "execution",
  "computerGeneration",
  "origin",
]);

/** A workspace or command answer as it goes to the caller. */
export function withoutEcho(result: CallToolResult): CallToolResult {
  const said = result.structuredContent as { data?: object } | undefined;
  if (!said?.data) return result;
  return encode(
    {
      ...said,
      data: Object.fromEntries(
        Object.entries(said.data).filter(([name]) => !echoed.has(name)),
      ),
    },
    result.isError === true,
  );
}

// Only Go's exact Read only explanation earns an owner remedy. Path, hardlink,
// other authority refusals and UNKNOWN keep their own codes without this advice,
// and the original refusal is never retried or upgraded by the text.
export function explainReadOnlyRefusal<
  T extends { readonly status: string; readonly refusalReason?: string },
>(
  result: T,
  workspace: string,
  effect: "wrote" | "removed" = "wrote",
  resent = false,
): T | (T & { message: string }) {
  if (
    result.status !== "refused" ||
    result.refusalReason !== "workspace_read_only"
  )
    return result;
  return {
    ...result,
    message: `This call ${effect} nothing.${resent ? ` ${before.change}` : ""} Workspace ${workspace} is Read only. If writing is needed, the owner can enable Setup → Workspaces → ${workspace} → Access → Read & write. Do not repeat this operation; after the owner changes access, use a new operationId.`,
  };
}
