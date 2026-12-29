import type { WindowSnapshot } from "../../contract/snapshot";
import type { UnresolvedAction } from "../../command/controls/row";
import { engineDown } from "../../../ipc/shell/runtime";

/** The update that did not finish, and a preference nobody confirmed. */
export function updateRows(snapshot: WindowSnapshot): UnresolvedAction[] {
  const down = engineDown(snapshot.engine);
  const rows: UnresolvedAction[] = [];
  const update = snapshot.update;
  if (update.phase === "failed" && update.recoveryRequired)
    rows.push({
      id: "update-recovery",
      label: "Update recovery",
      state: "unknown",
      cause:
        "An earlier update has no confirmed completion. Inspect the existing recovery options before taking another update action.",
      code: update.code,
    });
  else if (
    update.phase === "checking" ||
    update.phase === "downloading" ||
    update.phase === "applying"
  )
    rows.push({
      id: "update-progress",
      label: "Update in progress",
      state: "pending",
      cause:
        "The current update action is still in progress. Wait for its result; do not start it again.",
    });
  for (const [id, preference] of [
    ["automatic-update", update.automaticUpdatePreference],
    ["install-on-quit", update.installOnQuitPreference],
  ] as const)
    if (preference?.status === "unknown")
      rows.push({
        id,
        label: "Update preference",
        state: "unknown",
        cause: down
          ? "The saved update preference could not be confirmed."
          : "The saved update preference could not be confirmed. Refresh status before changing it again.",
        code: preference.code,
      });
  return rows;
}
