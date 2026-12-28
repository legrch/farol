// What was asked of this Mac last.
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import type { recentRows } from "./rows";

export function RecentActivity({
  rows,
  facade,
}: {
  rows: ReturnType<typeof recentRows>;
  facade: RendererFacade;
}) {
  return (
    <section className="home-recent" aria-labelledby="home-recent-title">
      <div className="home-section-title">
        <h2 id="home-recent-title">Recent activity</h2>
        <button onClick={() => facade.navigate({ area: "activity" })}>
          Show all
        </button>
      </div>
      {rows.map((event) => (
        <button
          className="home-row"
          key={event.id}
          onClick={() =>
            facade.navigate({ area: "activity", activityId: event.id })
          }
        >
          <time>{event.time}</time>
          <span className="home-row-label">{event.label}</span>
          <span className="home-event-state">{event.state}</span>
        </button>
      ))}
      {!rows.length && (
        <p className="description">
          Activity will appear here as you use Farol.
        </p>
      )}
    </section>
  );
}
