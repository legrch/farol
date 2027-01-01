import type { DesktopAuthority } from "../../../host/computer/authority";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
  WorkspaceRootIdentity,
} from "../../../ipc/configuration/contract";
import type { FolderPickAnswer, FolderPicked } from "../../../bridge/wire";
import { authorityFailure, caveatOf } from "../authority";
import { lost, type FolderResults, type LinkPorts } from "./link";

export type SelectedWorkspace = Readonly<{
  root: string;
  label: string;
  rootIdentity: WorkspaceRootIdentity;
}>;

const picked = (
  selected: SelectedWorkspace | "cancelled" | "invalid",
): FolderPicked =>
  typeof selected === "string"
    ? { answer: selected }
    : {
        answer: "chosen",
        root: selected.root,
        label: selected.label,
        identity: selected.rootIdentity,
      };

export function createChoice(
  ports: Pick<LinkPorts, "configurationFailure"> &
    Readonly<{
      selectedWorkspace: () => Promise<
        SelectedWorkspace | "cancelled" | "invalid"
      >;
      authority: Pick<DesktopAuthority, "change">;
    }>,
  link: Pick<FolderResults, "ask" | "ok" | "done">,
) {
  const { ask, ok, done } = link;

  async function choose(): Promise<ProductConfigurationResult> {
    const dropped = await ask("discard", {}, lost.held);
    if (dropped.failure) return dropped.failure;
    const selected = await ports.selectedWorkspace();
    const kept = await ask<FolderPickAnswer>(
      "pick",
      { picked: picked(selected) },
      lost.held,
    );
    if (kept.failure) return kept.failure;
    return ok({
      kind: "computer.workspace-pick",
      selectionId: kept.answer.selectionId!,
      displayPath: kept.answer.displayPath!,
    });
  }

  async function add(
    command: Extract<
      ProductConfigurationCommand,
      { kind: "computer.add-workspace" }
    >,
  ): Promise<ProductConfigurationResult> {
    let chosen: FolderPicked | undefined;
    if (command.selectionId === undefined) {
      chosen = picked(await ports.selectedWorkspace());
    }
    const added = await ports.authority.change(command, {
      add: {
        ...(chosen
          ? { picked: chosen }
          : { selectionId: command.selectionId! }),
        ...(command.access === undefined ? {} : { access: command.access }),
      },
    });
    if (!done(added) || !added.answer)
      return ports.configurationFailure(authorityFailure(added));
    const revision = Number(added.answer.revision);
    if (
      !added.answer.workspaceId ||
      !Number.isSafeInteger(revision) ||
      revision <= 0
    )
      return ports.configurationFailure("SETTINGS_WRITE_FAILED");
    return ok(
      {
        kind: "computer.workspace-selection",
        workspaceId: added.answer.workspaceId,
        revision,
      },
      caveatOf(added.code),
    );
  }

  return { choose, add };
}
