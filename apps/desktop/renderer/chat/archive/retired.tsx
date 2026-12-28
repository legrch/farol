import { useMemo } from "react";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import { StoredReplies, type ArchiveReads } from "./archive";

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
  const api = useMemo<ArchiveReads>(() => {
    const absent = () => Promise.reject(new Error("RETIRED_REPLY_UNAVAILABLE"));
    return {
      list: (after) => facade.listRetiredReplies?.(after) ?? absent(),
      read: (key, digest) => facade.readRetiredReply?.(key, digest) ?? absent(),
    };
  }, [facade]);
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
