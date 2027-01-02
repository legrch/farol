import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { StoredReplies } from "./StoredReplies";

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
  return (
    <StoredReplies
      key={key}
      api={facade.archive}
      available={snapshot.status === "current" && context !== null}
    />
  );
}
