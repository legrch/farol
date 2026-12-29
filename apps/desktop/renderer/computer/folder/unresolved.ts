import type { WindowSnapshot } from "../../contract/snapshot";
import type { UnresolvedAction } from "../../command/controls/row";
import { engineDown } from "../../../ipc/shell/runtime";

/** The workspace edits whose result was not read or not recorded. */
export function editRows(snapshot: WindowSnapshot): UnresolvedAction[] {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  const down = engineDown(snapshot.engine);
  const rows: UnresolvedAction[] = [];
  for (const operationId of new Set(
    [
      settings?.computer.pendingEdit?.operationId,
      snapshot.workspaceEditDelivery,
    ].filter((id): id is string => Boolean(id)),
  ))
    rows.push({
      id: `workspace-edit:${operationId}`,
      label: "Workspace edit",
      state: "pending",
      cause:
        snapshot.workspaceEditDelivery === operationId
          ? "The existing edit result is waiting for delivery acknowledgement. Review it before preparing another edit."
          : down
            ? "An existing workspace edit has no confirmed result."
            : "An existing workspace edit is waiting for observation. Read its result without submitting another edit.",
    });
  return rows;
}
