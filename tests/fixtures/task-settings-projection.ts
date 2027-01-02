// The facts a saved settings document says to Task, as the Go owner derives
// them (apps/engine/modules/computer/domain/settings/task.go). Test input only: it builds
// the facts the Go current source is asked over, and grants no authority.
import { parseJSON } from "../../apps/desktop/engine/bridge/channel/frame.ts";
import type { Json } from "../../apps/desktop/engine/bridge/wire.ts";
import { ProductSettingsSchema } from "../../apps/desktop/ipc/configuration/contract.ts";

// Lossless mapping of parsed/defaulted settings. Go selects matching
// workspaces, policy identity, negative evidence, ordering and equality.
export function taskSettingsFacts(settings: unknown): Json {
  const parsed = ProductSettingsSchema.safeParse(settings);
  if (!parsed.success) return { status: "settings-invalid" };
  const s = parsed.data;
  return parseJSON(
    JSON.stringify({
      status: "parsed",
      tasks: s.tasks ?? null,
      nativeHosts: {
        generation: String(s.nativeHosts.generation),
        route: s.nativeHosts.taskRoute,
        host: s.nativeHosts.codex,
      },
      computer: {
        computerId: s.computer.computerId,
        generation: String(s.computer.generation),
        workspaces: s.computer.workspaces.map((workspace) => ({
          workspaceId: workspace.workspaceId,
          root: workspace.root,
          access: workspace.access,
          rootIdentity: workspace.rootIdentity ?? null,
          gitMetadata: workspace.gitMetadata ?? null,
          excludedPaths: workspace.excludedPaths,
          gitHistoryApproved: workspace.gitHistoryApproved ?? null,
        })),
      },
      setup: {
        verified: s.setup.computer.verified,
        reachable: s.setup.computer.reachable,
        outcomeUnknown: s.setup.computer.outcomeUnknown,
      },
    }),
  ) as Json;
}
