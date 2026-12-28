// When the setup step of the folders is done, and what is said of it.
import {
  unresolvedWorkspaceRootChange,
  workspaceCheckRefusalReason,
  workspaceRootChangeRemedy,
} from "../../../../../src/ui/root";
import { savedSettings, type StepCheck } from "../../checkpoint/model";
import { readStep } from "../../checkpoint/read";
import { tellStep } from "../../checkpoint/tell";
import { changeRefusal } from "../../intents";

/**
 * The actions whose goal the passing step proves. A change the owner asked for
 * is not one: the step also passes when the change did not happen.
 */
export const provenByFolders = [
  "computer.check-folder",
  "computer.verify-workspace",
] as const;

export const foldersStep: StepCheck = (
  snapshot,
  inputsChanged = false,
  local = [],
) => {
  const settings = savedSettings(snapshot);
  const seen = readStep(snapshot, inputsChanged, local, {
    step: "folders",
    commands: ["computer.", "connector.stop"],
    confirming: ["computer.verify-workspace"],
    fence: "computer",
    checked: Boolean(
      settings?.setup.computer.verified ||
      settings?.computer.workspaces.some((workspace) => workspace.accessCheck),
    ),
    standing: (intents) =>
      settings
        ? unresolvedWorkspaceRootChange(
            intents,
            snapshot.setupCheckOrder,
            settings.computer.workspaces.map(
              (workspace) => workspace.workspaceId,
            ),
          )
        : undefined,
  });
  const rootRemedy = workspaceRootChangeRemedy(seen.refusal?.code);
  return tellStep(seen, {
    label: "Workspace access",
    success:
      "All listed workspaces passed their access checks. You can continue.",
    stale:
      "Workspace settings changed or their checks are no longer current. Review the access results below.",
    // A Stop of the folder check is the connection's change.
    refused:
      changeRefusal(seen.refusal) ??
      rootRemedy ??
      workspaceCheckRefusalReason(seen.refusal?.code),
    failed:
      "Farol could not check this workspace. Make sure it still exists and this account can open it.",
    guide: rootRemedy ? "Review workspace approval" : null,
  });
};
