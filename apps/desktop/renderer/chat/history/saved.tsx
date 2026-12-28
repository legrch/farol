import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import { ChatHistory } from "./history";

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
      api={{
        list: (offset) => facade.listChatHistory(offset),
        read: (offset, key) => facade.readChatHistory(offset, key),
      }}
      context={
        snapshot.status === "current" ? snapshot.chatHistoryContext : null
      }
      epoch={snapshot.chatHistoryEpoch}
    />
  );
}
