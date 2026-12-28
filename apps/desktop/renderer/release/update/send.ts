// What the update's operations share: one command's identity and settlement,
// the call to the bridge, and what of its reply may be adopted.
import {
  InstalledUpdateViewSchema,
  updateOutcomeUnresolved,
  type InstalledUpdateView,
} from "../../../../../src/modules/release/contract/installed";
import type { Intent } from "../../contract/intent";
import type { PreloadApi } from "../../contract/preload";
import type { UpdateAction } from "./model";
import type { WindowSnapshot } from "../../contract/snapshot";

/** What the update intents read and write; the controller owns every one. */
export type UpdateIntentPorts = Readonly<{
  /** The two bridge calls an update intent may make. */
  api: Pick<PreloadApi, "installedUpdate" | "settleUpdateDirect">;
  /** The live window snapshot, read again at every decision. */
  snapshot: () => WindowSnapshot;
  /** The controller's idempotent intention dispatcher. */
  dispatch: (
    key: string,
    payload: unknown,
    run: () => Promise<Intent>,
  ) => Promise<Intent>;
  /** Adopt an update observation; it also advances the shared revision. */
  adopt: (value: unknown) => void;
  /**
   * The shared update revision. It is a getter on the controller's single
   * counter, never a copy, so every adopted observation fences older replies.
   */
  revision: () => number;
}>;

export function dispatchUpdate(
  ports: UpdateIntentPorts,
  key: string,
  payload: unknown,
  run: (operationId: string) => Promise<Intent>,
): Promise<Intent> {
  let operationId: string | undefined;
  const result = ports.dispatch(key, payload, () => {
    operationId = crypto.randomUUID();
    return run(operationId);
  });
  return result.then((intent) => {
    if (operationId && intent.state !== "pending")
      ports.api.settleUpdateDirect?.({
        operationId,
        outcome: intent.state,
      });
    return intent;
  });
}

// A refusal of the next command does not take an unknown outcome off the
// window.
function adoptUnavailable(
  ports: UpdateIntentPorts,
  view: InstalledUpdateView,
  revision: number,
): void {
  const { update: shown } = ports.snapshot();
  if (
    (shown.phase === "failed" &&
      (shown.recoveryRequired || updateOutcomeUnresolved(shown.code))) ||
    (shown.phase === "ready" && updateOutcomeUnresolved(shown.blockedBy))
  )
    return;
  if (ports.revision() === revision) ports.adopt(view);
}

// The updater takes no command any more, so this one changed nothing.
export function refusedUnavailable(
  ports: UpdateIntentPorts,
  id: string,
  value: unknown,
  revision: number,
  choice?: "automaticUpdatePreference" | "installOnQuitPreference",
): Intent | null {
  const view = InstalledUpdateViewSchema.safeParse(value);
  if (!view.success || view.data.phase !== "unavailable") return null;
  // The updater was lost while this very choice was being written.
  if (choice && view.data[choice]?.status === "unknown") return null;
  adoptUnavailable(ports, view.data, revision);
  return { id, state: "refused", code: view.data.code };
}

export function invokeTrackedUpdate(
  ports: UpdateIntentPorts,
  command: Parameters<PreloadApi["installedUpdate"]>[0],
  operationId: string,
): Promise<unknown> {
  return ports.api.settleUpdateDirect
    ? ports.api.installedUpdate(command, operationId)
    : ports.api.installedUpdate(command);
}

/**
 * A command on the update itself, under the one "update" intent. `refuse` reads
 * an understood reply, after what may be adopted of it was, for what makes this
 * command a refusal whatever the phase.
 */
export function sendUpdate(
  ports: UpdateIntentPorts,
  action: UpdateAction,
  version: string | undefined,
  command: Parameters<PreloadApi["installedUpdate"]>[0],
  refuse?: (reply: InstalledUpdateView) => Intent | null,
): Promise<Intent> {
  return dispatchUpdate(
    ports,
    "update",
    { action, version },
    async (operationId) => {
      const revision = ports.revision();
      const value = InstalledUpdateViewSchema.safeParse(
        await invokeTrackedUpdate(ports, command, operationId),
      );
      if (!value.success)
        return {
          id: "update",
          state: "unknown",
          code: "UPDATE_OUTCOME_UNKNOWN",
        };
      // The reply settles this command, not a more recent progress observation.
      if (value.data.phase === "unavailable")
        adoptUnavailable(ports, value.data, revision);
      else if (ports.revision() === revision) ports.adopt(value.data);
      const refused = refuse?.(value.data);
      if (refused) return refused;
      return {
        id: "update",
        state:
          value.data.phase === "unavailable"
            ? "refused"
            : value.data.phase === "failed"
              ? updateOutcomeUnresolved(value.data.code)
                ? "unknown"
                : "refused"
              : "applied",
        code:
          value.data.phase === "failed" || value.data.phase === "unavailable"
            ? value.data.code
            : null,
      };
    },
  );
}
