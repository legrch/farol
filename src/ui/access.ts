import type {
  ApprovedProductWorkspace,
  ProductSettings,
} from "../pkg/product-settings/contract";

// A folder's green badge describes a bounded local access check at this exact
// build and scope. It never grants access or substitutes for descriptor checks.
export function folderAccessChecked(
  settings: ProductSettings,
  workspace: ApprovedProductWorkspace,
  buildId: string,
): boolean {
  const check = workspace.accessCheck;
  const identity = workspace.rootIdentity;
  if (check === null) return false;
  if (check)
    return (
      check.buildId === buildId &&
      check.computerGeneration === settings.computer.generation &&
      identity !== undefined &&
      check.rootIdentity.device === identity.device &&
      check.rootIdentity.inode === identity.inode
    );
  // Compatibility with a single previously verified folder; do not spread its
  // badge to other saved folders that were never part of that check.
  const prior = settings.setup.computer.verified;
  return (
    identity !== undefined &&
    prior?.workspaceId === workspace.workspaceId &&
    prior.buildId === buildId &&
    prior.configRevision === settings.computer.generation &&
    settings.setup.computer.reachable === "reachable" &&
    !settings.setup.computer.outcomeUnknown
  );
}

export function allFoldersChecked(
  settings: ProductSettings,
  buildId: string,
): boolean {
  return (
    settings.computer.workspaces.length > 0 &&
    settings.computer.workspaces.every((workspace) =>
      folderAccessChecked(settings, workspace, buildId),
    )
  );
}

export function folderDisplayName(workspace: ApprovedProductWorkspace): string {
  // Display the actual folder, not internal fixture labels or authority IDs.
  // The full path is displayed below. Every active grant remains visible.
  return workspace.root.split("/").filter(Boolean).at(-1) ?? workspace.root;
}

// What one publication holds. Go refuses the add that would pass the first and
// the change that would pass the second; a profile saved before may hold more.
const folderLimit = 32;
const exclusionLimit = 32;

/** The refusal of an add that found the list full, in plain words. */
export function folderLimitRefusal(
  code: string | null | undefined,
): string | null {
  return code === "WORKSPACE_LIMIT_REACHED"
    ? `Farol can hold ${folderLimit} folders. Remove one first.`
    : null;
}

/**
 * Why no folder is shared where the saved list is more than a publication
 * holds, null where it fits. A folder without its identity is not part of one.
 */
export function folderLimitNotice(
  workspaces: readonly ApprovedProductWorkspace[],
): string | null {
  const shared = workspaces.filter((workspace) => workspace.rootIdentity);
  const over = shared.length - folderLimit;
  if (over > 0)
    return `Farol can hold ${folderLimit} folders and shares none while there are more. Remove ${over === 1 ? "one" : over} first.`;
  const excluded = shared.reduce(
    (total, workspace) => total + workspace.excludedPaths.length,
    0,
  );
  return excluded > exclusionLimit
    ? `Farol can hold ${exclusionLimit} excluded paths in all and shares no folder while there are more. Remove a folder that has excluded paths.`
    : null;
}
