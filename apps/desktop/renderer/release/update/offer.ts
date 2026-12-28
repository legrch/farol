// What is done with one offered version: download it, skip it or leave it.
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { sendUpdate, type UpdateIntentPorts } from "./send";

const unavailable: Intent = {
  id: "update",
  state: "refused",
  code: "UPDATE_NOT_AVAILABLE",
};

export function offer(
  ports: UpdateIntentPorts,
  action: "download" | "skip" | "later",
  offered: string | undefined,
): Promise<Intent> {
  if (action !== "later" && ports.snapshot().update.phase !== "available")
    return Promise.resolve({ ...unavailable });
  if (!offered) return Promise.resolve({ ...unavailable });
  return sendUpdate(
    ports,
    action,
    offered,
    { kind: action, offer: offered },
    (reply) => {
      if (action !== "later") return null;
      // A newer offer, shown or replied, was not the one left for later.
      for (const shown of [ports.snapshot().update, reply]) {
        if (
          (shown.phase === "ready" || shown.phase === "available") &&
          shown.offer !== offered
        )
          return { ...unavailable };
      }
      return null;
    },
  );
}
