import type { RefObject } from "react";
import { unresolvedActions } from "../command/controls/unresolved";
import { ChatBrowser } from "../navigation/ChatBrowser";
import { Activity } from "../computer/activity/Activity";
import type { ActivityFilter } from "../computer/activity/model";
import type { useSetupIntents } from "../command/feedback/feedback";
import { PanelBoundary } from "../kit/PanelBoundary";
import { PageNoticeBar } from "./PageNoticeBar";
import { Home } from "../pages/homepage/Home";
import { Settings } from "../pages/settings/Settings";
import { Setup } from "../pages/setup/Setup";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { EngineStopped } from "./EngineStopped";
import { useScrollPositions } from "./hooks";
import { staleSentence } from "./model";

/** The page of the destination, under the notices about it. */
export function Stage({
  snapshot,
  facade,
  retained,
  onInputsChanged,
  filter,
  onFilter,
  heading,
}: Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  retained: ReturnType<typeof useSetupIntents>;
  onInputsChanged(changed: boolean): void;
  filter: ActivityFilter;
  onFilter(filter: ActivityFilter): void;
  heading: RefObject<HTMLHeadingElement | null>;
}>) {
  const destination = snapshot.destination;
  const scroll = useScrollPositions(destination);
  const stale = staleSentence(snapshot);
  return (
    <main
      ref={scroll.ref}
      className="stage"
      inert={snapshot.overlay !== "none"}
      onScrollCapture={scroll.onScrollCapture}
    >
      {destination.area === "chatgpt" &&
        !destination.taskId &&
        snapshot.pageNotice && (
          <PageNoticeBar
            notice={snapshot.pageNotice}
            onAnswer={(action, id) => facade.answerPageNotice?.(action, id)}
          />
        )}
      {snapshot.engine === "stopped" && (
        <EngineStopped snapshot={snapshot} facade={facade} />
      )}
      {stale && (
        <div className="notice" role="status">
          {stale}
          <button onClick={() => void facade.refresh()}>Refresh state</button>
        </div>
      )}
      <PanelBoundary key={destination.area}>
        {destination.area === "home" ? (
          <Home snapshot={snapshot} facade={facade} />
        ) : destination.area === "setup" ? (
          <Setup
            snapshot={snapshot}
            facade={facade}
            onInputsChanged={onInputsChanged}
          />
        ) : destination.area === "settings" ? (
          <Settings snapshot={snapshot} facade={facade} />
        ) : destination.area === "activity" ? (
          <div className="activity-page">
            {unresolvedActions(snapshot, retained).some(
              (action) => !action.inProgress,
            ) && (
              <button onClick={() => facade.overlay("unresolved-actions")}>
                Review unresolved actions
              </button>
            )}
            <Activity
              snapshot={snapshot}
              facade={facade}
              filter={filter}
              onFilter={onFilter}
              showList={true}
              heading={heading}
            />
          </div>
        ) : (
          <ChatBrowser snapshot={snapshot} facade={facade} />
        )}
      </PanelBoundary>
    </main>
  );
}
