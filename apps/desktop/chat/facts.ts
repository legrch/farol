import { createHash } from "node:crypto";
import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";
import type { ChatTaskFacts } from "../bridge/wire.ts";

// What only the desktop knows when it asks Go about a prepared task: its build
// and what the saved settings say now. Nothing here judges any of it.

// One spelling of a parsed record, whatever the order of its keys.
function spelled(value: unknown): string {
  if (value === null || typeof value !== "object")
    return JSON.stringify(value) ?? "null";
  if (Array.isArray(value)) return `[${value.map(spelled).join(",")}]`;
  return `{${Object.keys(value)
    .sort()
    .flatMap((key) => {
      const held = (value as Record<string, unknown>)[key];
      return held === undefined
        ? []
        : [`${JSON.stringify(key)}:${spelled(held)}`];
    })
    .join(",")}}`;
}

export function taskFacts(
  snapshot: ProductConfigurationSnapshot | undefined,
  buildId: string,
): ChatTaskFacts {
  if (snapshot?.status !== "ready") return { buildId };
  const { setup, computer } = snapshot.settings;
  const account = setup.chatgpt.verified;
  const checked = setup.computer.verified;
  return {
    buildId,
    settings: {
      reviewRequired: Boolean(setup.chatgpt.outcomeUnknown),
      ...(account
        ? {
            // The whole record: any change of it is another account to Go.
            account: createHash("sha256")
              .update(spelled(account))
              .digest("hex"),
            accountBuildId: account.buildId,
          }
        : {}),
      computerGeneration: String(computer.generation),
      // A check of no particular workspace verifies none of them.
      ...(checked?.workspaceId
        ? {
            verifiedWorkspaceId: checked.workspaceId,
            verifiedGeneration: String(checked.configRevision),
          }
        : {}),
      workspaces: computer.workspaces.map((workspace) => ({
        workspaceId: workspace.workspaceId,
        identified: Boolean(workspace.rootIdentity),
      })),
    },
  };
}
