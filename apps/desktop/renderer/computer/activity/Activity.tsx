import { useLayoutEffect, useRef, type RefObject } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { Icon } from "../../kit/Icon";
import { Commands } from "./Commands";
import { OperationsActivity } from "./OperationsActivity";
import { activitySelection, type ActivityFilter } from "./model";
import { ActivityDetails } from "./ActivityDetails";
import { ActivityNavigation } from "./ActivityNavigation";

export function Activity({
  snapshot,
  facade,
  filter,
  onFilter,
  showList,
  heading,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  filter: ActivityFilter;
  onFilter: (filter: ActivityFilter) => void;
  showList: boolean;
  heading: RefObject<HTMLHeadingElement | null>;
}) {
  const previousOverlay = useRef(snapshot.overlay);
  const previousSidebar = useRef(snapshot.sidebar);
  const { items, selected, missing, filtered } = activitySelection(
    snapshot,
    filter,
  );
  useLayoutEffect(() => {
    const returningFrom = previousOverlay.current;
    previousOverlay.current = snapshot.overlay;
    const before = previousSidebar.current;
    previousSidebar.current = snapshot.sidebar;
    // Widening or narrowing the sidebar leaves the focus on what did it.
    if (before !== snapshot.sidebar && before !== "overlay") return;
    if (
      snapshot.sidebar !== "overlay" &&
      snapshot.overlay === "none" &&
      (returningFrom === "none" || returningFrom === "activity")
    )
      heading.current?.focus({ preventScroll: true });
  }, [
    heading,
    snapshot.destination.activityId,
    snapshot.sidebar,
    snapshot.overlay,
  ]);
  const commands = facade.commands &&
    snapshot.status === "current" &&
    snapshot.runtime === "ready" && <Commands ask={facade.commands} />;
  if (
    snapshot.activityDiagnostics !== undefined ||
    snapshot.activity.some((row) => row.source)
  )
    return (
      <>
        {commands}
        <OperationsActivity snapshot={snapshot} facade={facade} />
      </>
    );
  const emptyTitle = missing
    ? "Event no longer available"
    : filter === "all" && !snapshot.activity.length
      ? "No activity yet"
      : !items.length
        ? "No events need attention"
        : "Selected event is outside this filter";
  const details =
    selected && !filtered ? (
      <ActivityDetails
        snapshot={snapshot}
        facade={facade}
        selected={selected}
      />
    ) : (
      <div className="activity-empty" role="status">
        <Icon name="activity" />
        <h2>{emptyTitle}</h2>
        <p>
          {missing
            ? "This event is no longer available in this window. Its absence does not establish an outcome."
            : filter === "all" && !snapshot.activity.length
              ? "Recorded task events appear here as work happens. Only recorded metadata is shown."
              : "Choose All activity or select a matching event to inspect recorded work."}
        </p>
        {filter === "attention" && (
          <button
            type="button"
            onClick={(event) => {
              const dialog = event.currentTarget.closest("dialog");
              const target = dialog
                ? dialog.querySelector<HTMLButtonElement>(
                    'button[aria-label="Close"]',
                  )
                : heading.current;
              onFilter("all");
              target?.focus();
            }}
          >
            Show all activity
          </button>
        )}
      </div>
    );
  return (
    <>
      {commands}
      <p className="description">
        Recorded stages and outcomes, without storing the conversation itself.
      </p>
      {showList && (
        <ActivityNavigation
          items={items}
          snapshot={snapshot}
          facade={facade}
          filter={filter}
          onFilter={onFilter}
        />
      )}
      {details}
    </>
  );
}
