import type { SettingsPage } from "../navigation/destinations";

/** Settings pages in rail order, with their headings. */
export const pages: readonly [SettingsPage, string][] = [
  ["general", "General"],
  ["claude", "Claude"],
  ["appearance", "Appearance"],
  ["shortcuts", "Keyboard shortcuts"],
];
