// The choice to install a downloaded update on a normal Quit.
import { InstalledUpdateViewSchema } from "../../../../../src/modules/release/contract/installed";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import {
  canSetInstallOnQuitPreference,
  installOnQuitPreferenceEligible,
} from "../../snapshot";
import {
  dispatchUpdate,
  invokeTrackedUpdate,
  refusedUnavailable,
  type UpdateIntentPorts,
} from "./send";

/** `facade` is the controller itself: the setter must be one it exposes. */
export function setInstallOnQuitPreference(
  ports: UpdateIntentPorts,
  enabled: boolean,
  facade: RendererFacade,
): Promise<Intent> {
  const key = "update-install-on-quit";
  const retained = ports.snapshot().intents[key];
  if (retained?.state === "unknown") return Promise.resolve(retained);
  if (
    typeof enabled !== "boolean" ||
    !canSetInstallOnQuitPreference(ports.snapshot(), facade)
  )
    return Promise.resolve({
      id: key,
      state: "refused",
      code: "UPDATE_QUIT_PREFERENCE_UNAVAILABLE",
    });
  if (ports.snapshot().update.installOnQuitPreference?.enabled === enabled)
    return Promise.resolve({ id: key, state: "applied", code: null });
  return dispatchUpdate(ports, key, enabled, async (operationId) => {
    // The digest await may have delivered a new admission fence. This
    // command's own pending intent is a latch, not an eligibility failure.
    if (!installOnQuitPreferenceEligible(ports.snapshot()))
      return {
        id: key,
        state: "refused",
        code: "UPDATE_QUIT_PREFERENCE_UNAVAILABLE",
      };
    const revision = ports.revision();
    const reply = await invokeTrackedUpdate(
      ports,
      { kind: "set-install-on-quit-preference", enabled },
      operationId,
    );
    const refused = refusedUnavailable(
      ports,
      key,
      reply,
      revision,
      "installOnQuitPreference",
    );
    if (refused) return refused;
    const parsed = InstalledUpdateViewSchema.safeParse(reply);
    if (!parsed.success || !parsed.data.installOnQuitPreference)
      return {
        id: key,
        state: "unknown",
        code: "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
      };
    if (ports.revision() === revision) ports.adopt(parsed.data);
    const result = parsed.data.installOnQuitPreference;
    return result.status === "confirmed" && result.enabled === enabled
      ? { id: key, state: "applied", code: null }
      : result.status === "blocked"
        ? { id: key, state: "refused", code: result.code }
        : {
            id: key,
            state: "unknown",
            code:
              result.status === "unknown"
                ? result.code
                : "UPDATE_QUIT_PREFERENCE_ACK_MISMATCH",
          };
  });
}
