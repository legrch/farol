// The two tools of setup verification.
import { z } from "zod";
import { annotations, IdentifierSchema } from "../answer/inputs.ts";
import { operationTarget } from "../answer/target.ts";
import type { ToolContext } from "./context.ts";

export function registerVerificationTools({
  server,
  run,
  options,
}: ToolContext): void {
  if (options.verification) {
    const verification = options.verification;
    // Both tools keep `readOnlyHint` although a check records its receipt:
    // without the hint ChatGPT asks the owner to confirm each call
    // (docs/reference/tool-answers.md, "Known").
    server.registerTool(
      "farol_connector_verify_catalogue",
      {
        title: "Verify Farol without workspace access",
        description:
          "Setup verification only when no workspace is configured. Use the exact current owner-visible challenge. Go checks an explicitly empty catalogue without file or command access. A completed attempt returns its original receipt. Never invent a challenge, use as a fallback, or resend after refusal or UNKNOWN. For a general connection test use computer_connection_status.",
        inputSchema: z.strictObject({
          challenge: z.string().regex(/^[!-~]{1,160}$/u),
        }),
        annotations,
      },
      async ({ challenge }, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "farol_connector_verify_catalogue",
            target: operationTarget({}), // Empty-catalogue verification has no workspace, path or command.
          },
          ctx.mcpReq.signal,
          async (call) => ({
            status: "ok",
            requestId: call.requestId,
            context: call.context,
            data: await verification.verifyCatalogue(challenge, call.requestId),
          }),
          undefined,
          undefined,
          false,
          true,
        ),
    );
    server.registerTool(
      "farol_connector_verify",
      {
        title: "Verify the current Go Computer connector",
        description:
          "Setup verification only: use the current owner-visible request with its exact challenge and workspace ID. Never invent a challenge or reuse one from a different connection. For a general test, use computer_connection_status if listed, otherwise catalogue; do not guess verification inputs. A matching completed verification returns its original receipt without another List. After refusal or UNKNOWN, do not resend. This grants no authority and proves no write, Shell or provider task.",
        inputSchema: z.strictObject({
          challenge: z.string().regex(/^[!-~]{1,160}$/u),
          workspaceId: IdentifierSchema,
        }),
        annotations,
      },
      async ({ challenge, workspaceId }, ctx) =>
        run(
          {
            source: "ChatGPT",
            kind: "farol_connector_verify",
            target: operationTarget({ workspaceId }),
          },
          ctx.mcpReq.signal,
          async (call) => ({
            status: "ok",
            requestId: call.requestId,
            context: call.context,
            data: await verification.verify(
              challenge,
              workspaceId,
              call.requestId,
            ),
          }),
          undefined,
          undefined,
          false,
          true,
        ),
    );
  }
}
