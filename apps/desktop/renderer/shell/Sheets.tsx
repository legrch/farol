import type { RefObject } from "react";
import { Activity } from "../computer/activity/Activity";
import type { ActivityFilter } from "../computer/activity/model";
import { RetiredReplies } from "../chat/archive/RetiredReplies";
import { SavedAnswers } from "../chat/history/SavedAnswers";
import { PanelBoundary } from "../kit/PanelBoundary";
import { Overlay } from "../kit/Overlay";
import { FarolWork } from "../task/FarolWork";
import { UnresolvedSheet } from "../command/controls/UnresolvedSheet";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { ChatDirect } from "../chat/direct/ChatDirect";
import { ChatReadonly } from "../chat/readonly/ChatReadonly";
import { TaskEditor } from "../task/TaskEditor";
import { Search } from "./Search";

type SheetsProps = Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  filter: ActivityFilter;
  onFilter(filter: ActivityFilter): void;
  heading: RefObject<HTMLHeadingElement | null>;
}>;

/** The sheet that is open over the page. */
export function Sheets({
  snapshot,
  facade,
  filter,
  onFilter,
  heading,
}: SheetsProps) {
  switch (snapshot.overlay) {
    case "chat-conversations":
      return (
        <Overlay
          title="Chat conversations"
          onClose={() => facade.overlay("none")}
        >
          <PanelBoundary>
            <FarolWork snapshot={snapshot} facade={facade} />
            <ChatDirect snapshot={snapshot} facade={facade} />
            <ChatReadonly snapshot={snapshot} facade={facade} />
            <SavedAnswers snapshot={snapshot} facade={facade} />
            <RetiredReplies snapshot={snapshot} facade={facade} />
          </PanelBoundary>
        </Overlay>
      );
    case "activity":
      return (
        <Overlay title="Recorded event" onClose={() => facade.overlay("none")}>
          <Activity
            snapshot={snapshot}
            facade={facade}
            filter={filter}
            onFilter={onFilter}
            showList={false}
            heading={heading}
          />
        </Overlay>
      );
    case "search":
      return <Search snapshot={snapshot} facade={facade} />;
    case "unresolved-actions":
      return (
        <Overlay
          title="Unresolved actions"
          className="unresolved-actions-sheet"
          onClose={() => facade.overlay("none")}
        >
          <UnresolvedSheet snapshot={snapshot} facade={facade} />
        </Overlay>
      );
    case "task":
      return (
        <Overlay title="Chat options" onClose={() => facade.overlay("none")}>
          <TaskEditor
            key={snapshot.destination.taskId}
            snapshot={snapshot}
            facade={facade}
          />
        </Overlay>
      );
    default:
      return null;
  }
}
