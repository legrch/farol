import { useState } from "react";
import type { Intent, RendererFacade, WindowSnapshot } from "./contract";
import { agentOwesResult } from "../../modules/chat/contract/agent";
import type { ProductTaskCommand } from "../../modules/chat/contract/product-task";
export function taskActionFeedback(label: string, result: Intent) {
  if (result.state === "pending") return `${label}: In progress…`;
  if (result.state === "unknown")
    return `${label}: Outcome unknown. The action may have taken effect. Review the retained result in Unresolved actions before continuing.`;
  if (result.state === "refused") {
    if (result.code === "TASK_OPERATION_IN_PROGRESS")
      return `${label}: Another action is still in progress. Wait for its result.`;
    if (result.code === "TASK_CANCEL_PAGE_CHANGED")
      return `${label}: Not cancelled. The ChatGPT window no longer shows this task's turn. Use Stop in the ChatGPT window if something is still running there.`;
    if (result.code === "TASK_CANCEL_NOT_YET_BOUND")
      return `${label}: Not cancelled yet. ChatGPT has not shown this turn's message. Try again in a moment, or use Stop in the ChatGPT window.`;
    return `${label}: Could not be completed.`;
  }
  return `${label}: Confirmed.`;
}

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
  const [returned, setReturned] = useState<
    Record<string, { result: Intent; retained: Intent | undefined }>
  >({});
  const taskId = snapshot.destination.taskId;
  const actionLabels = [
    ["rename", "Rename"],
    ["pin", "Pin"],
    ["cancel", "Cancel work"],
    ["close", "Close chat"],
  ] as const;
  const resultFor = (id: string) => {
    const current = snapshot.intents[id];
    const local = returned[id];
    return local && local.retained === current ? local.result : current;
  };
  const disabled = (action: string) => {
    const result = resultFor(`${action}:${taskId}`);
    return (
      snapshot.status !== "current" ||
      result?.state === "pending" ||
      result?.state === "unknown"
    );
  };
  const run = (command: ProductTaskCommand, action: string) => {
    const id = `${action}:${taskId}`;
    const latest = facade.getSnapshot();
    const retained = latest.intents[id];
    if (
      latest.status !== "current" ||
      retained?.state === "pending" ||
      retained?.state === "unknown"
    )
      return;
    void facade.task(command, id).then((result) => {
      const retained = facade.getSnapshot().intents[id];
      // Immediate validation refusals need not enter the controller map. A
      // late reply must never replace another dispatch's retained result.
      if (retained === result || retained === latest.intents[id])
        setReturned((previous) => ({
          ...previous,
          [id]: { result, retained },
        }));
    });
  };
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
            // An Agent of an earlier version that still owes its result: Cancel
            // is what records it as unknown, whatever the chat itself is doing.
            (!agentOwesResult(task.agent) &&
              !["running", "event_driven"].includes(task.lifecycle))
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
