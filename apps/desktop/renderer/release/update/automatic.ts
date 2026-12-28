// The choice to download and install updates by itself.
import { InstalledUpdateViewSchema } from "../../../../../src/modules/release/contract/installed";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { automaticUpdateAvailable } from "../../../../../src/ui/renderer/update-eligibility";
import {
  dispatchUpdate,
  invokeTrackedUpdate,
  refusedUnavailable,
  type UpdateIntentPorts,
} from "./send";

export function setAutomaticDownloads(
  ports: UpdateIntentPorts,
  enabled: boolean,
): Promise<Intent> {
  const key = "update-automatic-downloads";
  const current = ports.snapshot();
  const preference = current.update.automaticUpdatePreference;
  if (!automaticUpdateAvailable(current))
    return Promise.resolve({
      id: key,
      state: "refused",
      code: "UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE",
    });
  if (
    preference?.status === "confirmed" &&
    preference.enabled === enabled &&
    preference.scope === "download-and-install"
  )
    return Promise.resolve({ id: key, state: "applied", code: null });
  return dispatchUpdate(ports, key, enabled, async (operationId) => {
    const revision = ports.revision();
    const reply = await invokeTrackedUpdate(
      ports,
      {
        kind: "set-automatic-update-preference",
        enabled,
        scope: "download-and-install",
      },
      operationId,
    );
    const refused = refusedUnavailable(
      ports,
      key,
      reply,
      revision,
      "automaticUpdatePreference",
    );
    if (refused) return refused;
    const parsed = InstalledUpdateViewSchema.safeParse(reply);
    if (!parsed.success || !parsed.data.automaticUpdatePreference)
      return {
        id: key,
        state: "unknown",
        code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      };
    if (ports.revision() === revision) ports.adopt(parsed.data);
    const result = parsed.data.automaticUpdatePreference;
    return result.status === "confirmed" &&
      result.enabled === enabled &&
      result.scope === "download-and-install"
      ? { id: key, state: "applied", code: null }
      : result.status === "blocked"
        ? { id: key, state: "refused", code: result.code }
        : {
            id: key,
            state: "unknown",
            code:
              result.status === "unknown"
                ? result.code
                : "UPDATE_AUTOMATIC_PREFERENCE_ACK_MISMATCH",
          };
  });
}
