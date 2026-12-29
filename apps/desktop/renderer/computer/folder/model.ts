// What the folders' page decides without drawing.
import { engineDown } from "../../../ipc/shell/runtime";
import type {
  ApprovedProductWorkspace,
  ProductSettings,
} from "../../../ipc/configuration/contract";
import { folderAccessChecked } from "../../../ipc/computer/access";
import { folderLimitNotice } from "./limit";
import type { WindowSnapshot } from "../../contract/snapshot";
import { changeRefusal } from "../../command/feedback/words";
import type { Actions } from "../../command/dispatch/actions";
import { everyStepRefusal } from "../settings/refusals";
import type { FolderFlow } from "./flow";

/**
 * Why a control is disabled: a change of this window runs, an earlier one is
 * not confirmed, or the command is not allowed now.
 */
export type Held = "running" | "unconfirmed" | "not-allowed" | null;

/** One approved folder, and what its row offers. */
export type Folder = Readonly<{
  workspaceId: string;
  name: string;
  root: string;
  access: Readonly<{ value: "read" | "write"; held: Held }>;
  checked: boolean;
  /** Why the folder is not shown as checked, where the page says so. */
  unchecked: string | null;
  check: Held;
  writableByOthers: boolean;
  remove: Held;
}>;

/** The one choice of commands that every folder's row shows. */
export type Commands = Readonly<{
  ready: boolean;
  held: Held;
  note: "select" | "earlier-policy" | "git-only" | null;
}>;

export type FoldersPage = Readonly<{
  folders: readonly Folder[];
  commands: Commands;
  /** What is said of a connection that a folder check left stopped. */
  leftStopped: Readonly<{ said: string; connect: Held }> | null;
  tooMany: string | null;
  add: Readonly<{ running: boolean; held: Held; blocked: string | null }>;
}>;

/** Whether ChatGPT may run commands in every approved folder as it stands. */
export function commandsReady(computer: ProductSettings["computer"]): boolean {
  return (
    computer.commands === "workspace" &&
    computer.filePolicy === "approved-roots-v1" &&
    computer.workspaces.every(
      (workspace) => workspace.gitHistoryApproved === true,
    )
  );
}

// Draft admission binds presentation to the exact Computer scope. Local
// selection is never a Computer grant or a replacement for the host guards.
function workspaceChecked(
  snapshot: WindowSnapshot,
  workspace: ApprovedProductWorkspace,
): boolean {
  return (
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    snapshot.configuration?.status === "ready" &&
    !snapshot.configuration.settings.setup.computer.outcomeUnknown &&
    Boolean(
      snapshot.buildId &&
      folderAccessChecked(
        snapshot.configuration.settings,
        workspace,
        snapshot.buildId,
      ),
    )
  );
}

function commandsNote(computer: ProductSettings["computer"]): Commands["note"] {
  if (computer.commands === "verification") return "git-only";
  if (computer.commands !== "workspace") return null;
  if (computer.filePolicy !== "approved-roots-v1") return "earlier-policy";
  return commandsReady(computer) ? null : "select";
}

export function foldersPage(
  snapshot: WindowSnapshot,
  settings: ProductSettings,
  flow: Pick<
    FolderFlow,
    "unconfirmed" | "picking" | "busy" | "stopped" | "connectRefused"
  >,
  actions: Pick<Actions, "allowed" | "computerPauseReason">,
): FoldersPage {
  const { computer } = settings;
  const { allowed, computerPauseReason } = actions;
  const down = engineDown(snapshot.engine);
  // A withdrawal still goes to the engine during a check.
  const running: Held = flow.busy ? "running" : null;
  const picker: Held = flow.picking ? "running" : null;
  const paused: Held = running ?? (flow.unconfirmed ? "unconfirmed" : null);
  const unless = (permitted: boolean): Held =>
    permitted ? null : "not-allowed";

  const folder = (workspace: ApprovedProductWorkspace): Folder => {
    const { workspaceId, access } = workspace;
    const checked =
      workspaceChecked(snapshot, workspace) && !computerPauseReason;
    return {
      workspaceId,
      name: folderDisplayName(workspace),
      root: workspace.root,
      access: {
        value: access,
        held:
          // Read only is all a writable folder offers to change to.
          access === "write"
            ? (picker ??
              unless(allowed("computer.guide-folder", workspaceId, true)))
            : (paused ??
              unless(
                allowed("computer.guide-folder", workspaceId, false, {
                  access: "write",
                }),
              )),
      },
      checked,
      unchecked:
        checked || down
          ? null
          : (computerPauseReason ??
            "Workspace access has not passed its check."),
      check:
        paused ??
        unless(allowed("computer.guide-folder", workspaceId, false, {})),
      // From this folder's own saved check, so it survives other
      // configuration results and each folder shows its own note.
      writableByOthers:
        checked && workspace.accessCheck?.writableByOthers === true,
      remove:
        picker ?? unless(allowed("computer.remove-workspace", workspaceId)),
    };
  };

  const ready = commandsReady(computer);
  const leftStopped =
    flow.stopped === true &&
    !paused &&
    !down &&
    settings.connectors.secureMcp.runtime === null;
  return {
    folders: computer.workspaces.map(folder),
    commands: {
      ready,
      held: ready
        ? (picker ?? unless(allowed("computer.guide-folder", undefined, true)))
        : (paused ??
          unless(
            allowed("computer.guide-folder", undefined, false, {
              commands: "workspace",
              filePolicy: "approved-roots-v1",
            }),
          )),
      note: commandsNote(computer),
    },
    leftStopped: leftStopped
      ? {
          said: flow.connectRefused
            ? (everyStepRefusal(flow.connectRefused) ??
              changeRefusal(flow.connectRefused) ??
              "Farol could not connect. Check the folder's access, then Connect again.")
            : "The connection to this Mac was stopped for the folder check and is still stopped.",
          connect: unless(allowed("connector.start")),
        }
      : null,
    tooMany: folderLimitNotice(computer.workspaces),
    add: {
      running: flow.busy,
      held: paused ?? unless(allowed("computer.choose-workspace")),
      // Each row says why it is paused; with no row the add button has to.
      blocked:
        computer.workspaces.length === 0 && !flow.busy && !down
          ? computerPauseReason
          : null,
    },
  };
}

export function folderDisplayName(workspace: ApprovedProductWorkspace): string {
  // Display the actual folder, not internal fixture labels or authority IDs.
  // The full path is displayed below. Every active grant remains visible.
  return workspace.root.split("/").filter(Boolean).at(-1) ?? workspace.root;
}
