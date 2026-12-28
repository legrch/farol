import type { ApprovedProductWorkspace } from "../../../../../src/pkg/product-settings/contract";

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
