// The owner saw the notice of a version.
import {
  InstalledUpdateViewSchema,
  updateOutcomeUnresolved,
} from "../../../../../src/modules/release/contract/installed";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import {
  dispatchUpdate,
  invokeTrackedUpdate,
  refusedUnavailable,
  type UpdateIntentPorts,
} from "./send";

export function seen(
  ports: UpdateIntentPorts,
  noticeKey: string | undefined,
): Promise<Intent> {
  const current = ports.snapshot().update;
  const notice = "notice" in current ? current.notice : undefined;
  const intents = ports.snapshot().intents;
  if (
    !notice ||
    notice.key !== noticeKey ||
    notice.seen ||
    notice.blockedBy ||
    intents.update?.state === "pending" ||
    intents.update?.state === "unknown" ||
    (current.phase === "failed" && updateOutcomeUnresolved(current.code)) ||
    (current.phase === "ready" && updateOutcomeUnresolved(current.blockedBy))
  )
    return Promise.resolve({
      id: "update-notice",
      state: "refused",
      code: "UPDATE_NOTICE_NOT_AVAILABLE",
    });
  return dispatchUpdate(
    ports,
    "update-notice",
    { action: "notice-seen", noticeKey },
    async (operationId) => {
      const revision = ports.revision();
      const reply = await invokeTrackedUpdate(
        ports,
        { kind: "notice-seen", noticeKey: notice.key },
        operationId,
      );
      const refused = refusedUnavailable(
        ports,
        "update-notice",
        reply,
        revision,
      );
      if (refused) return refused;
      const value = InstalledUpdateViewSchema.safeParse(reply);
      if (
        !value.success ||
        !("notice" in value.data) ||
        !value.data.notice ||
        value.data.notice.key !== notice.key ||
        JSON.stringify({ ...value.data, notice: undefined }) !==
          JSON.stringify({ ...current, notice: undefined })
      )
        return {
          id: "update-notice",
          state: "unknown",
          code: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
        };
      // The reply acknowledges its bound notice, not a newer event. The
      // command's own published event may already have supplied this state.
      if (ports.revision() === revision) ports.adopt(value.data);
      const blocked = value.data.notice.blockedBy;
      return {
        id: "update-notice",
        state: updateOutcomeUnresolved(blocked)
          ? "unknown"
          : blocked || !value.data.notice.seen
            ? "refused"
            : "applied",
        code:
          blocked ??
          (value.data.notice.seen ? null : "UPDATE_NOTICE_NOT_ACKNOWLEDGED"),
      };
    },
  );
}
