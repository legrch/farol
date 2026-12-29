// Whether a command may be sent as the window stands.
import { checkOnly, type GuideChoices } from "../../computer/folder/withdraw";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Intent } from "../../contract/intent";
import type { Kind } from "./kind";
import { browserMayShow } from "../../chat/session/browser";
import { supportExportAllowed } from "./export";
import { isCommand, commandDependency } from "./depends";
import { STOP_INTENT } from "../feedback/stop";
import { earlierClientClosed } from "../../computer/connection/earlier";
import { dependencyFences } from "./fences";
import { readsAppTest } from "../../computer/check/kinds";
import { recoverableKeyFence } from "../../computer/connection/recovery";

export function commandAllowed(
  snapshot: WindowSnapshot,
  kind: Kind,
  workspaceId?: string,
  local: readonly Intent[] = [],
  reduces = kind === "computer.remove-workspace",
  // Asking for a folder alone describes its plain check. Changes supply their choices.
  guide: GuideChoices = {},
) {
  if (kind === "chatgpt.present-browser")
    return browserMayShow(snapshot, local);
  if (kind === "support.export") return supportExportAllowed(snapshot, local);
  if (
    !isCommand(kind) ||
    snapshot.status !== "current" ||
    snapshot.runtime !== "ready" ||
    !snapshot.buildId ||
    snapshot.configuration?.status !== "ready"
  )
    return false;
  const id = `settings:${kind}:${workspaceId ?? ""}`;
  if (
    [snapshot.intents[id], ...local.filter((item) => item.id === id)].some(
      (item) =>
        (item?.state === "pending" &&
          !(reduces && kind === "computer.guide-folder")) ||
        (!reduces &&
          item?.state === "unknown" &&
          id !== STOP_INTENT &&
          !item.savedValueRead &&
          !earlierClientClosed(item, snapshot)),
    )
  )
    return false;
  // The owner's Stop always goes to Go, which takes it over whatever is
  // uncertain or under way; a second press waits for the first.
  if (kind === "connector.stop") return true;
  if (reduces && kind === "computer.guide-folder") return true;
  if (
    workspaceId &&
    !snapshot.configuration.settings.computer.workspaces.some(
      (workspace) => workspace.workspaceId === workspaceId,
    )
  )
    return false;
  if (reduces) return true;
  // Owner Ping is a tunnel diagnostic (@Farol + challenge). Workspace
  // continuity and unrelated Computer pending edits must not disable Send;
  // main still validates the live runtime before the prompt leaves.
  if (kind === "connector.test-connection") return true;
  const fences = dependencyFences(
    snapshot,
    commandDependency(kind),
    local,
    readsAppTest(kind),
    kind === "connector.save-and-connect" &&
      recoverableKeyFence(snapshot) !== null,
    // The access check settles that mark.
    kind === "computer.guide-folder" && !!workspaceId && checkOnly(guide),
  );
  // The owner's word on the settings that are saved asks about no unconfirmed
  // result, and Go serves nothing until he gives it or makes his change.
  return (
    !fences.pending && (!fences.unknown || kind === "computer.keep-settings")
  );
}
