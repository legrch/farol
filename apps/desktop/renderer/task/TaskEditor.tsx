import { useState } from "react";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { taskActionFeedback } from "./feedback";
import { useTaskActions } from "./actions";

export function TaskEditor({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  const task = snapshot.tasks.tasks.find(
    (item) => item.taskId === snapshot.destination.taskId,
  );
  const [label, setLabel] = useState(task?.label ?? "");
  const taskId = snapshot.destination.taskId;
  const actionLabels = [
    ["rename", "Rename"],
    ["pin", "Pin"],
    ["cancel", "Cancel work"],
    ["close", "Close chat"],
  ] as const;
  const { resultFor, disabled, run } = useTaskActions(facade, snapshot, taskId);
  const results = actionLabels.flatMap(([action, label]) => {
    const id = `${action}:${taskId}`;
    const result = resultFor(id);
    return result
      ? [
          <p key={id} role="status">
            {taskActionFeedback(label, result)}
          </p>,
        ]
      : [];
  });
  const resultView = results.length > 0 && (
    <section aria-label="Chat action results">
      {results}
      {actionLabels.some(([action]) =>
        ["pending", "unknown"].includes(
          resultFor(`${action}:${taskId}`)?.state ?? "",
        ),
      ) && (
        <button
          className="text-button"
          onClick={() => facade.overlay("unresolved-actions")}
        >
          Inspect action details
        </button>
      )}
    </section>
  );
  if (!task)
    return (
      <div>
        {resultView}
        <p>No current chat is selected.</p>
      </div>
    );
  return (
    <div>
      <div className="field">
        <label htmlFor="task-label">
          {task.agent ? "Task name" : "Chat name"}
        </label>
        <input
          id="task-label"
          value={label}
          maxLength={80}
          onChange={(event) => setLabel(event.target.value)}
        />
      </div>
      <div className="control-row">
        <button
          disabled={disabled("rename") || !label.trim()}
          onClick={() =>
            run({ kind: "task.rename", taskId: task.taskId, label }, "rename")
          }
        >
          Rename
        </button>
        <button
          disabled={disabled("pin")}
          onClick={() =>
            run(
              { kind: "task.pin", taskId: task.taskId, pinned: !task.pinned },
              "pin",
            )
          }
        >
          {task.pinned ? "Unpin" : "Pin"}
        </button>
        <button
          disabled={
            disabled("cancel") ||
            !["running", "event_driven"].includes(task.lifecycle)
          }
          onClick={() =>
            run({ kind: "task.cancel", taskId: task.taskId }, "cancel")
          }
        >
          Cancel work
        </button>
        <button
          disabled={disabled("close")}
          onClick={() =>
            run({ kind: "task.close", taskId: task.taskId }, "close")
          }
        >
          Close chat
        </button>
      </div>
      {resultView}
    </div>
  );
}
