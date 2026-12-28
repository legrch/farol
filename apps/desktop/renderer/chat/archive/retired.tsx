import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import { StoredReplies } from "./archive";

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
