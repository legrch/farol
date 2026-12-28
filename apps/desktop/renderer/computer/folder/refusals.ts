import type { Intent } from "../../../../../src/ui/renderer/contract";
import { NOT_CHANGED, STOP_UNFINISHED } from "../settings/refusals";

// What Go still refuses a change of the folders for, and what ends it.
export const folderChange =
  /^settings:computer\.(?:choose-workspace|add-workspace|remove-workspace|update-access|update-commands|update-file-policy|keep-settings):/u;

/** Why a change of the folders was not made, where the window knows. */
export function folderRefusal(
  result: Intent | null | undefined,
): string | null {
  if (result?.state !== "refused") return null;
  // The unfinished Stop holds every change of the authority, not of folders only.
  const told =
    folderChange.test(result.id) ||
    (result.code === STOP_UNFINISHED &&
      /^settings:(?:computer|host)\./u.test(result.id));
  return told ? (NOT_CHANGED[result.code ?? ""] ?? null) : null;
}
