import { useEffect, useRef, useState } from "react";
import {
  CommandListSchema,
  CommandStoppedSchema,
  type AskCommands,
  type CommandRow,
} from "../../../ipc/computer/commands";
import { ActivityTime } from "./ActivityTime";

const states = {
  running: "Running",
  stopping: "Stopping…",
  requested: "Stop requested",
  exited: "Ended, but something it started may still be running",
  unknown: "Farol does not know whether it is still running",
};

function elapsed(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  return minutes < 60
    ? `${minutes} min ${seconds % 60} s`
    : `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

function Command({
  row,
  ask,
  available,
  poll,
  latestPoll,
  refresh,
  now,
  named,
}: {
  row: CommandRow;
  ask: AskCommands;
  available: boolean;
  poll: number;
  latestPoll: () => number;
  refresh: () => void;
  now: number;
  // Its text alone does not tell this command from the others.
  named: boolean;
}) {
  const sending = useRef(false);
  const [outcome, setOutcome] = useState<{
    message: string;
    through?: number;
  }>();
  const result =
    outcome && (outcome.through === undefined || poll <= outcome.through)
      ? outcome.message
      : "";
  const { commandId, client, text, folder } = row;
  const label = text || "Command hidden";
  const at = Number(row.startedAt);
  const seconds = Math.max(0, Math.floor((now - at) / 1000));
  async function stop() {
    if (sending.current || result || !available || !row.canStop) return;
    sending.current = true;
    setOutcome({ message: states.stopping });
    let message = "Farol could not confirm the stop.";
    try {
      const answer = CommandStoppedSchema.safeParse(
        await ask({
          kind: "stop",
          commandId,
          ...(client && { client }),
        }),
      );
      if (answer.success && answer.data.client === client)
        message = states.stopping;
    } catch {
      // Only a later list can offer another stop.
    } finally {
      setOutcome({ message, through: latestPoll() });
      sending.current = false;
      refresh();
    }
  }
  return (
    <div className="activity-command">
      <div>
        {client === "claude-local" && <small>Claude</small>}
        <code title={text}>{label}</code>
        {named && <small>{commandId}</small>}
        {folder && <small>{folder}</small>}
        <small>
          Started <ActivityTime at={at} compact /> · {elapsed(seconds)}
        </small>
      </div>
      <span role="status">{result || states[row.state]}</span>
      {available && !result && row.canStop && (
        <button
          type="button"
          aria-label={`Stop ${label}${named ? `, ${commandId}` : ""}${client ? ", Claude" : ""}`}
          onClick={() => void stop()}
        >
          Stop
        </button>
      )}
    </div>
  );
}

export function Commands({ ask }: { ask: AskCommands }) {
  const latestPoll = useRef(0);
  const refresh = useRef<() => void>(() => {});
  const [now, setNow] = useState(Date.now);
  const [list, setList] = useState<{
    commands: CommandRow[];
    more: boolean;
    // Nothing was read yet while it is undefined.
    available?: boolean;
    poll: number;
  }>({
    commands: [],
    more: false,
    poll: 0,
  });

  useEffect(() => {
    let closed = false;
    let reading = false;
    let queued = false;
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      clearTimeout(timer);
      if (closed || document.visibilityState === "hidden") return;
      if (reading) {
        queued = true;
        return;
      }
      reading = true;
      const poll = ++latestPoll.current;
      const answer = CommandListSchema.safeParse(
        await ask({ kind: "list" }).catch(() => null),
      );
      if (closed) return;
      reading = false;
      if (answer.success) setList({ ...answer.data, available: true, poll });
      else setList((previous) => ({ ...previous, available: false }));
      if (queued) {
        queued = false;
        void read();
      } else {
        timer = setTimeout(() => void read(), 2000);
      }
    }
    refresh.current = read;
    document.addEventListener("visibilitychange", read);
    void read();
    return () => {
      closed = true;
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", read);
    };
  }, [ask]);

  useEffect(() => {
    if (!list.commands.length) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [list.commands.length]);

  if (!list.commands.length && list.available !== false) return null;
  return (
    <section className="activity-commands" aria-label="Running commands">
      <h2>Running commands</h2>
      {list.available === false && (
        <p role="status">Farol cannot read the running commands right now.</p>
      )}
      {list.commands.map((row) => (
        <Command
          key={`${row.client ?? ""}:${row.commandId}`}
          row={row}
          ask={ask}
          now={now}
          named={
            !row.text ||
            list.commands.some(
              (other) => other !== row && other.text === row.text,
            )
          }
          available={list.available === true}
          poll={list.poll}
          latestPoll={() => latestPoll.current}
          refresh={() => refresh.current()}
        />
      ))}
      {list.more && <p>More commands are running than are shown here.</p>}
    </section>
  );
}
