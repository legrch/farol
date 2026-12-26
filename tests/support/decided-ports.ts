import type { InstalledUpdaterPorts as Decided } from "../../src/modules/release/app/installed";
import type { InstalledUpdaterPorts } from "../../src/modules/release/contract/updater";

/**
 * The ports as the TypeScript class takes them, for tests that drive the effects
 * with it. It stands for Go's judgement of what a search found, and proves
 * nothing about it: the rule is domain/update/visible.go of the release module.
 */
export function decidedPorts(ports: InstalledUpdaterPorts): Decided {
  let shown = "";
  return {
    ...ports,
    discover: async () => {
      const found = await ports.discover();
      if (!found.ok) return found;
      const { release, choices } = found;
      if (!choices)
        return {
          ok: false,
          code: "UPDATE_PREFERENCES_UNREADABLE",
          recoveryRequired: true,
        };
      if (!release || release.version === choices.skippedVersion)
        return { ok: true, available: false };
      shown = release.buildId;
      return {
        ok: true,
        available: true,
        version: release.version,
        buildId: release.buildId,
        deferred:
          release.version === choices.deferredVersion ||
          release.buildId === found.declinedBuildId,
        ...(release.notes ? { notes: release.notes } : {}),
      };
    },
    download: (onProgress) => ports.download(shown, onProgress),
  };
}
