// The support file: when it may be saved, and that it holds nothing up.
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Intent } from "../../contract/intent";

/**
 * A support export changes no state of Farol, and a second one is harmless:
 * whatever became of it, its intention fences no other command, setup,
 * connection or update and is no unresolved action.
 */
export function fencesNothing(id: string): boolean {
  return id.startsWith("settings:support.export:");
}

/** Only a pending export stops a second one. After an unknown one the owner
 * looks in the folder and may save again. */
export function supportExportAllowed(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
): boolean {
  const id = "settings:support.export:";
  return (
    supportExportAdmitted(snapshot) &&
    ![snapshot.intents[id], ...local.filter((item) => item.id === id)].some(
      (intent) => intent?.state === "pending",
    )
  );
}

// The report is wanted when something is broken, so settings, runtime and core
// need not be well: the window must only have heard its build from main.
export function supportExportAdmitted(snapshot: WindowSnapshot): boolean {
  return Boolean(snapshot.buildId) && snapshot.status !== "incompatible";
}
