import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { ChatHistory } from "./ChatHistory";

/** The saved answers as this window may read them now. */
export function SavedAnswers({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  return (
    <ChatHistory
      api={facade.history}
      context={
        snapshot.status === "current" ? snapshot.chatHistoryContext : null
      }
      epoch={snapshot.chatHistoryEpoch}
    />
  );
}
