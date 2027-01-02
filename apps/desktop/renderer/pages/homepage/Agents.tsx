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

function Agent({
  row,
  ask,
  poll,
  latestPoll,
  available,
}: {
  row: AgentRow;
  ask: AskAgents;
  poll: number;
  available: boolean;
  latestPoll: () => number;
}) {
  const [outcome, setOutcome] = useState<{
    message: string;
    through?: number;
  }>();
  const sending = useRef(false);
  const { taskId, dispatchId, release } = row;
  // A poll already in progress when the reply arrived cannot reopen an action.
  const result =
    outcome && (outcome.through === undefined || outcome.through >= poll)
      ? outcome.message
      : "";
  async function act() {
    if (!available || sending.current || result) return;
    if (release && !window.confirm(warning)) return;
    if (!release && !(row.canStop && dispatchId)) return;
    sending.current = true;
    setOutcome({ message: release ? "Releasing folder…" : "Requesting stop…" });
    let message = release
      ? "Farol could not confirm the release."
      : "Farol could not confirm the stop.";
    try {
      if (release) {
        const answer = await ask({ kind: "release", target: release });
        if (AgentReleasedSchema.safeParse(answer).success) message = released;
      } else if (dispatchId) {
        const answer = AgentStoppedSchema.safeParse(
          await ask({ kind: "stop", taskId, dispatchId }),
        );
        if (answer.success)
          message = answer.data.ended ? "Agent stopped." : "Stop requested.";
      }
    } catch {
      // Only a new inventory can offer another owner decision.
    } finally {
      setOutcome({ message, through: latestPoll() });
      sending.current = false;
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
      {available &&
        !result &&
        !row.releasedAt &&
        (release || (row.canStop && dispatchId)) && (
          <button onClick={() => void act()}>
            {release ? "Release folder" : "Stop"}
          </button>
        )}
    </div>
  );
}

type Inventory = {
  state: "loading" | "list" | "unavailable";
  rows: AgentRow[];
  poll: number;
};

// Refresh only the list. An action belongs to the exact row that was clicked.
export function Agents({ ask }: { ask: AskAgents }) {
  const started = useRef(0);
  const [{ state, rows, poll }, setList] = useState<Inventory>({
    state: "loading",
    rows: [],
    poll: 0,
  });
  useEffect(() => {
    let closed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      const poll = ++started.current;
      const result = AgentListSchema.safeParse(
        await ask({ kind: "list" }).catch(() => null),
      );
      if (closed) return;
      if (result.success) {
        setList({ state: "list", rows: result.data.rows, poll });
      } else {
        setList((previous) => ({ ...previous, state: "unavailable" }));
      }
      timer = setTimeout(() => void read(), 10000);
    }
    void read();
    return () => {
      closed = true;
      clearTimeout(timer);
    };
  }, [ask]);
  if (state === "loading" || !rows.length) return null;
  return (
    <section className="home-recent" aria-label="Coding agents">
      <h2>Coding agents</h2>
      {state === "unavailable" && (
        <p role="status">Farol cannot read the agents right now.</p>
      )}
      {rows.map((row) => (
        <Agent
          key={row.taskId}
          available={state === "list"}
          poll={poll}
          latestPoll={() => started.current}
          row={row}
          ask={ask}
        />
      ))}
    </section>
  );
}
