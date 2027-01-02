// Where the window's own preferences stay between its documents. Storage is
// asked for inside each call: reading it can throw.
import {
  parseNavigationShortcuts,
  type NavigationShortcuts,
} from "../../ipc/shell/shortcuts";
import type { Appearance } from "../contract/snapshot";

const APPEARANCE_ITEM = "farol.appearance.v1";
const SHORTCUTS_ITEM = "farol.navigation-shortcuts.v1";

type Kept = () => Storage;

export function keepAppearance(storage: Kept, value: Appearance): void {
  try {
    storage().setItem(APPEARANCE_ITEM, JSON.stringify(value));
  } catch {
    /* Preference persistence does not grant authority. */
  }
}

export function keepShortcuts(storage: Kept, value: NavigationShortcuts): void {
  try {
    storage().setItem(SHORTCUTS_ITEM, JSON.stringify(value));
  } catch {
    /* Retain active preference. */
  }
}

const known = (allowed: readonly string[], value: unknown): boolean =>
  typeof value === "string" && allowed.includes(value);

/** Applies a stored appearance only where every part of it is known. */
export function restoreAppearance(
  storage: Kept,
  apply: (value: Appearance) => void,
): void {
  try {
    const stored: unknown = JSON.parse(
      storage().getItem(APPEARANCE_ITEM) ?? "null",
    );
    if (
      stored &&
      typeof stored === "object" &&
      "theme" in stored &&
      "accent" in stored &&
      "font" in stored &&
      known(["light", "graphite", "system"], stored.theme) &&
      known(["iris", "cobalt", "amber"], stored.accent) &&
      known(["geist", "system"], stored.font)
    )
      apply({
        theme: stored.theme as Appearance["theme"],
        accent: stored.accent as Appearance["accent"],
        font: stored.font as Appearance["font"],
      });
  } catch {
    /* Retain valid defaults. */
  }
}

/** Activates stored shortcuts; what cannot be read or applied is left off. */
export async function restoreShortcuts(
  storage: Kept,
  apply: (value: NavigationShortcuts) => Promise<unknown>,
): Promise<void> {
  try {
    const stored = parseNavigationShortcuts(
      JSON.parse(storage().getItem(SHORTCUTS_ITEM) ?? "null"),
    );
    if (stored) await apply(stored);
  } catch {
    /* Invalid preferences do not activate shortcuts. */
  }
}
