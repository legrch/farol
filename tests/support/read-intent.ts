import { randomUUID } from "node:crypto";
import type { DesktopGoCore } from "../../apps/desktop/engine/host";

// Test-only. One preview of a workspace file under a fresh read intent, taken
// as the desktop takes it: Go admits the intent, reads the file and holds the
// preview. The bytes stay in Go, so a test sees how much was read, or why
// nothing was. The facts are the test's own saying of a verified setup; the
// admission and the read are Go's over the published folders.
export async function previewForIntent(
  host: DesktopGoCore,
  workspaceId: string,
  relativePath: string,
) {
  const operationId = randomUUID();
  const answer = await host.prepareReadonlyTask({
    operationId,
    workspaceId,
    workspaceLabel: "Disposable workspace",
    relativePath,
    facts: {
      buildId: "read-intent-test",
      settings: {
        reviewRequired: false,
        account: "a".repeat(64),
        accountBuildId: "read-intent-test",
        computerGeneration: "1",
        verifiedWorkspaceId: workspaceId,
        verifiedGeneration: "1",
        workspaces: [{ workspaceId, identified: true }],
      },
    },
  });
  return { operationId, answer };
}
