import { useEffect, useRef, useState } from "react";
import {
  AgentListSchema,
  AgentReleasedSchema,
  AgentStoppedSchema,
  type AgentRow,
  type AskAgents,
} from "../../../ipc/task/agents";

const warning =
  "Farol does not know whether this agent started. If it did, it may still be changing files in this folder. Release the folder anyway?";
const released = "Folder released. Whether the agent started is still unknown.";

function Agent({ row, ask }: { row: AgentRow; ask: AskAgents }) {
  const [result, setResult] = useState("");
  const sending = useRef(false);
  const { taskId, dispatchId, release } = row;
  async function act() {
    if (sending.current) return;
    if (release && !window.confirm(warning)) return;
    if (!release && !(row.canStop && dispatchId)) return;
    sending.current = true;
    setResult(release ? "Releasing folder…" : "Requesting stop…");
    try {
      if (release) {
        const answer = await ask({ kind: "release", target: release });
        setResult(
          AgentReleasedSchema.safeParse(answer).success
            ? released
            : "Farol could not confirm the release.",
        );
      } else if (dispatchId) {
        const answer = AgentStoppedSchema.safeParse(
          await ask({ kind: "stop", taskId, dispatchId }),
        );
        setResult(
          answer.success
            ? answer.data.ended
              ? "Agent stopped."
              : "Stop requested."
            : "Farol could not confirm the stop.",
        );
      }
    } catch {
      setResult(
        release
          ? "Farol could not confirm the release."
          : "Farol could not confirm the stop.",
      );
    }
  }
  const status = row.releasedAt
    ? released
    : result ||
      (row.pending === "create" || row.pending === "continue"
        ? "Start unknown"
        : (row.reportedLifecycle ?? row.lifecycle).replaceAll("_", " "));
  return (
    <div className="home-row">
      <span className="home-row-label">
        {row.folder}
        <br />
        <small>{taskId}</small>
      </span>
      <span className="home-event-state" role="status">
        {status}
      </span>
      {!result &&
        !row.releasedAt &&
        (release || (row.canStop && dispatchId)) && (
          <button onClick={() => void act()}>
            {release ? "Release folder" : "Stop"}
          </button>
        )}
    </div>
  );
}

// Refresh only the list. An action belongs to the exact row that was clicked.
export function Agents({ ask }: { ask: AskAgents }) {
  const [rows, setRows] = useState<AgentRow[]>([]);
  useEffect(() => {
    let closed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      const result = AgentListSchema.safeParse(
        await ask({ kind: "list" }).catch(() => null),
      );
      if (closed) return;
      setRows(result.success ? result.data.rows : []);
      timer = setTimeout(() => void read(), 10000);
    }
    void read();
    return () => {
      closed = true;
      clearTimeout(timer);
    };
  }, [ask]);
  if (!rows.length) return null;
  return (
    <section className="home-recent" aria-label="Coding agents">
      <h2>Coding agents</h2>
      {rows.map((row) => (
        <Agent
          key={[
            row.taskId,
            row.dispatchId,
            row.pending,
            row.release?.operationId,
            row.release?.revision,
            row.lifecycle,
            row.reportedLifecycle,
            row.cancelRequested,
          ].join(":")}
          row={row}
          ask={ask}
        />
      ))}
    </section>
  );
}
