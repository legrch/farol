import { useCallback, useEffect, useRef, useState } from "react";
import {
  HandoffReplySchema,
  type HandoffCommand,
  type HandoffReply,
  type HandoffTask,
  type HandoffView,
} from "../../../src/pkg/ipc/handoff";
import type { ApprovedProductWorkspace } from "../../../src/pkg/product-settings/contract";
import { folderDisplayName } from "../../../src/ui/access";
import type { RendererFacade } from "../../../src/ui/renderer/contract";
import { Overlay } from "./overlay";

const handoffNote =
  "Neither disconnecting ChatGPT nor turning coding tasks off stops running work.";
const handoffPollMs = 5_000;

const states: Record<HandoffTask["lifecycle"], string> = {
  running: "Running",
  needs_input: "Waiting for you in Codex",
  completed: "Finished",
  failed: "Failed",
  interrupted: "Stopped",
  outcome_unknown: "Unknown",
  refused: "Not started",
};
/** What Codex reported of a turn that nobody has looked at since. */
const reports: Record<NonNullable<HandoffTask["reportedLifecycle"]>, string> = {
  completed: "Codex reported it finished",
  failed: "Codex reported it failed",
  interrupted: "Codex reported it stopped",
};
const running = (task: HandoffTask) =>
  !task.reportedLifecycle &&
  (task.lifecycle === "running" || task.lifecycle === "needs_input");
/** The task may still be at work and Farol cannot tell. */
const unclear = (task: HandoffTask) =>
  !task.reportedLifecycle && task.lifecycle === "outcome_unknown";
/** A task that may still be at work. */
const live = (task: HandoffTask) => running(task) || unclear(task);

function clock(at: string): string {
  const date = new Date(at);
  return date.toLocaleString(undefined, {
    ...(date.toDateString() === new Date().toDateString()
      ? {}
      : { weekday: "short" as const }),
    hour: "2-digit",
    minute: "2-digit",
  });
}

function problemText(command: HandoffCommand, code: string): string {
  const unknown = code === "HANDOFF_OUTCOME_UNKNOWN";
  if (command.kind === "stop")
    return unknown
      ? "Farol does not know whether Codex took the stop. Look in Codex."
      : "The stop was refused. Look in Codex.";
  if (command.kind === "revoke")
    return unknown
      ? "Farol does not know whether it was turned off. Turn it off again."
      : "Not turned off. Try again.";
  if (unknown) return "Farol does not know whether this was saved.";
  if (code === "HANDOFF_CODEX_UNAVAILABLE")
    return "Not turned on: Farol cannot reach Codex.";
  if (code === "HANDOFF_FOLDER_REFUSED")
    return "Not turned on: Farol cannot use this folder.";
  return "Not turned on.";
}

export type Handoff = Readonly<{
  /** Null until it was read, and for good where nothing serves coding tasks. */
  view: HandoffView | null;
  unread: boolean;
  busy: boolean;
  problem: Readonly<{ at: string; text: string }> | null;
  act(command: HandoffCommand, at: string): Promise<void>;
}>;

/**
 * The window's reading of coding tasks. It reads again by itself while a task
 * may change and when the permission ends, so that the owner never has to ask.
 */
export function useHandoff(facade: RendererFacade, changed: unknown): Handoff {
  const [view, setView] = useState<HandoffView | null>(null);
  const [unread, setUnread] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Handoff["problem"]>(null);
  const [reads, setReads] = useState(0);
  const latest = useRef(0);
  // Only what has once answered is ever said to be unreadable, so that a window
  // without coding tasks shows nothing of them.
  const served = useRef(false);
  const ask = useCallback(
    async (command: HandoffCommand): Promise<HandoffReply | null> => {
      if (!facade.handoff) return { ok: false, code: "HANDOFF_UNAVAILABLE" };
      const parsed = HandoffReplySchema.safeParse(
        await facade.handoff(command).catch(() => null),
      );
      return parsed.success ? parsed.data : null;
    },
    [facade],
  );
  const read = useCallback(async () => {
    const turn = ++latest.current;
    const reply = await ask({ kind: "read" });
    if (turn !== latest.current) return;
    if (reply?.ok) setView(reply.view);
    // What was last read stays, so that turning off stays possible.
    if (reply?.ok === false && reply.code === "HANDOFF_UNAVAILABLE") {
      served.current = false;
      setView(null);
    } else if (reply) served.current = true;
    setUnread(!reply?.ok && served.current);
    setReads((count) => count + 1);
  }, [ask]);
  // An answer that arrives after the page has moved on is dropped.
  const drop = useCallback(() => {
    latest.current++;
  }, []);
  useEffect(() => {
    void read();
    return drop;
  }, [read, drop, changed]);
  useEffect(() => {
    if (busy) return;
    const until = view?.allowed ? Date.parse(view.allowed.until) : 0;
    const wait =
      unread || view?.tasks.some(live)
        ? handoffPollMs
        : until > Date.now()
          ? until - Date.now() + 1_000
          : null;
    if (wait === null) return;
    const timer = setTimeout(() => void read(), wait);
    return () => clearTimeout(timer);
  }, [view, unread, busy, reads, read]);
  const act = useCallback(
    async (command: HandoffCommand, at: string) => {
      setBusy(true);
      setProblem(null);
      const turn = ++latest.current;
      const reply = await ask(command);
      setBusy(false);
      if (reply?.ok && turn === latest.current) {
        setView(reply.view);
        setUnread(false);
        return;
      }
      if (!reply?.ok)
        setProblem({
          at,
          text: problemText(command, reply?.code ?? "HANDOFF_OUTCOME_UNKNOWN"),
        });
      // The change is not sent again; what became of it is read.
      await read();
    },
    [ask, read],
  );
  return { view, unread, busy, problem, act };
}

/** The one control of an approved folder. */
export function HandoffSwitch({
  handoff,
  workspace,
  workspaces,
  ready,
  down,
}: {
  handoff: Handoff;
  workspace: ApprovedProductWorkspace;
  workspaces: readonly ApprovedProductWorkspace[];
  ready: boolean;
  down: boolean;
}) {
  const [asking, setAsking] = useState(false);
  // The message of a stopped engine must not lie behind this sheet.
  useEffect(() => {
    if (down) setAsking(false);
  }, [down]);
  const { view, problem } = handoff;
  if (!view) return null;
  const at = workspace.workspaceId;
  const current =
    view.allowed && Date.parse(view.allowed.until) > Date.now()
      ? view.allowed
      : null;
  const until = current?.workspaceId === at ? current.until : null;
  const other =
    current && !until
      ? workspaces.find((item) => item.workspaceId === current.workspaceId)
      : undefined;
  const writable = workspace.access === "write";
  return (
    <div className="handoff-switch">
      <label>
        <input
          type="checkbox"
          aria-label={`ChatGPT may start coding tasks in ${folderDisplayName(workspace)}`}
          checked={until !== null}
          disabled={down || handoff.busy || (!until && (!writable || !ready))}
          onChange={() =>
            until ? void handoff.act({ kind: "revoke" }, at) : setAsking(true)
          }
        />
        ChatGPT may start coding tasks here
      </label>
      {until ? (
        <p className="description">
          Until {clock(until)}: writes only in this folder, no network, and
          Codex asks you for approvals in Codex.
        </p>
      ) : !writable ? (
        <p className="description">Needs Read &amp; write access.</p>
      ) : null}
      {problem?.at === at && (
        <p className="description" role="status">
          {problem.text}
        </p>
      )}
      {asking && !down && (
        <Overlay
          title={`Allow coding tasks in ${folderDisplayName(workspace)}?`}
          onClose={() => setAsking(false)}
        >
          <p>
            For 12 hours, ChatGPT can start Codex tasks that write only in this
            folder, with no network, and Codex asks you for approvals in Codex.
          </p>
          {/* Say more here once ChatGPT is given a turn's evidence: changed
              file names, commands and exit codes (question 4). */}
          <p className="description">ChatGPT sees their final answers.</p>
          {other && (
            <p className="description">
              This turns it off for {folderDisplayName(other)}.
            </p>
          )}
          <button
            type="button"
            className="primary"
            disabled={!ready || handoff.busy}
            onClick={() => {
              setAsking(false);
              void handoff.act({ kind: "allow", workspaceId: at }, at);
            }}
          >
            Allow
          </button>
          <button type="button" onClick={() => setAsking(false)}>
            Cancel
          </button>
        </Overlay>
      )}
    </div>
  );
}

/** Where the permission was never read, turning it off is still offered. */
export function HandoffUnread({
  handoff,
  down,
}: {
  handoff: Handoff;
  down: boolean;
}) {
  if (down || handoff.view || !handoff.unread) return null;
  return (
    <p className="description" role="status">
      Coding tasks could not be read.{" "}
      <button
        type="button"
        className="text-button"
        disabled={handoff.busy}
        onClick={() => void handoff.act({ kind: "revoke" }, "")}
      >
        Turn coding tasks off
      </button>
      {handoff.problem && ` ${handoff.problem.text}`}
    </p>
  );
}

function HandoffRow({
  task,
  handoff,
  down,
}: {
  task: HandoffTask;
  handoff: Handoff;
  down: boolean;
}) {
  const asked = task.pending === "cancel" || task.cancelRequested;
  const ended = !live(task);
  // The engine names the path; its last part is what the owner calls it.
  const folder =
    task.folder.split(/[\\/]/u).filter(Boolean).at(-1) ?? task.folder;
  const times = [
    task.startedAt && `started ${clock(task.startedAt)}`,
    task.seenAt && `last seen ${clock(task.seenAt)}`,
  ].filter(Boolean);
  return (
    <li aria-label={`Task in ${folder}`}>
      <strong title={task.folder}>{folder}</strong>
      <span>
        {task.reportedLifecycle
          ? reports[task.reportedLifecycle]
          : states[task.lifecycle]}
      </span>
      {times.length > 0 && <small>{times.join(" · ")}</small>}
      {asked && (
        <p className="description">
          Stop: asked{task.cancelRequested ? ", taken" : ""}
          {ended ? ", ended" : ""}
          {!task.cancelRequested && !ended ? ", not confirmed yet" : ""}.
        </p>
      )}
      {unclear(task) && (
        <p className="description">
          Farol cannot tell whether this task is running. Look in Codex. No new
          task starts in this folder meanwhile.
        </p>
      )}
      {running(task) &&
        !asked &&
        (task.canStop && task.dispatchId && !down ? (
          <button
            type="button"
            className="subtle"
            disabled={handoff.busy}
            onClick={() =>
              void handoff.act(
                {
                  kind: "stop",
                  taskId: task.taskId,
                  dispatchId: task.dispatchId!,
                },
                task.taskId,
              )
            }
          >
            Stop
          </button>
        ) : (
          <p className="description">Stop it in Codex.</p>
        ))}
      {handoff.problem?.at === task.taskId && (
        <p className="description" role="status">
          {handoff.problem.text}
        </p>
      )}
    </li>
  );
}

/** The short list of started tasks; nothing where there is none. */
export function HandoffTasks({
  facade,
  changed,
  down,
}: {
  facade: RendererFacade;
  changed: unknown;
  down: boolean;
}) {
  const handoff = useHandoff(facade, changed);
  const { view, unread } = handoff;
  // Every task that may be at work, and the latest five that are not.
  let ended = 0;
  const tasks = view?.tasks.filter((task) => live(task) || ++ended <= 5);
  if (!tasks?.length && (!unread || down)) return null;
  return (
    <section className="settings-group" aria-label="Coding tasks">
      <h2>Coding tasks</h2>
      {unread && !down && (
        <p className="description" role="status">
          Coding tasks could not be read.
        </p>
      )}
      {!!tasks?.length && (
        <>
          <p className="description">{handoffNote}</p>
          <ul className="handoff-tasks">
            {tasks.map((task) => (
              <HandoffRow
                key={task.taskId}
                task={task}
                handoff={handoff}
                down={down}
              />
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

/** Said beside Disconnect, and only while something is at work. */
export function HandoffRunningNote({
  facade,
  changed,
}: {
  facade: RendererFacade;
  changed: unknown;
}) {
  const { view } = useHandoff(facade, changed);
  return view?.tasks.some(live) ? (
    <p className="description">{handoffNote}</p>
  ) : null;
}
