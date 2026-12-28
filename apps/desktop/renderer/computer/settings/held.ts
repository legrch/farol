// What Go still withholds after a change of the saved settings, and what a
// change that was saved, or may have been, still has to say.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

export const MAY_NOT_OUTLIVE = "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART";
// What a change that was saved, or may have been, still has to say: something of
// it was not confirmed or not recorded. Told as what is said on every step is,
// over anything else the step says.
const SAID_AFTER_SAVING: Readonly<Record<string, string>> = {
  CONNECTOR_STOP_UNCONFIRMED:
    "Saved. Farol could not confirm that the connection stopped. Quit Farol and open it again.",
  SETTINGS_SAVED_ACCESS_HELD:
    "Saved. Farol stopped serving the earlier access but could not record that. Quit Farol and open it again. If this stays, export a diagnostic for support.",
  SETTINGS_SAVED_ACCESS_UNPROVEN:
    "Saved, but Farol cannot confirm that the earlier access has ended. Quit Farol and open it again.",
  [MAY_NOT_OUTLIVE]:
    "Farol could not confirm that this change was saved. It stopped serving your files now, but a restart of Farol may give back the access you took away. Make the change again. If Farol refuses it, quit Farol, open it again and make the change at once.",
};
export function savedCaveat(result: Intent | null | undefined): string | null {
  // Unproven access and an unproven save are no success; the others are told of
  // one.
  const state =
    result?.code === "SETTINGS_SAVED_ACCESS_UNPROVEN" ||
    result?.code === MAY_NOT_OUTLIVE
      ? "unknown"
      : "applied";
  if (result?.state !== state) return null;
  return SAID_AFTER_SAVING[result.code ?? ""] ?? null;
}
export const CHANGE_NOT_SAVED = "SETTINGS_CHANGE_NOT_SAVED";
// What the answers to a change of access say that Go withholds since, each until
// the owner keeps what is saved.
export const WITHHELD_SINCE: ReadonlySet<string> = new Set([
  CHANGE_NOT_SAVED,
  "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
  MAY_NOT_OUTLIVE,
]);
// A change that was refused, and one that a lost core never answered: whether the
// second was saved is not known. What stays allowed is named where Farol knows.
const heldChange = (stays: string) =>
  `Farol stopped serving your files: your last change of access may not have been saved. ${stays} Make the change again, or use these settings as they are.`;
export const HELD_CHANGE = heldChange("Look at the folders and their access.");
export const KEEP_SETTINGS = "Use these settings";
/** Go serves nothing until the owner makes his change again or keeps what is saved. */
export function changeHeld(snapshot: WindowSnapshot): boolean {
  return (
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.accessHeld === CHANGE_NOT_SAVED
  );
}
// Go holds access that it took away and could not record until it ends, so the
// sentence stays with the snapshot, whatever the last press answered. So does
// the one about a change that was not saved, until the owner's next change.
export function heldSaid(snapshot: WindowSnapshot): string | null {
  const configuration = snapshot.configuration;
  const held =
    configuration?.status === "ready" ? configuration.accessHeld : undefined;
  if (!held) return null;
  if (held !== CHANGE_NOT_SAVED) return SAID_AFTER_SAVING[held]!;
  const stays =
    configuration?.status === "ready" ? configuration.accessStays : undefined;
  if (!stays) return HELD_CHANGE;
  return heldChange(
    stays.allowed === "folder"
      ? `The folder ${stays.folder} is still allowed.`
      : `Writing in the folder ${stays.folder} is still allowed.`,
  );
}
