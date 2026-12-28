import { useRef } from "react";
import type { RefObject } from "react";
import { Activity } from "../computer/activity/activity";
import type { ActivityFilter } from "../computer/activity/model";
import { DeepTestPrompt } from "../computer/check/deep";
import type { useFullCheck } from "../computer/check/full";
import { FullCheckMenu } from "../computer/check/menu";
import { RetiredReplies } from "../chat/archive/retired";
import { SavedAnswers } from "../chat/history/saved";
import { PanelBoundary } from "../kit/boundary";
import { Overlay } from "../overlay";
import { Update } from "../release/update/sheet";
import { FarolWork } from "../task/work/work";
import { UnresolvedSheet } from "../unresolved";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";
import { ChatDirect } from "../chat/direct/direct";
import { ChatReadonly } from "../chat/readonly/page";
import { TaskEditor } from "../../../../src/ui/renderer/task";
import { Search } from "./search";

type SheetsProps = Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  fullCheck: ReturnType<typeof useFullCheck>;
  filter: ActivityFilter;
  onFilter(filter: ActivityFilter): void;
  heading: RefObject<HTMLHeadingElement | null>;
}>;

/** The sheet that is open over the page. */
export function Sheets(props: SheetsProps) {
  // Keyed: a sheet that replaces another is a new one, never its reuse.
  return <Sheet key={props.snapshot.overlay} {...props} />;
}

function Sheet({
  snapshot,
  facade,
  fullCheck,
  filter,
  onFilter,
  heading,
}: SheetsProps) {
  const first = useRef<HTMLButtonElement>(null);
  switch (snapshot.overlay) {
    case "connection-tests":
      return (
        <Overlay
          title="Checks"
          className="connection-tests-menu"
          initialFocus={first}
          onClose={() => facade.overlay("none")}
        >
          <FullCheckMenu
            snapshot={snapshot}
            facade={facade}
            intent={fullCheck.intent}
            run={fullCheck.run}
            first={first}
          />
        </Overlay>
      );
    case "deep-test":
      return (
        <Overlay
          title="Previous check results"
          className="deep-test-sheet"
          onClose={() => facade.overlay("none")}
        >
          <DeepTestPrompt snapshot={snapshot} facade={facade} />
        </Overlay>
      );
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
    case "update-recovery":
      return <Update snapshot={snapshot} facade={facade} />;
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
