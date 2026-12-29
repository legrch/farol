import type { WindowSnapshot } from "../contract/snapshot";
import type { UnresolvedAction } from "../command/controls/row";
import { engineDown } from "../../ipc/shell/runtime";

/** The saved Setup checks without an outcome. */
export function setupRows(snapshot: WindowSnapshot): UnresolvedAction[] {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  if (!settings) return [];
  const down = engineDown(snapshot.engine);
  const rows: UnresolvedAction[] = [];
  for (const [step, value] of Object.entries(settings.setup)) {
    if (!("outcomeUnknown" in value && value.outcomeUnknown)) continue;
    // Farol checks the folder of an unknown file outcome itself.
    if (step === "computer") {
      const check =
        snapshot.configuration?.status === "ready"
          ? snapshot.configuration.folderCheck
          : undefined;
      const checking = check === "checking" || check === "waiting";
      rows.push({
        id: "setup:computer",
        label: "Workspace access",
        state: checking ? "pending" : "unknown",
        cause: checking
          ? "Farol is checking folder access."
          : check === "stop-unconfirmed"
            ? "The connection stop is not confirmed, so folder access is not checked."
            : "Workspace access has not passed its check.",
      });
    } else
      rows.push({
        id: `setup:${step}`,
        label: step === "chatgpt" ? "ChatGPT sign-in" : "Connection check",
        state: "unknown",
        cause: down
          ? "The saved setup check has no confirmed outcome."
          : "The saved setup check has no confirmed outcome. Refresh status to inspect available evidence; this does not repeat the check.",
      });
  }
  return rows;
}
