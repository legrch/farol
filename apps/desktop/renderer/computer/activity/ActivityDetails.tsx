import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { engineDown } from "../../../ipc/shell/runtime";
import { Icon } from "../../kit/Icon";
import { ActivityTime } from "./ActivityTime";
import { activityPhase, activitySummary } from "./model";

export function ActivityDetails({
  snapshot,
  facade,
  selected,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  selected: WindowSnapshot["activity"][number];
}) {
  const matchingChat = snapshot.tasks.tasks.some(
    (task) =>
      task.taskId === selected.taskId && task.turnId === selected.turnId,
  );
  const { summary, outcome } = activitySummary(selected);
  return (
    <>
      <div className="activity-header">
        <Icon name="activity" />
        <div>
          <strong
            className={
              selected.phase === "outcome_unknown"
                ? "activity-unknown"
                : undefined
            }
          >
            {activityPhase(selected)}
          </strong>
          <p>
            <ActivityTime at={selected.at} />
          </p>
        </div>
        {matchingChat && !engineDown(snapshot.engine) && (
          <button
            type="button"
            onClick={() => {
              const latest = facade.getSnapshot();
              const recorded = latest.activity.some(
                (event) =>
                  event.id === selected.id &&
                  event.taskId === selected.taskId &&
                  event.turnId === selected.turnId,
              );
              const task = latest.tasks.tasks.find(
                (item) =>
                  item.taskId === selected.taskId &&
                  item.turnId === selected.turnId,
              );
              if (
                latest.status === "current" &&
                latest.runtime === "ready" &&
                recorded &&
                task &&
                task.agent?.observation !== "unavailable"
              )
                facade.navigate({ area: "chatgpt", taskId: task.taskId });
            }}
          >
            View chat
          </button>
        )}
      </div>
      {!matchingChat && (
        <div className="activity-history-limit">
          <h2>Chat no longer available here</h2>
          <p>
            The recorded conversation is no longer available in this slot. Its
            event can still be inspected.
          </p>
        </div>
      )}
      <h2>What was recorded</h2>
      <div className="activity-event">
        <ActivityTime at={selected.at} compact />
        <strong>{summary}</strong>
        <p>{outcome}</p>
      </div>
      <dl className="activity-facts">
        {[
          ["Event kind", selected.kind],
          ["Phase", selected.phase ?? "Not recorded"],
          ["Terminal code", selected.code ?? "Not recorded"],
          ["Operation", selected.operation ?? "Not recorded"],
        ].map(([key, value]) => (
          <div key={key}>
            <dt>{key}</dt>
            <dd>
              <code>{value}</code>
            </dd>
          </div>
        ))}
      </dl>
      <details className="activity-identifiers">
        <summary>Available technical identifiers</summary>
        <dl className="activity-facts">
          {[
            ["Event identity", selected.id],
            ["Task identity", selected.taskId],
            ["Turn identity", selected.turnId],
            ["Generation", selected.generation],
          ].map(([key, value]) => (
            <div key={key}>
              <dt>{key}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      </details>
      <p className="description">
        Only recorded metadata is shown. Conversation text, file contents and
        full tool payloads are excluded.
      </p>
    </>
  );
}
