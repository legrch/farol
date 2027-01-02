// What the folders' page decides without drawing.
import { commandsUnavailable } from "../../../ipc/operations/refusal";
import { engineDown } from "../../../ipc/shell/runtime";
import type {
  ApprovedProductWorkspace,
  ProductSettings,
} from "../../../ipc/configuration/contract";
import { folderAssessment } from "../../../ipc/computer/access";
import { folderLimitNotice } from "./limit";
import type { WindowSnapshot } from "../../contract/snapshot";
import { changeRefusal } from "../../command/feedback/words";
import type { Actions } from "../../command/dispatch/actions";
import { everyStepRefusal } from "../settings/refusals";
import type { FolderPlan } from "./update";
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

type Level = NonNullable<FolderPlan["commands"]>;
type Commands = Readonly<{
  value: Level | "";
  choices: readonly { level: Level; held: Held }[];
  note:
    "unconfirmed" | "full" | "select" | "earlier-policy" | "git-only" | null;
}>;

export type FoldersPage = Readonly<{
  folders: readonly Folder[];
  commands: Commands;
  commandsUnavailable: string | null;
  /** What is said of a connection that a folder check left stopped. */
  leftStopped: Readonly<{ said: string; connect: Held }> | null;
  tooMany: string | null;
  add: Readonly<{ running: boolean; held: Held; blocked: string | null }>;
}>;

// Draft admission binds presentation to the exact Computer scope. Local
// selection is never a Computer grant or a replacement for the host guards.
function workspaceChecked(
  snapshot: WindowSnapshot,
  workspace: ApprovedProductWorkspace,
): boolean {
  return (
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    folderAssessment(
      snapshot.configuration,
      workspace.workspaceId,
      snapshot.buildId,
    )?.checked === true
  );
}

function commandsNote(
  computer: ProductSettings["computer"],
  ready: boolean,
): Commands["note"] {
  if (computer.commands === "full") return "full";
  if (computer.commands === "verification") return "git-only";
  if (computer.commands !== "workspace") return null;
  if (computer.filePolicy !== "approved-roots-v1") return "earlier-policy";
  return ready ? null : "select";
}

export function foldersPage(
  snapshot: WindowSnapshot,
  settings: ProductSettings,
  flow: Pick<
    FolderFlow,
    | "unconfirmed"
    | "unconfirmedCommands"
    | "picking"
    | "busy"
    | "stopped"
    | "connectRefused"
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

  const set =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.folderSet
      : undefined;
  const unresolved = Boolean(flow.unconfirmedCommands);
  const full = computer.commands === "full";
  const ready = !full && (set?.commandsReady ?? false);
  const workspaceId = computer.workspaces[0]?.workspaceId;
  const commandHeld = (level: Level): Held => {
    if (level === "none") {
      return unresolved || full || !workspaceId
        ? unless(allowed("computer.update-commands", undefined, true))
        : (picker ??
            unless(allowed("computer.guide-folder", workspaceId, true)));
    }
    return (
      paused ??
      unless(
        allowed("computer.guide-folder", workspaceId, false, {
          commands: level,
          ...(level === "workspace" && {
            filePolicy: "approved-roots-v1" as const,
          }),
        }),
      )
    );
  };
  const leftStopped =
    flow.stopped === true &&
    !paused &&
    !down &&
    settings.connectors.secureMcp.runtime === null;
  return {
    folders: computer.workspaces.map(folder),
    commandsUnavailable:
      !unresolved && ready && !down && set?.shellRefusal
        ? commandsUnavailable(set.shellRefusal)
        : null,
    commands: {
      value: unresolved
        ? ""
        : full
          ? "full"
          : ready
            ? "workspace"
            : computer.commands === "none"
              ? "none"
              : "",
      choices: (set?.commandChoices ?? []).map((level) => ({
        level,
        held: commandHeld(level),
      })),
      note: unresolved ? "unconfirmed" : commandsNote(computer, ready),
    },
    leftStopped: leftStopped
      ? {
          said: flow.connectRefused
            ? (everyStepRefusal(flow.connectRefused) ??
              changeRefusal(flow.connectRefused) ??
              "Farol could not connect. Check the folder's access, then Connect again.")
            : "The connection to this Mac is still stopped. Choose Connect to start it again.",
          connect: unless(allowed("connector.start")),
        }
      : null,
    tooMany: folderLimitNotice(set),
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

export function folderLabels(
  folders: readonly Pick<Folder, "name" | "root">[],
): string[] {
  const counts = new Map<string, number>();
  for (const { name } of folders) {
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  return folders.map(({ name, root }) => {
    if (counts.get(name) === 1) return name;
    const path = root.replace(/\/+$/u, "");
    const parent = path.slice(0, path.lastIndexOf("/")) || "/";
    return `${name} — ${parent}`;
  });
}
