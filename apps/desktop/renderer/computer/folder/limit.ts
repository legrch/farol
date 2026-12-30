import type { ProductConfigurationSnapshot } from "../../../ipc/configuration/contract";
import type { Intent } from "../../contract/intent";

type FolderSet = Extract<
  ProductConfigurationSnapshot,
  { status: "ready" }
>["folderSet"];

/** The refusal of an add that found the list full, in plain words. */
export function folderLimitRefusal(
  result: Intent | null | undefined,
): string | null {
  if (result?.code !== "WORKSPACE_LIMIT_REACHED") return null;
  const folderLimit = result.addLimit;
  return folderLimit !== undefined
    ? `Farol can hold ${folderLimit} folders. Remove one first.`
    : "The folder list is full. Remove one first.";
}

/**
 * Why no folder is shared where the saved list is more than a publication
 * holds, null where it fits. A folder without its identity is not part of one.
 */
export function folderLimitNotice(set: FolderSet): string | null {
  if (!set) return null;
  const { identified, exclusions, folderLimit, exclusionLimit } = set;
  const over = identified - folderLimit;
  if (over > 0)
    return `Farol can hold ${folderLimit} folders and shares none while there are more. Remove ${over === 1 ? "one" : over} first.`;
  return exclusions > exclusionLimit
    ? `Farol can hold ${exclusionLimit} excluded paths in all and shares no folder while there are more. Remove a folder that has excluded paths.`
    : null;
}
