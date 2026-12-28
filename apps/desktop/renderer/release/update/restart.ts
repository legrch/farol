// The restart into a downloaded version.
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { confirmedRestartAllowed } from "../../../../../src/ui/renderer/update-eligibility";
import { sendUpdate, type UpdateIntentPorts } from "./send";

const notReady: Intent = {
  id: "update",
  state: "refused",
  code: "UPDATE_NOT_READY",
};

export function restart(
  ports: UpdateIntentPorts,
  action: "restart" | "restart-confirmed",
  version: string | undefined,
): Promise<Intent> {
  const state = ports.snapshot().update;
  if (action === "restart") {
    if (state.phase !== "ready" || state.blockedBy !== null)
      return Promise.resolve({ ...notReady });
    return sendUpdate(ports, action, version, { kind: action });
  }
  // A confirmation holds for the version it named and no other.
  if (
    !confirmedRestartAllowed(state) ||
    state.phase !== "ready" ||
    state.version !== version
  )
    return Promise.resolve({ ...notReady });
  return sendUpdate(ports, action, version, {
    kind: action,
    version: version!,
  });
}
