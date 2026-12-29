import type { Kind } from "../../command/admission/kind";

// The commands whose whole effect the saved settings show. A key, a running
// connector and a test in ChatGPT are not in them, and the access checks have
// their own stricter readback.
const shownBySettings = new Set<Kind>([
  "computer.rename",
  "computer.add-workspace",
  "computer.remove-workspace",
  "computer.update-exclusions",
  "computer.update-access",
  "computer.update-git-history",
  "computer.update-commands",
  "computer.update-file-policy",
  "computer.keep-settings",
  "host.select-codex",
  "host.select-discovered-codex",
  "host.verify-codex",
  "host.remove-codex",
  "host.clear-codex-tasks",
  "connector.select-chatgpt-app",
  "setup.progress",
]);

/** Whether the saved settings show the whole effect of the command. */
export function savedWhole(kind: string | undefined): boolean {
  return shownBySettings.has(kind as Kind);
}
