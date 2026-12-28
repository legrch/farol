// When the owner may choose to install a downloaded update on a normal Quit.
import type { RendererFacade } from "../../contract/facade";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { updateOutcomeUnresolved } from "../../../../../src/modules/release/contract/installed";

// This additive renderer capability stays within the controller slice while
// transitional facades without it remain observation-only.
export type InstallOnQuitFacade = RendererFacade & {
  setInstallOnQuitPreference(enabled: boolean): Promise<Intent>;
};
export function installOnQuitPreferenceEligible(
  snapshot: WindowSnapshot,
): boolean {
  const update = snapshot.update;
  const unsettled = (key: string) =>
    snapshot.intents[key]?.state === "pending" ||
    snapshot.intents[key]?.state === "unknown";
  return (
    snapshot.environment === "preview" &&
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    Boolean(snapshot.buildId) &&
    update.installOnQuitPreference?.status === "confirmed" &&
    update.installOnQuitPreference.scope === "install-on-normal-quit" &&
    snapshot.intents["update-install-on-quit"]?.state !== "unknown" &&
    snapshot.intents["update-automatic-downloads"]?.state !== "pending" &&
    !unsettled("update") &&
    !(update.phase === "ready" && updateOutcomeUnresolved(update.blockedBy)) &&
    (update.phase === "idle" ||
      update.phase === "available" ||
      update.phase === "ready" ||
      (update.phase === "failed" &&
        !update.recoveryRequired &&
        !updateOutcomeUnresolved(update.code)))
  );
}
export function canSetInstallOnQuitPreference(
  snapshot: WindowSnapshot,
  facade: RendererFacade,
): facade is InstallOnQuitFacade {
  return (
    "setInstallOnQuitPreference" in facade &&
    typeof facade.setInstallOnQuitPreference === "function" &&
    snapshot.intents["update-install-on-quit"]?.state !== "pending" &&
    installOnQuitPreferenceEligible(snapshot)
  );
}
