import { useMemo } from "react";
import { StoredReplies } from "../../../apps/desktop/renderer/recovery/archive";
import type { RendererFacade, WindowSnapshot } from "./contract";

const busyObservation = (_value: boolean) => {};

/** Current session read authority only; remount on every context/epoch change. */
export function RetiredReplies({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  const context = snapshot.chatHistoryContext;
  const key = JSON.stringify([
    snapshot.status,
    snapshot.chatHistoryEpoch,
    context?.profileId,
    context?.backendGeneration,
  ]);
  const api = useMemo(
    () => ({
      read: async (request: unknown) => {
        const query = request as
          | { kind: "archive-list"; after: string }
          | { kind: "archive-read"; key: string; digest: string };
        const data = await (query.kind === "archive-list"
          ? facade.listRetiredReplies?.(query.after)
          : facade.readRetiredReply?.(query.key, query.digest));
        if (!data) throw new Error("RETIRED_REPLY_UNAVAILABLE");
        return { status: "ok", data };
      },
    }),
    [facade],
  );
  return (
    <StoredReplies
      key={key}
      api={api}
      available={
        snapshot.status === "current" &&
        context !== null &&
        facade.listRetiredReplies !== undefined
      }
      starting={false}
      otherBusy={false}
      onBusy={busyObservation}
      context="retired"
    />
  );
}
