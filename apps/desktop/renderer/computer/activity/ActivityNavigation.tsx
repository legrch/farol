import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { ActivityTime } from "./ActivityTime";
import { activityPhase, type ActivityFilter } from "./model";
import type { ActivityEntry } from "./entry";

export function ActivityNavigation({
  items,
  snapshot,
  facade,
  filter,
  onFilter,
}: {
  items: readonly ActivityEntry[];
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  filter: ActivityFilter;
  onFilter: (filter: ActivityFilter) => void;
}) {
  const selectedId = snapshot.destination.activityId ?? items[0]?.id;
  return (
    <div className="activity-navigation">
      <p className="description">Events you can inspect.</p>
      <label className="activity-filter">
        Activity filter
        <select
          value={filter}
          onChange={(event) =>
            onFilter(event.target.value === "attention" ? "attention" : "all")
          }
        >
          <option value="all">All activity</option>
          <option value="attention">Needs attention</option>
        </select>
      </label>
      <nav aria-label="Recorded events">
        {items.map((event) => (
          <button
            type="button"
            className="activity-row"
            key={event.id}
            aria-current={selectedId === event.id ? "page" : undefined}
            onClick={() =>
              facade.navigate({ area: "activity", activityId: event.id })
            }
          >
            <span>
              <strong>{event.label}</strong>
              <small>
                {activityPhase(event)} · <ActivityTime at={event.at} compact />
              </small>
              {event.operation && <small>{event.operation}</small>}
            </span>
          </button>
        ))}
      </nav>
      {!items.length && <p className="description">No matching events.</p>}
      <p className="description activity-retention">
        Recorded metadata only. App operations remain available across restarts.
      </p>
    </div>
  );
}
