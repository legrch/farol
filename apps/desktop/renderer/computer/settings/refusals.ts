// What a refused change of the saved settings says, whichever command made it.
import { STOP_INTENT } from "../../command/feedback/stop";
import type { Intent } from "../../contract/intent";
import { CHANGE_NOT_SAVED, HELD_CHANGE } from "./held";

export const STOP_UNFINISHED = "AUTHORITY_STOP_UNFINISHED";
/** A refused write, by what had already happened when it was refused. */
export const NOT_SAVED: Readonly<Record<string, string>> = {
  SETTINGS_NOT_SAVED:
    "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
  SETTINGS_NOT_SAVED_CONNECTION_STOPPED:
    "Not saved: Farol stopped the connection for this change, but could not write its settings. Try again, then connect again.",
  SETTINGS_NOT_SAVED_KEY_SAVED:
    "Your connection details are saved, but Farol could not record the connection in its settings. Press Connect again.",
  SETTINGS_NOT_SAVED_FOLDER_SAVED:
    "The folder is saved, its check is not. Check it again.",
};
/** Why a change of the folders or of the connection was not made. */
export const NOT_CHANGED: Readonly<Record<string, string>> = {
  ...NOT_SAVED,
  AUTHORITY_CHANGE_IN_PROGRESS:
    "Not changed: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.",
  AUTHORITY_STOP_UNFINISHED:
    "Not changed: an earlier change did not finish. Quit Farol, open it again and make the change. If this stays, export a diagnostic for support.",
};
// The sentences a page must show whatever step is open: each alone says what to
// do, so it comes before older and general refusals. One with an id is said of
// that command only; the id of a key change goes on with its operation.
const SAID_ON_EVERY_STEP: readonly {
  code: string;
  id?: string;
  said: string;
}[] = [
  {
    code: "AUTHORITY_STOP_UNFINISHED",
    id: STOP_INTENT,
    said: "Not disconnected: an earlier change did not finish. Quit Farol and open it again. If this stays, export a diagnostic for support.",
  },
  {
    code: "AUTHORITY_STOP_UNFINISHED",
    id: "settings:connector.save-and-connect:",
    said: "Not connected: an earlier change did not finish. Quit Farol, open it again and enter the key again. If this stays, export a diagnostic for support.",
  },
  ...["settings:connector.start:", "settings:connector.repair:"].map((id) => ({
    code: "AUTHORITY_STOP_UNFINISHED",
    id,
    said: "Not connected: an earlier change did not finish. Quit Farol, open it again and connect again. If this stays, export a diagnostic for support.",
  })),
  // A confirmed step says too that a narrowing or removal was not saved: the owner
  // has to make it again. Access is withheld for it only where the state says so.
  {
    code: "SETTINGS_CHANGE_NOT_SAVED",
    said: "This change was not saved. Make it again.",
  },
  {
    code: "SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
    said: NOT_SAVED.SETTINGS_NOT_SAVED_CONNECTION_STOPPED!,
  },
  {
    code: "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
    said: "This change was not saved. Farol stopped serving your files now, but a restart of Farol would give back the access you took away. Make the change again.",
  },
];
// The connection refused over such a change, which is not a change itself.
export const refusedOverChange = (result: Intent): boolean =>
  result.code === CHANGE_NOT_SAVED &&
  result.id.startsWith("settings:connector.");
// Full access that is saved names only what was not restored after it. Nothing
// of it is repeated without the owner.
function savedNotRestored(guide: Intent["guide"]): string {
  const connection = guide?.step === "start";
  const what = connection ? "connection" : "folder check";
  const way = connection ? "Choose Connect." : "Check the folder again.";
  if (guide?.state === "unknown")
    return `Full access is saved, but Farol could not confirm the ${what}. Refresh status to see it. Do not repeat it.`;
  return guide?.state === "changed"
    ? `Full access is saved, but the folders or settings changed, so the ${what} was not restored. ${way}`
    : `Full access is saved, but the ${what} was not restored. ${way}`;
}
export function everyStepRefusal(
  result: Intent | null | undefined,
): string | null {
  // Its code holds over an outcome that is unknown too.
  if (result?.code === "SETTINGS_SAVED_NOT_RESTORED")
    return savedNotRestored(result.guide);
  if (result?.state !== "refused") return null;
  if (refusedOverChange(result)) return HELD_CHANGE;
  return (
    SAID_ON_EVERY_STEP.find(
      (row) => row.code === result.code && result.id.startsWith(row.id ?? ""),
    )?.said ?? null
  );
}

/** Said of every command that needed the settings: nothing is wrong with what it was for. */
export const SETTINGS_UNUSABLE =
  "Farol could not use its settings just now. Try again; if it keeps failing, quit and reopen Farol.";
